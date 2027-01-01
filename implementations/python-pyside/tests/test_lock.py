from __future__ import annotations

import os
import subprocess
import sys
import threading
import time
import uuid
from pathlib import Path

import pytest

from folder_sync.core.errors import LockBusyError, LockError
from folder_sync.core.lock import (
    LOCK_NAME,
    acquire_lab_lock,
    acquire_lab_lock_waiting,
)
from folder_sync.windows import native

pytestmark = pytest.mark.skipif(
    os.name != "nt", reason="Windows named mutex test"
)

CHILD_SCRIPT = Path(__file__).with_name("_lock_child.py")


def isolated_name() -> str:
    return (
        rf"Global\FolderSyncLab.Execution.v1.Test.{os.getpid()}."
        f"{uuid.uuid4().hex[:12]}"
    )


def run_child(mode: str, python_env, name: str | None = None) -> None:
    args = [sys.executable, str(CHILD_SCRIPT), mode]
    if name is not None:
        args.append(name)
    result = subprocess.run(
        args,
        env=python_env(),
        stdin=subprocess.DEVNULL,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert result.returncode == 0, f"child failed ({mode}): {result.stdout} {result.stderr}"


def exercise_exclusion(name: str, python_env) -> None:
    guard = acquire_lab_lock(name=name)
    try:
        assert guard.was_abandoned() is False
        with pytest.raises(LockBusyError):
            acquire_lab_lock(name=name)  # same-thread recursion
        run_child("blocked", python_env, name)
    finally:
        guard.release()
    run_child("acquire", python_env, name)
    # Keep a non-owning handle alive so Windows keeps the named mutex object.
    observer = native.create_mutex(name)
    try:
        run_child("abandon", python_env, name)
        recovered = acquire_lab_lock(name=name)
        try:
            assert recovered.was_abandoned() is True
        finally:
            recovered.release()
    finally:
        native.close_handle(observer)


def test_default_lock_name_is_the_shared_contract() -> None:
    assert LOCK_NAME == r"Global\FolderSyncLab.Execution.v1"


def test_cross_process_exclusion_release_and_abandoned_state(python_env) -> None:
    # Isolated name keeps the test deterministic while other lab apps may run.
    exercise_exclusion(isolated_name(), python_env)


def test_shared_lab_mutex_blocks_other_processes(python_env) -> None:
    try:
        guard = acquire_lab_lock()
    except LockBusyError as exc:
        pytest.skip(
            f"shared lab mutex {LOCK_NAME} is currently held by another "
            f"process: {exc}"
        )
    try:
        assert guard.was_abandoned() is False
        run_child("blocked", python_env)  # default shared name in child
    finally:
        guard.release()


def test_waiting_acquire_times_out_and_release_is_thread_owned() -> None:
    name = isolated_name()
    ready = threading.Event()
    release = threading.Event()
    box: dict[str, object] = {}

    def holder() -> None:
        guard = acquire_lab_lock(name=name)
        box["guard"] = guard
        ready.set()
        release.wait(5)
        guard.release()

    thread = threading.Thread(target=holder)
    thread.start()
    try:
        assert ready.wait(5), "holder thread did not acquire the mutex"
        started = time.monotonic()
        with pytest.raises(LockBusyError):
            acquire_lab_lock_waiting(0.15, name=name)
        elapsed = time.monotonic() - started
        assert elapsed >= 0.1
        with pytest.raises(LockError):
            box["guard"].release()  # type: ignore[union-attr]
    finally:
        release.set()
        thread.join(5)
    assert not thread.is_alive()
