"""Streaming copy/verify primitives with bounded memory.

``copy_to_unpublished`` writes into an already-created exclusive temporary on
the destination volume, hashes both the source stream and the read-back
temporary, and never publishes or deletes anything itself.
"""

from __future__ import annotations

import hashlib
import os
import stat as stat_module
from dataclasses import dataclass
from enum import StrEnum
from typing import BinaryIO, Callable

from .control import RunControl
from .errors import ChangedError
from .fsmeta import has_unsupported_attributes, open_readonly_no_reparse, unchanged
from .model import U64_MAX, valid_sha256

BLOCK_SIZE = 1024 * 1024


class Phase(StrEnum):
    COPYING = "copying"
    VERIFYING = "verifying"


@dataclass(frozen=True)
class CopyProgress:
    phase: Phase
    bytes_done: int
    bytes_total: int


@dataclass(frozen=True)
class HashedFile:
    sha256: str
    size_bytes: int
    stat: os.stat_result


def copy_to_unpublished(
    source: BinaryIO,
    temporary: BinaryIO,
    expected_bytes: int,
    expected_hash: str,
    control: RunControl,
    emit: Callable[[CopyProgress], None] | None = None,
    block_size: int = BLOCK_SIZE,
) -> int:
    if block_size <= 0:
        raise ValueError("block_size must be positive")
    control.checkpoint()
    if not valid_sha256(expected_hash):
        raise ChangedError("Invalid expected SHA-256")
    if expected_bytes < 0 or expected_bytes > U64_MAX:
        raise ChangedError("Invalid expected size")
    temporary.seek(0, os.SEEK_END)
    if temporary.tell() != 0:
        raise ChangedError("Temporary destination must be empty")
    temporary.seek(0)

    buffer = bytearray(block_size)
    view = memoryview(buffer)
    source_hash = hashlib.sha256()
    written = 0
    while True:
        control.checkpoint()
        count = source.readinto(buffer)
        if not count:
            break
        written += count
        if written > expected_bytes:
            raise ChangedError("Source grew after preview")
        temporary.write(view[:count])
        source_hash.update(view[:count])
        if emit is not None:
            emit(CopyProgress(Phase.COPYING, written, expected_bytes))
    if written != expected_bytes or source_hash.hexdigest() != expected_hash:
        raise ChangedError("Source content changed after preview")

    control.checkpoint()
    temporary.flush()
    os.fsync(temporary.fileno())
    temporary.seek(0)
    verify_hash = hashlib.sha256()
    verified = 0
    while True:
        control.checkpoint()
        count = temporary.readinto(buffer)
        if not count:
            break
        verified += count
        if verified > expected_bytes:
            raise ChangedError("Temporary grew during verification")
        verify_hash.update(view[:count])
        if emit is not None:
            emit(CopyProgress(Phase.VERIFYING, verified, expected_bytes))
    if verified != expected_bytes or verify_hash.hexdigest() != expected_hash:
        raise ChangedError("Temporary content failed verification")
    control.checkpoint()
    return verified


def hash_regular_file(
    path: str | os.PathLike[str],
    control: RunControl | None = None,
    block_size: int = BLOCK_SIZE,
) -> HashedFile:
    """Hash a plain file without following reparse points and detect changes."""
    if block_size <= 0:
        raise ValueError("block_size must be positive")
    descriptor = open_readonly_no_reparse(path)
    try:
        before = os.fstat(descriptor)
        if not stat_module.S_ISREG(before.st_mode) or has_unsupported_attributes(
            before
        ):
            raise ChangedError(f"Not a plain regular file: {path}")
        hasher = hashlib.sha256()
        total = 0
        with os.fdopen(descriptor, "rb", closefd=True) as handle:
            descriptor = -1
            buffer = bytearray(block_size)
            view = memoryview(buffer)
            while True:
                if control is not None:
                    control.checkpoint()
                count = handle.readinto(buffer)
                if not count:
                    break
                total += count
                hasher.update(view[:count])
            after = os.fstat(handle.fileno())
        if total != before.st_size or not unchanged(before, after):
            raise ChangedError(f"Changed since validation: {path}")
        return HashedFile(sha256=hasher.hexdigest(), size_bytes=total, stat=after)
    finally:
        if descriptor != -1:
            os.close(descriptor)
