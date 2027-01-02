from __future__ import annotations

import hashlib
import os
import threading
import time
from dataclasses import dataclass
from pathlib import Path

import pytest

from folder_sync.core.backup import Versions
from folder_sync.core.control import RunControl
from folder_sync.core.errors import (
    CancelledError,
    ChangedError,
    InvalidRootError,
    SyncError,
)
from folder_sync.core.executor import (
    BLOCK_SIZE,
    Execution,
    ItemStatus,
    ProgressEvent,
    RunSummary,
    execute,
)
from folder_sync.core.journal import JournalStage
from folder_sync.core.model import (
    Entry,
    EntryKind,
    Issue,
    OperationKind,
    Snapshot,
    SyncMode,
    SyncPlan,
)
from folder_sync.core.planner import plan
from folder_sync.core.preview import Preview, analyze_folders
from folder_sync.core.scanner import scan
from folder_sync.core.store import Profile, Store
from folder_sync.core.volume import volume_for_path

pytestmark = pytest.mark.skipif(
    os.name != "nt", reason="Windows-only real filesystem tests"
)

EMPTY_SHA256 = (
    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)


@dataclass
class Fixture:
    left: Path
    right: Path
    store: Store
    profile: Profile


@pytest.fixture
def fx(tmp_path: Path):
    left = tmp_path / "origen"
    right = tmp_path / "destino"
    left.mkdir()
    right.mkdir()
    volume = volume_for_path(left)
    profile = Profile(
        id="p",
        left_path=left,
        right_path=right,
        left_volume=volume.identity,
        right_volume=volume_for_path(right).identity,
        mode=SyncMode.ONE_WAY,
    )
    store = Store.open(tmp_path / "app.db")
    store.save_profile(profile)
    store.begin_run("run-1", profile.id)
    try:
        yield Fixture(left=left, right=right, store=store, profile=profile)
    finally:
        store.close()


def analyze(fx: Fixture) -> Preview:
    return analyze_folders(fx.left, fx.right)


def execute_preview(
    fx: Fixture,
    preview: Preview | SyncPlan,
    *,
    run_id: str = "run-1",
    control: RunControl | None = None,
    emit=None,
    block_size: int = BLOCK_SIZE,
    fault_injector=None,
) -> RunSummary:
    sync_plan = preview.plan if isinstance(preview, Preview) else preview
    return execute(
        Execution(
            plan=sync_plan,
            store=fx.store,
            run_id=run_id,
            profile_id="p",
            left=fx.left,
            right=fx.right,
            control=control if control is not None else RunControl(),
            block_size=block_size,
            fault_injector=fault_injector,
        ),
        emit,
    )


def run_fx(
    fx: Fixture,
    *,
    control: RunControl | None = None,
    fault_injector=None,
    block_size: int = BLOCK_SIZE,
):
    preview = analyze(fx)
    events: list[ProgressEvent] = []
    summary = execute_preview(
        fx,
        preview,
        control=control,
        emit=events.append,
        fault_injector=fault_injector,
        block_size=block_size,
    )
    return preview, summary, events


def test_copies_new_file_and_verifies_destination(fx: Fixture) -> None:
    (fx.left / "hola.txt").write_bytes(b"abc")
    _, summary, events = run_fx(fx)
    assert [item.relative_path for item in summary.completed] == ["hola.txt"]
    assert summary.failed == []
    assert summary.cancelled is False
    assert summary.copied_bytes == 3
    assert (fx.right / "hola.txt").read_bytes() == b"abc"
    phases = [event.phase for event in events]
    assert "copying" in phases
    assert "verifying" in phases
    assert phases[-1] == "completed"
    assert any(
        event.phase == "completed"
        and event.bytes_done == 3
        and event.status == ItemStatus.COMPLETED
        for event in events
    )
    assert fx.store.pending_intents("p") == []
    assert fx.store.load_baseline("p").hashes["hola.txt"] == hashlib.sha256(
        b"abc"
    ).hexdigest()
    owner = fx.right / ".folder-sync-lab" / "owner.json"
    assert owner.read_text(encoding="utf-8") == "folder-sync-lab"


def test_replace_keeps_previous_version(fx: Fixture) -> None:
    (fx.left / "doc.txt").write_bytes(b"nuevo")
    (fx.right / "doc.txt").write_bytes(b"anterior")
    _, summary, _ = run_fx(fx)
    assert len(summary.completed) == 1
    assert summary.failed == []
    assert (fx.right / "doc.txt").read_bytes() == b"nuevo"
    versions_dir = fx.right / ".folder-sync-lab" / "versions"
    backups = sorted(
        path
        for path in versions_dir.iterdir()
        if path.is_file()
        and path.name.startswith("doc.txt.")
        and path.name.endswith(".bak")
    )
    assert len(backups) == 1
    assert backups[0].read_bytes() == b"anterior"
    assert backups[0].parent == versions_dir
    assert Versions.open(fx.right).used_bytes() >= len(b"anterior")


def test_destination_only_files_are_never_deleted(fx: Fixture) -> None:
    (fx.left / "a.txt").write_bytes(b"a")
    (fx.right / "solo-destino.txt").write_bytes(b"conservar")
    _, summary, _ = run_fx(fx)
    assert summary.copied_bytes == 1
    assert (fx.right / "solo-destino.txt").read_bytes() == b"conservar"
    assert (fx.right / "a.txt").read_bytes() == b"a"
    skipped = {item.relative_path: item for item in summary.skipped}
    assert "solo-destino.txt" in skipped
    assert skipped["solo-destino.txt"].status == ItemStatus.SKIPPED
    assert skipped["solo-destino.txt"].error is None


def test_changed_source_size_keeps_destination_untouched(fx: Fixture) -> None:
    (fx.left / "x.txt").write_bytes(b"abc")
    preview = analyze(fx)
    (fx.left / "x.txt").write_bytes(b"cambiado")
    summary = execute_preview(fx, preview)
    assert len(summary.failed) == 1
    assert summary.completed == []
    assert "x.txt" not in {p.name for p in fx.right.iterdir()}
    assert list(fx.right.glob(".folder-sync-lab.tmp-*")) == []
    assert fx.store.pending_intents("p") == []
    assert fx.store.load_baseline("p").hashes == {}


def test_changed_source_same_size_keeps_destination_untouched(
    fx: Fixture,
) -> None:
    (fx.left / "x.txt").write_bytes(b"abc")
    (fx.right / "x.txt").write_bytes(b"old")
    preview = analyze(fx)
    (fx.left / "x.txt").write_bytes(b"xyz")  # same size, different hash
    summary = execute_preview(fx, preview)
    assert len(summary.failed) == 1
    assert summary.completed == []
    assert (fx.right / "x.txt").read_bytes() == b"old"
    assert list(fx.right.glob(".folder-sync-lab.tmp-*")) == []
    versions_dir = fx.right / ".folder-sync-lab" / "versions"
    assert list(versions_dir.iterdir()) == []
    assert fx.store.pending_intents("p") == []


def test_destination_changes_blocks_replace(fx: Fixture) -> None:
    (fx.left / "doc.txt").write_bytes(b"nuevo")
    (fx.right / "doc.txt").write_bytes(b"anterior")
    preview = analyze(fx)
    (fx.right / "doc.txt").write_bytes(b"ajeno")
    summary = execute_preview(fx, preview)
    assert len(summary.failed) == 1
    assert summary.completed == []
    assert (fx.right / "doc.txt").read_bytes() == b"ajeno"
    versions_dir = fx.right / ".folder-sync-lab" / "versions"
    if versions_dir.exists():
        assert list(versions_dir.iterdir()) == []
    assert fx.store.pending_intents("p") == []


def test_cancellation_keeps_already_published_files(fx: Fixture) -> None:
    (fx.left / "a.txt").write_bytes(b"1")
    (fx.left / "b.txt").write_bytes(b"2")
    preview = analyze(fx)
    control = RunControl()
    events: list[ProgressEvent] = []

    def on_event(event: ProgressEvent) -> None:
        events.append(event)
        if event.phase == "completed":
            control.cancel()

    summary = execute_preview(fx, preview, control=control, emit=on_event)
    assert summary.cancelled is True
    assert [item.relative_path for item in summary.completed] == ["a.txt"]
    assert summary.failed == []
    assert (fx.right / "a.txt").read_bytes() == b"1"
    assert not (fx.right / "b.txt").exists()
    assert fx.store.pending_intents("p") == []
    with pytest.raises(CancelledError):
        control.checkpoint()


def test_pause_does_not_publish_incomplete_temporary(fx: Fixture) -> None:
    data = bytes(range(256)) * 1200  # 307200 bytes, multiple blocks
    (fx.left / "big.bin").write_bytes(data)
    preview = analyze(fx)
    control = RunControl()
    paused = threading.Event()
    events: list[ProgressEvent] = []
    result: dict[str, RunSummary] = {}

    def on_event(event: ProgressEvent) -> None:
        events.append(event)
        if event.phase == "copying" and not paused.is_set():
            control.pause()
            paused.set()

    def worker() -> None:
        result["summary"] = execute_preview(
            fx,
            preview,
            control=control,
            emit=on_event,
            block_size=65536,
        )

    thread = threading.Thread(target=worker)
    thread.start()
    try:
        assert paused.wait(10), "copy did not reach the first progress event"
        time.sleep(0.2)
        assert thread.is_alive()
        assert not (fx.right / "big.bin").exists()
        temporaries = list(fx.right.glob(".folder-sync-lab.tmp-*"))
        assert len(temporaries) == 1
        control.resume()
        thread.join(15)
    finally:
        if thread.is_alive():
            control.cancel()
            thread.join(5)
    assert not thread.is_alive()
    summary = result["summary"]
    assert summary.cancelled is False
    assert len(summary.completed) == 1
    assert summary.failed == []
    assert (fx.right / "big.bin").read_bytes() == data
    assert list(fx.right.glob(".folder-sync-lab.tmp-*")) == []
    assert fx.store.pending_intents("p") == []
    assert any(event.phase == "verifying" for event in events)


def test_second_run_reports_no_changes(fx: Fixture) -> None:
    (fx.left / "a.txt").write_bytes(b"a")
    run_fx(fx)
    preview = analyze(fx)
    assert preview.plan.transfer_bytes == 0
    assert len(preview.plan.operations) == 1
    assert preview.plan.operations[0].kind == OperationKind.UNCHANGED
    fx.store.begin_run("run-2", "p")
    events: list[ProgressEvent] = []
    summary = execute_preview(fx, preview, run_id="run-2", emit=events.append)
    assert summary.completed == []
    assert summary.failed == []
    assert [item.relative_path for item in summary.skipped] == ["a.txt"]
    assert (fx.right / "a.txt").read_bytes() == b"a"


def test_conflict_blocks_even_earlier_copies(fx: Fixture) -> None:
    (fx.left / "a.txt").write_bytes(b"a")
    (fx.left / "z").mkdir()
    (fx.right / "z").write_bytes(b"keep")
    with pytest.raises(ChangedError, match="conflict"):
        execute_preview(fx, analyze(fx).plan)
    assert not (fx.right / "a.txt").exists()
    assert (fx.right / "z").read_bytes() == b"keep"
    assert not (fx.right / ".folder-sync-lab").exists()


def test_plan_with_issues_copies_nothing(fx: Fixture) -> None:
    (fx.left / "a.txt").write_bytes(b"a")
    preview = analyze(fx)
    broken = SyncPlan(
        operations=preview.plan.operations,
        issues=[Issue(None, "test")],
        transfer_bytes=preview.plan.transfer_bytes,
    )
    with pytest.raises(ChangedError):
        execute_preview(fx, broken)
    assert not (fx.right / "a.txt").exists()
    assert not (fx.right / ".folder-sync-lab").exists()


def test_internal_folder_without_marker_blocks_execution(fx: Fixture) -> None:
    (fx.left / "a.txt").write_bytes(b"a")
    internal = fx.right / ".folder-sync-lab"
    internal.mkdir()
    (internal / "user.txt").write_bytes(b"keep")

    preview = analyze(fx)
    assert preview.plan.issues
    with pytest.raises(ChangedError):
        execute_preview(fx, preview)
    assert not (fx.right / "a.txt").exists()
    assert (internal / "user.txt").read_bytes() == b"keep"

    # A valid plan still cannot make the executor adopt an unowned internal dir.
    entry = Entry(
        relative_path="a.txt",
        kind=EntryKind.FILE,
        size_bytes=1,
        modified_time=0,
        modified_time_subsec_nanos=0,
        sha256=hashlib.sha256(b"a").hexdigest(),
    )
    direct_plan = plan(
        Snapshot(entries=[entry], issues=[]),
        Snapshot(entries=[], issues=[]),
        None,
        SyncMode.ONE_WAY,
    )
    with pytest.raises(InvalidRootError, match="ownership marker"):
        execute_preview(fx, direct_plan)
    assert not (fx.right / "a.txt").exists()

    (internal / "owner.json").write_text("someone-else", encoding="utf-8")
    with pytest.raises(InvalidRootError, match="another application"):
        execute_preview(fx, direct_plan)
    assert not (fx.right / "a.txt").exists()


def test_zero_byte_file_completes_without_division(fx: Fixture) -> None:
    (fx.left / "empty.txt").write_bytes(b"")
    _, summary, events = run_fx(fx)
    assert [item.relative_path for item in summary.completed] == ["empty.txt"]
    assert summary.completed[0].bytes == 0
    assert summary.copied_bytes == 0
    assert summary.failed == []
    destination = fx.right / "empty.txt"
    assert destination.exists()
    assert destination.stat().st_size == 0
    assert hashlib.sha256(destination.read_bytes()).hexdigest() == EMPTY_SHA256
    completed = [event for event in events if event.phase == "completed"]
    assert len(completed) == 1
    assert completed[0].bytes_done == 0
    assert completed[0].bytes_total == 0


def test_replace_with_zero_bytes_retains_previous(fx: Fixture) -> None:
    (fx.left / "zero.txt").write_bytes(b"")
    (fx.right / "zero.txt").write_bytes(b"old content")
    _, summary, _ = run_fx(fx)
    assert len(summary.completed) == 1
    assert (fx.right / "zero.txt").stat().st_size == 0
    backups = [
        path
        for path in (fx.right / ".folder-sync-lab" / "versions").iterdir()
        if path.name.endswith(".bak")
    ]
    assert len(backups) == 1
    assert backups[0].read_bytes() == b"old content"


def test_creates_empty_directory_and_implicit_parents(fx: Fixture) -> None:
    (fx.left / "empty").mkdir()
    nested = fx.left / "sub" / "dir"
    nested.mkdir(parents=True)
    (nested / "file.txt").write_bytes(b"nested")
    _, summary, events = run_fx(fx)
    completed = {item.relative_path for item in summary.completed}
    assert {"empty", "sub/dir", "sub/dir/file.txt"} <= completed
    assert (fx.right / "empty").is_dir()
    assert (fx.right / "sub" / "dir" / "file.txt").read_bytes() == b"nested"
    assert summary.failed == []
    dir_events = [
        event
        for event in events
        if event.relative_path in ("empty", "sub/dir")
        and event.phase == "completed"
    ]
    assert all(
        event.bytes_done == 0 and event.bytes_total == 0 for event in dir_events
    )


def test_preserves_modified_time(fx: Fixture) -> None:
    source = fx.left / "stamp.txt"
    source.write_bytes(b"abc")
    stamp_ns = 1_600_000_000_750_000_000
    os.utime(source, ns=(stamp_ns, stamp_ns))
    _, summary, _ = run_fx(fx)
    assert len(summary.completed) == 1
    assert (fx.right / "stamp.txt").stat().st_mtime_ns == stamp_ns


def test_unicode_and_spaces_are_copied_and_right_only_kept(fx: Fixture) -> None:
    source = fx.left / "carpeta vacía" / "日本語 archivo.txt"
    source.parent.mkdir()
    source.write_bytes(b"hola")
    (fx.right / "conservar ñ.txt").write_bytes(b"keep")
    _, summary, _ = run_fx(fx)
    copied = fx.right / "carpeta vacía" / "日本語 archivo.txt"
    assert copied.read_bytes() == b"hola"
    assert hashlib.sha256(copied.read_bytes()).hexdigest() == hashlib.sha256(
        b"hola"
    ).hexdigest()
    assert (fx.right / "conservar ñ.txt").read_bytes() == b"keep"
    assert summary.failed == []
    completed = {item.relative_path for item in summary.completed}
    assert "carpeta vacía" in completed
    assert "carpeta vacía/日本語 archivo.txt" in completed
    assert summary.copied_bytes == 4


def test_large_file_streams_across_blocks(fx: Fixture) -> None:
    data = bytes(range(256)) * 500  # 128000 bytes
    (fx.left / "large.bin").write_bytes(data)
    _, summary, events = run_fx(fx, block_size=8192)
    assert summary.failed == []
    assert summary.copied_bytes == len(data)
    destination = fx.right / "large.bin"
    assert destination.read_bytes() == data
    assert hashlib.sha256(destination.read_bytes()).hexdigest() == hashlib.sha256(
        data
    ).hexdigest()
    copying = [
        event for event in events if event.phase == "copying"
    ]
    verifying = [event for event in events if event.phase == "verifying"]
    assert len(copying) > 1
    assert len(verifying) > 1
    assert copying[-1].bytes_done == len(data)
    assert all(event.bytes_total == len(data) for event in copying + verifying)


def test_injected_failure_mid_copy_cleans_temp_and_keeps_destination(
    fx: Fixture,
) -> None:
    (fx.left / "doc.txt").write_bytes(b"nuevo")
    (fx.right / "doc.txt").write_bytes(b"anterior")
    preview = analyze(fx)

    def fault(stage: str, relative: str) -> None:
        if stage == "mid_copy":
            raise SyncError("injected mid copy")

    summary = execute_preview(fx, preview, fault_injector=fault)
    assert len(summary.failed) == 1
    assert summary.completed == []
    assert (fx.right / "doc.txt").read_bytes() == b"anterior"
    assert list(fx.right.glob(".folder-sync-lab.tmp-*")) == []
    assert fx.store.pending_intents("p") == []
    assert fx.store.load_baseline("p").hashes == {}
    versions_dir = fx.right / ".folder-sync-lab" / "versions"
    assert list(versions_dir.iterdir()) == []


@pytest.mark.parametrize('change', ['backup', 'destination', 'new'])
def test_late_change_blocks_publish(fx: Fixture, change: str) -> None:
    (fx.left / 'a').write_bytes(b'new')
    target = fx.right / 'a'
    if change != 'new':
        target.write_bytes(b'old')

    def fault(stage, relative):
        if stage == 'after_retain':
            path = next(fx.right.rglob('*.bak')) if change == 'backup' else target
            path.write_bytes(b'bad')

    result = execute_preview(fx, analyze(fx), fault_injector=fault)
    assert result.failed
    assert target.read_bytes() == (b'old' if change == 'backup' else b'bad')


def test_injected_failure_before_publish_cleans_temp_and_aborts_intent(
    fx: Fixture,
) -> None:
    (fx.left / "a.txt").write_bytes(b"abc")
    preview = analyze(fx)

    def fault(stage: str, relative: str) -> None:
        if stage == "after_temporary_verified":
            raise SyncError("injected before publish")

    summary = execute_preview(fx, preview, fault_injector=fault)
    assert len(summary.failed) == 1
    assert not (fx.right / "a.txt").exists()
    assert list(fx.right.glob(".folder-sync-lab.tmp-*")) == []
    assert fx.store.pending_intents("p") == []
    assert fx.store.load_baseline("p").hashes == {}


def test_pending_publication_stops_later_directories(fx: Fixture) -> None:
    (fx.left / 'a').write_bytes(b'a')
    (fx.left / 'z').mkdir()

    def fault(stage, relative):
        if stage == 'after_publish_before_finalize':
            raise SyncError('finalization failed')

    result = execute_preview(fx, analyze(fx), fault_injector=fault)
    assert result.failed and fx.store.pending_intents('p')
    assert not (fx.right / 'z').exists()


@pytest.mark.parametrize('changed', [None, 'left', 'right'])
def test_recover_only_matching_publication(fx: Fixture, changed) -> None:
    from folder_sync.core.recovery import recover_published

    (fx.left / 'a.txt').write_bytes(b'abc')

    def fault(stage, relative):
        if stage == 'after_publish_before_finalize':
            raise SyncError('interrupted')

    assert execute_preview(fx, analyze(fx), fault_injector=fault).failed
    profile = fx.store.load_profile('p')
    if changed:
        path = getattr(fx, changed) / 'a.txt'
        path.write_bytes(b'xyz')
        with pytest.raises(ChangedError):
            recover_published(fx.store, profile, RunControl())
        assert path.read_bytes() == b'xyz'
        assert fx.store.pending_intents('p')
    else:
        recover_published(fx.store, profile, RunControl())
        assert not fx.store.pending_intents('p')
        assert 'a.txt' in fx.store.load_baseline('p').hashes
        fx.store.begin_run('next', 'p')


@pytest.mark.parametrize('verified', [False, True])
def test_interrupted_temp_is_preserved(fx: Fixture, verified):
    from hashlib import sha256
    from folder_sync.core.journal import JournalIntent
    from folder_sync.core.recovery import recover_published

    name = '.folder-sync-lab.tmp-' + 'a' * 32
    (fx.left / 'a').write_bytes(b'abc')
    (fx.right / name).write_bytes(b'abc' if verified else b'ab')
    fx.store.begin_run('interrupted', 'p')
    fx.store.record_intent(JournalIntent('op', 'interrupted', 'a', name, sha256(b'abc').hexdigest()))
    if verified:
        fx.store.advance_intent('op', JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED)
    recover_published(fx.store, fx.profile, RunControl())
    assert not fx.store.pending_intents('p')
    assert not (fx.right / 'a').exists()
    assert not (fx.right / name).exists()
    saved = next((fx.right / '.folder-sync-lab' / 'recovery').iterdir())
    assert saved.read_bytes() == (b'abc' if verified else b'ab')


def test_injected_failure_after_publish_keeps_pending_and_blocks_run(
    fx: Fixture,
) -> None:
    (fx.left / "a.txt").write_bytes(b"abc")
    preview = analyze(fx)

    def fault(stage: str, relative: str) -> None:
        if stage == "after_publish_before_finalize":
            raise SyncError("injected after publish")

    summary = execute_preview(fx, preview, fault_injector=fault)
    assert len(summary.failed) == 1
    assert (fx.right / "a.txt").read_bytes() == b"abc"
    pending = fx.store.pending_intents("p")
    assert len(pending) == 1
    assert pending[0].stage == JournalStage.PUBLISHED
    assert pending[0].relative_path == "a.txt"
    assert fx.store.load_baseline("p").hashes == {}
    with pytest.raises(ChangedError):
        fx.store.begin_run("run-2", "p")
