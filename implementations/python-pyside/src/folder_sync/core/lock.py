"""Cross-process exclusion through the shared Win32 lab mutex.

This is exclusion only, not a recovery protocol: a process can die after
publication, so durable journal/recovery checks must still run whenever a guard
is acquired (including when ``was_abandoned()`` is true).
"""

from __future__ import annotations

import os
import threading

from ..windows import native
from .errors import LockBusyError, LockError, UnsupportedError

LOCK_NAME = r"Global\FolderSyncLab.Execution.v1"
_local = threading.local()


class LabGuard:
    """Owned Win32 mutex handle.  Must be released on the acquiring thread."""

    def __init__(self, handle: int, abandoned: bool) -> None:
        self._handle = handle
        self._abandoned = abandoned
        self._owner_thread = threading.get_ident()
        self._released = False

    def was_abandoned(self) -> bool:
        return self._abandoned

    def release(self) -> None:
        if self._released:
            return
        if threading.get_ident() != self._owner_thread:
            raise LockError(
                "Synchronization lock must be released by the thread that acquired it"
            )
        self._released = True
        try:
            native.release_mutex(self._handle)
        except OSError as exc:
            raise LockError(f"ReleaseMutex failed: {exc}") from exc
        finally:
            try:
                native.close_handle(self._handle)
            except OSError:
                pass
            if getattr(_local, "handle", None) == self._handle:
                _local.held = False
                _local.handle = None

    def __enter__(self) -> "LabGuard":
        return self

    def __exit__(self, *exc_info: object) -> bool:
        self.release()
        return False


def acquire_lab_lock(timeout: float = 0.0, *, name: str = LOCK_NAME) -> LabGuard:
    """Acquire a named lab mutex (default: the shared cross-port mutex).

    ``name`` is only varied by isolated tests/tools so they do not collide with
    another running implementation; production callers use the default.
    """
    if os.name != "nt":
        raise UnsupportedError("Windows is required")
    if not name:
        raise LockError("Mutex name cannot be empty")
    if getattr(_local, "held", False):
        raise LockBusyError("This thread already owns the synchronization lock")
    try:
        handle = native.create_mutex(name)
    except OSError as exc:
        raise LockError(f"CreateMutexW failed: {exc}") from exc
    if timeout is None or timeout <= 0:
        milliseconds = 0
    else:
        milliseconds = min(int(timeout * 1000), 0xFFFFFFFE)
    try:
        result = native.wait_for_single_object(handle, milliseconds)
    except OSError as exc:
        native.close_handle(handle)
        raise LockError(f"WaitForSingleObject failed: {exc}") from exc
    if result in (native.WAIT_OBJECT_0, native.WAIT_ABANDONED):
        _local.held = True
        _local.handle = handle
        return LabGuard(handle, result == native.WAIT_ABANDONED)
    try:
        native.close_handle(handle)
    except OSError:
        pass
    if result == native.WAIT_TIMEOUT:
        raise LockBusyError("Another synchronization is active")
    raise LockError(f"Unexpected mutex wait result: {result}")


def acquire_lab_lock_waiting(timeout: float, *, name: str = LOCK_NAME) -> LabGuard:
    return acquire_lab_lock(timeout, name=name)
