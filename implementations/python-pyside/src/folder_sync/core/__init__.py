"""Core engine of the Python port: pure rules, Windows I/O, persistence, safety."""

from .control import RunControl
from .errors import (
    CancelledError,
    ChangedError,
    ContractError,
    DatabaseError,
    InvalidRootError,
    LockBusyError,
    LockError,
    SyncError,
    UnsupportedError,
)
from .model import (
    Baseline,
    Direction,
    Entry,
    EntryKind,
    Issue,
    Operation,
    OperationKind,
    Snapshot,
    SyncMode,
    SyncPlan,
)
from .planner import plan, valid_path
from .preview import Preview, analyze_folders, analyze_pair

__all__ = [
    "Baseline",
    "CancelledError",
    "ChangedError",
    "ContractError",
    "DatabaseError",
    "Direction",
    "Entry",
    "EntryKind",
    "InvalidRootError",
    "Issue",
    "LockBusyError",
    "LockError",
    "Operation",
    "OperationKind",
    "Preview",
    "RunControl",
    "Snapshot",
    "SyncError",
    "SyncMode",
    "SyncPlan",
    "UnsupportedError",
    "analyze_folders",
    "analyze_pair",
    "plan",
    "valid_path",
]
