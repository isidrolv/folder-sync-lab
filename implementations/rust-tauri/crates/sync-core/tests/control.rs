use std::{
    sync::{mpsc, Arc},
    time::Duration,
};
use sync_core::{RunControl, SyncError};

#[test]
fn cancellation_is_terminal_even_after_resume() {
    let control = RunControl::default();
    control.cancel();
    control.resume();
    assert!(matches!(control.checkpoint(), Err(SyncError::Cancelled)));
}

fn paused_worker() -> (
    Arc<RunControl>,
    mpsc::Receiver<Result<(), SyncError>>,
    std::thread::JoinHandle<()>,
) {
    let control = Arc::new(RunControl::default());
    control.pause();
    let worker_control = Arc::clone(&control);
    let (entered_tx, entered_rx) = mpsc::channel();
    let (done_tx, done_rx) = mpsc::channel();
    let thread = std::thread::spawn(move || {
        entered_tx.send(()).unwrap();
        let _ = done_tx.send(worker_control.checkpoint());
    });
    entered_rx.recv_timeout(Duration::from_secs(2)).unwrap();
    (control, done_rx, thread)
}
#[test]
fn pause_waits_until_resumed() {
    let (control, done, worker) = paused_worker();
    let early = done.recv_timeout(Duration::from_millis(100));
    control.resume();
    let later = done.recv_timeout(Duration::from_secs(2));
    worker.join().unwrap();
    assert!(matches!(early, Err(mpsc::RecvTimeoutError::Timeout)));
    assert!(matches!(later, Ok(Ok(()))));
}
#[test]
fn cancel_wakes_a_paused_worker() {
    let (control, done, worker) = paused_worker();
    let early = done.recv_timeout(Duration::from_millis(100));
    control.cancel();
    let later = done.recv_timeout(Duration::from_secs(2));
    worker.join().unwrap();
    assert!(matches!(early, Err(mpsc::RecvTimeoutError::Timeout)));
    assert!(matches!(later, Ok(Err(SyncError::Cancelled))));
}
