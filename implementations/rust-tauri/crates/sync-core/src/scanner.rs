use crate::{paths::ValidatedRoot, RunControl, Snapshot, SyncError};

pub fn scan(root: &ValidatedRoot, control: &RunControl) -> Result<Snapshot, SyncError> {
    control.checkpoint()?;
    root.verify_identity(&root.identity)?;
    platform::scan(root, control)
}

#[cfg(windows)]
mod platform {
    use super::*;
    use crate::{Entry, EntryKind, Issue};
    use sha2::{Digest, Sha256};
    use std::{
        fs::{self, File, Metadata, OpenOptions},
        io::Read,
        os::windows::fs::{MetadataExt, OpenOptionsExt},
        path::Path,
        time::UNIX_EPOCH,
    };

    const REPARSE: u32 = 0x400;
    const UNSUPPORTED: u32 = REPARSE | 0x4000 | 0x1000 | 0x40000 | 0x400000;
    const OPEN_REPARSE: u32 = 0x0020_0000;
    const BACKUP_SEMANTICS: u32 = 0x0200_0000;

    pub fn scan(root: &ValidatedRoot, control: &RunControl) -> Result<Snapshot, SyncError> {
        // Keep ancestor handles alive so directories cannot be renamed underneath traversal.
        let _guards: Vec<_> = root
            .path()
            .ancestors()
            .map(directory_guard)
            .collect::<Result<_, _>>()?;
        root.verify_identity(&root.identity)?;
        let mut result = Snapshot::default();
        visit(root.path(), root.path(), control, &mut result)?;
        root.verify_identity(&root.identity)?;
        result
            .entries
            .sort_by(|a, b| a.relative_path.cmp(&b.relative_path));
        Ok(result)
    }
    fn directory_guard(path: &Path) -> Result<File, SyncError> {
        let file = OpenOptions::new()
            .read(true)
            .access_mode(0x80)
            .share_mode(1)
            .custom_flags(OPEN_REPARSE | BACKUP_SEMANTICS)
            .open(path)?;
        let metadata = file.metadata()?;
        if !metadata.is_dir() || metadata.file_attributes() & UNSUPPORTED != 0 {
            return Err(SyncError::Unsupported(
                "Directory is a reparse point or unavailable".into(),
            ));
        }
        Ok(file)
    }
    /// The internal area is ours only when it carries our ownership marker.
    fn owned_internal_area(path: &Path) -> bool {
        std::fs::read_to_string(path.join("owner.json"))
            .is_ok_and(|content| content.trim() == "folder-sync-lab")
    }
    fn relative(root: &Path, path: &Path) -> Option<String> {
        path.strip_prefix(root)
            .ok()?
            .to_str()
            .map(|p| p.replace('\\', "/"))
    }
    fn report(result: &mut Snapshot, root: &Path, path: &Path, error: impl std::fmt::Display) {
        result.issues.push(Issue {
            relative_path: relative(root, path),
            reason: error.to_string(),
        });
    }
    fn visit(
        root: &Path,
        directory: &Path,
        control: &RunControl,
        result: &mut Snapshot,
    ) -> Result<(), SyncError> {
        control.checkpoint()?;
        let _guard = match directory_guard(directory) {
            Ok(guard) => guard,
            Err(error) => {
                report(result, root, directory, error);
                return Ok(());
            }
        };
        let items = match fs::read_dir(directory) {
            Ok(items) => items,
            Err(error) => {
                report(result, root, directory, error);
                return Ok(());
            }
        };
        for item in items {
            control.checkpoint()?;
            let item = match item {
                Ok(item) => item,
                Err(error) => {
                    report(result, root, directory, error);
                    continue;
                }
            };
            let path = item.path();
            let Some(relative_path) = relative(root, &path) else {
                report(result, root, &path, "Non-Unicode path unsupported");
                continue;
            };
            if directory == root && item.file_name().eq_ignore_ascii_case(".folder-sync-lab") {
                if owned_internal_area(&path) {
                    continue;
                }
                report(
                    result,
                    root,
                    &path,
                    "Reserved internal directory requires an application ownership marker",
                );
                continue;
            }
            let meta = match fs::symlink_metadata(&path) {
                Ok(meta) => meta,
                Err(error) => {
                    report(result, root, &path, error);
                    continue;
                }
            };
            if meta.file_attributes() & UNSUPPORTED != 0 {
                report(
                    result,
                    root,
                    &path,
                    "Reparse, encrypted, offline or cloud files are unsupported",
                );
                continue;
            }
            if meta.is_dir() {
                match timestamp(&meta) {
                    Ok((modified_time, modified_time_subsec_nanos)) => result.entries.push(Entry {
                        relative_path,
                        kind: EntryKind::Directory,
                        size_bytes: 0,
                        modified_time,
                        modified_time_subsec_nanos,
                        sha256: None,
                    }),
                    Err(error) => {
                        report(result, root, &path, error);
                        continue;
                    }
                }
                visit(root, &path, control, result)?;
            } else if meta.is_file() {
                match read_entry(&path, relative_path, &meta, control) {
                    Ok(entry) => result.entries.push(entry),
                    Err(SyncError::Cancelled) => return Err(SyncError::Cancelled),
                    Err(error) => report(result, root, &path, error),
                }
            } else {
                report(result, root, &path, "Not a regular file or directory");
            }
        }
        Ok(())
    }
    fn timestamp(meta: &Metadata) -> Result<(i64, u32), SyncError> {
        let (seconds, nanos) = match meta.modified()?.duration_since(UNIX_EPOCH) {
            Ok(d) => (i128::from(d.as_secs()), d.subsec_nanos()),
            Err(error) => {
                let d = error.duration();
                let fractional = d.subsec_nanos() != 0;
                (
                    -i128::from(d.as_secs()) - i128::from(fractional),
                    if fractional {
                        1_000_000_000 - d.subsec_nanos()
                    } else {
                        0
                    },
                )
            }
        };
        let seconds = i64::try_from(seconds)
            .map_err(|_| SyncError::Unsupported("Timestamp outside i64".into()))?;
        Ok((seconds, nanos))
    }
    fn unchanged(a: &Metadata, b: &Metadata) -> bool {
        a.len() == b.len()
            && a.last_write_time() == b.last_write_time()
            && a.creation_time() == b.creation_time()
            && a.file_attributes() == b.file_attributes()
    }
    fn read_entry(
        path: &Path,
        relative_path: String,
        before: &Metadata,
        control: &RunControl,
    ) -> Result<Entry, SyncError> {
        let mut file = OpenOptions::new()
            .read(true)
            .share_mode(1)
            .custom_flags(OPEN_REPARSE)
            .open(path)?;
        let opened = file.metadata()?;
        if !opened.is_file()
            || opened.file_attributes() & UNSUPPORTED != 0
            || !unchanged(before, &opened)
        {
            return Err(SyncError::Changed(relative_path));
        }
        let mut hash = Sha256::new();
        let mut buffer = vec![0_u8; 1024 * 1024];
        let mut bytes = 0_u64;
        loop {
            control.checkpoint()?;
            let count = file.read(&mut buffer)?;
            if count == 0 {
                break;
            }
            bytes = bytes
                .checked_add(count as u64)
                .ok_or_else(|| SyncError::Changed(relative_path.clone()))?;
            hash.update(&buffer[..count]);
        }
        let after = file.metadata()?;
        if bytes != opened.len()
            || !unchanged(&opened, &after)
            || !unchanged(&after, &fs::symlink_metadata(path)?)
        {
            return Err(SyncError::Changed(relative_path));
        }
        let (modified_time, modified_time_subsec_nanos) = timestamp(&after)?;
        Ok(Entry {
            relative_path,
            kind: EntryKind::File,
            size_bytes: bytes,
            modified_time,
            modified_time_subsec_nanos,
            sha256: Some(format!("{:x}", hash.finalize())),
        })
    }
}

#[cfg(not(windows))]
mod platform {
    use super::*;
    pub fn scan(_root: &ValidatedRoot, _control: &RunControl) -> Result<Snapshot, SyncError> {
        Err(SyncError::Unsupported("Windows is required".into()))
    }
}
