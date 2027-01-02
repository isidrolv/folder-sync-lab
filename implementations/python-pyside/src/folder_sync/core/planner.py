"""Pure one-way planning rules for A -> B.

This module never reads or writes a selected folder.  Bidirectional planning is
deliberately blocked: every ``two_way`` request returns an issue and zero
operations, so it can never silently fall back to one-way copying.
"""

from __future__ import annotations

import re
import unicodedata

from .model import (
    U64_MAX,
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
    valid_sha256,
)

INTERNAL_DIR = ".folder-sync-lab"
_TEMP_FILE_RE = re.compile(r"^\.folder-sync-lab\.tmp-[0-9a-f]{32}$")
_RESERVED_STEMS = frozenset({"CON", "PRN", "AUX", "NUL"})
_FORBIDDEN_CHARS = frozenset('\\:<>"|?*')


def _is_control(ch: str) -> bool:
    return unicodedata.category(ch) == "Cc"


def valid_path(path: str) -> bool:
    """Validate a relative path in the shared contract (``/`` separators)."""
    if not path:
        return False
    parts = path.split("/")
    if parts[0].lower() == INTERNAL_DIR:
        return False
    for part in parts:
        if not part or part in (".", ".."):
            return False
        if part.endswith(".") or part.endswith(" "):
            return False
        for ch in part:
            if _is_control(ch) or ch in _FORBIDDEN_CHARS:
                return False
        stem = part.split(".", 1)[0].upper()
        if stem in _RESERVED_STEMS:
            return False
        if len(stem) == 4 and stem[:3] in ("COM", "LPT") and stem[3] in "123456789":
            return False
    return True


def valid_temporary_path(path: str) -> bool:
    """Validate the reserved sibling-temporary form used by the executor.

    Temporaries live next to their destination as
    ``<parent>/.folder-sync-lab.tmp-<32 hex>``.  Journal records must match this
    exact shape so recovery never considers arbitrary user files temporary.
    """
    if not path or "\\" in path:
        return False
    parts = path.split("/")
    if not _TEMP_FILE_RE.match(parts[-1]):
        return False
    if len(parts) == 1:
        return True
    return valid_path("/".join(parts[:-1]))


def path_parent(path: str) -> str:
    if "/" not in path:
        return ""
    return path.rsplit("/", 1)[0]


def valid_temporary_for(relative_path: str, temporary_path: str) -> bool:
    return (
        valid_path(relative_path)
        and valid_temporary_path(temporary_path)
        and path_parent(relative_path).lower() == path_parent(temporary_path).lower()
    )


def _index(snapshot: Snapshot, issues: list[Issue]) -> dict[str, Entry]:
    entries: dict[str, Entry] = {}
    for entry in snapshot.entries:
        if entry.kind == EntryKind.FILE:
            valid_metadata = entry.sha256 is not None and valid_sha256(entry.sha256)
        else:
            valid_metadata = entry.size_bytes == 0 and entry.sha256 is None
        key = entry.relative_path.lower()
        duplicate = key in entries
        entries[key] = entry
        if (
            not valid_path(entry.relative_path)
            or not valid_metadata
            or duplicate
            or not (0 <= entry.modified_time_subsec_nanos < 1_000_000_000)
        ):
            issues.append(
                Issue(
                    entry.relative_path,
                    "Invalid path, content metadata, or case-insensitive duplicate",
                )
            )
    for path in sorted(entries):
        parent = path
        while "/" in parent:
            prefix, _ = parent.rsplit("/", 1)
            existing = entries.get(prefix)
            if existing is not None and existing.kind == EntryKind.FILE:
                issues.append(
                    Issue(path, "Snapshot contains a file as an ancestor")
                )
                break
            parent = prefix
    return entries


def plan(
    left: Snapshot,
    right: Snapshot,
    baseline: Baseline | None,
    mode: SyncMode,
) -> SyncPlan:
    del baseline  # One-way planning does not use a baseline; two-way is blocked.
    result = SyncPlan()
    result.issues.extend(left.issues)
    result.issues.extend(right.issues)
    if mode == SyncMode.TWO_WAY:
        result.issues.append(
            Issue(
                None,
                "Bidirectional planning is not implemented yet; no writes permitted",
            )
        )
    a = _index(left, result.issues)
    b = _index(right, result.issues)
    if result.issues:
        return result

    # Parent membership avoids scanning the opposite snapshot for each file.
    def ancestors(entries: dict[str, Entry]) -> set[str]:
        parents = set()
        for key in entries:
            while "/" in key:
                key = path_parent(key)
                if key in parents:
                    break
                parents.add(key)
        return parents

    left_parents = ancestors(a)
    right_parents = ancestors(b)
    paths = sorted(set(a) | set(b))
    blocked_parents: list[str] = []
    for path in paths:
        if any(path.startswith(parent + "/") for parent in blocked_parents):
            continue
        source = a.get(path)
        target = b.get(path)
        entry = source if source is not None else target
        if entry is None:  # pragma: no cover - union guarantees an entry
            continue
        source_is_file = source is not None and source.kind == EntryKind.FILE
        target_is_file = target is not None and target.kind == EntryKind.FILE
        implicit_conflict = (
            source_is_file and path in right_parents
        ) or (target_is_file and path in left_parents)

        if implicit_conflict:
            kind = OperationKind.CONFLICT
        elif source is None:
            # Destination-only entries are retained, never deleted.
            kind = OperationKind.UNCHANGED
        elif target is None:
            if source.kind == EntryKind.DIRECTORY:
                kind = OperationKind.CREATE_DIRECTORY
            else:
                kind = OperationKind.COPY_NEW
        elif source.kind != target.kind:
            kind = OperationKind.CONFLICT
        elif source.kind == EntryKind.DIRECTORY or source.sha256 == target.sha256:
            kind = OperationKind.UNCHANGED
        else:
            # Source is authoritative regardless of the destination timestamp.
            kind = OperationKind.REPLACE

        if kind == OperationKind.CONFLICT:
            blocked_parents.append(path)

        writes = kind in (
            OperationKind.COPY_NEW,
            OperationKind.REPLACE,
            OperationKind.CREATE_DIRECTORY,
        )
        byte_count = (
            entry.size_bytes
            if kind in (OperationKind.COPY_NEW, OperationKind.REPLACE)
            else 0
        )
        total = result.transfer_bytes + byte_count
        if total > U64_MAX:
            return SyncPlan(
                issues=[Issue(None, "Transfer byte total exceeds supported range")]
            )
        result.transfer_bytes = total

        extra: dict[str, object] = {}
        if kind in (OperationKind.COPY_NEW, OperationKind.REPLACE):
            if source is not None:
                extra["source_sha256"] = source.sha256
            if kind == OperationKind.REPLACE and target is not None:
                extra["expected_destination_sha256"] = target.sha256
            if kind == OperationKind.COPY_NEW:
                extra["destination_was_absent"] = True
        result.operations.append(
            Operation(
                relative_path=entry.relative_path,
                kind=kind,
                direction=Direction.LEFT_TO_RIGHT if writes else None,
                bytes=byte_count,
                **extra,
            )
        )
    return result
