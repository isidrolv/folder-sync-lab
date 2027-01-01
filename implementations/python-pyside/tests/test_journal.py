from __future__ import annotations

import json
import sqlite3
from pathlib import Path

import pytest

from folder_sync.core.errors import ChangedError, DatabaseError
from folder_sync.core.journal import JournalIntent, JournalStage
from folder_sync.core.store import (
    APPLICATION_ID,
    Profile,
    Store,
    VerifiedEntry,
)

HASH = "a" * 64
TEMP_ID = "0123456789abcdef0123456789abcdef"


def profile() -> Profile:
    return Profile(
        id="p",
        left_path=Path(r"C:\a"),
        right_path=Path(r"D:\b"),
        left_volume="vol-a",
        right_volume="vol-b",
    )


def intent() -> JournalIntent:
    return JournalIntent(
        operation_id="op-1",
        run_id="run",
        relative_path="data/file.txt",
        temporary_path=f"data/.folder-sync-lab.tmp-{TEMP_ID}",
        expected_sha256=HASH,
        stage=JournalStage.INTENT,
    )


def fixture(tmp_path: Path) -> tuple[Path, Store, Profile]:
    db = tmp_path / "app.db"
    store = Store.open(db)
    target = profile()
    store.save_profile(target)
    store.begin_run("run", target.id)
    return db, store, target


def test_migration_from_schema_v2_retains_profile_and_existing_run(
    tmp_path: Path,
) -> None:
    path = tmp_path / "v2.db"
    target = profile()
    connection = sqlite3.connect(path)
    connection.executescript(
        f"PRAGMA application_id={APPLICATION_ID};"
        "PRAGMA user_version=2;"
        "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL,data TEXT NOT NULL);"
        "CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id));"
        "CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id,relative_path));"
    )
    connection.execute(
        "INSERT INTO profiles VALUES(?,?)",
        (target.id, json.dumps(target.to_dict())),
    )
    connection.execute("INSERT INTO runs VALUES('run','p')")
    connection.commit()
    connection.close()
    store = Store.open(path)
    try:
        assert store.load_profile("p") == target
        store.record_intent(intent())
        assert store.pending_intents("p") == [intent()]
    finally:
        store.close()


def test_intent_survives_restart_before_any_write(tmp_path: Path) -> None:
    db, store, _ = fixture(tmp_path)
    store.record_intent(intent())
    store.close()
    reopened = Store.open(db)
    try:
        assert reopened.pending_intents("p") == [intent()]
    finally:
        reopened.close()


def test_stage_transitions_are_ordered_and_durable(tmp_path: Path) -> None:
    db, store, _ = fixture(tmp_path)
    try:
        store.record_intent(intent())
        with pytest.raises(ChangedError):
            store.advance_intent(
                "op-1", JournalStage.INTENT, JournalStage.PUBLISHED
            )
        store.advance_intent(
            "op-1", JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED
        )
        with pytest.raises(ChangedError):
            store.advance_intent(
                "op-1", JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED
            )
        store.close()
        store = Store.open(db)
        assert (
            store.pending_intents("p")[0].stage
            == JournalStage.TEMPORARY_VERIFIED
        )
        store.advance_intent(
            "op-1",
            JournalStage.TEMPORARY_VERIFIED,
            JournalStage.PUBLISHED,
        )
        with pytest.raises(ChangedError):
            store.advance_intent(
                "op-1", JournalStage.PUBLISHED, JournalStage.FINALIZED
            )
        assert store.pending_intents("p")[0].stage == JournalStage.PUBLISHED
        wrong = VerifiedEntry.matching("data/other.txt", HASH, HASH)
        with pytest.raises(ChangedError):
            store.finalize_intent("op-1", wrong)
        assert store.pending_intents("p")[0].stage == JournalStage.PUBLISHED
        verified = VerifiedEntry.matching("data/file.txt", HASH, HASH)
        store.finalize_intent("op-1", verified)
        assert store.pending_intents("p") == []
        assert store.load_baseline("p").hashes["data/file.txt"] == HASH
    finally:
        store.close()


def test_profile_cannot_change_while_recovery_is_pending(tmp_path: Path) -> None:
    _, store, target = fixture(tmp_path)
    try:
        store.record_intent(intent())
        target.right_volume = "other"
        with pytest.raises(ChangedError):
            store.save_profile(target)
        loaded = store.load_profile("p")
        assert loaded is not None and loaded.right_volume == "vol-b"
        assert store.pending_intents("p") == [intent()]
    finally:
        store.close()


def test_only_one_pending_intent_per_profile_prevents_overlap(
    tmp_path: Path,
) -> None:
    _, store, _ = fixture(tmp_path)
    try:
        store.record_intent(intent())
        with pytest.raises(ChangedError):
            store.begin_run("run-2", "p")
        second = intent()
        second.operation_id = "op-2"
        with pytest.raises(ChangedError):
            store.record_intent(second)
        assert store.pending_intents("p") == [intent()]
    finally:
        store.close()


def test_pending_and_stale_runs_cannot_change_baseline(tmp_path: Path) -> None:
    _, store, _ = fixture(tmp_path)
    try:
        verified = VerifiedEntry.matching("data/file.txt", HASH, HASH)
        store.record_intent(intent())
        with pytest.raises(ChangedError):
            store.commit_verified("run", [verified])
        assert store.load_baseline("p").hashes == {}
    finally:
        store.close()


def test_stale_run_cannot_change_baseline_even_without_pending_journal(
    tmp_path: Path,
) -> None:
    _, store, _ = fixture(tmp_path)
    try:
        store.begin_run("newer", "p")
        verified = VerifiedEntry.matching("data/file.txt", HASH, HASH)
        with pytest.raises(ChangedError):
            store.commit_verified("run", [verified])
        assert store.load_baseline("p").hashes == {}
    finally:
        store.close()


def test_stale_run_cannot_start_journal_operation(tmp_path: Path) -> None:
    _, store, _ = fixture(tmp_path)
    try:
        store.begin_run("newer", "p")
        with pytest.raises(ChangedError):
            store.record_intent(intent())
        assert store.pending_intents("p") == []
    finally:
        store.close()


def test_failed_finalization_keeps_pending_record_and_old_baseline(
    tmp_path: Path,
) -> None:
    db, store, _ = fixture(tmp_path)
    try:
        store.record_intent(intent())
        store.advance_intent(
            "op-1", JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED
        )
        store.advance_intent(
            "op-1",
            JournalStage.TEMPORARY_VERIFIED,
            JournalStage.PUBLISHED,
        )
        other = sqlite3.connect(db, timeout=5.0)
        other.execute(
            "CREATE TRIGGER fail_baseline BEFORE INSERT ON baseline "
            "BEGIN SELECT RAISE(ABORT, 'injected'); END"
        )
        other.commit()
        other.close()
        verified = VerifiedEntry.matching("data/file.txt", HASH, HASH)
        with pytest.raises(DatabaseError):
            store.finalize_intent("op-1", verified)
        assert store.load_baseline("p").hashes == {}
        assert store.pending_intents("p")[0].stage == JournalStage.PUBLISHED
    finally:
        store.close()


def test_invalid_or_duplicate_intents_are_rejected(tmp_path: Path) -> None:
    _, store, _ = fixture(tmp_path)
    try:
        invalid = intent()
        invalid.relative_path = "../outside"
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        invalid = intent()
        invalid.temporary_path = ".folder-sync-lab/nested/tmp-1"
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        invalid = intent()
        invalid.temporary_path = "other/.temp-123"
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        invalid = intent()
        invalid.temporary_path = ".folder-sync-lab/"
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        invalid = intent()
        invalid.expected_sha256 = "invalid"
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        invalid = intent()
        invalid.stage = JournalStage.PUBLISHED
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        invalid = intent()
        invalid.temporary_path = f".folder-sync-lab.tmp-{TEMP_ID}"
        with pytest.raises(ChangedError):
            store.record_intent(invalid)
        store.record_intent(intent())
        with pytest.raises(ChangedError):
            store.record_intent(intent())
        assert store.pending_intents("p") == [intent()]
    finally:
        store.close()


def test_abort_intent_only_removes_unpublished_intents(tmp_path: Path) -> None:
    _, store, _ = fixture(tmp_path)
    try:
        store.record_intent(intent())
        store.advance_intent(
            "op-1", JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED
        )
        store.abort_intent("op-1")
        assert store.pending_intents("p") == []
        store.record_intent(intent())
        store.advance_intent(
            "op-1", JournalStage.INTENT, JournalStage.TEMPORARY_VERIFIED
        )
        store.advance_intent(
            "op-1",
            JournalStage.TEMPORARY_VERIFIED,
            JournalStage.PUBLISHED,
        )
        with pytest.raises(ChangedError):
            store.abort_intent("op-1")
        pending = store.pending_intents("p")
        assert len(pending) == 1
        assert pending[0].stage == JournalStage.PUBLISHED
    finally:
        store.close()
