from __future__ import annotations

import hashlib
import json
import os
import subprocess
import sys
import uuid
from pathlib import Path

import pytest

from folder_sync.core.lock import acquire_lab_lock

pytestmark = pytest.mark.skipif(
    os.name != "nt", reason="Windows real filesystem CLI tests"
)


def run_cli(
    args: list[str],
    python_env,
    tmp_path: Path,
    extra_env: dict[str, str] | None = None,
    timeout: int = 60,
):
    env_extra = {
        "FOLDER_SYNC_LAB_DB": str(tmp_path / "state.db"),
        "PYTHONIOENCODING": "utf-8",
        # Isolated mutex name so other running implementations do not block tests.
        "FOLDER_SYNC_LAB_TEST_LOCK_NAME": (
            rf"Global\FolderSyncLab.Execution.v1.Test.cli.{os.getpid()}."
            f"{uuid.uuid4().hex[:12]}"
        ),
    }
    if extra_env:
        env_extra.update(extra_env)
    return subprocess.run(
        [sys.executable, "-m", "folder_sync", *args],
        cwd=str(tmp_path),
        env=python_env(env_extra),
        stdin=subprocess.DEVNULL,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout,
    )


def make_pair(tmp_path: Path) -> tuple[Path, Path]:
    left = tmp_path / "left"
    right = tmp_path / "right"
    left.mkdir()
    right.mkdir()
    return left, right


def test_version_and_help(python_env, tmp_path: Path) -> None:
    version = run_cli(["--version"], python_env, tmp_path)
    assert version.returncode == 0
    assert version.stdout.strip() == "folder-sync 0.1.0"
    help_result = run_cli(["--help"], python_env, tmp_path)
    assert help_result.returncode == 0
    for token in ("analyze", "sync", "--version"):
        assert token in help_result.stdout
    sub_help = run_cli(["analyze", "--help"], python_env, tmp_path)
    assert sub_help.returncode == 0
    assert "--json" in sub_help.stdout


def test_analyze_human_and_json_are_read_only(python_env, tmp_path: Path) -> None:
    left, right = make_pair(tmp_path)
    (left / "new.txt").write_bytes(b"data")
    (left / "empty").mkdir()
    (right / "keep.txt").write_bytes(b"keep")
    before_left = sorted(p.relative_to(left).as_posix() for p in left.rglob("*"))
    before_right = sorted(p.relative_to(right).as_posix() for p in right.rglob("*"))

    human = run_cli(["analyze", str(left), str(right)], python_env, tmp_path)
    assert human.returncode == 0, human.stderr
    for token in (
        "Mode: one_way",
        "copy_new",
        "create_directory",
        "unchanged",
        "new.txt",
        "empty",
        "keep.txt",
        "issues=0",
    ):
        assert token in human.stdout

    as_json = run_cli(
        ["analyze", str(left), str(right), "--json"], python_env, tmp_path
    )
    assert as_json.returncode == 0, as_json.stderr
    payload = json.loads(as_json.stdout)
    assert set(payload.keys()) == {"plan", "left_volume", "right_volume"}
    plan = payload["plan"]
    assert set(plan.keys()) == {"operations", "issues", "transfer_bytes"}
    assert plan["issues"] == []
    assert plan["transfer_bytes"] == 4
    kinds = {op["relative_path"]: op["kind"] for op in plan["operations"]}
    assert kinds == {
        "empty": "create_directory",
        "keep.txt": "unchanged",
        "new.txt": "copy_new",
    }
    for key in ("left_volume", "right_volume"):
        volume = payload[key]
        assert volume["identity"]
        assert volume["filesystem"] in ("NTFS", "exFAT")
        assert volume["total_bytes"] == volume["free_bytes"] + volume["used_bytes"]

    after_left = sorted(p.relative_to(left).as_posix() for p in left.rglob("*"))
    after_right = sorted(p.relative_to(right).as_posix() for p in right.rglob("*"))
    assert after_left == before_left
    assert after_right == before_right
    assert not (right / "new.txt").exists()
    assert not (right / ".folder-sync-lab").exists()


def test_analyze_rejects_nested_roots(python_env, tmp_path: Path) -> None:
    left, right = make_pair(tmp_path)
    child = left / "child"
    child.mkdir()
    result = run_cli(["analyze", str(left), str(child)], python_env, tmp_path)
    assert result.returncode == 1
    assert "error:" in result.stderr
    assert "nested" in result.stderr


def test_sync_smoke_copies_verifies_and_preserves_destination_only(
    python_env, tmp_path: Path
) -> None:
    left, right = make_pair(tmp_path)
    (left / "a.txt").write_bytes(b"hola")
    (left / "zero.bin").write_bytes(b"")
    (left / "sub").mkdir()
    (left / "sub" / "niño.txt").write_bytes("niño".encode("utf-8"))
    (right / "a.txt").write_bytes(b"viejo")
    (right / "solo.txt").write_bytes(b"conservar")

    result = run_cli(["sync", str(left), str(right)], python_env, tmp_path)
    assert result.returncode == 0, result.stderr
    assert "Sync finished" in result.stdout
    assert "completed  a.txt" in result.stdout
    assert (right / "a.txt").read_bytes() == b"hola"
    assert (right / "zero.bin").read_bytes() == b""
    assert (right / "sub" / "niño.txt").read_bytes() == "niño".encode("utf-8")
    assert (right / "solo.txt").read_bytes() == b"conservar"
    for relative in ("a.txt", "zero.bin", "sub/niño.txt"):
        left_bytes = (left / relative).read_bytes()
        right_bytes = (right / relative).read_bytes()
        assert hashlib.sha256(left_bytes).hexdigest() == hashlib.sha256(
            right_bytes
        ).hexdigest()

    owner = right / ".folder-sync-lab" / "owner.json"
    assert owner.read_text(encoding="utf-8") == "folder-sync-lab"
    backups = [
        path
        for path in (right / ".folder-sync-lab" / "versions").iterdir()
        if path.name.startswith("a.txt.") and path.name.endswith(".bak")
    ]
    assert len(backups) == 1
    assert backups[0].read_bytes() == b"viejo"


def test_second_analyze_and_second_sync_report_no_changes(
    python_env, tmp_path: Path
) -> None:
    left, right = make_pair(tmp_path)
    (left / "a.txt").write_bytes(b"hola")
    (left / "empty").mkdir()
    (right / "solo.txt").write_bytes(b"conservar")
    first = run_cli(["sync", str(left), str(right)], python_env, tmp_path)
    assert first.returncode == 0, first.stderr

    analyzed = run_cli(
        ["analyze", str(left), str(right), "--json"], python_env, tmp_path
    )
    assert analyzed.returncode == 0, analyzed.stderr
    payload = json.loads(analyzed.stdout)
    plan = payload["plan"]
    assert plan["issues"] == []
    assert plan["transfer_bytes"] == 0
    assert plan["operations"]
    assert all(op["kind"] == "unchanged" for op in plan["operations"])

    second = run_cli(["sync", str(left), str(right)], python_env, tmp_path)
    assert second.returncode == 0, second.stderr
    assert "copied_bytes=0" in second.stdout
    assert "completed=0" in second.stdout
    assert (right / "solo.txt").read_bytes() == b"conservar"
    assert (right / "a.txt").read_bytes() == b"hola"
    assert (right / "empty").is_dir()
    backups = [
        path
        for path in (right / ".folder-sync-lab" / "versions").iterdir()
        if path.name.endswith(".bak")
    ]
    assert backups == []


def test_sync_blocks_on_unowned_internal_folder(python_env, tmp_path: Path) -> None:
    left, right = make_pair(tmp_path)
    (left / "a.txt").write_bytes(b"hola")
    internal = right / ".folder-sync-lab"
    internal.mkdir()
    (internal / "user.txt").write_bytes(b"keep")
    result = run_cli(["sync", str(left), str(right)], python_env, tmp_path)
    assert result.returncode == 1
    assert "issue" in result.stderr.lower()
    assert not (right / "a.txt").exists()
    assert (internal / "user.txt").read_bytes() == b"keep"


def test_cli_respects_busy_lab_lock(python_env, tmp_path: Path) -> None:
    left, right = make_pair(tmp_path)
    (left / "a.txt").write_bytes(b"hola")
    name = (
        rf"Global\FolderSyncLab.Execution.v1.Test.busy.{os.getpid()}."
        f"{uuid.uuid4().hex[:12]}"
    )
    with acquire_lab_lock(name=name):
        result = run_cli(
            ["sync", str(left), str(right)],
            python_env,
            tmp_path,
            extra_env={"FOLDER_SYNC_LAB_TEST_LOCK_NAME": name},
        )
    assert result.returncode == 1
    assert "Another synchronization is active" in result.stderr
    assert not (right / "a.txt").exists()
    assert not (right / ".folder-sync-lab").exists()
