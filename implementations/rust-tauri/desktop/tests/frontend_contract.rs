//! The desktop frontend and the Rust command layer must agree on command names.
//! A typo in either side silently breaks the dashboard, so the contract is tested.
use std::{fs, path::PathBuf};

fn desktop_root() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
}

#[test]
fn every_invoked_command_is_registered() {
    let root = desktop_root();
    let script = fs::read_to_string(root.join("../dist/app.js")).expect("frontend script exists");
    let commands: Vec<&str> = script
        .match_indices("invoke(\"")
        .map(|(index, _)| {
            let rest = &script[index + 8..];
            let end = rest.find('"').expect("closing quote");
            &rest[..end]
        })
        .collect();
    assert!(!commands.is_empty(), "frontend invokes no command");
    let handlers = fs::read_to_string(root.join("src/lib.rs")).expect("command module exists");
    for command in commands {
        assert!(
            handlers.contains(&format!("{command},")),
            "command '{command}' is invoked but not registered"
        );
    }
}

#[test]
fn frontend_references_existing_files() {
    let root = desktop_root();
    let html = fs::read_to_string(root.join("../dist/index.html")).expect("frontend html exists");
    for asset in ["styles.css", "app.js"] {
        assert!(
            html.contains(asset),
            "index.html does not reference {asset}"
        );
        assert!(
            root.join("../dist").join(asset).exists(),
            "{asset} is referenced but missing"
        );
    }
}

#[test]
fn cancel_button_is_wired_to_a_registered_command() {
    let root = desktop_root();
    let script = fs::read_to_string(root.join("../dist/app.js")).expect("frontend script exists");
    let handlers = fs::read_to_string(root.join("src/lib.rs")).expect("command module exists");
    assert!(script.contains("cancel_sync"));
    assert!(handlers.contains("cancel_sync,"));
}
