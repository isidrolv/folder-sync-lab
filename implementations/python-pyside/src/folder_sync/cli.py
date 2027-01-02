"""Command line interface: ``python -m folder_sync``."""

from __future__ import annotations

import argparse
import json
import os
import signal
import sqlite3
import sys
import uuid

from . import __version__
from .core.recovery import recover_published
from .core.appstate import default_db_path, profile_id_for
from .core.control import RunControl
from .core.errors import CancelledError, ChangedError, SyncError
from .core.executor import Execution, ProgressEvent, execute
from .core.lock import LOCK_NAME, acquire_lab_lock
from .core.model import SyncMode
from .core.paths import ValidatedPair, validate_pair
from .core.planner import plan
from .core.preview import Preview, analyze_pair
from .core.scanner import scan
from .core.store import Profile, Store
from .core.volume import volume_for_path


def _cli_lock_name() -> str:
    # Test-isolation hook only; normal runs always use the shared cross-port name.
    return os.environ.get("FOLDER_SYNC_LAB_TEST_LOCK_NAME") or LOCK_NAME


def _print_analysis(preview: Preview, pair: ValidatedPair) -> None:
    print("Mode: one_way (left -> right)")
    for label, path, volume in (
        ("Left", pair.left.path, preview.left_volume),
        ("Right", pair.right.path, preview.right_volume),
    ):
        print(f"{label}: {path}")
        print(
            "  volume: "
            f"{volume.identity} | {volume.filesystem} | "
            f"total={volume.total_bytes} free={volume.free_bytes} used={volume.used_bytes}"
        )
    sync_plan = preview.plan
    print(
        "Plan: "
        f"operations={len(sync_plan.operations)} "
        f"transfer_bytes={sync_plan.transfer_bytes} "
        f"issues={len(sync_plan.issues)}"
    )
    for operation in sync_plan.operations:
        direction = operation.direction.value if operation.direction else "-"
        print(
            f"  {operation.kind.value:<16} {direction:<13} "
            f"{operation.bytes:>12}  {operation.relative_path}"
        )
    for issue in sync_plan.issues:
        print(f"  ISSUE {issue.relative_path or '<root>'}: {issue.reason}")


def cmd_analyze(args: argparse.Namespace) -> int:
    with acquire_lab_lock(name=_cli_lock_name()):
        control = RunControl()
        pair = validate_pair(args.left, args.right)
        preview = analyze_pair(pair, control)
    if args.as_json:
        print(json.dumps(preview.to_dict(), ensure_ascii=True, indent=2))
    else:
        _print_analysis(preview, pair)
    return 0


def _sync_plan_for(pair: ValidatedPair, control: RunControl):
    left_snapshot = scan(pair.left, control)
    right_snapshot = scan(pair.right, control)
    return plan(left_snapshot, right_snapshot, None, SyncMode.ONE_WAY)


def cmd_sync(args: argparse.Namespace) -> int:
    control = RunControl()
    previous_handler = None
    try:
        previous_handler = signal.getsignal(signal.SIGINT)
        signal.signal(signal.SIGINT, lambda signum, frame: control.cancel())
    except (ValueError, OSError, AttributeError):
        previous_handler = None
    try:
        with acquire_lab_lock(name=_cli_lock_name()):
            pair = validate_pair(args.left, args.right)
            left_volume = volume_for_path(pair.left.path)
            right_volume = volume_for_path(pair.right.path)
            db_path = default_db_path()
            db_path.parent.mkdir(parents=True, exist_ok=True)
            with Store.open(db_path) as store:
                profile_id = profile_id_for(pair)
                profile = Profile(
                    id=profile_id,
                    left_path=pair.left.path,
                    right_path=pair.right.path,
                    left_volume=left_volume.identity,
                    right_volume=right_volume.identity,
                    mode=SyncMode.ONE_WAY,
                )
                existing = store.load_profile(profile_id)
                if existing is None:
                    store.save_profile(profile)
                elif (
                    existing.left_path != profile.left_path
                    or existing.right_path != profile.right_path
                    or existing.left_volume != profile.left_volume
                    or existing.right_volume != profile.right_volume
                ):
                    raise ChangedError(
                        "Volume or path identity differs from stored profile; review profile before synchronizing"
                    )
                recover_published(store, profile, control)
                sync_plan = _sync_plan_for(pair, control)
                if sync_plan.has_conflicts:
                    raise ChangedError("Resolve file/directory conflicts before syncing; nothing was copied")
                if sync_plan.issues:
                    details = "; ".join(
                        (
                            f"{issue.relative_path}: {issue.reason}"
                            if issue.relative_path
                            else issue.reason
                        )
                        for issue in sync_plan.issues[:5]
                    )
                    raise ChangedError(
                        f"Analysis contains {len(sync_plan.issues)} issue(s); nothing was copied ({details})"
                    )
                run_id = uuid.uuid4().hex
                store.begin_run(run_id, profile_id)

                def emit(event: ProgressEvent) -> None:
                    if event.phase == "completed":
                        print(f"completed  {event.relative_path}")

                summary = execute(
                    Execution(
                        plan=sync_plan,
                        store=store,
                        run_id=run_id,
                        profile_id=profile_id,
                        left=pair.left.path,
                        right=pair.right.path,
                        control=control,
                    ),
                    emit,
                )
        for failed in summary.failed:
            print(
                f"failed     {failed.relative_path}: {failed.error}",
                file=sys.stderr,
            )
        print(
            f"Sync {'cancelled' if summary.cancelled else 'finished'}: "
            f"completed={len(summary.completed)} "
            f"failed={len(summary.failed)} "
            f"skipped={len(summary.skipped)} "
            f"copied_bytes={summary.copied_bytes}"
        )
        if summary.cancelled:
            return 130
        return 1 if summary.failed else 0
    finally:
        if previous_handler is not None:
            try:
                signal.signal(signal.SIGINT, previous_handler)
            except (ValueError, OSError):
                pass


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="folder-sync",
        description="Folder Sync Lab Python port: safe one-way folder synchronization (left -> right).",
    )
    parser.add_argument(
        "--version", action="version", version=f"folder-sync {__version__}"
    )
    subparsers = parser.add_subparsers(dest="command", required=True)
    analyze = subparsers.add_parser(
        "analyze", help="Analyze two folders without writing to them"
    )
    analyze.add_argument("left")
    analyze.add_argument("right")
    analyze.add_argument(
        "--json", action="store_true", dest="as_json", help="Emit JSON preview"
    )
    analyze.set_defaults(func=cmd_analyze)
    sync = subparsers.add_parser(
        "sync", help="Analyze and synchronize left -> right safely"
    )
    sync.add_argument("left")
    sync.add_argument("right")
    sync.set_defaults(func=cmd_sync)
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return int(args.func(args))
    except (CancelledError, KeyboardInterrupt):
        print("Cancelled", file=sys.stderr)
        return 130
    except (SyncError, OSError, sqlite3.Error) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
