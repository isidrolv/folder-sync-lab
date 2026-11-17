//! Stream into an already-created, unpublished temporary destination.
//! This primitive DOES NOT create, publish, sync, journal, or clean up a file.
//! Callers must supply a new, exclusive, private empty temporary on the same
//! destination volume and must not expose it as a finished copy.
use crate::{RunControl, SyncError};
use sha2::{Digest, Sha256};
use std::io::{Read, Seek, SeekFrom, Write};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Phase {
    Copying,
    Verifying,
}
#[derive(Debug, Clone, Copy)]
pub struct Progress {
    pub phase: Phase,
    pub bytes: u64,
    pub total: u64,
}
#[derive(Debug, Clone, Copy)]
pub struct VerifiedCopy {
    pub bytes: u64,
}

pub fn copy_to_unpublished<R: Read, W: Read + Write + Seek>(
    source: &mut R,
    temporary: &mut W,
    expected_bytes: u64,
    expected_hash: &str,
    control: &RunControl,
    mut emit: impl FnMut(Progress),
) -> Result<VerifiedCopy, SyncError> {
    control.checkpoint()?;
    if expected_hash.len() != 64
        || !expected_hash
            .bytes()
            .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
    {
        return Err(SyncError::Changed("Invalid expected SHA-256".into()));
    }
    if temporary.seek(SeekFrom::End(0))? != 0 {
        return Err(SyncError::Changed(
            "Temporary destination must be empty".into(),
        ));
    }
    temporary.seek(SeekFrom::Start(0))?;
    let mut buffer = vec![0_u8; 1024 * 1024];
    let mut source_hash = Sha256::new();
    let mut bytes = 0_u64;
    loop {
        control.checkpoint()?;
        let n = source.read(&mut buffer)?;
        if n == 0 {
            break;
        }
        bytes = bytes
            .checked_add(n as u64)
            .ok_or_else(|| SyncError::Changed("Source size overflow".into()))?;
        if bytes > expected_bytes {
            return Err(SyncError::Changed("Source grew after preview".into()));
        }
        temporary.write_all(&buffer[..n])?;
        source_hash.update(&buffer[..n]);
        emit(Progress {
            phase: Phase::Copying,
            bytes,
            total: expected_bytes,
        });
    }
    if bytes != expected_bytes || format!("{:x}", source_hash.finalize()) != expected_hash {
        return Err(SyncError::Changed(
            "Source content changed after preview".into(),
        ));
    }
    control.checkpoint()?;
    temporary.flush()?;
    temporary.seek(SeekFrom::Start(0))?;
    let mut verification_hash = Sha256::new();
    let mut verified = 0_u64;
    loop {
        control.checkpoint()?;
        let n = temporary.read(&mut buffer)?;
        if n == 0 {
            break;
        }
        verified = verified
            .checked_add(n as u64)
            .ok_or_else(|| SyncError::Changed("Temporary size overflow".into()))?;
        if verified > expected_bytes {
            return Err(SyncError::Changed(
                "Temporary grew during verification".into(),
            ));
        }
        verification_hash.update(&buffer[..n]);
        emit(Progress {
            phase: Phase::Verifying,
            bytes: verified,
            total: expected_bytes,
        });
    }
    if verified != expected_bytes || format!("{:x}", verification_hash.finalize()) != expected_hash
    {
        return Err(SyncError::Changed(
            "Temporary content failed verification".into(),
        ));
    }
    control.checkpoint()?;
    Ok(VerifiedCopy { bytes })
}
