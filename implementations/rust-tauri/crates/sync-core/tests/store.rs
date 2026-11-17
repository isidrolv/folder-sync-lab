use std::path::PathBuf;
use sync_core::{
    store::{Profile, Store, VerifiedEntry},
    SyncMode,
};

const A: &str = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
const B: &str = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";
fn profile() -> Profile {
    Profile::new(
        "profile-1".into(),
        PathBuf::from(r"C:\left"),
        PathBuf::from(r"D:\right"),
        "volume-a".into(),
        "volume-b".into(),
    )
}
#[test]
fn profile_roundtrip() {
    let dir = tempfile::tempdir().unwrap();
    let db = dir.path().join("state.db");
    let store = Store::open(&db).unwrap();
    let p = profile();
    store.save_profile(&p).unwrap();
    drop(store);
    let reopened = Store::open(&db).unwrap();
    assert_eq!(reopened.load_profile(&p.id).unwrap().unwrap(), p);
}
#[test]
fn new_profile_defaults_one_way() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(&dir.path().join("state.db")).unwrap();
    let p = profile();
    store.save_profile(&p).unwrap();
    assert_eq!(
        store.load_profile(&p.id).unwrap().unwrap().mode,
        SyncMode::OneWay
    );
}
#[test]
fn failed_entry_never_updates_baseline() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(&dir.path().join("state.db")).unwrap();
    let p = profile();
    store.save_profile(&p).unwrap();
    store.begin_run("run-1", &p.id).unwrap();
    assert!(VerifiedEntry::matching("x.txt", Some(A), Some(B)).is_err());
    assert!(store.load_baseline(&p.id).unwrap().hashes.is_empty());
}
#[test]
fn commit_verified_is_scoped_to_run_profile() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(&dir.path().join("state.db")).unwrap();
    let p = profile();
    store.save_profile(&p).unwrap();
    store.begin_run("run-1", &p.id).unwrap();
    let entry = VerifiedEntry::matching("x.txt", Some(A), Some(A)).unwrap();
    assert!(store
        .commit_verified("unknown-run", std::slice::from_ref(&entry))
        .is_err());
    store.commit_verified("run-1", &[entry]).unwrap();
    assert_eq!(
        store.load_baseline(&p.id).unwrap().hashes["x.txt"],
        Some(A.into())
    );
}
#[test]
fn schema_upgrade_preserves_profile() {
    let dir = tempfile::tempdir().unwrap();
    let db = dir.path().join("state.db");
    let p = profile();
    {
        let db = rusqlite::Connection::open(&db).unwrap();
        db.execute_batch("PRAGMA application_id = 1179864130; PRAGMA user_version = 1; CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);").unwrap();
        db.execute(
            "INSERT INTO profiles(id,data) VALUES(?1,?2)",
            rusqlite::params![p.id, serde_json::to_string(&p).unwrap()],
        )
        .unwrap();
    }
    let store = Store::open(&db).unwrap();
    assert_eq!(store.load_profile(&p.id).unwrap().unwrap(), p);
    assert!(store.load_baseline(&p.id).unwrap().hashes.is_empty());
}
#[test]
fn two_stores_do_not_share_mutable_database() {
    let dir = tempfile::tempdir().unwrap();
    let first = Store::open(&dir.path().join("first.db")).unwrap();
    let second = Store::open(&dir.path().join("second.db")).unwrap();
    first.save_profile(&profile()).unwrap();
    assert!(second.load_profile("profile-1").unwrap().is_none());
}
#[test]
fn transaction_failure_rolls_back_all_entries() {
    let dir = tempfile::tempdir().unwrap();
    let db = dir.path().join("state.db");
    let store = Store::open(&db).unwrap();
    let p = profile();
    store.save_profile(&p).unwrap();
    store.begin_run("run-1", &p.id).unwrap();
    let connection = rusqlite::Connection::open(&db).unwrap();
    connection.execute_batch("CREATE TRIGGER simulated_disk_failure BEFORE INSERT ON baseline WHEN NEW.relative_path='fail.txt' BEGIN SELECT RAISE(ABORT, 'injected failure'); END;").unwrap();
    let entries = [
        VerifiedEntry::matching("first.txt", Some(A), Some(A)).unwrap(),
        VerifiedEntry::matching("fail.txt", Some(B), Some(B)).unwrap(),
    ];
    assert!(store.commit_verified("run-1", &entries).is_err());
    assert!(store.load_baseline(&p.id).unwrap().hashes.is_empty());
}
#[test]
fn profile_change_invalidates_old_run_and_baseline() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(&dir.path().join("state.db")).unwrap();
    let mut p = profile();
    store.save_profile(&p).unwrap();
    store.begin_run("run-1", &p.id).unwrap();
    store
        .commit_verified(
            "run-1",
            &[VerifiedEntry::matching("x.txt", Some(A), Some(A)).unwrap()],
        )
        .unwrap();
    p.right_volume = "new-device".into();
    store.save_profile(&p).unwrap();
    assert!(store.load_baseline(&p.id).unwrap().hashes.is_empty());
    assert!(store
        .commit_verified(
            "run-1",
            &[VerifiedEntry::matching("x.txt", Some(A), Some(A)).unwrap()]
        )
        .is_err());
}
#[test]
fn future_or_foreign_schema_is_not_adopted() {
    let dir = tempfile::tempdir().unwrap();
    let db = dir.path().join("foreign.db");
    let other = rusqlite::Connection::open(&db).unwrap();
    other
        .execute_batch("CREATE TABLE user_data(value TEXT);")
        .unwrap();
    drop(other);
    assert!(Store::open(&db).is_err());
    let future = dir.path().join("future.db");
    let connection = rusqlite::Connection::open(&future).unwrap();
    connection
        .execute_batch("PRAGMA application_id = 1179864130; PRAGMA user_version = 999;")
        .unwrap();
    drop(connection);
    assert!(Store::open(&future).is_err());
}
#[test]
fn unverified_or_unsafe_entry_is_rejected() {
    for path in ["../escape", "C:/absolute", "NUL.txt", ".folder-sync-lab/x"] {
        assert!(VerifiedEntry::matching(path, Some(A), Some(A)).is_err());
    }
    assert!(VerifiedEntry::matching("x.txt", Some("not a hash"), Some("not a hash")).is_err());
}
#[test]
fn verified_absence_is_saved_without_file_operations() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(&dir.path().join("state.db")).unwrap();
    let p = profile();
    store.save_profile(&p).unwrap();
    store.begin_run("run-1", &p.id).unwrap();
    store
        .commit_verified(
            "run-1",
            &[VerifiedEntry::matching("gone.txt", None, None).unwrap()],
        )
        .unwrap();
    assert_eq!(
        store.load_baseline(&p.id).unwrap().hashes.get("gone.txt"),
        Some(&None)
    );
}
