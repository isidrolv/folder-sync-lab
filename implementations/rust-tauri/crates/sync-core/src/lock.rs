//! Cross-process exclusion only; this is not a recovery protocol.
//! A process may terminate after publication even when no mutex survives, so
//! durable recovery markers must always be checked, including on non-abandoned locks.
use crate::SyncError;

#[cfg(windows)]
mod platform {
    use super::SyncError;
    use std::{cell::Cell, marker::PhantomData, os::windows::ffi::OsStrExt, rc::Rc};
    thread_local! { static HELD: Cell<bool> = const { Cell::new(false) }; }
    use windows_sys::Win32::{
        Foundation::{CloseHandle, HANDLE, WAIT_ABANDONED, WAIT_OBJECT_0, WAIT_TIMEOUT},
        System::Threading::{CreateMutexW, ReleaseMutex, WaitForSingleObject},
    };
    const NAME: &str = r"Global\FolderSyncLab.Execution.v1";

    /// Win32 mutexes are thread-owned. Guard must not move to another thread.
    pub struct LabGuard {
        handle: HANDLE,
        abandoned: bool,
        _not_send_or_sync: PhantomData<Rc<()>>,
    }
    impl LabGuard {
        pub fn was_abandoned(&self) -> bool {
            self.abandoned
        }
    }
    impl Drop for LabGuard {
        fn drop(&mut self) {
            // SAFETY: handle is owned by this guard and this guard is !Send.
            unsafe {
                ReleaseMutex(self.handle);
                CloseHandle(self.handle);
            }
            HELD.with(|held| held.set(false));
        }
    }
    pub fn acquire_lab_lock() -> Result<LabGuard, SyncError> {
        acquire_within(std::time::Duration::ZERO)
    }
    /// Wait up to `timeout` for the lab lock. Used by the desktop layer so a
    /// second window reports "busy" instead of failing instantly.
    pub fn acquire_lab_lock_waiting(timeout: std::time::Duration) -> Result<LabGuard, SyncError> {
        acquire_within(timeout)
    }
    fn acquire_within(timeout: std::time::Duration) -> Result<LabGuard, SyncError> {
        if HELD.with(Cell::get) {
            return Err(SyncError::Changed(
                "This thread already owns the synchronization lock".into(),
            ));
        }
        let wide: Vec<u16> = std::ffi::OsStr::new(NAME)
            .encode_wide()
            .chain(Some(0))
            .collect();
        // SAFETY: NUL-terminated name, no initial ownership, handle is closed on all paths.
        let handle = unsafe { CreateMutexW(std::ptr::null(), 0, wide.as_ptr()) };
        if handle.is_null() {
            return Err(std::io::Error::last_os_error().into());
        }
        let milliseconds = timeout.as_millis().min(u32::MAX as u128) as u32;
        let result = unsafe { WaitForSingleObject(handle, milliseconds) };
        if result == WAIT_OBJECT_0 || result == WAIT_ABANDONED {
            HELD.with(|held| held.set(true));
            return Ok(LabGuard {
                handle,
                abandoned: result == WAIT_ABANDONED,
                _not_send_or_sync: PhantomData,
            });
        }
        let error = if result == WAIT_TIMEOUT {
            SyncError::Changed("Another synchronization is active".into())
        } else {
            std::io::Error::last_os_error().into()
        };
        unsafe {
            CloseHandle(handle);
        }
        Err(error)
    }
}
#[cfg(not(windows))]
mod platform {
    use super::SyncError;
    pub struct LabGuard;
    impl LabGuard {
        pub fn was_abandoned(&self) -> bool {
            false
        }
    }
    pub fn acquire_lab_lock() -> Result<LabGuard, SyncError> {
        Err(SyncError::Unsupported("Windows required".into()))
    }
    pub fn acquire_lab_lock_waiting(_timeout: std::time::Duration) -> Result<LabGuard, SyncError> {
        Err(SyncError::Unsupported("Windows required".into()))
    }
}
pub use platform::{acquire_lab_lock, acquire_lab_lock_waiting, LabGuard};
