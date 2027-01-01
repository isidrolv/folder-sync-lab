"""Shared Windows file-metadata helpers (attributes, timestamps, safe open)."""

from __future__ import annotations

import os
import stat as stat_module
from pathlib import Path

from ..windows import native
from .errors import UnsupportedError
from .model import I64_MAX, I64_MIN

INTERNAL_DIR = ".folder-sync-lab"
OWNER_FILE = "owner.json"
OWNER_MARKER = "folder-sync-lab"

FILE_ATTRIBUTE_REPARSE_POINT = 0x400
FILE_ATTRIBUTE_ENCRYPTED = 0x4000
FILE_ATTRIBUTE_OFFLINE = 0x1000
FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS = 0x40000
FILE_ATTRIBUTE_RECALL_ON_OPEN = 0x400000
UNSUPPORTED_ATTRIBUTES = (
    FILE_ATTRIBUTE_REPARSE_POINT
    | FILE_ATTRIBUTE_ENCRYPTED
    | FILE_ATTRIBUTE_OFFLINE
    | FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
    | FILE_ATTRIBUTE_RECALL_ON_OPEN
)


def attributes(stat_result: os.stat_result) -> int:
    return int(getattr(stat_result, "st_file_attributes", 0))


def is_reparse_point(stat_result: os.stat_result) -> bool:
    return bool(attributes(stat_result) & FILE_ATTRIBUTE_REPARSE_POINT)


def has_unsupported_attributes(stat_result: os.stat_result) -> bool:
    return bool(attributes(stat_result) & UNSUPPORTED_ATTRIBUTES)


def _creation_ns(stat_result: os.stat_result) -> int:
    return int(getattr(stat_result, "st_birthtime_ns", stat_result.st_ctime_ns))


def unchanged(a: os.stat_result, b: os.stat_result) -> bool:
    """Compare the metadata fields Rust's reference scanner treats as identity."""
    return (
        a.st_size == b.st_size
        and a.st_mtime_ns == b.st_mtime_ns
        and _creation_ns(a) == _creation_ns(b)
        and attributes(a) == attributes(b)
    )


def timestamp(stat_result: os.stat_result) -> tuple[int, int]:
    """Return (whole seconds, subsecond nanoseconds) with non-negative nanos."""
    seconds, nanos = divmod(int(stat_result.st_mtime_ns), 1_000_000_000)
    if seconds < I64_MIN or seconds > I64_MAX:
        raise UnsupportedError("Timestamp outside i64")
    return seconds, nanos


def open_readonly_no_reparse(path: str | os.PathLike[str]) -> int:
    return native.open_readonly_no_reparse(os.fspath(path))


def read_owner_marker(internal_dir: Path) -> str | None:
    """Read ``owner.json`` only if it is a plain regular file."""
    marker = internal_dir / OWNER_FILE
    descriptor = -1
    try:
        meta = os.lstat(marker)
        if not stat_module.S_ISREG(meta.st_mode) or has_unsupported_attributes(meta):
            return None
        descriptor = open_readonly_no_reparse(marker)
        with os.fdopen(descriptor, "rb", closefd=True) as handle:
            descriptor = -1
            data = handle.read(256)
        return data.decode("utf-8")
    except (OSError, UnicodeDecodeError):
        return None
    finally:
        if descriptor != -1:
            os.close(descriptor)


def owned_internal_area(internal_dir: Path) -> bool:
    content = read_owner_marker(internal_dir)
    return content is not None and content.strip() == OWNER_MARKER
