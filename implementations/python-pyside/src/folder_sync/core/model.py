"""Shared, JSON-compatible planning model.

The strict object parsers mirror ``spec/schemas/scenario-v1.schema.json``:
unknown properties are rejected, integers are range-checked, and hashes are
lowercase SHA-256 hex strings.  Operations also carry optional analysis
metadata used by the executor for revalidation.  That metadata is deliberately
excluded from ``to_dict()`` so serialized plans keep the shared schema shape.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from enum import StrEnum
from typing import Any, Mapping

from .errors import ContractError

U64_MAX = (1 << 64) - 1
I64_MIN = -(1 << 63)
I64_MAX = (1 << 63) - 1
HEX_LOWER = frozenset("0123456789abcdef")


def valid_sha256(value: object) -> bool:
    return (
        isinstance(value, str)
        and len(value) == 64
        and all(ch in HEX_LOWER for ch in value)
    )


def _require_object(value: object, context: str) -> Mapping[str, Any]:
    if not isinstance(value, Mapping):
        raise ContractError(f"{context}: expected a JSON object")
    return value


def _require_keys(
    data: Mapping[str, Any],
    required: set[str],
    optional: set[str] | None = None,
    context: str = "object",
) -> None:
    allowed = required | (optional or set())
    keys = set(data.keys())
    missing = sorted(required - keys)
    extra = sorted(keys - allowed)
    if missing:
        raise ContractError(f"{context}: missing propertie(s) {missing}")
    if extra:
        raise ContractError(f"{context}: unknown propertie(s) {extra}")


def _require_str(value: object, name: str, *, non_empty: bool = False) -> str:
    if not isinstance(value, str):
        raise ContractError(f"{name}: expected string")
    if non_empty and not value:
        raise ContractError(f"{name}: must not be empty")
    return value


def _require_int(value: object, name: str, *, minimum: int, maximum: int) -> int:
    # bool is a subclass of int in Python; JSON booleans are not integers.
    if type(value) is not int:
        raise ContractError(f"{name}: expected integer")
    if value < minimum or value > maximum:
        raise ContractError(f"{name}: integer outside [{minimum}, {maximum}]")
    return value


class EntryKind(StrEnum):
    FILE = "file"
    DIRECTORY = "directory"


class SyncMode(StrEnum):
    ONE_WAY = "one_way"
    TWO_WAY = "two_way"


class Direction(StrEnum):
    LEFT_TO_RIGHT = "left_to_right"
    RIGHT_TO_LEFT = "right_to_left"


class OperationKind(StrEnum):
    COPY_NEW = "copy_new"
    REPLACE = "replace"
    CREATE_DIRECTORY = "create_directory"
    UNCHANGED = "unchanged"
    CONFLICT = "conflict"
    PENDING_ABSENCE = "pending_absence"


@dataclass(frozen=True)
class Entry:
    relative_path: str
    kind: EntryKind
    size_bytes: int
    modified_time: int
    modified_time_subsec_nanos: int = 0
    sha256: str | None = None

    @classmethod
    def from_dict(cls, value: object) -> "Entry":
        data = _require_object(value, "entry")
        _require_keys(
            data,
            {"relative_path", "kind", "size_bytes", "modified_time", "sha256"},
            {"modified_time_subsec_nanos"},
            "entry",
        )
        relative_path = _require_str(
            data["relative_path"], "relative_path", non_empty=True
        )
        kind_raw = data["kind"]
        if kind_raw not in (EntryKind.FILE.value, EntryKind.DIRECTORY.value):
            raise ContractError(f"kind: unsupported entry kind {kind_raw!r}")
        size_bytes = _require_int(
            data["size_bytes"], "size_bytes", minimum=0, maximum=U64_MAX
        )
        modified_time = _require_int(
            data["modified_time"],
            "modified_time",
            minimum=I64_MIN,
            maximum=I64_MAX,
        )
        nanos = _require_int(
            data.get("modified_time_subsec_nanos", 0),
            "modified_time_subsec_nanos",
            minimum=0,
            maximum=999_999_999,
        )
        sha256 = data["sha256"]
        if sha256 is not None and not valid_sha256(sha256):
            raise ContractError("sha256: expected null or 64 lowercase hex digits")
        return cls(
            relative_path=relative_path,
            kind=EntryKind(kind_raw),
            size_bytes=size_bytes,
            modified_time=modified_time,
            modified_time_subsec_nanos=nanos,
            sha256=sha256,
        )

    def to_dict(self) -> dict[str, Any]:
        return {
            "relative_path": self.relative_path,
            "kind": self.kind.value,
            "size_bytes": self.size_bytes,
            "modified_time": self.modified_time,
            "modified_time_subsec_nanos": self.modified_time_subsec_nanos,
            "sha256": self.sha256,
        }


@dataclass(frozen=True)
class Issue:
    relative_path: str | None
    reason: str

    @classmethod
    def from_dict(cls, value: object) -> "Issue":
        data = _require_object(value, "issue")
        _require_keys(data, {"relative_path", "reason"}, context="issue")
        relative_path = data["relative_path"]
        if relative_path is not None:
            relative_path = _require_str(relative_path, "relative_path")
        reason = _require_str(data["reason"], "reason")
        return cls(relative_path=relative_path, reason=reason)

    def to_dict(self) -> dict[str, Any]:
        return {"relative_path": self.relative_path, "reason": self.reason}


@dataclass
class Snapshot:
    entries: list[Entry] = field(default_factory=list)
    issues: list[Issue] = field(default_factory=list)

    @classmethod
    def from_dict(cls, value: object) -> "Snapshot":
        data = _require_object(value, "snapshot")
        _require_keys(data, {"entries", "issues"}, context="snapshot")
        entries_raw = data["entries"]
        issues_raw = data["issues"]
        if not isinstance(entries_raw, list) or not isinstance(issues_raw, list):
            raise ContractError("snapshot: entries and issues must be arrays")
        return cls(
            entries=[Entry.from_dict(item) for item in entries_raw],
            issues=[Issue.from_dict(item) for item in issues_raw],
        )

    def to_dict(self) -> dict[str, Any]:
        return {
            "entries": [entry.to_dict() for entry in self.entries],
            "issues": [issue.to_dict() for issue in self.issues],
        }


@dataclass
class Baseline:
    hashes: dict[str, str | None] = field(default_factory=dict)

    @classmethod
    def from_dict(cls, value: object) -> "Baseline":
        data = _require_object(value, "baseline")
        _require_keys(data, {"hashes"}, context="baseline")
        hashes_raw = data["hashes"]
        if not isinstance(hashes_raw, Mapping):
            raise ContractError("baseline.hashes: expected object")
        hashes: dict[str, str | None] = {}
        for key, raw_hash in hashes_raw.items():
            if not isinstance(key, str):
                raise ContractError("baseline.hashes: keys must be strings")
            if raw_hash is not None and not valid_sha256(raw_hash):
                raise ContractError(
                    f"baseline.hashes[{key!r}]: expected null or lowercase SHA-256"
                )
            hashes[key] = raw_hash
        return cls(hashes=hashes)

    def to_dict(self) -> dict[str, Any]:
        return {"hashes": dict(self.hashes)}


@dataclass
class Operation:
    relative_path: str
    kind: OperationKind
    direction: Direction | None
    bytes: int
    # Analysis metadata for safe execution; not part of the shared JSON schema.
    source_sha256: str | None = field(default=None, compare=False, repr=False)
    expected_destination_sha256: str | None = field(
        default=None, compare=False, repr=False
    )
    destination_was_absent: bool = field(
        default=False, compare=False, repr=False
    )

    @classmethod
    def from_dict(cls, value: object) -> "Operation":
        data = _require_object(value, "operation")
        _require_keys(
            data, {"relative_path", "kind", "direction", "bytes"}, context="operation"
        )
        relative_path = _require_str(data["relative_path"], "relative_path")
        kind_raw = data["kind"]
        if kind_raw not in {item.value for item in OperationKind}:
            raise ContractError(f"operation.kind: unsupported {kind_raw!r}")
        direction_raw = data["direction"]
        if direction_raw is None:
            direction = None
        else:
            if direction_raw not in {
                Direction.LEFT_TO_RIGHT.value,
                Direction.RIGHT_TO_LEFT.value,
            }:
                raise ContractError(
                    f"operation.direction: unsupported {direction_raw!r}"
                )
            direction = Direction(direction_raw)
        byte_count = _require_int(
            data["bytes"], "operation.bytes", minimum=0, maximum=U64_MAX
        )
        return cls(
            relative_path=relative_path,
            kind=OperationKind(kind_raw),
            direction=direction,
            bytes=byte_count,
        )

    def to_dict(self) -> dict[str, Any]:
        return {
            "relative_path": self.relative_path,
            "kind": self.kind.value,
            "direction": None if self.direction is None else self.direction.value,
            "bytes": self.bytes,
        }


@dataclass
class SyncPlan:
    operations: list[Operation] = field(default_factory=list)
    issues: list[Issue] = field(default_factory=list)
    transfer_bytes: int = 0

    @property
    def has_conflicts(self) -> bool:
        return any(op.kind == OperationKind.CONFLICT for op in self.operations)

    @classmethod
    def from_dict(cls, value: object) -> "SyncPlan":
        data = _require_object(value, "plan")
        _require_keys(
            data, {"operations", "issues", "transfer_bytes"}, context="plan"
        )
        operations_raw = data["operations"]
        issues_raw = data["issues"]
        if not isinstance(operations_raw, list) or not isinstance(issues_raw, list):
            raise ContractError("plan: operations and issues must be arrays")
        transfer_bytes = _require_int(
            data["transfer_bytes"],
            "plan.transfer_bytes",
            minimum=0,
            maximum=U64_MAX,
        )
        return cls(
            operations=[Operation.from_dict(item) for item in operations_raw],
            issues=[Issue.from_dict(item) for item in issues_raw],
            transfer_bytes=transfer_bytes,
        )

    def to_dict(self) -> dict[str, Any]:
        return {
            "operations": [operation.to_dict() for operation in self.operations],
            "issues": [issue.to_dict() for issue in self.issues],
            "transfer_bytes": self.transfer_bytes,
        }
