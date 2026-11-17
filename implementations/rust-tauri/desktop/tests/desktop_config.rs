//! The frontend relies on the global Tauri bridge. Without it the script
//! cannot load and every button stays dead, so the setting is pinned here.
use std::{fs, path::PathBuf};

fn desktop_root() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
}

#[test]
fn global_tauri_bridge_is_enabled() {
    let config =
        fs::read_to_string(desktop_root().join("tauri.conf.json")).expect("tauri config exists");
    let value: serde_json::Value = serde_json::from_str(&config).expect("config is valid JSON");
    assert_eq!(
        value["app"]["withGlobalTauri"],
        serde_json::Value::Bool(true),
        "the frontend uses window.__TAURI__; the bridge must be enabled"
    );
}

#[test]
fn frontend_dist_is_declared_and_present() {
    let config =
        fs::read_to_string(desktop_root().join("tauri.conf.json")).expect("tauri config exists");
    let value: serde_json::Value = serde_json::from_str(&config).expect("config is valid JSON");
    let dist = value["build"]["frontendDist"]
        .as_str()
        .expect("frontendDist is set");
    let resolved = desktop_root().join(dist);
    assert!(resolved.exists(), "frontendDist {dist} does not exist");
    assert!(
        resolved.join("index.html").exists(),
        "index.html is missing from {dist}"
    );
}

#[test]
fn dialog_permission_is_granted_for_folder_selection() {
    let capability = fs::read_to_string(desktop_root().join("capabilities/default.json"))
        .expect("capability file exists");
    assert!(
        capability.contains("dialog:allow-open"),
        "the folder picker needs dialog:allow-open"
    );
}
