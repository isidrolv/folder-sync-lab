use std::io::{self, Cursor, Read, Seek, SeekFrom, Write};
use sync_core::{
    stream::{copy_to_unpublished, Phase},
    RunControl,
};
const ABC: &str = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
const EMPTY: &str = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";

#[test]
fn copies_and_rechecks_hash_before_returning() {
    let mut out = Cursor::new(Vec::new());
    let mut events = Vec::new();
    let result = copy_to_unpublished(
        &mut &b"abc"[..],
        &mut out,
        3,
        ABC,
        &RunControl::default(),
        |e| events.push(e),
    )
    .unwrap();
    assert_eq!(out.into_inner(), b"abc");
    assert_eq!(result.bytes, 3);
    assert!(events
        .iter()
        .any(|e| e.phase == Phase::Copying && e.bytes == 3));
    assert!(events
        .iter()
        .any(|e| e.phase == Phase::Verifying && e.bytes == 3));
}
#[test]
fn refuses_nonempty_output_before_writing() {
    let mut out = Cursor::new(b"keep".to_vec());
    assert!(copy_to_unpublished(
        &mut &b"abc"[..],
        &mut out,
        3,
        ABC,
        &RunControl::default(),
        |_| {}
    )
    .is_err());
    assert_eq!(out.into_inner(), b"keep");
}
#[test]
fn detects_changed_source_content_and_size() {
    let mut out = Cursor::new(Vec::new());
    assert!(copy_to_unpublished(
        &mut &b"xyz"[..],
        &mut out,
        3,
        ABC,
        &RunControl::default(),
        |_| {}
    )
    .is_err());
    let mut out = Cursor::new(Vec::new());
    assert!(copy_to_unpublished(
        &mut &b"abcd"[..],
        &mut out,
        3,
        ABC,
        &RunControl::default(),
        |_| {}
    )
    .is_err());
}
#[test]
fn zero_bytes_verify_without_percentage_division() {
    let mut out = Cursor::new(Vec::new());
    let result = copy_to_unpublished(
        &mut &b""[..],
        &mut out,
        0,
        EMPTY,
        &RunControl::default(),
        |_| {},
    )
    .unwrap();
    assert_eq!(result.bytes, 0);
}
#[test]
fn cancelled_before_copy_does_not_write() {
    let mut out = Cursor::new(Vec::new());
    let control = RunControl::default();
    control.cancel();
    assert!(copy_to_unpublished(&mut &b"abc"[..], &mut out, 3, ABC, &control, |_| {}).is_err());
    assert!(out.into_inner().is_empty());
}
#[test]
fn cancellation_during_progress_stops_before_more_blocks() {
    let input = vec![1u8; 3 * 1024 * 1024];
    let mut out = Cursor::new(Vec::new());
    let control = RunControl::default();
    let result = copy_to_unpublished(
        &mut input.as_slice(),
        &mut out,
        input.len() as u64,
        ABC,
        &control,
        |event| {
            if event.phase == Phase::Copying {
                control.cancel();
            }
        },
    );
    assert!(result.is_err());
    assert!(!out.get_ref().is_empty());
    assert!(out.get_ref().len() < input.len());
}
struct CorruptOnRead(Cursor<Vec<u8>>);
impl Write for CorruptOnRead {
    fn write(&mut self, b: &[u8]) -> io::Result<usize> {
        self.0.write(b)
    }
    fn flush(&mut self) -> io::Result<()> {
        self.0.flush()
    }
}
impl Seek for CorruptOnRead {
    fn seek(&mut self, pos: SeekFrom) -> io::Result<u64> {
        self.0.seek(pos)
    }
}
impl Read for CorruptOnRead {
    fn read(&mut self, b: &mut [u8]) -> io::Result<usize> {
        let n = self.0.read(b)?;
        if n > 0 {
            b[0] ^= 1;
        }
        Ok(n)
    }
}
#[test]
fn corrupt_readback_is_detected() {
    let mut out = CorruptOnRead(Cursor::new(Vec::new()));
    assert!(copy_to_unpublished(
        &mut &b"abc"[..],
        &mut out,
        3,
        ABC,
        &RunControl::default(),
        |_| {}
    )
    .is_err());
}
