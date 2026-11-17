//! Retain the previous version of a replaced file before publishing a new one.
//! Versions live under `.folder-sync-lab/versions` inside the destination root.
use crate::SyncError;
use std::path::{Path, PathBuf};

pub const INTERNAL_DIR: &str = ".folder-sync-lab";
const OWNER_FILE: &str = "owner.json";

#[derive(Debug)]
pub struct Versions {
    root: PathBuf,
}

impl Versions {
    /// Create the internal area if missing. Refuse to adopt a directory we do not own.
    pub fn open(destination_root: &Path) -> Result<Self, SyncError> {
        let root = destination_root.join(INTERNAL_DIR);
        let marker = root.join(OWNER_FILE);
        if root.exists() {
            if !marker.exists() {
                return Err(SyncError::InvalidRoot(format!(
                    "{INTERNAL_DIR} exists without an ownership marker; move it aside before synchronizing"
                )));
            }
            let content = std::fs::read_to_string(&marker)?;
            if content.trim() != "folder-sync-lab" {
                return Err(SyncError::InvalidRoot(format!(
                    "{INTERNAL_DIR} belongs to another application"
                )));
            }
        } else {
            std::fs::create_dir_all(root.join("versions"))?;
            std::fs::write(&marker, "folder-sync-lab")?;
        }
        Ok(Self { root })
    }
    pub fn root(&self) -> &Path {
        &self.root
    }
    /// Copy the current destination content into the versions area, keeping its name.
    pub fn retain(&self, relative_path: &str, existing: &Path) -> Result<PathBuf, SyncError> {
        let folder = self.root.join("versions").join(relative_path);
        if let Some(parent) = folder.parent() {
            std::fs::create_dir_all(parent)?;
        }
        let stamp = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        let name = folder
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("file")
            .to_string();
        let target = folder.with_file_name(format!("{name}.{stamp}.bak"));
        std::fs::copy(existing, &target)?;
        Ok(target)
    }
    pub fn used_bytes(&self) -> Result<u64, SyncError> {
        fn walk(path: &Path, total: &mut u64) -> Result<(), SyncError> {
            if !path.exists() {
                return Ok(());
            }
            for entry in std::fs::read_dir(path)? {
                let entry = entry?;
                let meta = entry.metadata()?;
                if meta.is_dir() {
                    walk(&entry.path(), total)?;
                } else {
                    *total = total.saturating_add(meta.len());
                }
            }
            Ok(())
        }
        let mut total = 0;
        walk(&self.root.join("versions"), &mut total)?;
        Ok(total)
    }
}
