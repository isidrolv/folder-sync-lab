use crate::{Baseline, SyncError, SyncMode};
use rusqlite::{params, Connection, OptionalExtension};
use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};

const APPLICATION_ID: i64 = 1_179_864_130;
const SCHEMA_VERSION: i64 = 3;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Profile {
    pub id: String,
    pub left_path: PathBuf,
    pub right_path: PathBuf,
    pub left_volume: String,
    pub right_volume: String,
    #[serde(default)]
    pub mode: SyncMode,
}
impl Profile {
    pub fn new(
        id: String,
        left_path: PathBuf,
        right_path: PathBuf,
        left_volume: String,
        right_volume: String,
    ) -> Self {
        Self {
            id,
            left_path,
            right_path,
            left_volume,
            right_volume,
            mode: SyncMode::OneWay,
        }
    }
}

/// Content equality checked by the caller; construction rejects disagreement and unsafe paths.
/// This is not a disk-verification capability: the future executor must hash the real files.
#[derive(Debug, Clone)]
pub struct VerifiedEntry {
    relative_path: String,
    hash: Option<String>,
}
impl VerifiedEntry {
    pub fn matching(
        path: &str,
        left: Option<&str>,
        right: Option<&str>,
    ) -> Result<Self, SyncError> {
        let valid_hash = left.is_none_or(|hash| {
            hash.len() == 64
                && hash
                    .bytes()
                    .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
        });
        if left != right || !valid_hash || !crate::planner::valid_path(path) {
            return Err(SyncError::Changed(
                "Baseline entry must be safe and identical on both sides".into(),
            ));
        }
        Ok(Self {
            relative_path: path.into(),
            hash: left.map(str::to_owned),
        })
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub enum JournalStage {
    Intent,
    TemporaryVerified,
    Published,
    Finalized,
}
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct JournalIntent {
    pub operation_id: String,
    pub run_id: String,
    pub relative_path: String,
    pub temporary_path: String,
    pub expected_sha256: String,
    pub stage: JournalStage,
}
pub struct Store {
    connection: Connection,
}
impl Store {
    /// Finalize a published operation and persist its verified baseline atomically.
    pub fn finalize_intent(&self, id: &str, verified: &VerifiedEntry) -> Result<(), SyncError> {
        let transaction = rusqlite::Transaction::new_unchecked(
            &self.connection,
            rusqlite::TransactionBehavior::Immediate,
        )?;
        let row: Option<(String, String)> = transaction.query_row("SELECT j.data,r.profile_id FROM journal j JOIN runs r ON r.id=j.run_id WHERE j.operation_id=?1 AND j.stage=2", [id], |r| Ok((r.get(0)?, r.get(1)?))).optional()?;
        let (data, profile) =
            row.ok_or_else(|| SyncError::Changed("Operation is not published".into()))?;
        let intent: JournalIntent = serde_json::from_str(&data)?;
        if verified.relative_path != intent.relative_path
            || verified.hash.as_deref() != Some(&intent.expected_sha256)
        {
            return Err(SyncError::Changed(
                "Verified result does not match intent".into(),
            ));
        }
        transaction.execute("INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?1,?2,?3) ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash", params![profile,verified.relative_path,verified.hash])?;
        transaction.execute(
            "UPDATE journal SET stage=3 WHERE operation_id=?1 AND stage=2",
            [id],
        )?;
        transaction.commit()?;
        Ok(())
    }
    /// Record intended work before it can publish anything. This API alone does not perform recovery.
    pub fn record_intent(&self, intent: &JournalIntent) -> Result<(), SyncError> {
        let temporary = std::path::Path::new(&intent.temporary_path);
        let in_internal_area = temporary
            .components()
            .next()
            .is_some_and(|c| c.as_os_str().eq_ignore_ascii_case(".folder-sync-lab"));
        let hash = &intent.expected_sha256;
        if intent.operation_id.trim().is_empty()
            || intent.run_id.trim().is_empty()
            || intent.stage != JournalStage::Intent
            || !crate::planner::valid_path(&intent.relative_path)
            || !crate::planner::valid_temporary_path(&intent.temporary_path)
            || intent.relative_path.to_lowercase() == intent.temporary_path.to_lowercase()
            || !in_internal_area
            || hash.len() != 64
            || !hash
                .bytes()
                .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
        {
            return Err(SyncError::Changed("Invalid journal intent".into()));
        }
        let written = self.connection.execute("INSERT INTO journal(operation_id,run_id,data,stage)
            SELECT ?1, r.id, ?3, 0 FROM runs r WHERE r.id=?2 AND r.rowid=(SELECT MAX(newer.rowid) FROM runs newer WHERE newer.profile_id=r.profile_id) AND NOT EXISTS
            (SELECT 1 FROM journal j JOIN runs previous ON previous.id=j.run_id WHERE previous.profile_id=r.profile_id AND j.stage<3)",
            params![intent.operation_id, intent.run_id, serde_json::to_string(intent)?])?;
        if written != 1 {
            return Err(SyncError::Changed(
                "Run missing or profile has pending recovery".into(),
            ));
        }
        Ok(())
    }
    pub fn advance_intent(
        &self,
        id: &str,
        from: JournalStage,
        to: JournalStage,
    ) -> Result<(), SyncError> {
        let a = from as i64;
        let b = to as i64;
        if b != a + 1 || to == JournalStage::Finalized {
            return Err(SyncError::Changed("Invalid journal transition".into()));
        }
        let affected = self.connection.execute(
            "UPDATE journal SET stage=?1 WHERE operation_id=?2 AND stage=?3",
            params![b, id, a],
        )?;
        if affected != 1 {
            return Err(SyncError::Changed(
                "Journal state changed or operation not found".into(),
            ));
        }
        Ok(())
    }
    pub fn pending_intents(&self, profile_id: &str) -> Result<Vec<JournalIntent>, SyncError> {
        let mut statement = self.connection.prepare("SELECT j.data,j.stage FROM journal j JOIN runs r ON j.run_id=r.id WHERE r.profile_id=?1 AND j.stage<3 ORDER BY j.operation_id")?;
        let rows = statement.query_map([profile_id], |row| {
            Ok((row.get::<_, String>(0)?, row.get::<_, i64>(1)?))
        })?;
        let mut intents = Vec::new();
        for row in rows {
            let (data, stage) = row?;
            let mut intent: JournalIntent = serde_json::from_str(&data)?;
            intent.stage = match stage {
                0 => JournalStage::Intent,
                1 => JournalStage::TemporaryVerified,
                2 => JournalStage::Published,
                _ => return Err(SyncError::Changed("Invalid journal state".into())),
            };
            intents.push(intent);
        }
        Ok(intents)
    }
    pub fn open(path: &Path) -> Result<Self, SyncError> {
        let mut connection = Connection::open(path)?;
        connection.busy_timeout(std::time::Duration::from_secs(5))?;
        let application: i64 =
            connection.pragma_query_value(None, "application_id", |r| r.get(0))?;
        let version: i64 = connection.pragma_query_value(None, "user_version", |r| r.get(0))?;
        let tables: i64 = connection.query_row(
            "SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'",
            [],
            |r| r.get(0),
        )?;
        let fresh = application == 0 && version == 0 && tables == 0;
        if !fresh && (application != APPLICATION_ID || !(1..=SCHEMA_VERSION).contains(&version)) {
            return Err(SyncError::Unsupported(
                "Unknown database owner or unsupported schema version".into(),
            ));
        }
        connection.pragma_update(None, "foreign_keys", "ON")?;
        {
            let transaction = connection.transaction()?;
            if version == 0 {
                transaction.execute_batch(
                    "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);",
                )?;
            }
            if version < 2 {
                transaction.execute_batch("CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id));
                    CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id, relative_path));")?;
            }
            if version < 3 {
                transaction.execute_batch("CREATE TABLE journal(operation_id TEXT PRIMARY KEY NOT NULL, run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE, data TEXT NOT NULL, stage INTEGER NOT NULL CHECK(stage BETWEEN 0 AND 3)); CREATE INDEX journal_run_idx ON journal(run_id);")?;
            }
            transaction.pragma_update(None, "application_id", APPLICATION_ID)?;
            transaction.pragma_update(None, "user_version", SCHEMA_VERSION)?;
            transaction.commit()?;
        }
        connection.pragma_update(None, "journal_mode", "WAL")?;
        connection.pragma_update(None, "synchronous", "FULL")?;
        Ok(Self { connection })
    }
    pub fn save_profile(&self, profile: &Profile) -> Result<(), SyncError> {
        if profile.id.trim().is_empty()
            || profile.left_volume.is_empty()
            || profile.right_volume.is_empty()
            || !profile.left_path.is_absolute()
            || !profile.right_path.is_absolute()
        {
            return Err(SyncError::InvalidRoot(
                "Profile needs an id, absolute paths and volume identities".into(),
            ));
        }
        let transaction = rusqlite::Transaction::new_unchecked(
            &self.connection,
            rusqlite::TransactionBehavior::Immediate,
        )?;
        let old_data: Option<String> = transaction
            .query_row(
                "SELECT data FROM profiles WHERE id=?1",
                [&profile.id],
                |row| row.get(0),
            )
            .optional()?;
        let old: Option<Profile> = old_data
            .map(|data| serde_json::from_str(&data))
            .transpose()?;
        if old.as_ref().is_some_and(|old| old != profile) {
            let pending: i64 = transaction.query_row("SELECT count(*) FROM journal j JOIN runs r ON j.run_id=r.id WHERE r.profile_id=?1 AND j.stage<3", [&profile.id], |row| row.get(0))?;
            if pending != 0 {
                return Err(SyncError::Changed(
                    "Profile has pending recovery operations".into(),
                ));
            }
            transaction.execute("DELETE FROM baseline WHERE profile_id=?1", [&profile.id])?;
            transaction.execute("DELETE FROM runs WHERE profile_id=?1", [&profile.id])?;
        }
        transaction.execute("INSERT INTO profiles(id,data) VALUES(?1,?2) ON CONFLICT(id) DO UPDATE SET data=excluded.data",
            params![profile.id, serde_json::to_string(profile)?])?;
        transaction.commit()?;
        Ok(())
    }
    pub fn load_profile(&self, id: &str) -> Result<Option<Profile>, SyncError> {
        let data: Option<String> = self
            .connection
            .query_row("SELECT data FROM profiles WHERE id=?1", [id], |r| r.get(0))
            .optional()?;
        data.map(|data| serde_json::from_str(&data).map_err(SyncError::from))
            .transpose()
    }
    pub fn begin_run(&self, run: &str, profile: &str) -> Result<(), SyncError> {
        if run.trim().is_empty() {
            return Err(SyncError::Changed("Run id cannot be empty".into()));
        }
        let inserted = self.connection.execute(
            "INSERT INTO runs(id,profile_id) SELECT ?1,p.id FROM profiles p WHERE p.id=?2 AND NOT EXISTS (SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id WHERE r.profile_id=p.id AND j.stage<3)",
            params![run, profile],
        )?;
        if inserted != 1 {
            return Err(SyncError::Changed(
                "Profile missing or has pending recovery".into(),
            ));
        }
        Ok(())
    }
    pub fn load_baseline(&self, id: &str) -> Result<Baseline, SyncError> {
        if self.load_profile(id)?.is_none() {
            return Err(SyncError::Changed("Profile no longer exists".into()));
        }
        let mut statement = self.connection.prepare(
            "SELECT relative_path,hash FROM baseline WHERE profile_id=?1 ORDER BY relative_path",
        )?;
        let pairs = statement.query_map([id], |row| {
            Ok((row.get::<_, String>(0)?, row.get::<_, Option<String>>(1)?))
        })?;
        let mut result = Baseline::default();
        for pair in pairs {
            let (path, hash) = pair?;
            result.hashes.insert(path, hash);
        }
        Ok(result)
    }
    pub fn commit_verified(&self, run: &str, entries: &[VerifiedEntry]) -> Result<(), SyncError> {
        let transaction = rusqlite::Transaction::new_unchecked(
            &self.connection,
            rusqlite::TransactionBehavior::Immediate,
        )?;
        let profile: Option<String> = transaction
            .query_row("SELECT profile_id FROM runs WHERE id=?1", [run], |r| {
                r.get(0)
            })
            .optional()?;
        let profile =
            profile.ok_or_else(|| SyncError::Changed("Unknown or invalidated run".into()))?;
        let blocked: i64 = transaction.query_row("SELECT EXISTS(SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id WHERE r.profile_id=?1 AND j.stage<3) OR EXISTS(SELECT 1 FROM runs newer WHERE newer.profile_id=?1 AND newer.rowid > (SELECT rowid FROM runs WHERE id=?2))", params![profile,run], |r| r.get(0))?;
        if blocked != 0 {
            return Err(SyncError::Changed(
                "Run is stale or recovery is pending".into(),
            ));
        }
        for entry in entries {
            transaction.execute(
                "INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?1,?2,?3)
                ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash",
                params![profile, entry.relative_path, entry.hash],
            )?;
        }
        transaction.commit()?;
        Ok(())
    }
}
