#![cfg(windows)]
use std::path::PathBuf;
use sync_core::store::{JournalIntent, JournalStage, Profile, Store};
const HASH: &str = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
fn fixture() -> (tempfile::TempDir, Store, Profile) {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(&dir.path().join("app.db")).unwrap();
    let p = Profile::new(
        "p".into(),
        PathBuf::from(r"C:\a"),
        PathBuf::from(r"D:\b"),
        "vol-a".into(),
        "vol-b".into(),
    );
    store.save_profile(&p).unwrap();
    store.begin_run("run", "p").unwrap();
    (dir, store, p)
}
fn intent() -> JournalIntent {
    JournalIntent {
        operation_id: "op-1".into(),
        run_id: "run".into(),
        relative_path: "data/file.txt".into(),
        temporary_path: ".folder-sync-lab/tmp-1".into(),
        expected_sha256: HASH.into(),
        stage: JournalStage::Intent,
    }
}
#[test]
fn migration_from_schema_v2_retains_profile_and_existing_run() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("v2.db");
    let profile = Profile::new(
        "p".into(),
        PathBuf::from(r"C:\a"),
        PathBuf::from(r"D:\b"),
        "vol-a".into(),
        "vol-b".into(),
    );
    let db = rusqlite::Connection::open(&path).unwrap();
    db.execute_batch("PRAGMA application_id=1179864130; PRAGMA user_version=2; CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL,data TEXT NOT NULL); CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id)); CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id,relative_path));").unwrap();
    db.execute(
        "INSERT INTO profiles VALUES(?1,?2)",
        rusqlite::params![profile.id, serde_json::to_string(&profile).unwrap()],
    )
    .unwrap();
    db.execute("INSERT INTO runs VALUES('run','p')", [])
        .unwrap();
    drop(db);
    let store = Store::open(&path).unwrap();
    assert_eq!(store.load_profile("p").unwrap(), Some(profile));
    store.record_intent(&intent()).unwrap();
    assert_eq!(store.pending_intents("p").unwrap(), vec![intent()]);
}
#[test]
fn intent_survives_restart_before_any_write() {
    let (dir, store, _) = fixture();
    store.record_intent(&intent()).unwrap();
    drop(store);
    let reopened = Store::open(&dir.path().join("app.db")).unwrap();
    assert_eq!(reopened.pending_intents("p").unwrap(), vec![intent()]);
}
#[test]
fn stage_transitions_are_ordered_and_durable() {
    let (dir, store, _) = fixture();
    store.record_intent(&intent()).unwrap();
    assert!(store
        .advance_intent("op-1", JournalStage::Intent, JournalStage::Published)
        .is_err());
    store
        .advance_intent(
            "op-1",
            JournalStage::Intent,
            JournalStage::TemporaryVerified,
        )
        .unwrap();
    assert!(store
        .advance_intent(
            "op-1",
            JournalStage::Intent,
            JournalStage::TemporaryVerified
        )
        .is_err());
    drop(store);
    let store = Store::open(&dir.path().join("app.db")).unwrap();
    assert_eq!(
        store.pending_intents("p").unwrap()[0].stage,
        JournalStage::TemporaryVerified
    );
    store
        .advance_intent(
            "op-1",
            JournalStage::TemporaryVerified,
            JournalStage::Published,
        )
        .unwrap();
    assert!(store
        .advance_intent("op-1", JournalStage::Published, JournalStage::Finalized)
        .is_err());
    assert_eq!(
        store.pending_intents("p").unwrap()[0].stage,
        JournalStage::Published
    );
    let wrong = sync_core::store::VerifiedEntry::matching("data/other.txt", Some(HASH), Some(HASH))
        .unwrap();
    assert!(store.finalize_intent("op-1", &wrong).is_err());
    assert_eq!(
        store.pending_intents("p").unwrap()[0].stage,
        JournalStage::Published
    );
    let verified =
        sync_core::store::VerifiedEntry::matching("data/file.txt", Some(HASH), Some(HASH)).unwrap();
    store.finalize_intent("op-1", &verified).unwrap();
    assert!(store.pending_intents("p").unwrap().is_empty());
    assert_eq!(
        store.load_baseline("p").unwrap().hashes["data/file.txt"],
        Some(HASH.into())
    );
}
#[test]
fn profile_cannot_change_while_recovery_is_pending() {
    let (_dir, store, mut p) = fixture();
    store.record_intent(&intent()).unwrap();
    p.right_volume = "other".into();
    assert!(store.save_profile(&p).is_err());
    assert_eq!(
        store.load_profile("p").unwrap().unwrap().right_volume,
        "vol-b"
    );
    assert_eq!(store.pending_intents("p").unwrap(), vec![intent()]);
}
#[test]
fn only_one_pending_intent_per_profile_prevents_overlap() {
    let (_dir, store, _) = fixture();
    store.record_intent(&intent()).unwrap();
    assert!(store.begin_run("run-2", "p").is_err());
    let mut second = intent();
    second.operation_id = "op-2".into();
    assert!(store.record_intent(&second).is_err());
    assert_eq!(store.pending_intents("p").unwrap(), vec![intent()]);
}
#[test]
fn pending_and_stale_runs_cannot_change_baseline() {
    use sync_core::store::VerifiedEntry;
    let (_dir, store, _) = fixture();
    let v = VerifiedEntry::matching("data/file.txt", Some(HASH), Some(HASH)).unwrap();
    store.record_intent(&intent()).unwrap();
    assert!(store
        .commit_verified("run", std::slice::from_ref(&v))
        .is_err());
    assert!(store.load_baseline("p").unwrap().hashes.is_empty());
}
#[test]
fn stale_run_cannot_change_baseline_even_without_pending_journal() {
    use sync_core::store::VerifiedEntry;
    let (_dir, store, _) = fixture();
    store.begin_run("newer", "p").unwrap();
    let v = VerifiedEntry::matching("data/file.txt", Some(HASH), Some(HASH)).unwrap();
    assert!(store
        .commit_verified("run", std::slice::from_ref(&v))
        .is_err());
    assert!(store.load_baseline("p").unwrap().hashes.is_empty());
}
#[test]
fn stale_run_cannot_start_journal_operation() {
    let (_dir, store, _) = fixture();
    store.begin_run("newer", "p").unwrap();
    assert!(store.record_intent(&intent()).is_err());
    assert!(store.pending_intents("p").unwrap().is_empty());
}
#[test]
fn failed_finalization_keeps_pending_record_and_old_baseline() {
    use sync_core::store::VerifiedEntry;
    let (dir, store, _) = fixture();
    store.record_intent(&intent()).unwrap();
    store
        .advance_intent(
            "op-1",
            JournalStage::Intent,
            JournalStage::TemporaryVerified,
        )
        .unwrap();
    store
        .advance_intent(
            "op-1",
            JournalStage::TemporaryVerified,
            JournalStage::Published,
        )
        .unwrap();
    let db = rusqlite::Connection::open(dir.path().join("app.db")).unwrap();
    db.execute_batch("CREATE TRIGGER fail_baseline BEFORE INSERT ON baseline BEGIN SELECT RAISE(ABORT, 'injected'); END;").unwrap();
    let verified = VerifiedEntry::matching("data/file.txt", Some(HASH), Some(HASH)).unwrap();
    assert!(store.finalize_intent("op-1", &verified).is_err());
    assert!(store.load_baseline("p").unwrap().hashes.is_empty());
    assert_eq!(
        store.pending_intents("p").unwrap()[0].stage,
        JournalStage::Published
    );
}
#[test]
fn invalid_or_duplicate_intents_are_rejected() {
    let (_dir, store, _) = fixture();
    let mut invalid = intent();
    invalid.relative_path = "../outside".into();
    assert!(store.record_intent(&invalid).is_err());
    let mut invalid = intent();
    invalid.temporary_path = ".folder-sync-lab/nested/tmp-1".into();
    assert!(store.record_intent(&invalid).is_err());
    let mut invalid = intent();
    invalid.temporary_path = "other/.temp-123".into();
    assert!(store.record_intent(&invalid).is_err());
    let mut invalid = intent();
    invalid.temporary_path = ".folder-sync-lab/".into();
    assert!(store.record_intent(&invalid).is_err());
    let mut invalid = intent();
    invalid.expected_sha256 = "invalid".into();
    assert!(store.record_intent(&invalid).is_err());
    let mut invalid = intent();
    invalid.stage = JournalStage::Published;
    assert!(store.record_intent(&invalid).is_err());
    store.record_intent(&intent()).unwrap();
    assert!(store.record_intent(&intent()).is_err());
    assert_eq!(store.pending_intents("p").unwrap(), vec![intent()]);
}
