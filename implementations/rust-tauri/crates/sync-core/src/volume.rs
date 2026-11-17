use crate::{paths::ValidatedRoot, SyncError};
use serde::{Deserialize, Serialize};
use std::path::Path;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct VolumeInfo {
    pub identity: String,
    pub filesystem: String,
    pub total_bytes: u64,
    pub free_bytes: u64,
    pub available_bytes: u64,
    pub used_bytes: u64,
}

/// Read volume information for an arbitrary local path (used by the desktop layer).
pub fn volume_for_path(path: &Path) -> Result<VolumeInfo, SyncError> {
    read_volume(path)
}

pub fn volume_info(root: &ValidatedRoot) -> Result<VolumeInfo, SyncError> {
    root.verify_identity(&root.identity)?;
    read_volume(root.path())
}

#[cfg(windows)]
pub(crate) fn read_volume(path: &Path) -> Result<VolumeInfo, SyncError> {
    use std::{os::windows::ffi::OsStrExt, ptr};
    use windows_sys::Win32::Storage::FileSystem::{
        GetDiskFreeSpaceExW, GetDriveTypeW, GetVolumeInformationW,
        GetVolumeNameForVolumeMountPointW, GetVolumePathNameW,
    };
    let input: Vec<u16> = path.as_os_str().encode_wide().chain(Some(0)).collect();
    let mut mount = vec![0_u16; 32768];
    // SAFETY: input is NUL-terminated and each output buffer matches its stated length.
    if unsafe { GetVolumePathNameW(input.as_ptr(), mount.as_mut_ptr(), mount.len() as u32) } == 0 {
        return Err(std::io::Error::last_os_error().into());
    }
    let drive = unsafe { GetDriveTypeW(mount.as_ptr()) };
    if !matches!(drive, 2 | 3) {
        return Err(SyncError::Unsupported(
            "Only fixed/removable local volumes are supported".into(),
        ));
    }
    let mut guid = [0_u16; 128];
    let mut filesystem = [0_u16; 64];
    let mut serial = 0;
    let mut max_component = 0;
    let mut flags = 0;
    if unsafe {
        GetVolumeNameForVolumeMountPointW(mount.as_ptr(), guid.as_mut_ptr(), guid.len() as u32)
    } == 0
    {
        return Err(std::io::Error::last_os_error().into());
    }
    if unsafe {
        GetVolumeInformationW(
            mount.as_ptr(),
            ptr::null_mut(),
            0,
            &mut serial,
            &mut max_component,
            &mut flags,
            filesystem.as_mut_ptr(),
            filesystem.len() as u32,
        )
    } == 0
    {
        return Err(std::io::Error::last_os_error().into());
    }
    fn text(value: &[u16]) -> String {
        String::from_utf16_lossy(
            &value[..value.iter().position(|&c| c == 0).unwrap_or(value.len())],
        )
    }
    let filesystem = text(&filesystem);
    if !filesystem.eq_ignore_ascii_case("NTFS") && !filesystem.eq_ignore_ascii_case("exFAT") {
        return Err(SyncError::Unsupported(format!(
            "Unsupported filesystem: {filesystem}"
        )));
    }
    let (mut available, mut total, mut free) = (0_u64, 0_u64, 0_u64);
    if unsafe { GetDiskFreeSpaceExW(mount.as_ptr(), &mut available, &mut total, &mut free) } == 0 {
        return Err(std::io::Error::last_os_error().into());
    }
    Ok(VolumeInfo {
        identity: format!("{}:{serial:08x}", text(&guid).to_lowercase()),
        filesystem,
        total_bytes: total,
        free_bytes: free,
        available_bytes: available,
        used_bytes: total.saturating_sub(free),
    })
}

#[cfg(not(windows))]
pub(crate) fn read_volume(_path: &Path) -> Result<VolumeInfo, SyncError> {
    Err(SyncError::Unsupported("Windows is required".into()))
}
