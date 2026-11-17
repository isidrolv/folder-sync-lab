#![cfg(windows)]
use std::{fs, path::PathBuf};
use sync_core::{
    executor::execute,
    planner::plan,
    preview::analyze_folders,
    store::{Profile, Store},
    RunControl, SyncMode,
};

struct Fixture {
    left: PathBuf,
    right: PathBuf,
    store: Store,
    profile: Profile,
}
fn fixture() -> Fixture {
    let temp = tempfile::tempdir().unwrap();
    let left = temp.path().join("origen");
    let right = temp.path().join("destino");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    let volumes = sync_core::volume::volume_for_path(&left).unwrap();
    let profile = Profile::new(
        "p".into(),
        left.clone(),
        right.clone(),
        volumes.identity.clone(),
        "x".into(),
    );
    let store = Store::open(&temp.path().join("app.db")).unwrap();
    store.save_profile(&profile).unwrap();
    store.begin_run("run-1", "p").unwrap();
    Fixture {
        left,
        right,
        store,
        profile,
    }
}
fn run(
    fx: &Fixture,
) -> (
    sync_core::executor::RunSummary,
    Vec<sync_core::executor::ProgressEvent>,
) {
    let preview = analyze_folders(&fx.left, &fx.right, &RunControl::default()).unwrap();
    let mut events = Vec::new();
    let summary = execute(
        sync_core::executor::Execution {
            plan: &preview.plan,
            store: &fx.store,
            run_id: "run-1",
            profile_id: &fx.profile.id,
            left: &fx.left,
            right: &fx.right,
            control: &RunControl::default(),
        },
        |event| events.push(event),
    )
    .unwrap();
    (summary, events)
}
#[test]
fn copies_new_file_and_verifies_destination() {
    let fx = fixture();
    fs::write(fx.left.join("hola.txt"), b"abc").unwrap();
    let (summary, events) = run(&fx);
    assert_eq!(summary.completed.len(), 1);
    assert!(summary.failed.is_empty());
    assert_eq!(fs::read(fx.right.join("hola.txt")).unwrap(), b"abc");
    assert_eq!(summary.copied_bytes, 3);
    assert!(events.iter().any(|e| e.phase == "completed"));
}
#[test]
fn replace_keeps_previous_version() {
    let fx = fixture();
    fs::write(fx.left.join("doc.txt"), b"nuevo").unwrap();
    fs::write(fx.right.join("doc.txt"), b"anterior").unwrap();
    let (summary, _) = run(&fx);
    assert_eq!(summary.completed.len(), 1);
    assert_eq!(fs::read(fx.right.join("doc.txt")).unwrap(), b"nuevo");
    let versions = fx.right.join(".folder-sync-lab/versions/doc.txt");
    assert!(fs::read_dir(versions.parent().unwrap())
        .unwrap()
        .next()
        .is_some());
    let kept = fs::read_dir(versions.parent().unwrap())
        .unwrap()
        .next()
        .unwrap()
        .unwrap()
        .path();
    assert_eq!(fs::read(kept).unwrap(), b"anterior");
}
#[test]
fn destination_only_files_are_never_deleted() {
    let fx = fixture();
    fs::write(fx.left.join("a.txt"), b"a").unwrap();
    fs::write(fx.right.join("solo-destino.txt"), b"conservar").unwrap();
    let (summary, _) = run(&fx);
    assert_eq!(summary.copied_bytes, 1);
    assert_eq!(
        fs::read(fx.right.join("solo-destino.txt")).unwrap(),
        b"conservar"
    );
}
#[test]
fn changed_source_keeps_destination_untouched() {
    let fx = fixture();
    fs::write(fx.left.join("x.txt"), b"abc").unwrap();
    let preview = analyze_folders(&fx.left, &fx.right, &RunControl::default()).unwrap();
    fs::write(fx.left.join("x.txt"), b"cambiado").unwrap();
    let summary = execute(
        sync_core::executor::Execution {
            plan: &preview.plan,
            store: &fx.store,
            run_id: "run-1",
            profile_id: &fx.profile.id,
            left: &fx.left,
            right: &fx.right,
            control: &RunControl::default(),
        },
        |_| {},
    )
    .unwrap();
    assert_eq!(summary.failed.len(), 1);
    assert!(!fx.right.join("x.txt").exists());
}
#[test]
fn cancellation_keeps_already_published_files() {
    let fx = fixture();
    fs::write(fx.left.join("uno.txt"), b"1").unwrap();
    fs::write(fx.left.join("dos.txt"), b"2").unwrap();
    let preview = analyze_folders(&fx.left, &fx.right, &RunControl::default()).unwrap();
    let control = RunControl::default();
    execute(
        sync_core::executor::Execution {
            plan: &preview.plan,
            store: &fx.store,
            run_id: "run-1",
            profile_id: &fx.profile.id,
            left: &fx.left,
            right: &fx.right,
            control: &control,
        },
        |event| {
            if event.phase == "completed" {
                control.cancel();
            }
        },
    )
    .unwrap();
    assert!(control.checkpoint().is_err());
    assert!(fx.right.join("uno.txt").exists() || fx.right.join("dos.txt").exists());
}
#[test]
fn internal_folder_without_marker_blocks_execution() {
    let fx = fixture();
    fs::create_dir(fx.right.join(".folder-sync-lab")).unwrap();
    fs::write(fx.left.join("a.txt"), b"a").unwrap();
    let preview = analyze_folders(&fx.left, &fx.right, &RunControl::default()).unwrap();
    let result = execute(
        sync_core::executor::Execution {
            plan: &preview.plan,
            store: &fx.store,
            run_id: "run-1",
            profile_id: &fx.profile.id,
            left: &fx.left,
            right: &fx.right,
            control: &RunControl::default(),
        },
        |_| {},
    );
    assert!(result.is_err());
    assert!(!fx.right.join("a.txt").exists());
}
#[test]
fn second_run_reports_no_changes() {
    let fx = fixture();
    fs::write(fx.left.join("a.txt"), b"a").unwrap();
    run(&fx);
    let preview = analyze_folders(&fx.left, &fx.right, &RunControl::default()).unwrap();
    assert_eq!(preview.plan.transfer_bytes, 0);
    assert_eq!(preview.plan.operations.len(), 1);
    assert_eq!(
        preview.plan.operations[0].kind,
        sync_core::OperationKind::Unchanged
    );
}
#[test]
fn plan_with_issues_copies_nothing() {
    let fx = fixture();
    fs::write(fx.left.join("a.txt"), b"a").unwrap();
    let mut broken = plan(
        &sync_core::Snapshot::default(),
        &sync_core::Snapshot::default(),
        None,
        SyncMode::OneWay,
    );
    broken.issues.push(sync_core::Issue {
        relative_path: None,
        reason: "test".into(),
    });
    let result = execute(
        sync_core::executor::Execution {
            plan: &broken,
            store: &fx.store,
            run_id: "run-1",
            profile_id: &fx.profile.id,
            left: &fx.left,
            right: &fx.right,
            control: &RunControl::default(),
        },
        |_| {},
    );
    assert!(result.is_err());
    assert!(!fx.right.join("a.txt").exists());
}
