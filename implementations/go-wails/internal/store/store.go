// Package store persists profiles, runs, baselines and the durable operation journal
// in a local SQLite database owned by this implementation.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/planner"
	"folder-sync-lab/go-wails/internal/syncerr"
)

const (
	// ApplicationID identifies databases owned by this Go implementation.
	// It is intentionally different from the Rust reference (1179864130) so the Go port
	// never adopts or mutates another implementation's SQLite file even if pointed at it.
	ApplicationID int64 = 1179864131
	// SchemaVersion is the current schema version (profiles, runs, baseline, journal).
	SchemaVersion int64 = 3
)

// Store wraps one SQLite database file.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens (creating or migrating) the SQLite database at path.
// Foreign databases or future schema versions are rejected instead of adopted.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, syncerr.InvalidRoot("Database path cannot be empty")
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, syncerr.Database(err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, syncerr.Database(err)
	}
	// A single connection keeps per-connection PRAGMAs (foreign_keys, synchronous, busy_timeout)
	// in effect and serializes access inside this process.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	closeOnError := func(err error) (*Store, error) {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		return closeOnError(syncerr.Database(err))
	}
	var application, version int64
	if err := db.QueryRow("PRAGMA application_id").Scan(&application); err != nil {
		return closeOnError(syncerr.Database(err))
	}
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return closeOnError(syncerr.Database(err))
	}
	var tables int64
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'").Scan(&tables); err != nil {
		return closeOnError(syncerr.Database(err))
	}
	fresh := application == 0 && version == 0 && tables == 0
	if !fresh && (application != ApplicationID || version < 1 || version > SchemaVersion) {
		return closeOnError(syncerr.Unsupported("Unknown database owner or unsupported schema version"))
	}
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		return closeOnError(syncerr.Database(err))
	}

	tx, err := db.Begin()
	if err != nil {
		return closeOnError(syncerr.Database(err))
	}
	migrate := func() error {
		if version == 0 {
			if _, err := tx.Exec("CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);"); err != nil {
				return err
			}
		}
		if version < 2 {
			if _, err := tx.Exec(`CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id));
				CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id, relative_path));`); err != nil {
				return err
			}
		}
		if version < 3 {
			if _, err := tx.Exec(`CREATE TABLE journal(operation_id TEXT PRIMARY KEY NOT NULL, run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE, data TEXT NOT NULL, stage INTEGER NOT NULL CHECK(stage BETWEEN 0 AND 3));
				CREATE INDEX journal_run_idx ON journal(run_id);`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA application_id = %d", ApplicationID)); err != nil {
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := migrate(); err != nil {
		_ = tx.Rollback()
		return closeOnError(syncerr.Database(err))
	}
	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode = WAL").Scan(&journalMode); err != nil {
		return closeOnError(syncerr.Database(err))
	}
	if _, err := db.Exec("PRAGMA synchronous = FULL"); err != nil {
		return closeOnError(syncerr.Database(err))
	}
	return &Store{db: db, path: path}, nil
}

// Close releases the database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// SaveProfile inserts or updates a profile. Changing an existing profile is refused
// while recovery operations are pending; otherwise it invalidates the old baseline and runs.
func (s *Store) SaveProfile(profile model.Profile) error {
	profile.Mode = model.NormalizeMode(profile.Mode)
	if strings.TrimSpace(profile.ID) == "" ||
		strings.TrimSpace(profile.LeftVolume) == "" ||
		strings.TrimSpace(profile.RightVolume) == "" ||
		!filepath.IsAbs(profile.LeftPath) ||
		!filepath.IsAbs(profile.RightPath) ||
		!model.IsValidMode(profile.Mode) {
		return syncerr.InvalidRoot("Profile needs an id, absolute paths and volume identities")
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return syncerr.Serialization(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return syncerr.Database(err)
	}
	defer tx.Rollback()

	var oldData string
	loadErr := tx.QueryRow("SELECT data FROM profiles WHERE id=?1", profile.ID).Scan(&oldData)
	if loadErr != nil && !errors.Is(loadErr, sql.ErrNoRows) {
		return syncerr.Database(loadErr)
	}
	if loadErr == nil {
		var old model.Profile
		if err := json.Unmarshal([]byte(oldData), &old); err != nil {
			return syncerr.Serialization(err)
		}
		old.Mode = model.NormalizeMode(old.Mode)
		if old != profile {
			var pending int64
			if err := tx.QueryRow("SELECT count(*) FROM journal j JOIN runs r ON j.run_id=r.id WHERE r.profile_id=?1 AND j.stage<3", profile.ID).Scan(&pending); err != nil {
				return syncerr.Database(err)
			}
			if pending != 0 {
				return syncerr.Changed("Profile has pending recovery operations")
			}
			if _, err := tx.Exec("DELETE FROM baseline WHERE profile_id=?1", profile.ID); err != nil {
				return syncerr.Database(err)
			}
			if _, err := tx.Exec("DELETE FROM runs WHERE profile_id=?1", profile.ID); err != nil {
				return syncerr.Database(err)
			}
		}
	}
	if _, err := tx.Exec("INSERT INTO profiles(id,data) VALUES(?1,?2) ON CONFLICT(id) DO UPDATE SET data=excluded.data", profile.ID, string(data)); err != nil {
		return syncerr.Database(err)
	}
	if err := tx.Commit(); err != nil {
		return syncerr.Database(err)
	}
	return nil
}

// LoadProfile returns the profile or nil when it does not exist.
func (s *Store) LoadProfile(id string) (*model.Profile, error) {
	var data string
	err := s.db.QueryRow("SELECT data FROM profiles WHERE id=?1", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, syncerr.Database(err)
	}
	var profile model.Profile
	if err := json.Unmarshal([]byte(data), &profile); err != nil {
		return nil, syncerr.Serialization(err)
	}
	profile.Mode = model.NormalizeMode(profile.Mode)
	return &profile, nil
}

// BeginRun starts a run for profile unless the profile is missing or has pending recovery.
func (s *Store) BeginRun(runID, profileID string) error {
	if strings.TrimSpace(runID) == "" {
		return syncerr.Changed("Run id cannot be empty")
	}
	result, err := s.db.Exec(`INSERT INTO runs(id,profile_id)
		SELECT ?1, p.id FROM profiles p
		WHERE p.id=?2 AND NOT EXISTS (
			SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id WHERE r.profile_id=p.id AND j.stage<3
		)`, runID, profileID)
	if err != nil {
		return syncerr.Database(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return syncerr.Database(err)
	}
	if affected != 1 {
		return syncerr.Changed("Profile missing or has pending recovery")
	}
	return nil
}

// RunProfile returns the profile id owning runID, or an error when the run is unknown.
func (s *Store) RunProfile(runID string) (string, error) {
	var profileID string
	err := s.db.QueryRow("SELECT profile_id FROM runs WHERE id=?1", runID).Scan(&profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", syncerr.Changed("Unknown or invalidated run")
	}
	if err != nil {
		return "", syncerr.Database(err)
	}
	return profileID, nil
}

// LoadBaseline returns the persisted verified baseline for a profile.
func (s *Store) LoadBaseline(profileID string) (model.Baseline, error) {
	profile, err := s.LoadProfile(profileID)
	if err != nil {
		return model.Baseline{}, err
	}
	if profile == nil {
		return model.Baseline{}, syncerr.Changed("Profile no longer exists")
	}
	rows, err := s.db.Query("SELECT relative_path,hash FROM baseline WHERE profile_id=?1 ORDER BY relative_path", profileID)
	if err != nil {
		return model.Baseline{}, syncerr.Database(err)
	}
	defer rows.Close()
	result := model.NewBaseline()
	for rows.Next() {
		var path string
		var hash sql.NullString
		if err := rows.Scan(&path, &hash); err != nil {
			return model.Baseline{}, syncerr.Database(err)
		}
		if hash.Valid {
			value := hash.String
			result.Hashes[path] = &value
		} else {
			result.Hashes[path] = nil
		}
	}
	if err := rows.Err(); err != nil {
		return model.Baseline{}, syncerr.Database(err)
	}
	return result, nil
}

// VerifiedEntry is a safe path whose content was verified identical on both sides
// (or verified absent on both sides when Hash is nil).
type VerifiedEntry struct {
	RelativePath string
	Hash         *string
}

// MatchingEntry constructs a VerifiedEntry, rejecting disagreement, unsafe paths and invalid hashes.
func MatchingEntry(path string, left, right *string) (VerifiedEntry, error) {
	if !model.EqualHashPtr(left, right) || !planner.ValidPath(path) {
		return VerifiedEntry{}, syncerr.Changed("Baseline entry must be safe and identical on both sides")
	}
	if left != nil && !model.ValidSHA256(*left) {
		return VerifiedEntry{}, syncerr.Changed("Baseline entry must be safe and identical on both sides")
	}
	return VerifiedEntry{RelativePath: path, Hash: model.CloneHashPtr(left)}, nil
}

func validateVerified(entry VerifiedEntry) error {
	if !planner.ValidPath(entry.RelativePath) {
		return syncerr.Changed("Baseline entry path is unsafe")
	}
	if entry.Hash != nil && !model.ValidSHA256(*entry.Hash) {
		return syncerr.Changed("Baseline entry hash is invalid")
	}
	return nil
}

func (s *Store) upsertBaseline(tx *sql.Tx, profileID, path string, hash *string) error {
	var value any
	if hash != nil {
		value = *hash
	}
	_, err := tx.Exec(`INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?1,?2,?3)
		ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash`, profileID, path, value)
	return err
}

// CommitVerified atomically stores verified baseline entries for a run.
// Rows are only written when the run is current for its profile and no journal is pending.
func (s *Store) CommitVerified(runID string, entries []VerifiedEntry) error {
	for _, entry := range entries {
		if err := validateVerified(entry); err != nil {
			return err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return syncerr.Database(err)
	}
	defer tx.Rollback()

	var profileID string
	err = tx.QueryRow("SELECT profile_id FROM runs WHERE id=?1", runID).Scan(&profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return syncerr.Changed("Unknown or invalidated run")
	}
	if err != nil {
		return syncerr.Database(err)
	}
	var blocked int64
	if err := tx.QueryRow(`SELECT
		EXISTS(SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id WHERE r.profile_id=?1 AND j.stage<3)
		OR EXISTS(SELECT 1 FROM runs newer WHERE newer.profile_id=?1 AND newer.rowid > (SELECT rowid FROM runs WHERE id=?2))`,
		profileID, runID).Scan(&blocked); err != nil {
		return syncerr.Database(err)
	}
	if blocked != 0 {
		return syncerr.Changed("Run is stale or recovery is pending")
	}
	for _, entry := range entries {
		if err := s.upsertBaseline(tx, profileID, entry.RelativePath, entry.Hash); err != nil {
			return syncerr.Database(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return syncerr.Database(err)
	}
	return nil
}

// JournalStage tracks the durable publication protocol for each file operation.
type JournalStage int

const (
	StageIntent            JournalStage = 0
	StageTemporaryVerified JournalStage = 1
	StagePublished         JournalStage = 2
	StageFinalized         JournalStage = 3
)

// JournalIntent is the durable record of one copy/replace operation.
type JournalIntent struct {
	OperationID    string       `json:"operation_id"`
	RunID          string       `json:"run_id"`
	RelativePath   string       `json:"relative_path"`
	TemporaryPath  string       `json:"temporary_path"`
	ExpectedSHA256 string       `json:"expected_sha256"`
	Stage          JournalStage `json:"stage"`
}

func inInternalArea(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return strings.EqualFold(first, planner.InternalDirName)
}

// RecordIntent stores the intent before a temporary file can be created or published.
func (s *Store) RecordIntent(intent JournalIntent) error {
	if strings.TrimSpace(intent.OperationID) == "" ||
		strings.TrimSpace(intent.RunID) == "" ||
		intent.Stage != StageIntent ||
		!planner.ValidPath(intent.RelativePath) ||
		!planner.ValidTemporaryPath(intent.TemporaryPath) ||
		strings.EqualFold(intent.RelativePath, intent.TemporaryPath) ||
		!inInternalArea(intent.TemporaryPath) ||
		!model.ValidSHA256(intent.ExpectedSHA256) {
		return syncerr.Changed("Invalid journal intent")
	}
	data, err := json.Marshal(intent)
	if err != nil {
		return syncerr.Serialization(err)
	}
	result, err := s.db.Exec(`INSERT INTO journal(operation_id, run_id, data, stage)
		SELECT ?1, r.id, ?3, 0 FROM runs r
		WHERE r.id=?2
		  AND r.rowid=(SELECT MAX(newer.rowid) FROM runs newer WHERE newer.profile_id=r.profile_id)
		  AND NOT EXISTS (SELECT 1 FROM journal j JOIN runs previous ON previous.id=j.run_id WHERE previous.profile_id=r.profile_id AND j.stage<3)`,
		intent.OperationID, intent.RunID, string(data))
	if err != nil {
		return syncerr.Database(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return syncerr.Database(err)
	}
	if affected != 1 {
		return syncerr.Changed("Run missing or profile has pending recovery")
	}
	return nil
}

// AdvanceIntent moves an intent one stage forward (Intent -> TemporaryVerified -> Published).
func (s *Store) AdvanceIntent(id string, from, to JournalStage) error {
	if to != from+1 || from < StageIntent || to > StagePublished || to == StageFinalized {
		return syncerr.Changed("Invalid journal transition")
	}
	result, err := s.db.Exec("UPDATE journal SET stage=?1 WHERE operation_id=?2 AND stage=?3", int64(to), id, int64(from))
	if err != nil {
		return syncerr.Database(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return syncerr.Database(err)
	}
	if affected != 1 {
		return syncerr.Changed("Journal state changed or operation not found")
	}
	return nil
}

// PendingIntents returns every non-finalized intent for a profile (stage < Finalized).
func (s *Store) PendingIntents(profileID string) ([]JournalIntent, error) {
	rows, err := s.db.Query(`SELECT j.data, j.stage FROM journal j JOIN runs r ON j.run_id=r.id
		WHERE r.profile_id=?1 AND j.stage<3 ORDER BY j.operation_id`, profileID)
	if err != nil {
		return nil, syncerr.Database(err)
	}
	defer rows.Close()
	intents := []JournalIntent{}
	for rows.Next() {
		var data string
		var stage int64
		if err := rows.Scan(&data, &stage); err != nil {
			return nil, syncerr.Database(err)
		}
		var intent JournalIntent
		if err := json.Unmarshal([]byte(data), &intent); err != nil {
			return nil, syncerr.Serialization(err)
		}
		switch stage {
		case 0:
			intent.Stage = StageIntent
		case 1:
			intent.Stage = StageTemporaryVerified
		case 2:
			intent.Stage = StagePublished
		default:
			return nil, syncerr.Changed("Invalid journal state")
		}
		intents = append(intents, intent)
	}
	if err := rows.Err(); err != nil {
		return nil, syncerr.Database(err)
	}
	return intents, nil
}

// HasPending reports whether the profile has non-finalized journal intents.
func (s *Store) HasPending(profileID string) (bool, error) {
	intents, err := s.PendingIntents(profileID)
	if err != nil {
		return false, err
	}
	return len(intents) > 0, nil
}

// FinalizeIntent atomically records the verified baseline hash and marks the intent finalized.
func (s *Store) FinalizeIntent(id string, verified VerifiedEntry) error {
	if err := validateVerified(verified); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return syncerr.Database(err)
	}
	defer tx.Rollback()

	var data, profileID string
	err = tx.QueryRow(`SELECT j.data, r.profile_id FROM journal j JOIN runs r ON r.id=j.run_id
		WHERE j.operation_id=?1 AND j.stage=2`, id).Scan(&data, &profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return syncerr.Changed("Operation is not published")
	}
	if err != nil {
		return syncerr.Database(err)
	}
	var intent JournalIntent
	if err := json.Unmarshal([]byte(data), &intent); err != nil {
		return syncerr.Serialization(err)
	}
	if verified.RelativePath != intent.RelativePath || verified.Hash == nil || *verified.Hash != intent.ExpectedSHA256 {
		return syncerr.Changed("Verified result does not match intent")
	}
	if err := s.upsertBaseline(tx, profileID, verified.RelativePath, verified.Hash); err != nil {
		return syncerr.Database(err)
	}
	result, err := tx.Exec("UPDATE journal SET stage=3 WHERE operation_id=?1 AND stage=2", id)
	if err != nil {
		return syncerr.Database(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return syncerr.Database(err)
	}
	if affected != 1 {
		return syncerr.Changed("Journal state changed or operation not found")
	}
	if err := tx.Commit(); err != nil {
		return syncerr.Database(err)
	}
	return nil
}

// AbandonIntent removes an intent that never reached publication (stage Intent or TemporaryVerified).
// Published intents can never be abandoned; they require reconciliation and block new runs.
func (s *Store) AbandonIntent(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return syncerr.Database(err)
	}
	defer tx.Rollback()
	result, err := tx.Exec("DELETE FROM journal WHERE operation_id=?1 AND stage<2", id)
	if err != nil {
		return syncerr.Database(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return syncerr.Database(err)
	}
	if affected != 1 {
		return syncerr.Changed("Operation is not abandonable")
	}
	if err := tx.Commit(); err != nil {
		return syncerr.Database(err)
	}
	return nil
}
