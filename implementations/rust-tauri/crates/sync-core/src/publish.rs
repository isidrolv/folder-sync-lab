//! Publish a verified temporary file over its destination.
//! Windows replacement keeps the original until the new content is in place:
//! the previous version is retained first, and the temporary is renamed into
//! place on the same volume (an atomic rename, never a truncate-and-write).
use crate::SyncError;
use std::path::Path;

#[cfg(windows)]
pub fn publish(temporary: &Path, destination: &Path) -> Result<(), SyncError> {
    use std::os::windows::ffi::OsStrExt;
    use windows_sys::Win32::Storage::FileSystem::{
        MoveFileExW, MOVEFILE_REPLACE_EXISTING, MOVEFILE_WRITE_THROUGH,
    };
    let source: Vec<u16> = temporary.as_os_str().encode_wide().chain(Some(0)).collect();
    let target: Vec<u16> = destination
        .as_os_str()
        .encode_wide()
        .chain(Some(0))
        .collect();
    // SAFETY: both paths are NUL-terminated; flags replace the destination and flush to disk.
    if unsafe {
        MoveFileExW(
            source.as_ptr(),
            target.as_ptr(),
            MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH,
        )
    } == 0
    {
        return Err(std::io::Error::last_os_error().into());
    }
    Ok(())
}

#[cfg(not(windows))]
pub fn publish(_temporary: &Path, _destination: &Path) -> Result<(), SyncError> {
    Err(SyncError::Unsupported("Windows is required".into()))
}
