use crate::SyncError;
use std::sync::{Condvar, Mutex};

#[derive(Default)]
struct State {
    paused: bool,
    cancelled: bool,
}

/// One-way cancellation and cooperative pause, checked between streaming blocks.
#[derive(Default)]
pub struct RunControl {
    state: Mutex<State>,
    wake: Condvar,
}
impl RunControl {
    pub fn cancel(&self) {
        let mut state = self.state.lock().unwrap_or_else(|e| e.into_inner());
        state.cancelled = true;
        self.wake.notify_all();
    }
    pub fn pause(&self) {
        self.state.lock().unwrap_or_else(|e| e.into_inner()).paused = true;
    }
    pub fn resume(&self) {
        self.state.lock().unwrap_or_else(|e| e.into_inner()).paused = false;
        self.wake.notify_all();
    }
    pub fn checkpoint(&self) -> Result<(), SyncError> {
        let mut state = self
            .state
            .lock()
            .map_err(|_| SyncError::Changed("Control state poisoned".into()))?;
        while state.paused && !state.cancelled {
            state = self
                .wake
                .wait(state)
                .map_err(|_| SyncError::Changed("Control state poisoned".into()))?;
        }
        if state.cancelled {
            Err(SyncError::Cancelled)
        } else {
            Ok(())
        }
    }
}
