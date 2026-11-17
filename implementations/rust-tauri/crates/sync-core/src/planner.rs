//! Pure planning only: this module never reads or writes a selected folder.
use crate::model::*;
use std::collections::{BTreeMap, BTreeSet};

pub fn plan(
    left: &Snapshot,
    right: &Snapshot,
    _baseline: Option<&Baseline>,
    mode: SyncMode,
) -> SyncPlan {
    let mut result = SyncPlan::default();
    result.issues.extend(left.issues.clone());
    result.issues.extend(right.issues.clone());
    if mode == SyncMode::TwoWay {
        result.issues.push(Issue {
            relative_path: None,
            reason: "Bidirectional planning is not implemented yet; no writes permitted".into(),
        });
    }
    let a = index(left, &mut result.issues);
    let b = index(right, &mut result.issues);
    if !result.issues.is_empty() {
        return result;
    }
    let paths: BTreeSet<_> = a.keys().chain(b.keys()).collect();
    let mut blocked_parents: Vec<String> = Vec::new();
    for path in paths {
        if blocked_parents
            .iter()
            .any(|parent| path.starts_with(&format!("{parent}/")))
        {
            continue;
        }
        let source = a.get(path).copied();
        let target = b.get(path).copied();
        let entry = source.or(target).expect("union contains an entry");
        let child_prefix = format!("{path}/");
        let implicit_conflict = (source.is_some_and(|s| s.kind == EntryKind::File)
            && b.keys().any(|key| key.starts_with(&child_prefix)))
            || (target.is_some_and(|t| t.kind == EntryKind::File)
                && a.keys().any(|key| key.starts_with(&child_prefix)));
        let kind = if implicit_conflict {
            OperationKind::Conflict
        } else {
            match (source, target) {
                (None, Some(_)) => OperationKind::Unchanged,
                (Some(s), None) if s.kind == EntryKind::Directory => OperationKind::CreateDirectory,
                (Some(_), None) => OperationKind::CopyNew,
                (Some(s), Some(t)) if s.kind != t.kind => OperationKind::Conflict,
                (Some(s), Some(t)) if s.kind == EntryKind::Directory || s.sha256 == t.sha256 => {
                    OperationKind::Unchanged
                }
                (Some(_), Some(_)) => OperationKind::Replace,
                (None, None) => unreachable!(),
            }
        };
        if kind == OperationKind::Conflict {
            blocked_parents.push(path.clone());
        }
        let writes = matches!(
            kind,
            OperationKind::CopyNew | OperationKind::Replace | OperationKind::CreateDirectory
        );
        let bytes = if matches!(kind, OperationKind::CopyNew | OperationKind::Replace) {
            entry.size_bytes
        } else {
            0
        };
        let Some(total) = result.transfer_bytes.checked_add(bytes) else {
            return SyncPlan {
                issues: vec![Issue {
                    relative_path: None,
                    reason: "Transfer byte total exceeds supported range".into(),
                }],
                ..SyncPlan::default()
            };
        };
        result.transfer_bytes = total;
        result.operations.push(Operation {
            relative_path: entry.relative_path.clone(),
            kind,
            direction: writes.then_some(Direction::LeftToRight),
            bytes,
        });
    }
    result
}

fn index<'a>(snapshot: &'a Snapshot, issues: &mut Vec<Issue>) -> BTreeMap<String, &'a Entry> {
    let mut entries = BTreeMap::new();
    for entry in &snapshot.entries {
        let valid_hash = entry.sha256.as_ref().is_some_and(|h| {
            h.len() == 64
                && h.bytes()
                    .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
        });
        let valid_metadata = match entry.kind {
            EntryKind::File => valid_hash,
            EntryKind::Directory => entry.size_bytes == 0 && entry.sha256.is_none(),
        };
        let duplicate = entries
            .insert(entry.relative_path.to_lowercase(), entry)
            .is_some();
        if !valid_path(&entry.relative_path)
            || !valid_metadata
            || duplicate
            || entry.modified_time_subsec_nanos >= 1_000_000_000
        {
            issues.push(Issue {
                relative_path: Some(entry.relative_path.clone()),
                reason: "Invalid path, content metadata, or case-insensitive duplicate".into(),
            });
        }
    }
    for path in entries.keys() {
        let mut parent = path.as_str();
        while let Some((prefix, _)) = parent.rsplit_once('/') {
            if entries
                .get(prefix)
                .is_some_and(|entry| entry.kind == EntryKind::File)
            {
                issues.push(Issue {
                    relative_path: Some(path.clone()),
                    reason: "Snapshot contains a file as an ancestor".into(),
                });
                break;
            }
            parent = prefix;
        }
    }
    entries
}

/// Temporary files live inside the reserved internal area, which `valid_path`
/// rejects for user data. This validates the internal-area form only.
pub(crate) fn valid_temporary_path(path: &str) -> bool {
    let Some(rest) = path.strip_prefix(".folder-sync-lab/") else {
        return false;
    };
    !rest.is_empty()
        && !rest.contains('/')
        && rest != "."
        && rest != ".."
        && !rest.ends_with(['.', ' '])
}

pub(crate) fn valid_path(path: &str) -> bool {
    !path.is_empty()
        && !path
            .split('/')
            .next()
            .is_some_and(|part| part.eq_ignore_ascii_case(".folder-sync-lab"))
        && path.split('/').all(|part| {
            if part.is_empty()
                || part == "."
                || part == ".."
                || part.ends_with(['.', ' '])
                || part
                    .chars()
                    .any(|c| c.is_control() || "\\:<>\"|?*".contains(c))
            {
                return false;
            }
            let stem = part
                .split('.')
                .next()
                .unwrap_or_default()
                .to_ascii_uppercase();
            !matches!(stem.as_str(), "CON" | "PRN" | "AUX" | "NUL")
                && !(stem.len() == 4
                    && (stem.starts_with("COM") || stem.starts_with("LPT"))
                    && matches!(stem.as_bytes()[3], b'1'..=b'9'))
        })
}
