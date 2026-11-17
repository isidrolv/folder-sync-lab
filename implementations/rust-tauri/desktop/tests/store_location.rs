//! The desktop layer must be able to create its database location on first run.
use std::path::PathBuf;

#[test]
fn store_opens_in_a_missing_application_directory() {
    let base = std::env::var("TEMP").unwrap_or_else(|_| ".".to_string());
    let root = PathBuf::from(base).join("folder-sync-lab-db-test");
    let _ = std::fs::remove_dir_all(&root);
    let path = root.join("FolderSyncLab").join("state.db");
    assert!(!path.parent().unwrap().exists());
    let store = folder_sync_lab_desktop::open_store_at(&path).unwrap();
    let profile = sync_core::store::Profile::new(
        "p".into(),
        PathBuf::from(r"C:\a"),
        PathBuf::from(r"D:\b"),
        "vol-a".into(),
        "vol-b".into(),
    );
    store.save_profile(&profile).unwrap();
    assert_eq!(store.load_profile("p").unwrap(), Some(profile));
    let _ = std::fs::remove_dir_all(&root);
}

#[test]
fn database_path_lives_in_the_local_application_data_folder() {
    let path = folder_sync_lab_desktop::database_path();
    assert!(path.ends_with("FolderSyncLab/state.db"), "{path:?}");
}
