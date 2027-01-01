"""Real Windows folder scanner with streaming SHA-256 and safety checks.

Rules mirrored from the shared design/reference:
- Never follow symlinks, junctions or other reparse points.
- Report encrypted/offline/cloud placeholders and inaccessible entries as
  issues instead of silently skipping them.
- Include empty directories, zero-byte files, hidden/system files and Unicode
  names.
- Skip the root ``.folder-sync-lab`` area only when our ownership marker is
  present; an unowned directory with that name is an issue, never adopted.
- Detect changes while hashing by comparing metadata before/after reading.
"""

from __future__ import annotations

import hashlib
import os
import stat as stat_module
from pathlib import Path

from .control import RunControl
from .errors import CancelledError, ChangedError, SyncError
from .fsmeta import (
    INTERNAL_DIR,
    has_unsupported_attributes,
    open_readonly_no_reparse,
    owned_internal_area,
    timestamp,
    unchanged,
)
from .model import U64_MAX, Entry, EntryKind, Issue, Snapshot
from .paths import ValidatedRoot

BLOCK_SIZE = 1024 * 1024


def scan(root: ValidatedRoot, control: RunControl) -> Snapshot:
    control.checkpoint()
    root.verify_identity(root.identity)
    result = Snapshot()
    _visit(root.path, root.path, control, result)
    root.verify_identity(root.identity)
    result.entries.sort(key=lambda entry: entry.relative_path)
    return result


def _relative(root: Path, path: Path) -> str | None:
    if path == root:
        return None
    try:
        relative = path.relative_to(root).as_posix()
    except ValueError:
        return None
    try:
        relative.encode("utf-8")
    except UnicodeEncodeError:
        return None
    return relative


def _report(result: Snapshot, root: Path, path: Path, reason: str) -> None:
    result.issues.append(Issue(relative_path=_relative(root, path), reason=reason))


def _visit(root: Path, directory: Path, control: RunControl, result: Snapshot) -> None:
    control.checkpoint()
    try:
        directory_meta = os.lstat(directory)
    except OSError as exc:
        _report(result, root, directory, str(exc))
        return
    if not stat_module.S_ISDIR(directory_meta.st_mode) or has_unsupported_attributes(
        directory_meta
    ):
        _report(result, root, directory, "Directory is a reparse point or unavailable")
        return
    try:
        with os.scandir(directory) as iterator:
            for item in iterator:
                control.checkpoint()
                path = Path(item.path)
                relative_path = _relative(root, path)
                if relative_path is None:
                    _report(result, root, directory, "Non-Unicode path unsupported")
                    continue
                try:
                    meta = os.lstat(path)
                except OSError as exc:
                    _report(result, root, path, str(exc))
                    continue
                if directory == root and item.name.lower() == INTERNAL_DIR:
                    if (
                        stat_module.S_ISDIR(meta.st_mode)
                        and not has_unsupported_attributes(meta)
                        and owned_internal_area(path)
                    ):
                        continue
                    _report(
                        result,
                        root,
                        path,
                        "Reserved internal directory requires an application ownership marker",
                    )
                    continue
                if has_unsupported_attributes(meta):
                    _report(
                        result,
                        root,
                        path,
                        "Reparse, encrypted, offline or cloud files are unsupported",
                    )
                    continue
                if stat_module.S_ISDIR(meta.st_mode):
                    try:
                        modified_time, nanos = timestamp(meta)
                    except SyncError as exc:
                        _report(result, root, path, str(exc))
                        continue
                    result.entries.append(
                        Entry(
                            relative_path=relative_path,
                            kind=EntryKind.DIRECTORY,
                            size_bytes=0,
                            modified_time=modified_time,
                            modified_time_subsec_nanos=nanos,
                            sha256=None,
                        )
                    )
                    _visit(root, path, control, result)
                elif stat_module.S_ISREG(meta.st_mode):
                    try:
                        entry = _read_entry(path, relative_path, meta, control)
                    except CancelledError:
                        raise
                    except (SyncError, OSError) as exc:
                        _report(result, root, path, str(exc) or type(exc).__name__)
                        continue
                    result.entries.append(entry)
                else:
                    _report(result, root, path, "Not a regular file or directory")
    except OSError as exc:
        _report(result, root, directory, str(exc))


def _read_entry(
    path: Path,
    relative_path: str,
    before: os.stat_result,
    control: RunControl,
) -> Entry:
    descriptor = open_readonly_no_reparse(path)
    try:
        opened = os.fstat(descriptor)
        if (
            not stat_module.S_ISREG(opened.st_mode)
            or has_unsupported_attributes(opened)
            or not unchanged(before, opened)
        ):
            raise ChangedError(f"Changed since validation: {relative_path}")
        hasher = hashlib.sha256()
        total = 0
        with os.fdopen(descriptor, "rb", closefd=True) as handle:
            descriptor = -1
            buffer = bytearray(BLOCK_SIZE)
            while True:
                control.checkpoint()
                count = handle.readinto(buffer)
                if not count:
                    break
                total += count
                if total > U64_MAX:
                    raise ChangedError(f"Changed since validation: {relative_path}")
                hasher.update(memoryview(buffer)[:count])
            after_handle = os.fstat(handle.fileno())
        try:
            after_path = os.lstat(path)
        except OSError as exc:
            raise ChangedError(
                f"Changed since validation: {relative_path}"
            ) from exc
        if (
            total != opened.st_size
            or not unchanged(opened, after_handle)
            or not unchanged(after_handle, after_path)
        ):
            raise ChangedError(f"Changed since validation: {relative_path}")
        modified_time, nanos = timestamp(after_handle)
        return Entry(
            relative_path=relative_path,
            kind=EntryKind.FILE,
            size_bytes=total,
            modified_time=modified_time,
            modified_time_subsec_nanos=nanos,
            sha256=hasher.hexdigest(),
        )
    finally:
        if descriptor != -1:
            os.close(descriptor)
