"""Safe plan executor for one-way A -> B copies.

Guarantees:
- No writes at all when the plan contains issues.
- Unique sibling temporary created exclusively, copied in blocks, fsynced,
  read-back verified with SHA-256, then published with ``os.replace``; the
  destination is never truncated.
- Source content/hash/metadata and destination state are revalidated before
  publication; source or destination changes leave the destination untouched.
- Replaced files retain their previous version under ``.folder-sync-lab``.
- Destination-only entries are never deleted.
- Cooperative pause/cancel between blocks; cancellation keeps already
  published files and cleans an unpublished temporary.
- Durable journal intents around publication; ambiguous post-publish failures
  leave a pending journal that blocks the profile until recovery.
"""

from __future__ import annotations

import os
import stat as stat_module
import shutil
import uuid
from dataclasses import dataclass, field
from enum import StrEnum
from pathlib import Path
from typing import Callable

from .backup import Versions
from .control import RunControl
from .errors import CancelledError, ChangedError, SyncError
from .fsmeta import has_unsupported_attributes, open_readonly_no_reparse, unchanged
from .journal import JournalIntent, JournalStage
from .model import Operation, OperationKind, SyncPlan
from .store import Store, VerifiedEntry
from .stream import (
    BLOCK_SIZE,
    Phase,
    copy_to_unpublished,
    hash_regular_file,
)


class ItemStatus(StrEnum):
    COMPLETED = "completed"
    SKIPPED = "skipped"
    FAILED = "failed"
    CANCELLED = "cancelled"


@dataclass(frozen=True)
class ItemOutcome:
    relative_path: str
    status: ItemStatus
    bytes: int
    error: str | None

    def to_dict(self) -> dict[str, object]:
        return {
            "relative_path": self.relative_path,
            "status": self.status.value,
            "bytes": self.bytes,
            "error": self.error,
        }


@dataclass
class RunSummary:
    completed: list[ItemOutcome] = field(default_factory=list)
    failed: list[ItemOutcome] = field(default_factory=list)
    skipped: list[ItemOutcome] = field(default_factory=list)
    copied_bytes: int = 0
    cancelled: bool = False

    def to_dict(self) -> dict[str, object]:
        return {
            "completed": [item.to_dict() for item in self.completed],
            "failed": [item.to_dict() for item in self.failed],
            "skipped": [item.to_dict() for item in self.skipped],
            "copied_bytes": self.copied_bytes,
            "cancelled": self.cancelled,
        }


@dataclass(frozen=True)
class ProgressEvent:
    relative_path: str
    phase: str
    bytes_done: int
    bytes_total: int
    status: ItemStatus | None = None

    def to_dict(self) -> dict[str, object]:
        return {
            "relative_path": self.relative_path,
            "phase": self.phase,
            "bytes_done": self.bytes_done,
            "bytes_total": self.bytes_total,
            "status": None if self.status is None else self.status.value,
        }


@dataclass
class Execution:
    plan: SyncPlan
    store: Store
    run_id: str
    profile_id: str
    left: Path
    right: Path
    control: RunControl = field(default_factory=RunControl)
    block_size: int = BLOCK_SIZE
    fault_injector: Callable[[str, str], None] | None = None


def _reason(exc: BaseException) -> str:
    return str(exc) or type(exc).__name__


def _inject(execution: Execution, stage: str, relative_path: str) -> None:
    hook = execution.fault_injector
    if hook is not None:
        hook(stage, relative_path)


def _temporary_relative(relative_path: str) -> str:
    parent = relative_path.rsplit("/", 1)[0] if "/" in relative_path else ""
    name = f".folder-sync-lab.tmp-{uuid.uuid4().hex}"
    return f"{parent}/{name}" if parent else name


def _cleanup_temp(temp_path: Path, created: bool) -> bool:
    if not created:
        return True
    if not os.path.lexists(temp_path):
        return True
    try:
        os.remove(temp_path)
        return True
    except OSError:
        return False


def _ensure_directory_chain(root: Path, parts: list[str]) -> Path:
    current = root
    for part in parts:
        current = current / part
        try:
            meta = os.lstat(current)
        except FileNotFoundError:
            try:
                os.mkdir(current)
            except FileExistsError:
                pass
            try:
                meta = os.lstat(current)
            except OSError as exc:
                raise ChangedError(
                    f"Cannot create destination directory: {exc}"
                ) from exc
        except OSError as exc:
            raise ChangedError(
                f"Cannot inspect destination directory: {exc}"
            ) from exc
        if not stat_module.S_ISDIR(meta.st_mode) or has_unsupported_attributes(
            meta
        ):
            raise ChangedError(
                "Destination path component is not a plain directory"
            )
    return current


def _create_directory(right: Path, relative_path: str) -> None:
    parts = relative_path.split("/")
    parent = _ensure_directory_chain(right, parts[:-1])
    target = parent / parts[-1]
    try:
        meta = os.lstat(target)
    except FileNotFoundError:
        try:
            os.mkdir(target)
            return
        except FileExistsError:
            meta = os.lstat(target)
    if not stat_module.S_ISDIR(meta.st_mode) or has_unsupported_attributes(meta):
        raise ChangedError(
            f"Destination is not a plain directory: {relative_path}"
        )


def _copy_one(
    execution: Execution,
    operation: Operation,
    versions: Versions,
    emit: Callable[[ProgressEvent], None],
) -> int:
    control = execution.control
    relative = operation.relative_path
    left = Path(execution.left)
    right = Path(execution.right)
    parts = relative.split("/")
    source = left.joinpath(*parts)
    destination = right.joinpath(*parts)
    is_replace = operation.kind == OperationKind.REPLACE

    control.checkpoint()
    if operation.source_sha256 is not None:
        expected_hash = operation.source_sha256
    else:
        expected_hash = hash_regular_file(
            source, control, execution.block_size
        ).sha256

    # The destination must still be exactly what the plan assumed.
    if operation.kind == OperationKind.COPY_NEW:
        if os.path.lexists(destination):
            raise ChangedError(
                f"Destination already exists or appeared after analysis: {relative}"
            )
    elif is_replace:
        if not os.path.lexists(destination):
            raise ChangedError(
                f"Destination is missing after analysis: {relative}"
            )
        meta = os.lstat(destination)
        if not stat_module.S_ISREG(
            meta.st_mode
        ) or has_unsupported_attributes(meta):
            raise ChangedError(f"Destination changed after analysis: {relative}")
        if operation.expected_destination_sha256 is not None:
            current = hash_regular_file(
                destination, control, execution.block_size
            ).sha256
            if current != operation.expected_destination_sha256:
                raise ChangedError(
                    f"Destination changed after analysis: {relative}"
                )

    temp_relative = _temporary_relative(relative)
    temp_path = right.joinpath(*temp_relative.split("/"))
    operation_id = f"{execution.run_id}:{relative}"
    intent = JournalIntent(
        operation_id=operation_id,
        run_id=execution.run_id,
        relative_path=relative,
        temporary_path=temp_relative,
        expected_sha256=expected_hash,
        stage=JournalStage.INTENT,
    )
    _inject(execution, "before_intent", relative)
    execution.store.record_intent(intent)
    intent_recorded = True
    temp_created = False
    published = False

    try:
        _inject(execution, "after_intent", relative)
        _ensure_directory_chain(right, parts[:-1])
        control.checkpoint()
        flags = os.O_RDWR | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0)
        descriptor = os.open(os.fspath(temp_path), flags, 0o600)
        temp_created = True
        try:
            temp_handle = os.fdopen(descriptor, "w+b", closefd=True)
        except BaseException:
            os.close(descriptor)
            raise
        source_after: os.stat_result | None = None
        with temp_handle:
            source_descriptor = open_readonly_no_reparse(source)
            try:
                source_before = os.fstat(source_descriptor)
                if not stat_module.S_ISREG(
                    source_before.st_mode
                ) or has_unsupported_attributes(source_before):
                    raise ChangedError(
                        f"Source changed after analysis: {relative}"
                    )
                if (
                    operation.source_sha256 is not None
                    and source_before.st_size != operation.bytes
                ):
                    raise ChangedError(
                        f"Source changed after analysis: {relative}"
                    )
                with os.fdopen(
                    source_descriptor, "rb", closefd=True
                ) as source_handle:
                    source_descriptor = -1
                    mid_copy_fault_done = False

                    def on_progress(progress) -> None:
                        nonlocal mid_copy_fault_done
                        emit(
                            ProgressEvent(
                                relative_path=relative,
                                phase=progress.phase.value,
                                bytes_done=progress.bytes_done,
                                bytes_total=progress.bytes_total,
                                status=None,
                            )
                        )
                        if (
                            not mid_copy_fault_done
                            and progress.phase == Phase.COPYING
                        ):
                            mid_copy_fault_done = True
                            _inject(execution, "mid_copy", relative)

                    copy_to_unpublished(
                        source_handle,
                        temp_handle,
                        operation.bytes,
                        expected_hash,
                        control,
                        on_progress,
                        execution.block_size,
                    )
                    source_after = os.fstat(source_handle.fileno())
                if not unchanged(source_before, source_after):
                    raise ChangedError(
                        f"Source changed during copy: {relative}"
                    )
                try:
                    path_after = os.lstat(source)
                except OSError as exc:
                    raise ChangedError(
                        f"Source changed during copy: {relative}"
                    ) from exc
                if not unchanged(source_after, path_after):
                    raise ChangedError(
                        f"Source changed during copy: {relative}"
                    )
            finally:
                if source_descriptor != -1:
                    os.close(source_descriptor)
        if source_after is not None:
            try:
                os.utime(
                    temp_path,
                    ns=(source_after.st_atime_ns, source_after.st_mtime_ns),
                )
            except OSError:
                pass

        control.checkpoint()
        execution.store.advance_intent(
            operation_id, JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED
        )
        _inject(execution, "after_temporary_verified", relative)
        control.checkpoint()

        if operation.kind == OperationKind.COPY_NEW:
            if os.path.lexists(destination):
                raise ChangedError(
                    f"Destination appeared after analysis: {relative}"
                )
        else:
            if not os.path.lexists(destination):
                raise ChangedError(
                    f"Destination disappeared after analysis: {relative}"
                )
            meta = os.lstat(destination)
            if not stat_module.S_ISREG(
                meta.st_mode
            ) or has_unsupported_attributes(meta):
                raise ChangedError(
                    f"Destination changed after analysis: {relative}"
                )
            if operation.expected_destination_sha256 is not None:
                recheck = hash_regular_file(
                    destination, control, execution.block_size
                ).sha256
                if recheck != operation.expected_destination_sha256:
                    raise ChangedError(
                        f"Destination changed after analysis: {relative}"
                    )
            backup = versions.retain(relative, destination)
        _inject(execution, "after_retain", relative)
        control.checkpoint()

        if is_replace:
            expected = operation.expected_destination_sha256
            if not expected or hash_regular_file(backup, control, execution.block_size).sha256 != expected:
                raise ChangedError(f"Backup verification failed: {relative}")
            if hash_regular_file(destination, control, execution.block_size).sha256 != expected:
                raise ChangedError(f"Destination changed during backup: {relative}")
            os.replace(temp_path, destination)
        else:
            # On Windows rename refuses to overwrite a newly arrived file.
            if os.path.lexists(destination):
                raise ChangedError(f"Destination appeared during copy: {relative}")
            os.rename(temp_path, destination)
        published = True
        temp_created = False
        execution.store.advance_intent(
            operation_id,
            JournalStage.TEMPORARY_VERIFIED,
            JournalStage.PUBLISHED,
        )
        published_hash = hash_regular_file(
            destination, control, execution.block_size
        ).sha256
        if published_hash != expected_hash:
            raise ChangedError(f"Published content differs: {relative}")
        _inject(execution, "after_publish_before_finalize", relative)
        execution.store.finalize_intent(
            operation_id,
            VerifiedEntry.matching(relative, expected_hash, expected_hash),
        )
        return operation.bytes
    except BaseException:
        if not published:
            removed = _cleanup_temp(temp_path, temp_created)
            if intent_recorded and removed:
                try:
                    execution.store.abort_intent(operation_id)
                except Exception:
                    pass
        raise


def execute(
    execution: Execution,
    emit: Callable[[ProgressEvent], None] | None = None,
) -> RunSummary:
    plan = execution.plan
    if plan.has_conflicts:
        raise ChangedError("Plan contains conflicts; nothing was copied")
    if plan.issues:
        raise ChangedError("Plan contains issues; nothing was copied")
    right = Path(execution.right)
    # Peak additional bytes: retained versions plus the current temporary.
    growth = peak = 0
    for op in plan.operations:
        if op.kind == OperationKind.REPLACE:
            target = right.joinpath(*op.relative_path.split("/"))
            old_size = os.lstat(target).st_size if os.path.lexists(target) else 0
            peak = max(peak, growth + op.bytes + old_size)
        growth += op.bytes
    required = max(peak, growth)
    free = shutil.disk_usage(right).free
    if required > free:
        raise ChangedError(f"Insufficient space: need {required} bytes, available {free}")
    versions = Versions.open(right)
    emitter = emit if emit is not None else (lambda event: None)
    summary = RunSummary()
    for operation in plan.operations:
        kind = operation.kind
        relative = operation.relative_path
        if kind == OperationKind.UNCHANGED:
            summary.skipped.append(
                ItemOutcome(relative, ItemStatus.SKIPPED, 0, None)
            )
            continue
        if kind in (OperationKind.CONFLICT, OperationKind.PENDING_ABSENCE):
            summary.skipped.append(
                ItemOutcome(
                    relative,
                    ItemStatus.SKIPPED,
                    0,
                    "Requires manual decision",
                )
            )
            continue
        try:
            execution.control.checkpoint()
        except CancelledError:
            summary.cancelled = True
            break
        if kind == OperationKind.CREATE_DIRECTORY:
            try:
                _create_directory(right, relative)
                summary.completed.append(
                    ItemOutcome(relative, ItemStatus.COMPLETED, 0, None)
                )
                emitter(
                    ProgressEvent(
                        relative, "completed", 0, 0, ItemStatus.COMPLETED
                    )
                )
            except CancelledError:
                summary.cancelled = True
                break
            except (SyncError, OSError) as exc:
                summary.failed.append(
                    ItemOutcome(relative, ItemStatus.FAILED, 0, _reason(exc))
                )
            continue
        if kind not in (OperationKind.COPY_NEW, OperationKind.REPLACE):
            summary.skipped.append(
                ItemOutcome(
                    relative, ItemStatus.SKIPPED, 0, "Unsupported operation"
                )
            )
            continue
        try:
            written = _copy_one(execution, operation, versions, emitter)
        except CancelledError:
            summary.cancelled = True
            break
        except (SyncError, OSError) as exc:
            summary.failed.append(
                ItemOutcome(relative, ItemStatus.FAILED, 0, _reason(exc))
            )
            if execution.store.pending_intents(execution.profile_id):
                break
            continue
        summary.copied_bytes += written
        summary.completed.append(
            ItemOutcome(relative, ItemStatus.COMPLETED, written, None)
        )
        emitter(
            ProgressEvent(
                relative,
                "completed",
                written,
                written,
                ItemStatus.COMPLETED,
            )
        )
    return summary
