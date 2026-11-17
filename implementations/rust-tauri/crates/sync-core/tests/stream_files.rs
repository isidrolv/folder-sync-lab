use sha2::{Digest, Sha256};
use std::{
    fs::{self, OpenOptions},
    io::Read,
};
use sync_core::{
    stream::{copy_to_unpublished, Phase},
    RunControl,
};

#[test]
fn copies_real_file_in_blocks_and_preserves_existing_destination() {
    let dir = tempfile::tempdir().unwrap();
    let source_path = dir.path().join("source.bin");
    let target_path = dir.path().join("existing.bin");
    let temporary_path = dir.path().join("temporary.bin");
    let content = vec![42_u8; 3 * 1024 * 1024 + 7];
    fs::write(&source_path, &content).unwrap();
    fs::write(&target_path, b"original destination").unwrap();
    let mut source = fs::File::open(&source_path).unwrap();
    let mut temp = OpenOptions::new()
        .create_new(true)
        .read(true)
        .write(true)
        .open(&temporary_path)
        .unwrap();
    let hash = format!("{:x}", Sha256::digest(&content));
    let mut events = Vec::new();
    let copied = copy_to_unpublished(
        &mut source,
        &mut temp,
        content.len() as u64,
        &hash,
        &RunControl::default(),
        |event| events.push(event),
    )
    .unwrap();
    temp.sync_all().unwrap();
    assert_eq!(copied.bytes, content.len() as u64);
    assert_eq!(fs::read(&temporary_path).unwrap(), content);
    assert_eq!(fs::read(&target_path).unwrap(), b"original destination");
    assert_eq!(
        events.iter().filter(|e| e.phase == Phase::Copying).count(),
        4
    );
    assert_eq!(
        events
            .iter()
            .rfind(|e| e.phase == Phase::Verifying)
            .unwrap()
            .bytes,
        copied.bytes
    );
}

#[test]
fn cancel_real_file_transfer_does_not_publish_destination() {
    let dir = tempfile::tempdir().unwrap();
    let source_path = dir.path().join("source.bin");
    let target_path = dir.path().join("destination.bin");
    let temporary_path = dir.path().join("temporary.bin");
    let content = vec![91_u8; 3 * 1024 * 1024];
    fs::write(&source_path, &content).unwrap();
    fs::write(&target_path, b"original").unwrap();
    let mut source = fs::File::open(&source_path).unwrap();
    let mut temp = OpenOptions::new()
        .create_new(true)
        .read(true)
        .write(true)
        .open(&temporary_path)
        .unwrap();
    let control = RunControl::default();
    let result = copy_to_unpublished(
        &mut source,
        &mut temp,
        content.len() as u64,
        &format!("{:x}", Sha256::digest(&content)),
        &control,
        |event| {
            if event.phase == Phase::Copying {
                control.cancel();
            }
        },
    );
    assert!(result.is_err());
    assert_eq!(fs::read(&target_path).unwrap(), b"original");
    assert!(fs::metadata(&temporary_path).unwrap().len() < content.len() as u64);
}

struct BrokenReader;
impl Read for BrokenReader {
    fn read(&mut self, _: &mut [u8]) -> std::io::Result<usize> {
        Err(std::io::Error::other("injected source failure"))
    }
}
#[test]
fn failed_read_propagates_without_publishing_destination() {
    let dir = tempfile::tempdir().unwrap();
    let target = dir.path().join("destination.bin");
    fs::write(&target, b"safe").unwrap();
    let path = dir.path().join("temp.bin");
    let mut temp = OpenOptions::new()
        .create_new(true)
        .read(true)
        .write(true)
        .open(path)
        .unwrap();
    let result = copy_to_unpublished(
        &mut BrokenReader,
        &mut temp,
        0,
        "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
        &RunControl::default(),
        |_| {},
    );
    assert!(result.is_err());
    assert_eq!(fs::read(target).unwrap(), b"safe");
}
