#![cfg(windows)]
use std::fs;
use sync_core::{
    executor::{execute, ItemStatus},
    preview::analyze_folders,
    store::{Profile, Store},
    RunControl,
};

/// The desktop layer must never let an analysis write to the selected folders.
#[test]
fn analysis_then_sync_copies_only_new_and_changed_files() {
    let temp = tempfile::tempdir().unwrap();
    let left = temp.path().join("origen");
    let right = temp.path().join("destino");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    fs::write(left.join("nuevo.txt"), b"contenido").unwrap();
    fs::write(left.join("igual.txt"), b"igual").unwrap();
    fs::write(right.join("igual.txt"), b"igual").unwrap();
    fs::write(right.join("solo-destino.txt"), b"conservar").unwrap();

    let preview = analyze_folders(&left, &right, &RunControl::default()).unwrap();
    assert_eq!(
        preview.plan.transfer_bytes, 9,
        "only the new file is transferred"
    );

    let store = Store::open(&temp.path().join("state.db")).unwrap();
    let left_volume = sync_core::volume::volume_for_path(&left).unwrap();
    let right_volume = sync_core::volume::volume_for_path(&right).unwrap();
    let profile = Profile::new(
        "desktop".into(),
        left.clone(),
        right.clone(),
        left_volume.identity,
        right_volume.identity,
    );
    store.save_profile(&profile).unwrap();
    store.begin_run("run-desktop", "desktop").unwrap();

    let summary = execute(
        sync_core::executor::Execution {
            plan: &preview.plan,
            store: &store,
            run_id: "run-desktop",
            profile_id: "desktop",
            left: &left,
            right: &right,
            control: &RunControl::default(),
        },
        |_| {},
    )
    .unwrap();

    assert_eq!(summary.completed.len(), 1);
    assert!(summary.failed.is_empty());
    assert_eq!(summary.completed[0].status, ItemStatus::Completed);
    assert_eq!(fs::read(right.join("nuevo.txt")).unwrap(), b"contenido");
    assert_eq!(
        fs::read(right.join("solo-destino.txt")).unwrap(),
        b"conservar"
    );
    assert!(
        !right.join("igual.txt").exists() || fs::read(right.join("igual.txt")).unwrap() == b"igual"
    );
}
