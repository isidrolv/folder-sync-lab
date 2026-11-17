use serde::Serialize;
use std::path::PathBuf;
use sync_core::{
    backup::Versions,
    executor::{execute, Execution, ItemOutcome, ProgressEvent},
    lock::acquire_lab_lock_waiting,
    preview::analyze_folders,
    store::{Profile, Store},
    RunControl,
};
use tauri::{Emitter, State};

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct VolumeSummary {
    filesystem: String,
    total_bytes: u64,
    free_bytes: u64,
    used_bytes: u64,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct OperationRow {
    relative_path: String,
    kind: String,
    bytes: u64,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct AnalysisResponse {
    transfer_bytes: u64,
    new_files: usize,
    replaced_files: usize,
    unchanged_files: usize,
    conflict_files: usize,
    total_files: usize,
    operations: Vec<OperationRow>,
    left_volume: VolumeSummary,
    right_volume: VolumeSummary,
    issues: Vec<String>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct RunResponse {
    completed: Vec<ItemOutcome>,
    failed: Vec<ItemOutcome>,
    skipped: Vec<ItemOutcome>,
    copied_bytes: u64,
    cancelled: bool,
}

struct Session {
    control: RunControl,
}

#[tauri::command]
fn analyze(left: String, right: String) -> Result<AnalysisResponse, String> {
    let guard =
        acquire_lab_lock_waiting(std::time::Duration::from_secs(2)).map_err(|e| e.to_string())?;
    let _ = &guard;
    let preview = analyze_folders(
        &PathBuf::from(left),
        &PathBuf::from(right),
        &RunControl::default(),
    )
    .map_err(|e| e.to_string())?;
    let mut new_files = 0;
    let mut replaced_files = 0;
    let mut unchanged_files = 0;
    let mut conflict_files = 0;
    let mut operations = Vec::new();
    for operation in &preview.plan.operations {
        let kind = match operation.kind {
            sync_core::OperationKind::CopyNew => {
                new_files += 1;
                "new"
            }
            sync_core::OperationKind::Replace => {
                replaced_files += 1;
                "replace"
            }
            sync_core::OperationKind::Unchanged => {
                unchanged_files += 1;
                "unchanged"
            }
            sync_core::OperationKind::Conflict => {
                conflict_files += 1;
                "conflict"
            }
            sync_core::OperationKind::CreateDirectory => "directory",
            sync_core::OperationKind::PendingAbsence => "pending",
        };
        operations.push(OperationRow {
            relative_path: operation.relative_path.clone(),
            kind: kind.into(),
            bytes: operation.bytes,
        });
    }
    Ok(AnalysisResponse {
        transfer_bytes: preview.plan.transfer_bytes,
        new_files,
        replaced_files,
        unchanged_files,
        conflict_files,
        total_files: preview.plan.operations.len(),
        operations,
        left_volume: VolumeSummary {
            filesystem: preview.left_volume.filesystem,
            total_bytes: preview.left_volume.total_bytes,
            free_bytes: preview.left_volume.free_bytes,
            used_bytes: preview.left_volume.used_bytes,
        },
        right_volume: VolumeSummary {
            filesystem: preview.right_volume.filesystem,
            total_bytes: preview.right_volume.total_bytes,
            free_bytes: preview.right_volume.free_bytes,
            used_bytes: preview.right_volume.used_bytes,
        },
        issues: preview
            .plan
            .issues
            .iter()
            .map(|issue| match &issue.relative_path {
                Some(path) => format!("{path}: {}", issue.reason),
                None => issue.reason.clone(),
            })
            .collect(),
    })
}

#[tauri::command]
fn start_sync(
    app: tauri::AppHandle,
    session: State<'_, Session>,
    left: String,
    right: String,
) -> Result<RunResponse, String> {
    let _guard =
        acquire_lab_lock_waiting(std::time::Duration::from_secs(5)).map_err(|e| e.to_string())?;
    let control = RunControl::default();
    let left_path = PathBuf::from(left);
    let right_path = PathBuf::from(right);
    let preview = analyze_folders(&left_path, &right_path, &control).map_err(|e| e.to_string())?;
    if !preview.plan.issues.is_empty() {
        return Err("The analysis contains issues; nothing was copied".into());
    }
    let store = open_store()?;
    let left_volume = sync_core::volume::volume_for_path(&left_path).map_err(|e| e.to_string())?;
    let right_volume =
        sync_core::volume::volume_for_path(&right_path).map_err(|e| e.to_string())?;
    let profile_id = format!("session-{}", std::process::id());
    let profile = Profile::new(
        profile_id.clone(),
        left_path.clone(),
        right_path.clone(),
        left_volume.identity,
        right_volume.identity,
    );
    store.save_profile(&profile).map_err(|e| e.to_string())?;
    let run_id = format!("run-{}", std::process::id());
    store
        .begin_run(&run_id, &profile_id)
        .map_err(|e| e.to_string())?;
    let app_handle = app.clone();
    let summary = execute(
        Execution {
            plan: &preview.plan,
            store: &store,
            run_id: &run_id,
            profile_id: &profile_id,
            left: &left_path,
            right: &right_path,
            control: &control,
        },
        |event: ProgressEvent| {
            let _ = app_handle.emit("sync-progress", &event);
        },
    )
    .map_err(|e| e.to_string())?;
    let _ = &session;
    Ok(RunResponse {
        completed: summary.completed,
        failed: summary.failed,
        skipped: summary.skipped,
        copied_bytes: summary.copied_bytes,
        cancelled: summary.cancelled,
    })
}

#[tauri::command]
fn cancel_sync(session: State<'_, Session>) {
    session.control.cancel();
}

#[tauri::command]
fn versions_used(right: String) -> Result<u64, String> {
    let versions = Versions::open(&PathBuf::from(right)).map_err(|e| e.to_string())?;
    versions.used_bytes().map_err(|e| e.to_string())
}

pub fn database_path() -> PathBuf {
    let base = std::env::var("LOCALAPPDATA")
        .map(PathBuf::from)
        .unwrap_or_else(|_| PathBuf::from("."));
    base.join("FolderSyncLab").join("state.db")
}

/// Open the application database, creating its folder on first run.
pub fn open_store_at(path: &std::path::Path) -> Result<Store, String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|error| format!("Could not create {}: {error}", parent.display()))?;
    }
    Store::open(path).map_err(|error| error.to_string())
}

fn open_store() -> Result<Store, String> {
    open_store_at(&database_path())
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .manage(Session {
            control: RunControl::default(),
        })
        .invoke_handler(tauri::generate_handler![
            analyze,
            start_sync,
            cancel_sync,
            versions_used
        ])
        .setup(|_app| Ok(()))
        .run(tauri::generate_context!())
        .expect("error while running Folder Sync Lab");
}
