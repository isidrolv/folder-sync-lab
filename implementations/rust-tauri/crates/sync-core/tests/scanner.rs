#![cfg(windows)]
use std::{
    fs::{self, OpenOptions},
    os::windows::fs::OpenOptionsExt,
};
use sync_core::{paths::validate_pair, scanner::scan, volume::volume_info, RunControl, SyncError};
use tempfile::TempDir;

fn folders() -> (TempDir, std::path::PathBuf, std::path::PathBuf) {
    let temp = tempfile::tempdir().unwrap();
    let left = temp.path().join("left");
    let right = temp.path().join("right");
    fs::create_dir(&left).unwrap();
    fs::create_dir(&right).unwrap();
    (temp, left, right)
}
#[test]
fn reject_same_or_nested_root() {
    let (_t, left, right) = folders();
    fs::create_dir(left.join("child")).unwrap();
    assert!(validate_pair(&left, &left).is_err());
    assert!(validate_pair(&left, &left.join("child")).is_err());
    assert!(validate_pair(&left.join("child"), &left).is_err());
    assert!(validate_pair(&left, &right).is_ok());
    assert!(validate_pair(&left.join("missing"), &right).is_err());
}
#[test]
fn reject_junction_alias() {
    let (temp, left, right) = folders();
    let alias = temp.path().join("alias");
    let status = std::process::Command::new("cmd.exe")
        .args(["/D", "/C", "mklink", "/J"])
        .arg(&alias)
        .arg(&left)
        .output()
        .unwrap();
    assert!(
        status.status.success(),
        "{}",
        String::from_utf8_lossy(&status.stderr)
    );
    assert!(validate_pair(&alias, &right).is_err());
    assert!(validate_pair(&left, &alias).is_err());
}
#[test]
fn volume_identity_change_blocks() {
    let (_t, left, right) = folders();
    let pair = validate_pair(&left, &right).unwrap();
    let info = volume_info(&pair.left).unwrap();
    assert!(!info.identity.is_empty());
    assert!(info.total_bytes > 0);
    assert_eq!(info.total_bytes, info.free_bytes + info.used_bytes);
    assert!(pair.left.verify_identity(&info.identity).is_ok());
    assert!(pair.left.verify_identity("different-volume").is_err());
}
#[test]
fn includes_empty_unicode_hidden() {
    let (_t, left, right) = folders();
    fs::create_dir(left.join("vacía_日本語")).unwrap();
    fs::write(left.join("café.txt"), b"abc").unwrap();
    fs::write(left.join("hidden.txt"), b"").unwrap();
    let wide: Vec<u16> = left
        .join("hidden.txt")
        .as_os_str()
        .encode_wide()
        .chain(Some(0))
        .collect();
    unsafe {
        assert_ne!(
            windows_sys::Win32::Storage::FileSystem::SetFileAttributesW(wide.as_ptr(), 2),
            0
        );
    }
    let pair = validate_pair(&left, &right).unwrap();
    let result = scan(&pair.left, &RunControl::default()).unwrap();
    assert!(result.issues.is_empty(), "{:?}", result.issues);
    assert_eq!(result.entries.len(), 3);
    let file = result
        .entries
        .iter()
        .find(|e| e.relative_path == "café.txt")
        .unwrap();
    assert_eq!(file.size_bytes, 3);
    assert_eq!(
        file.sha256.as_deref(),
        Some("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
    );
    assert!(result
        .entries
        .iter()
        .any(|e| e.relative_path == "vacía_日本語"));
    assert!(result
        .entries
        .iter()
        .any(|e| e.relative_path == "hidden.txt" && e.size_bytes == 0));
}
use std::os::windows::ffi::OsStrExt;
#[test]
fn inaccessible_is_issue() {
    let (_t, left, right) = folders();
    fs::write(left.join("locked.txt"), b"abc").unwrap();
    let _lock = OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(left.join("locked.txt"))
        .unwrap();
    let pair = validate_pair(&left, &right).unwrap();
    let result = scan(&pair.left, &RunControl::default()).unwrap();
    assert!(result
        .entries
        .iter()
        .all(|e| e.relative_path != "locked.txt"));
    assert!(result
        .issues
        .iter()
        .any(|e| e.relative_path.as_deref() == Some("locked.txt")));
}
#[test]
fn hash_detects_equal_metadata_change() {
    let (_t, left, right) = folders();
    let path = left.join("same.txt");
    let time = fs::FileTimes::new()
        .set_modified(std::time::UNIX_EPOCH + std::time::Duration::from_secs(1_600_000_000));
    fs::write(&path, b"abc").unwrap();
    fs::File::options()
        .write(true)
        .open(&path)
        .unwrap()
        .set_times(time)
        .unwrap();
    let pair = validate_pair(&left, &right).unwrap();
    let before = scan(&pair.left, &RunControl::default()).unwrap();
    fs::write(&path, b"xyz").unwrap();
    fs::File::options()
        .write(true)
        .open(&path)
        .unwrap()
        .set_times(time)
        .unwrap();
    let after = scan(&pair.left, &RunControl::default()).unwrap();
    assert_eq!(
        before.entries[0].modified_time,
        after.entries[0].modified_time
    );
    assert_eq!(before.entries[0].size_bytes, after.entries[0].size_bytes);
    assert_ne!(before.entries[0].sha256, after.entries[0].sha256);
}
#[test]
fn internal_name_collision_is_reported_without_writes() {
    let (_t, left, right) = folders();
    fs::create_dir(left.join(".folder-sync-lab")).unwrap();
    fs::write(left.join(".folder-sync-lab/user.txt"), b"keep").unwrap();
    let pair = validate_pair(&left, &right).unwrap();
    let snapshot = scan(&pair.left, &RunControl::default()).unwrap();
    assert!(!snapshot.issues.is_empty());
    assert!(snapshot
        .entries
        .iter()
        .all(|e| !e.relative_path.contains("user.txt")));
    assert_eq!(
        fs::read(left.join(".folder-sync-lab/user.txt")).unwrap(),
        b"keep"
    );
    assert_eq!(fs::read_dir(&right).unwrap().count(), 0);
}
#[test]
fn nested_junction_is_not_followed() {
    let (temp, left, right) = folders();
    let outside = temp.path().join("outside");
    fs::create_dir(&outside).unwrap();
    fs::write(outside.join("private.txt"), b"do not follow").unwrap();
    let output = std::process::Command::new("cmd.exe")
        .args(["/D", "/C", "mklink", "/J"])
        .arg(left.join("jump"))
        .arg(&outside)
        .output()
        .unwrap();
    assert!(output.status.success());
    let pair = validate_pair(&left, &right).unwrap();
    let snapshot = scan(&pair.left, &RunControl::default()).unwrap();
    assert!(snapshot.entries.is_empty());
    assert!(snapshot
        .issues
        .iter()
        .any(|i| i.relative_path.as_deref() == Some("jump")));
}
#[test]
fn internal_name_below_root_is_user_data() {
    let (_t, left, right) = folders();
    fs::create_dir_all(left.join("project/.folder-sync-lab")).unwrap();
    fs::write(left.join("project/.folder-sync-lab/user.txt"), b"abc").unwrap();
    let pair = validate_pair(&left, &right).unwrap();
    let snapshot = scan(&pair.left, &RunControl::default()).unwrap();
    assert!(snapshot.issues.is_empty(), "{:?}", snapshot.issues);
    assert!(snapshot
        .entries
        .iter()
        .any(|e| e.relative_path == "project/.folder-sync-lab/user.txt"));
    let plan = sync_core::plan(
        &snapshot,
        &sync_core::Snapshot::default(),
        None,
        sync_core::SyncMode::OneWay,
    );
    assert!(plan.issues.is_empty());
    assert!(plan
        .operations
        .iter()
        .any(|e| e.relative_path == "project/.folder-sync-lab/user.txt"));
}
#[test]
fn modified_time_preserves_ntfs_fraction() {
    let (_t, left, right) = folders();
    let path = left.join("fraction.txt");
    fs::write(&path, b"abc").unwrap();
    let time = fs::FileTimes::new()
        .set_modified(std::time::UNIX_EPOCH + std::time::Duration::new(1_600_000_000, 750_000_000));
    fs::File::options()
        .write(true)
        .open(&path)
        .unwrap()
        .set_times(time)
        .unwrap();
    let pair = validate_pair(&left, &right).unwrap();
    let snapshot = scan(&pair.left, &RunControl::default()).unwrap();
    assert_eq!(snapshot.entries[0].modified_time, 1_600_000_000);
    assert_eq!(snapshot.entries[0].modified_time_subsec_nanos, 750_000_000);
}
#[test]
fn cancelled_scan_stops_without_writes() {
    let (_t, left, right) = folders();
    let pair = validate_pair(&left, &right).unwrap();
    let control = RunControl::default();
    control.cancel();
    assert!(matches!(
        scan(&pair.left, &control),
        Err(SyncError::Cancelled)
    ));
    assert_eq!(fs::read_dir(left).unwrap().count(), 0);
    assert_eq!(fs::read_dir(right).unwrap().count(), 0);
}
