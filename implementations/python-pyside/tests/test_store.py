from __future__ import annotations

import json
import sqlite3
from pathlib import Path

import pytest

from folder_sync.core.errors import ChangedError, DatabaseError, UnsupportedError
from folder_sync.core.model import SyncMode
from folder_sync.core.store import (
    APPLICATION_ID,
    SCHEMA_VERSION,
    Profile,
    Store,
    VerifiedEntry,
)

A = "a" * 64
B = "b" * 64


def profile() -> Profile:
    return Profile(
        id="profile-1",
        left_path=Path(r"C:\left"),
        right_path=Path(r"D:\right"),
        left_volume="volume-a",
        right_volume="volume-b",
    )


def test_profile_roundtrip(tmp_path: Path) -> None:
    db = tmp_path / "state.db"
    store = Store.open(db)
    target = profile()
    store.save_profile(target)
    store.close()
    reopened = Store.open(db)
    try:
        assert reopened.load_profile(target.id) == target
    finally:
        reopened.close()


def test_new_profile_defaults_one_way(tmp_path: Path) -> None:
    store = Store.open(tmp_path / "state.db")
    try:
        target = profile()
        assert target.mode == SyncMode.ONE_WAY
        store.save_profile(target)
        loaded = store.load_profile(target.id)
        assert loaded is not None
        assert loaded.mode == SyncMode.ONE_WAY
    finally:
        store.close()


def test_schema_version_and_owner_are_recorded(tmp_path: Path) -> None:
    db = tmp_path / "state.db"
    store = Store.open(db)
    store.close()
    connection = sqlite3.connect(db)
    try:
        assert connection.execute("PRAGMA application_id").fetchone()[0] == APPLICATION_ID
        assert connection.execute("PRAGMA user_version").fetchone()[0] == SCHEMA_VERSION
        names = {
            row[0]
            for row in connection.execute(
                "SELECT name FROM sqlite_master WHERE type='table'"
            )
        }
        assert {"profiles", "runs", "baseline", "journal"} <= names
    finally:
        connection.close()


def test_failed_entry_never_updates_baseline(tmp_path: Path) -> None:
    store = Store.open(tmp_path / "state.db")
    try:
        target = profile()
        store.save_profile(target)
        store.begin_run("run-1", target.id)
        with pytest.raises(ChangedError):
            VerifiedEntry.matching("x.txt", A, B)
        assert store.load_baseline(target.id).hashes == {}
    finally:
        store.close()


def test_commit_verified_is_scoped_to_run_profile(tmp_path: Path) -> None:
    store = Store.open(tmp_path / "state.db")
    try:
        target = profile()
        store.save_profile(target)
        store.begin_run("run-1", target.id)
        entry = VerifiedEntry.matching("x.txt", A, A)
        with pytest.raises(ChangedError):
            store.commit_verified("unknown-run", [entry])
        store.commit_verified("run-1", [entry])
        assert store.load_baseline(target.id).hashes["x.txt"] == A
    finally:
        store.close()


def test_schema_upgrade_preserves_profile(tmp_path: Path) -> None:
    db = tmp_path / "state.db"
    target = profile()
    connection = sqlite3.connect(db)
    connection.execute(f"PRAGMA application_id = {APPLICATION_ID}")
    connection.execute("PRAGMA user_version = 1")
    connection.execute(
        "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL)"
    )
    connection.execute(
        "INSERT INTO profiles(id,data) VALUES(?,?)",
        (target.id, json.dumps(target.to_dict())),
    )
    connection.commit()
    connection.close()
    store = Store.open(db)
    try:
        assert store.load_profile(target.id) == target
        assert store.load_baseline(target.id).hashes == {}
    finally:
        store.close()
    check = sqlite3.connect(db)
    try:
        assert check.execute("PRAGMA user_version").fetchone()[0] == SCHEMA_VERSION
    finally:
        check.close()


def test_two_stores_do_not_share_mutable_database(tmp_path: Path) -> None:
    first = Store.open(tmp_path / "first.db")
    second = Store.open(tmp_path / "second.db")
    try:
        first.save_profile(profile())
        assert second.load_profile("profile-1") is None
    finally:
        first.close()
        second.close()


def test_transaction_failure_rolls_back_all_entries(tmp_path: Path) -> None:
    db = tmp_path / "state.db"
    store = Store.open(db)
    try:
        target = profile()
        store.save_profile(target)
        store.begin_run("run-1", target.id)
        other = sqlite3.connect(db, timeout=5.0)
        other.execute(
            "CREATE TRIGGER simulated_disk_failure BEFORE INSERT ON baseline "
            "WHEN NEW.relative_path='fail.txt' BEGIN SELECT RAISE(ABORT, 'injected failure'); END"
        )
        other.commit()
        other.close()
        entries = [
            VerifiedEntry.matching("first.txt", A, A),
            VerifiedEntry.matching("fail.txt", B, B),
        ]
        with pytest.raises(DatabaseError):
            store.commit_verified("run-1", entries)
        assert store.load_baseline(target.id).hashes == {}

        # The connection must remain usable after the rolled-back transaction.
        other = sqlite3.connect(db, timeout=5.0)
        other.execute("DROP TRIGGER simulated_disk_failure")
        other.commit()
        other.close()
        store.commit_verified("run-1", entries)
        assert store.load_baseline(target.id).hashes == {
            "first.txt": A,
            "fail.txt": B,
        }
    finally:
        store.close()


def test_profile_change_invalidates_old_run_and_baseline(tmp_path: Path) -> None:
    store = Store.open(tmp_path / "state.db")
    try:
        target = profile()
        store.save_profile(target)
        store.begin_run("run-1", target.id)
        entry = VerifiedEntry.matching("x.txt", A, A)
        store.commit_verified("run-1", [entry])
        target.right_volume = "new-device"
        store.save_profile(target)
        assert store.load_baseline(target.id).hashes == {}
        with pytest.raises(ChangedError):
            store.commit_verified("run-1", [entry])
    finally:
        store.close()


def test_future_or_foreign_schema_is_not_adopted(tmp_path: Path) -> None:
    foreign = tmp_path / "foreign.db"
    connection = sqlite3.connect(foreign)
    connection.execute("CREATE TABLE user_data(value TEXT)")
    connection.commit()
    connection.close()
    with pytest.raises(UnsupportedError):
        Store.open(foreign)

    future = tmp_path / "future.db"
    connection = sqlite3.connect(future)
    connection.execute(f"PRAGMA application_id = {APPLICATION_ID}")
    connection.execute("PRAGMA user_version = 999")
    connection.commit()
    connection.close()
    with pytest.raises(UnsupportedError):
        Store.open(future)


def test_unverified_or_unsafe_entry_is_rejected() -> None:
    for path in ["../escape", "C:/absolute", "NUL.txt", ".folder-sync-lab/x"]:
        with pytest.raises(ChangedError):
            VerifiedEntry.matching(path, A, A)
    with pytest.raises(ChangedError):
        VerifiedEntry.matching("x.txt", "not a hash", "not a hash")
    with pytest.raises(ChangedError):
        VerifiedEntry.matching("x.txt", A, None)


def test_verified_absence_is_saved_without_file_operations(tmp_path: Path) -> None:
    store = Store.open(tmp_path / "state.db")
    try:
        target = profile()
        store.save_profile(target)
        store.begin_run("run-1", target.id)
        store.commit_verified(
            "run-1", [VerifiedEntry.matching("gone.txt", None, None)]
        )
        baseline = store.load_baseline(target.id)
        assert "gone.txt" in baseline.hashes
        assert baseline.hashes["gone.txt"] is None
    finally:
        store.close()
