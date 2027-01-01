"""Expected failure types for the Python port of Folder Sync Lab."""

from __future__ import annotations


class SyncError(Exception):
    """Base class for failures reported by the synchronization engine."""


class InvalidRootError(SyncError):
    """A selected folder is missing, unsafe, nested, or otherwise invalid."""


class UnsupportedError(SyncError):
    """The filesystem, platform, or feature is outside the supported scope."""


class ChangedError(SyncError):
    """State changed after validation, or an operation is stale/blocked."""


class CancelledError(SyncError):
    """A cooperative cancellation checkpoint was hit."""


class ContractError(SyncError):
    """A JSON contract or stored document is malformed."""


class DatabaseError(SyncError):
    """SQLite failed while reading or writing application state."""


class LockError(SyncError):
    """The cross-process lab mutex could not be used safely."""


class LockBusyError(LockError):
    """Another operation currently owns the lab mutex."""
