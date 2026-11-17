//! End-to-end check of the desktop flow with a real replacement.
#![cfg(windows)]
use std::fs;
use sync_core::{
    executor::{execute, Execution, ItemStatus},
    preview::analyze_folders,
    store::{Profile, Store},
    RunControl,
};

#[test]
fn replacement_keeps_the_previous_version_and_verifies_the_new_content() {
    let temp = tempfile::tempdir().unwrap();
    let left = temp.path().join("origen");
    let right = temp.path().join("destino");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    fs::write(left.join("doc.txt"), b"version nueva").unwrap();
    fs::write(right.join("doc.txt"), b"version anterior").unwrap();

    let preview = analyze_folders(&left, &right, &RunControl::default()).unwrap();
    assert_eq!(preview.plan.operations.len(), 1);

    let store = Store::open(&temp.path().join("state.db")).unwrap();
    let profile = Profile::new(
        "desktop".into(),
        left.clone(),
        right.clone(),
        sync_core::volume::volume_for_path(&left).unwrap().identity,
        sync_core::volume::volume_for_path(&right).unwrap().identity,
    );
    store.save_profile(&profile).unwrap();
    store.begin_run("run-desktop", "desktop").unwrap();

    let summary = execute(
        Execution {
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
    assert_eq!(summary.completed[0].status, ItemStatus::Completed);
    assert_eq!(fs::read(right.join("doc.txt")).unwrap(), b"version nueva");

    let versions = right.join(".folder-sync-lab/versions");
    assert!(versions.is_dir(), "the versions area must exist");
    let kept = fs::read_dir(&versions)
        .unwrap()
        .next()
        .unwrap()
        .unwrap()
        .path();
    assert_eq!(fs::read(kept).unwrap(), b"version anterior");
}

#[test]
fn running_twice_copies_nothing_the_second_time() {
    let temp = tempfile::tempdir().unwrap();
    let left = temp.path().join("origen");
    let right = temp.path().join("destino");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    fs::write(left.join("a.txt"), b"contenido").unwrap();

    let store = Store::open(&temp.path().join("state.db")).unwrap();
    let profile = Profile::new(
        "desktop".into(),
        left.clone(),
        right.clone(),
        sync_core::volume::volume_for_path(&left).unwrap().identity,
        sync_core::volume::volume_for_path(&right).unwrap().identity,
    );
    store.save_profile(&profile).unwrap();

    for run in ["run-1", "run-2"] {
        store.begin_run(run, "desktop").unwrap();
        let preview = analyze_folders(&left, &right, &RunControl::default()).unwrap();
        let summary = execute(
            Execution {
                plan: &preview.plan,
                store: &store,
                run_id: run,
                profile_id: "desktop",
                left: &left,
                right: &right,
                control: &RunControl::default(),
            },
            |_| {},
        )
        .unwrap();
        if run == "run-1" {
            assert_eq!(summary.completed.len(), 1);
        } else {
            assert_eq!(
                summary.completed.len(),
                0,
                "nothing changed the second time"
            );
            assert_eq!(summary.copied_bytes, 0);
        }
    }
}
