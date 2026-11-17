//! Copy files from the source root into the destination root following a plan.
//! Guarantees: the destination is never truncated; every file is verified
//! before and after publication; a replaced file keeps its previous version;
//! cancellations leave the destination untouched for the current item and
//! keep already published items.
use crate::{
    backup::Versions,
    publish::publish,
    store::{JournalStage, Store},
    stream::{copy_to_unpublished, Phase},
    RunControl, SyncError, SyncPlan,
};
use serde::Serialize;
use std::{io::Read, path::Path};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum ItemStatus {
    Completed,
    Skipped,
    Failed,
    Cancelled,
}

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ItemOutcome {
    pub relative_path: String,
    pub status: ItemStatus,
    pub bytes: u64,
    pub error: Option<String>,
}

#[derive(Debug, Clone, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct RunSummary {
    pub completed: Vec<ItemOutcome>,
    pub failed: Vec<ItemOutcome>,
    pub skipped: Vec<ItemOutcome>,
    pub copied_bytes: u64,
    pub cancelled: bool,
}

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ProgressEvent {
    pub relative_path: String,
    pub phase: &'static str,
    pub bytes_done: u64,
    pub bytes_total: u64,
    pub status: Option<ItemStatus>,
}

/// Everything one execution needs. `left` is the source root, `right` the destination root.
pub struct Execution<'a> {
    pub plan: &'a SyncPlan,
    pub store: &'a Store,
    pub run_id: &'a str,
    pub profile_id: &'a str,
    pub left: &'a Path,
    pub right: &'a Path,
    pub control: &'a RunControl,
}

/// Execute a plan against the source and destination roots.
pub fn execute(
    context: Execution<'_>,
    mut emit: impl FnMut(ProgressEvent),
) -> Result<RunSummary, SyncError> {
    let Execution {
        plan,
        store,
        run_id,
        profile_id,
        left,
        right,
        control,
    } = context;
    if !plan.issues.is_empty() {
        return Err(SyncError::Changed(
            "Plan contains issues; nothing was copied".into(),
        ));
    }
    let versions = Versions::open(right)?;
    let mut summary = RunSummary::default();
    for operation in &plan.operations {
        match operation.kind {
            crate::OperationKind::Unchanged => {
                summary.skipped.push(ItemOutcome {
                    relative_path: operation.relative_path.clone(),
                    status: ItemStatus::Skipped,
                    bytes: 0,
                    error: None,
                });
                continue;
            }
            crate::OperationKind::Conflict | crate::OperationKind::PendingAbsence => {
                summary.skipped.push(ItemOutcome {
                    relative_path: operation.relative_path.clone(),
                    status: ItemStatus::Skipped,
                    bytes: 0,
                    error: Some("Requires manual decision".into()),
                });
                continue;
            }
            _ => {}
        }
        match control.checkpoint() {
            Err(SyncError::Cancelled) => {
                summary.cancelled = true;
                break;
            }
            Err(error) => return Err(error),
            Ok(()) => {}
        }
        let relative = operation.relative_path.clone();
        let source = left.join(&relative);
        let destination = right.join(&relative);
        let temporary_relative = format!(
            ".folder-sync-lab/tmp-{}-{}",
            std::process::id(),
            relative.replace('/', "-")
        );
        let temporary = right.join(&temporary_relative);
        let result = copy_one(
            &relative,
            &source,
            &destination,
            &temporary,
            &temporary_relative,
            operation.bytes,
            store,
            run_id,
            profile_id,
            &versions,
            control,
            &mut emit,
            &mut summary,
        );
        match result {
            Ok(bytes) => {
                summary.copied_bytes = summary.copied_bytes.saturating_add(bytes);
            }
            Err(SyncError::Cancelled) => {
                summary.cancelled = true;
                break;
            }
            Err(error) => {
                summary.failed.push(ItemOutcome {
                    relative_path: relative.clone(),
                    status: ItemStatus::Failed,
                    bytes: 0,
                    error: Some(error.to_string()),
                });
            }
        }
    }
    Ok(summary)
}

#[allow(clippy::too_many_arguments)]
fn copy_one(
    relative: &str,
    source: &Path,
    destination: &Path,
    temporary: &Path,
    temporary_relative: &str,
    expected_bytes: u64,
    store: &Store,
    run_id: &str,
    profile_id: &str,
    versions: &Versions,
    control: &RunControl,
    emit: &mut impl FnMut(ProgressEvent),
    summary: &mut RunSummary,
) -> Result<u64, SyncError> {
    let hash = hash_of(source)?;
    if let Some(parent) = temporary.parent() {
        std::fs::create_dir_all(parent)?;
    }
    let operation_id = format!("{run_id}:{relative}");
    store.record_intent(&crate::store::JournalIntent {
        operation_id: operation_id.clone(),
        run_id: run_id.into(),
        relative_path: relative.into(),
        temporary_path: temporary_relative.into(),
        expected_sha256: hash.clone(),
        stage: JournalStage::Intent,
    })?;
    let mut temporary_file = std::fs::OpenOptions::new()
        .create_new(true)
        .read(true)
        .write(true)
        .open(temporary)?;
    let outcome = copy_to_unpublished(
        &mut std::fs::File::open(source)?,
        &mut temporary_file,
        expected_bytes,
        &hash,
        control,
        |progress| {
            emit(ProgressEvent {
                relative_path: relative.into(),
                phase: match progress.phase {
                    Phase::Copying => "copying",
                    Phase::Verifying => "verifying",
                },
                bytes_done: progress.bytes,
                bytes_total: progress.total,
                status: None,
            })
        },
    );
    temporary_file.sync_all()?;
    drop(temporary_file);
    outcome?;
    store.advance_intent(
        &operation_id,
        JournalStage::Intent,
        JournalStage::TemporaryVerified,
    )?;
    if let Some(parent) = destination.parent() {
        std::fs::create_dir_all(parent)?;
    }
    if destination.exists() {
        versions.retain(relative, destination)?;
    }
    publish(temporary, destination)?;
    store.advance_intent(
        &operation_id,
        JournalStage::TemporaryVerified,
        JournalStage::Published,
    )?;
    let published = hash_of(destination)?;
    if published != hash {
        return Err(SyncError::Changed(format!(
            "Published content differs: {relative}"
        )));
    }
    store.finalize_intent(
        &operation_id,
        &crate::store::VerifiedEntry::matching(relative, Some(&hash), Some(&hash))?,
    )?;
    emit(ProgressEvent {
        relative_path: relative.into(),
        phase: "completed",
        bytes_done: expected_bytes,
        bytes_total: expected_bytes,
        status: Some(ItemStatus::Completed),
    });
    summary.completed.push(ItemOutcome {
        relative_path: relative.into(),
        status: ItemStatus::Completed,
        bytes: expected_bytes,
        error: None,
    });
    let _ = profile_id;
    Ok(expected_bytes)
}

fn hash_of(path: &Path) -> Result<String, SyncError> {
    use sha2::{Digest, Sha256};
    let mut file = std::fs::File::open(path)?;
    let mut hash = Sha256::new();
    let mut buffer = vec![0_u8; 1024 * 1024];
    loop {
        let count = file.read(&mut buffer)?;
        if count == 0 {
            break;
        }
        hash.update(&buffer[..count]);
    }
    Ok(format!("{:x}", hash.finalize()))
}
