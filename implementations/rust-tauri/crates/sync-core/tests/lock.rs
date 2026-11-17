#![cfg(windows)]
use std::process::Command;
use sync_core::lock::acquire_lab_lock;

#[test]
fn child_probe() {
    match std::env::var("SYNC_LAB_LOCK_CHILD").ok().as_deref() {
        Some("blocked") => assert!(acquire_lab_lock().is_err()),
        Some("acquire") => assert!(acquire_lab_lock().is_ok()),
        Some("abandon") => {
            let guard = acquire_lab_lock().expect("child acquires lock");
            std::mem::forget(guard);
            std::process::exit(0);
        }
        _ => {}
    }
}
fn child(mode: &str) {
    let status = Command::new(std::env::current_exe().unwrap())
        .args(["--exact", "child_probe", "--nocapture"])
        .env("SYNC_LAB_LOCK_CHILD", mode)
        .status()
        .unwrap();
    assert!(status.success(), "child failed: {mode}");
}
#[test]
fn cross_process_exclusion_release_and_abandoned_state() {
    let guard = acquire_lab_lock().unwrap();
    assert!(!guard.was_abandoned());
    assert!(
        acquire_lab_lock().is_err(),
        "same-thread recursive acquisition must not start another operation"
    );
    child("blocked");
    drop(guard);
    child("acquire");
    // Keep a non-owning handle alive; Windows destroys a named mutex when the last handle closes.
    use std::os::windows::ffi::OsStrExt;
    let name: Vec<u16> = std::ffi::OsStr::new(r"Global\FolderSyncLab.Execution.v1")
        .encode_wide()
        .chain(Some(0))
        .collect();
    let observer = unsafe {
        windows_sys::Win32::System::Threading::CreateMutexW(std::ptr::null(), 0, name.as_ptr())
    };
    assert!(!observer.is_null());
    child("abandon");
    let guard = acquire_lab_lock().unwrap();
    assert!(guard.was_abandoned(), "crashed owner must trigger recovery");
    drop(guard);
    unsafe {
        windows_sys::Win32::Foundation::CloseHandle(observer);
    }
}
