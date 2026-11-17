use crate::{volume, SyncError};
use std::path::{Path, PathBuf};

#[derive(Debug, Clone)]
pub struct ValidatedRoot {
    pub(crate) path: PathBuf,
    pub(crate) identity: String,
}
#[derive(Debug)]
pub struct ValidatedPair {
    pub left: ValidatedRoot,
    pub right: ValidatedRoot,
}
impl ValidatedRoot {
    pub fn path(&self) -> &Path {
        &self.path
    }
    pub fn verify_identity(&self, expected: &str) -> Result<(), SyncError> {
        verify_components(&self.path)?;
        let current = volume::read_volume(&self.path)?;
        if current.identity != expected || current.identity != self.identity {
            return Err(SyncError::Changed(
                "Volume identity differs from validated profile".into(),
            ));
        }
        Ok(())
    }
}

pub fn validate_pair(left: &Path, right: &Path) -> Result<ValidatedPair, SyncError> {
    fn root(path: &Path) -> Result<ValidatedRoot, SyncError> {
        let absolute = std::path::absolute(path)?;
        verify_components(&absolute)?;
        if !std::fs::metadata(&absolute)?.is_dir() {
            return Err(SyncError::InvalidRoot(
                "Root must be an existing directory".into(),
            ));
        }
        let path = std::fs::canonicalize(absolute)?;
        let info = volume::read_volume(&path)?;
        Ok(ValidatedRoot {
            path,
            identity: info.identity,
        })
    }
    let left = root(left)?;
    let right = root(right)?;
    let a = left.path.to_string_lossy().to_lowercase();
    let b = right.path.to_string_lossy().to_lowercase();
    if a == b
        || a.starts_with(&format!("{}\\", b.trim_end_matches('\\')))
        || b.starts_with(&format!("{}\\", a.trim_end_matches('\\')))
    {
        return Err(SyncError::InvalidRoot(
            "Roots must be distinct and not nested".into(),
        ));
    }
    Ok(ValidatedPair { left, right })
}

#[cfg(windows)]
pub(crate) fn verify_components(path: &Path) -> Result<(), SyncError> {
    use std::{
        os::windows::fs::MetadataExt,
        path::{Component, Prefix},
    };
    match path.components().next() {
        Some(Component::Prefix(prefix))
            if matches!(prefix.kind(), Prefix::Disk(_) | Prefix::VerbatimDisk(_)) => {}
        _ => {
            return Err(SyncError::Unsupported(
                "Only local drive-letter roots are supported".into(),
            ))
        }
    }
    for component in path.ancestors() {
        let meta = std::fs::symlink_metadata(component)?;
        if meta.file_attributes() & 0x400 != 0 {
            return Err(SyncError::InvalidRoot(
                "Reparse points in the root path are unsupported".into(),
            ));
        }
    }
    Ok(())
}
#[cfg(not(windows))]
pub(crate) fn verify_components(_path: &Path) -> Result<(), SyncError> {
    Err(SyncError::Unsupported("Windows is required".into()))
}
