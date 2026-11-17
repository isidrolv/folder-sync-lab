#![cfg(windows)]
use std::fs;
use sync_core::{
    paths::validate_pair,
    prepared::PreparedSync,
    store::{Profile, Store},
    volume::volume_info,
    OperationKind, RunControl, SyncMode,
};

fn fixture() -> (tempfile::TempDir, Profile, Store) {
    let temp = tempfile::tempdir().unwrap();
    let left = temp.path().join("source");
    let right = temp.path().join("destination");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    let pair = validate_pair(&left, &right).unwrap();
    let profile = Profile::new(
        "test-profile".into(),
        left,
        right,
        volume_info(&pair.left).unwrap().identity,
        volume_info(&pair.right).unwrap().identity,
    );
    let store = Store::open(&temp.path().join("profiles.db")).unwrap();
    store.save_profile(&profile).unwrap();
    (temp, profile, store)
}
#[test]
fn prepared_plan_comes_from_real_snapshots_without_writing_either_root() {
    let (_temp, profile, store) = fixture();
    fs::write(profile.left_path.join("source.txt"), b"abc").unwrap();
    let prepared = PreparedSync::prepare(&store, &profile.id, &RunControl::default()).unwrap();
    assert_eq!(prepared.plan().transfer_bytes, 3);
    assert_eq!(prepared.plan().operations[0].kind, OperationKind::CopyNew);
    assert!(fs::read_dir(&profile.right_path).unwrap().next().is_none());
    assert_eq!(
        fs::read(profile.left_path.join("source.txt")).unwrap(),
        b"abc"
    );
    assert!(prepared.revalidate(&store, &RunControl::default()).is_ok());
}
#[test]
fn revalidate_rejects_source_changes_after_preview() {
    let (_temp, profile, store) = fixture();
    fs::write(profile.left_path.join("file.txt"), b"abc").unwrap();
    let prepared = PreparedSync::prepare(&store, &profile.id, &RunControl::default()).unwrap();
    fs::write(profile.left_path.join("file.txt"), b"xyz").unwrap();
    assert!(prepared.revalidate(&store, &RunControl::default()).is_err());
    assert!(fs::read_dir(&profile.right_path).unwrap().next().is_none());
}
#[test]
fn revalidate_rejects_destination_changes_after_preview() {
    let (_temp, profile, store) = fixture();
    fs::write(profile.left_path.join("file.txt"), b"abc").unwrap();
    let prepared = PreparedSync::prepare(&store, &profile.id, &RunControl::default()).unwrap();
    fs::write(profile.right_path.join("file.txt"), b"newer").unwrap();
    assert!(prepared.revalidate(&store, &RunControl::default()).is_err());
    assert_eq!(
        fs::read(profile.right_path.join("file.txt")).unwrap(),
        b"newer"
    );
}
#[test]
fn profile_changed_after_preview_is_rejected() {
    let (_temp, mut profile, store) = fixture();
    let prepared = PreparedSync::prepare(&store, &profile.id, &RunControl::default()).unwrap();
    profile.mode = SyncMode::TwoWay;
    store.save_profile(&profile).unwrap();
    assert!(prepared.revalidate(&store, &RunControl::default()).is_err());
}
#[test]
fn wrong_saved_volume_is_rejected() {
    let (_temp, mut profile, store) = fixture();
    profile.right_volume = "not-the-volume".into();
    store.save_profile(&profile).unwrap();
    assert!(PreparedSync::prepare(&store, &profile.id, &RunControl::default()).is_err());
}
#[test]
fn source_scan_incident_cannot_create_executable_preview() {
    use std::os::windows::fs::OpenOptionsExt;
    let (_temp, profile, store) = fixture();
    let path = profile.left_path.join("locked.txt");
    fs::write(&path, b"private").unwrap();
    let _exclusive = fs::OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(path)
        .unwrap();
    assert!(PreparedSync::prepare(&store, &profile.id, &RunControl::default()).is_err());
    assert!(fs::read_dir(&profile.right_path).unwrap().next().is_none());
}
#[test]
fn cancellation_prevents_preparation_and_revalidation() {
    let (_temp, profile, store) = fixture();
    let control = RunControl::default();
    control.cancel();
    assert!(PreparedSync::prepare(&store, &profile.id, &control).is_err());
    let prepared = PreparedSync::prepare(&store, &profile.id, &RunControl::default()).unwrap();
    assert!(prepared.revalidate(&store, &control).is_err());
}
#[test]
fn pending_recovery_blocks_a_new_preview_and_revalidation() {
    use sync_core::store::{JournalIntent, JournalStage};
    let (_temp, profile, store) = fixture();
    let prepared = PreparedSync::prepare(&store, &profile.id, &RunControl::default()).unwrap();
    store.begin_run("run-1", &profile.id).unwrap();
    store
        .record_intent(&JournalIntent {
            operation_id: "operation-1".into(),
            run_id: "run-1".into(),
            relative_path: "file.txt".into(),
            temporary_path: ".folder-sync-lab/tmp-1".into(),
            expected_sha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
                .into(),
            stage: JournalStage::Intent,
        })
        .unwrap();
    assert!(PreparedSync::prepare(&store, &profile.id, &RunControl::default()).is_err());
    assert!(prepared.revalidate(&store, &RunControl::default()).is_err());
}
#[test]
fn bidirectional_remains_blocked_before_history_support() {
    let (_temp, mut profile, store) = fixture();
    profile.mode = SyncMode::TwoWay;
    store.save_profile(&profile).unwrap();
    assert!(PreparedSync::prepare(&store, &profile.id, &RunControl::default()).is_err());
}
