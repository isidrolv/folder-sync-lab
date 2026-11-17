#![cfg(windows)]
use std::fs;
use sync_core::{preview::analyze_folders, RunControl};
static SERIAL: std::sync::Mutex<()> = std::sync::Mutex::new(());

#[test]
fn preview_reports_real_plan_and_volumes_without_modifying_folders() {
    let _serial = SERIAL.lock().unwrap();
    let dir = tempfile::tempdir().unwrap();
    let left = dir.path().join("origen");
    let right = dir.path().join("destino");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    fs::write(left.join("hola.txt"), b"abc").unwrap();
    let result = analyze_folders(&left, &right, &RunControl::default()).unwrap();
    assert_eq!(result.plan.transfer_bytes, 3);
    assert_eq!(result.plan.operations.len(), 1);
    assert!(result.left_volume.total_bytes > 0);
    assert_eq!(fs::read(left.join("hola.txt")).unwrap(), b"abc");
    assert_eq!(fs::read_dir(right).unwrap().count(), 0);
}
#[test]
fn preview_rejects_equal_paths_and_cancelled_analysis() {
    let _serial = SERIAL.lock().unwrap();
    let dir = tempfile::tempdir().unwrap();
    let left = dir.path().join("a");
    let right = dir.path().join("b");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    assert!(analyze_folders(&left, &left, &RunControl::default()).is_err());
    let control = RunControl::default();
    control.cancel();
    assert!(analyze_folders(&left, &right, &control).is_err());
}
