from __future__ import annotations

import ctypes
import hashlib
import os
import subprocess
from ctypes import wintypes
from pathlib import Path

import pytest

from folder_sync.core.control import RunControl
from folder_sync.core.errors import CancelledError, ChangedError, InvalidRootError
from folder_sync.core.model import EntryKind, OperationKind, Snapshot, SyncMode
from folder_sync.core.paths import validate_pair
from folder_sync.core.planner import plan
from folder_sync.core.scanner import scan
from folder_sync.core.volume import volume_info

pytestmark = pytest.mark.skipif(
    os.name != "nt", reason="Windows-only real filesystem tests"
)

EMPTY_SHA256 = (
    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)


def folders(tmp_path: Path) -> tuple[Path, Path]:
    left = tmp_path / "left"
    right = tmp_path / "right"
    left.mkdir()
    right.mkdir()
    return left, right


def make_junction(link: Path, target: Path) -> None:
    result = subprocess.run(
        ["cmd.exe", "/D", "/C", "mklink", "/J", str(link), str(target)],
        stdin=subprocess.DEVNULL,
        capture_output=True,
    )
    assert result.returncode == 0, result.stderr.decode(errors="replace")


def set_attributes(path: Path, attributes: int) -> None:
    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel32.SetFileAttributesW.argtypes = [wintypes.LPCWSTR, wintypes.DWORD]
    kernel32.SetFileAttributesW.restype = wintypes.BOOL
    assert kernel32.SetFileAttributesW(str(path), attributes)


def lock_exclusively(path: Path):
    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel32.CreateFileW.argtypes = [
        wintypes.LPCWSTR,
        wintypes.DWORD,
        wintypes.DWORD,
        ctypes.c_void_p,
        wintypes.DWORD,
        wintypes.DWORD,
        wintypes.HANDLE,
    ]
    kernel32.CreateFileW.restype = wintypes.HANDLE
    kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel32.CloseHandle.restype = wintypes.BOOL
    handle = kernel32.CreateFileW(str(path), 0x80000000, 0, None, 3, 0x80, None)
    invalid = ctypes.c_void_p(-1).value
    assert handle not in (None, invalid), "could not open lock file"
    return handle, kernel32


def test_reject_same_or_nested_root(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    child = left / "child"
    child.mkdir()
    with pytest.raises(InvalidRootError):
        validate_pair(left, left)
    with pytest.raises(InvalidRootError):
        validate_pair(left, child)
    with pytest.raises(InvalidRootError):
        validate_pair(child, left)
    assert validate_pair(left, right).left.path == left.resolve()
    with pytest.raises(InvalidRootError):
        validate_pair(left / "missing", right)


def test_sibling_prefix_is_not_nested(tmp_path: Path) -> None:
    first = tmp_path / "left"
    second = tmp_path / "left2"
    first.mkdir()
    second.mkdir()
    pair = validate_pair(first, second)
    assert pair.left.path != pair.right.path


def test_reject_junction_alias(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    alias = tmp_path / "alias"
    make_junction(alias, left)
    with pytest.raises(InvalidRootError):
        validate_pair(alias, right)
    with pytest.raises(InvalidRootError):
        validate_pair(left, alias)


def test_volume_identity_change_blocks(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    pair = validate_pair(left, right)
    info = volume_info(pair.left)
    assert info.identity
    assert info.total_bytes > 0
    assert info.filesystem in ("NTFS", "exFAT")
    assert info.total_bytes == info.free_bytes + info.used_bytes
    assert pair.left.verify_identity(info.identity) is None
    with pytest.raises(ChangedError):
        pair.left.verify_identity("different-volume")


def test_includes_empty_unicode_hidden(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    (left / "vacía_日本語").mkdir()
    (left / "café.txt").write_bytes(b"abc")
    hidden = left / "hidden.txt"
    hidden.write_bytes(b"")
    set_attributes(hidden, 0x2)  # FILE_ATTRIBUTE_HIDDEN
    pair = validate_pair(left, right)
    result = scan(pair.left, RunControl())
    assert result.issues == []
    assert len(result.entries) == 3
    by_path = {entry.relative_path: entry for entry in result.entries}
    cafe = by_path["café.txt"]
    assert cafe.kind == EntryKind.FILE
    assert cafe.size_bytes == 3
    assert cafe.sha256 == hashlib.sha256(b"abc").hexdigest()
    hidden_entry = by_path["hidden.txt"]
    assert hidden_entry.size_bytes == 0
    assert hidden_entry.sha256 == EMPTY_SHA256
    directory = by_path["vacía_日本語"]
    assert directory.kind == EntryKind.DIRECTORY
    assert directory.size_bytes == 0
    assert directory.sha256 is None


def test_inaccessible_is_issue(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    locked = left / "locked.txt"
    locked.write_bytes(b"abc")
    handle, kernel32 = lock_exclusively(locked)
    try:
        pair = validate_pair(left, right)
        result = scan(pair.left, RunControl())
    finally:
        kernel32.CloseHandle(handle)
    assert all(entry.relative_path != "locked.txt" for entry in result.entries)
    assert any(issue.relative_path == "locked.txt" for issue in result.issues)


def test_hash_detects_equal_metadata_change(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    path = left / "same.txt"
    stamp = 1_600_000_000 * 1_000_000_000
    path.write_bytes(b"abc")
    os.utime(path, ns=(stamp, stamp))
    pair = validate_pair(left, right)
    before = scan(pair.left, RunControl())
    path.write_bytes(b"xyz")
    os.utime(path, ns=(stamp, stamp))
    after = scan(pair.left, RunControl())
    assert before.entries[0].modified_time == after.entries[0].modified_time
    assert before.entries[0].size_bytes == after.entries[0].size_bytes
    assert before.entries[0].sha256 != after.entries[0].sha256


def test_internal_name_collision_is_reported_without_writes(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    internal = left / ".folder-sync-lab"
    internal.mkdir()
    (internal / "user.txt").write_bytes(b"keep")
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    assert snapshot.issues
    assert all(
        "user.txt" not in entry.relative_path for entry in snapshot.entries
    )
    assert (internal / "user.txt").read_bytes() == b"keep"
    assert list(right.iterdir()) == []


def test_owned_internal_area_is_excluded(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    internal = left / ".folder-sync-lab"
    (internal / "versions").mkdir(parents=True)
    (internal / "owner.json").write_text("folder-sync-lab", encoding="utf-8")
    (internal / "versions" / "old.bak").write_bytes(b"old")
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    assert snapshot.issues == []
    assert snapshot.entries == []


def test_foreign_internal_marker_is_reported(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    internal = left / ".folder-sync-lab"
    internal.mkdir()
    (internal / "owner.json").write_text("someone-else", encoding="utf-8")
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    assert snapshot.entries == []
    assert any(
        issue.relative_path == ".folder-sync-lab" for issue in snapshot.issues
    )


def test_nested_junction_is_not_followed(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    outside = tmp_path / "outside"
    outside.mkdir()
    (outside / "private.txt").write_bytes(b"do not follow")
    make_junction(left / "jump", outside)
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    assert snapshot.entries == []
    assert any(issue.relative_path == "jump" for issue in snapshot.issues)


def test_internal_name_below_root_is_user_data(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    nested = left / "project" / ".folder-sync-lab"
    nested.mkdir(parents=True)
    (nested / "user.txt").write_bytes(b"abc")
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    assert snapshot.issues == []
    assert any(
        entry.relative_path == "project/.folder-sync-lab/user.txt"
        for entry in snapshot.entries
    )
    sync_plan = plan(snapshot, Snapshot(), None, SyncMode.ONE_WAY)
    assert sync_plan.issues == []
    assert any(
        operation.relative_path == "project/.folder-sync-lab/user.txt"
        and operation.kind == OperationKind.COPY_NEW
        for operation in sync_plan.operations
    )


def test_modified_time_preserves_ntfs_fraction(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    path = left / "fraction.txt"
    path.write_bytes(b"abc")
    stamp_ns = 1_600_000_000_750_000_000
    os.utime(path, ns=(stamp_ns, stamp_ns))
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    entry = snapshot.entries[0]
    assert entry.modified_time == 1_600_000_000
    assert entry.modified_time_subsec_nanos == 750_000_000


def test_cancelled_scan_stops_without_writes(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    pair = validate_pair(left, right)
    control = RunControl()
    control.cancel()
    with pytest.raises(CancelledError):
        scan(pair.left, control)
    assert list(left.iterdir()) == []
    assert list(right.iterdir()) == []


def test_streaming_hash_of_file_larger_than_block(tmp_path: Path) -> None:
    left, right = folders(tmp_path)
    data = bytes(range(256)) * 10_000  # 2.56 MiB > 1 MiB scanner buffer
    (left / "large.bin").write_bytes(data)
    pair = validate_pair(left, right)
    snapshot = scan(pair.left, RunControl())
    assert snapshot.issues == []
    entry = snapshot.entries[0]
    assert entry.size_bytes == len(data)
    assert entry.sha256 == hashlib.sha256(data).hexdigest()
