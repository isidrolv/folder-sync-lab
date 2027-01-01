package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"folder-sync-lab/go-wails/internal/model"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func strPtr(s string) *string { return &s }

func testProfile() model.Profile {
	return model.NewProfile("profile-1", `C:\left`, `D:\right`, "volume-a", "volume-b")
}

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dbPath
}

func rawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		t.Fatalf("raw pragma: %v", err)
	}
	return db
}

func mustMatching(t *testing.T, path string, left, right *string) VerifiedEntry {
	t.Helper()
	entry, err := MatchingEntry(path, left, right)
	if err != nil {
		t.Fatalf("MatchingEntry(%q): %v", path, err)
	}
	return entry
}

func TestProfileRoundtrip(t *testing.T) {
	s, dbPath := openTestStore(t)
	p := testProfile()
	if err := s.SaveProfile(p); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	loaded, err := reopened.LoadProfile(p.ID)
	if err != nil || loaded == nil || *loaded != p {
		t.Fatalf("profile roundtrip mismatch: %+v err=%v", loaded, err)
	}
	var application, version int64
	var journalMode string
	if err := reopened.db.QueryRow("PRAGMA application_id").Scan(&application); err != nil {
		t.Fatal(err)
	}
	if err := reopened.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := reopened.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if application != ApplicationID || version != SchemaVersion || !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("unexpected pragmas: app=%d version=%d journal=%q", application, version, journalMode)
	}
}

func TestNewProfileDefaultsOneWay(t *testing.T) {
	s, _ := openTestStore(t)
	p := testProfile()
	p.Mode = ""
	if err := s.SaveProfile(p); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := s.LoadProfile(p.ID)
	if err != nil || loaded == nil || loaded.Mode != model.OneWay {
		t.Fatalf("mode should default to one_way: %+v err=%v", loaded, err)
	}
	// A legacy JSON document without "mode" must also load as one_way.
	legacy := `{"id":"legacy","left_path":"C:\\a","right_path":"D:\\b","left_volume":"va","right_volume":"vb"}`
	if _, err := s.db.Exec("INSERT INTO profiles(id,data) VALUES('legacy', ?)", legacy); err != nil {
		t.Fatalf("insert legacy: %v", err)
	}
	loaded, err = s.LoadProfile("legacy")
	if err != nil || loaded == nil || loaded.Mode != model.OneWay {
		t.Fatalf("legacy profile must default to one_way: %+v err=%v", loaded, err)
	}
}

func TestFailedEntryNeverUpdatesBaseline(t *testing.T) {
	s, _ := openTestStore(t)
	p := testProfile()
	if err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRun("run-1", p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := MatchingEntry("x.txt", strPtr(hashA), strPtr(hashB)); err == nil {
		t.Fatal("disagreeing hashes must be rejected")
	}
	if _, err := MatchingEntry("../escape", strPtr(hashA), strPtr(hashA)); err == nil {
		t.Fatal("unsafe path must be rejected")
	}
	if _, err := s.LoadBaseline(p.ID); err != nil {
		t.Fatalf("load baseline: %v", err)
	}
	baseline, _ := s.LoadBaseline(p.ID)
	if len(baseline.Hashes) != 0 {
		t.Fatalf("baseline must stay empty: %v", baseline.Hashes)
	}
}

func TestCommitVerifiedIsScopedToRunProfile(t *testing.T) {
	s, _ := openTestStore(t)
	p := testProfile()
	_ = s.SaveProfile(p)
	_ = s.BeginRun("run-1", p.ID)
	entry := mustMatching(t, "x.txt", strPtr(hashA), strPtr(hashA))
	if err := s.CommitVerified("unknown-run", []VerifiedEntry{entry}); err == nil {
		t.Fatal("unknown run must be rejected")
	}
	if err := s.CommitVerified("run-1", []VerifiedEntry{entry}); err != nil {
		t.Fatalf("commit: %v", err)
	}
	baseline, err := s.LoadBaseline(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if baseline.Hashes["x.txt"] == nil || *baseline.Hashes["x.txt"] != hashA {
		t.Fatalf("baseline missing entry: %v", baseline.Hashes)
	}
}

func TestSchemaUpgradePreservesProfile(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	p := testProfile()
	data, _ := json.Marshal(p)
	db := rawDB(t, dbPath)
	if _, err := db.Exec("PRAGMA application_id = 1179864131; PRAGMA user_version = 1; CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);"); err != nil {
		t.Fatalf("create v1: %v", err)
	}
	if _, err := db.Exec("INSERT INTO profiles(id,data) VALUES(?,?)", p.ID, string(data)); err != nil {
		t.Fatalf("insert v1: %v", err)
	}
	db.Close()

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open v1: %v", err)
	}
	defer s.Close()
	loaded, err := s.LoadProfile(p.ID)
	if err != nil || loaded == nil || *loaded != p {
		t.Fatalf("profile lost during upgrade: %+v err=%v", loaded, err)
	}
	baseline, err := s.LoadBaseline(p.ID)
	if err != nil || len(baseline.Hashes) != 0 {
		t.Fatalf("baseline should be empty after upgrade: %+v err=%v", baseline, err)
	}
	_ = s.BeginRun("run-after-upgrade", p.ID)
}

func TestMigrationFromV2RetainsProfileAndExistingRun(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "v2.db")
	p := testProfile()
	data, _ := json.Marshal(p)
	db := rawDB(t, dbPath)
	if _, err := db.Exec(`PRAGMA application_id=1179864131; PRAGMA user_version=2;
		CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL,data TEXT NOT NULL);
		CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id));
		CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id,relative_path));`); err != nil {
		t.Fatalf("create v2: %v", err)
	}
	if _, err := db.Exec("INSERT INTO profiles VALUES(?,?)", p.ID, string(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO runs VALUES('run','profile-1')"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open v2: %v", err)
	}
	defer s.Close()
	loaded, _ := s.LoadProfile(p.ID)
	if loaded == nil || *loaded != p {
		t.Fatalf("profile lost: %+v", loaded)
	}
	intent := testIntent()
	if err := s.RecordIntent(intent); err != nil {
		t.Fatalf("record intent after v2 migration: %v", err)
	}
	pending, err := s.PendingIntents(p.ID)
	if err != nil || len(pending) != 1 || pending[0] != intent {
		t.Fatalf("pending intent mismatch: %+v err=%v", pending, err)
	}
}

func TestTwoStoresDoNotShareDatabase(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(filepath.Join(dir, "first.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(filepath.Join(dir, "second.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.SaveProfile(testProfile()); err != nil {
		t.Fatal(err)
	}
	loaded, err := second.LoadProfile("profile-1")
	if err != nil || loaded != nil {
		t.Fatalf("second database must not see first database data: %+v err=%v", loaded, err)
	}
}

func TestTransactionFailureRollsBackAllEntries(t *testing.T) {
	s, dbPath := openTestStore(t)
	p := testProfile()
	if err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRun("run-1", p.ID); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, dbPath)
	if _, err := db.Exec("CREATE TRIGGER simulated_disk_failure BEFORE INSERT ON baseline WHEN NEW.relative_path='fail.txt' BEGIN SELECT RAISE(ABORT, 'injected failure'); END;"); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	db.Close()
	entries := []VerifiedEntry{
		mustMatching(t, "first.txt", strPtr(hashA), strPtr(hashA)),
		mustMatching(t, "fail.txt", strPtr(hashB), strPtr(hashB)),
	}
	if err := s.CommitVerified("run-1", entries); err == nil {
		t.Fatal("injected failure must fail the transaction")
	}
	baseline, err := s.LoadBaseline(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(baseline.Hashes) != 0 {
		t.Fatalf("transaction must roll back all entries: %v", baseline.Hashes)
	}
}

func TestProfileChangeInvalidatesOldRunAndBaseline(t *testing.T) {
	s, _ := openTestStore(t)
	p := testProfile()
	if err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRun("run-1", p.ID); err != nil {
		t.Fatal(err)
	}
	entry := mustMatching(t, "x.txt", strPtr(hashA), strPtr(hashA))
	if err := s.CommitVerified("run-1", []VerifiedEntry{entry}); err != nil {
		t.Fatal(err)
	}
	p.RightVolume = "new-device"
	if err := s.SaveProfile(p); err != nil {
		t.Fatalf("save changed profile: %v", err)
	}
	baseline, err := s.LoadBaseline(p.ID)
	if err != nil || len(baseline.Hashes) != 0 {
		t.Fatalf("baseline must be cleared on profile change: %+v err=%v", baseline, err)
	}
	if err := s.CommitVerified("run-1", []VerifiedEntry{entry}); err == nil {
		t.Fatal("old run must be invalidated by profile change")
	}
}

func TestFutureOrForeignSchemaIsNotAdopted(t *testing.T) {
	dir := t.TempDir()
	foreignPath := filepath.Join(dir, "foreign.db")
	db := rawDB(t, foreignPath)
	if _, err := db.Exec("CREATE TABLE user_data(value TEXT);"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err := Open(foreignPath); err == nil {
		s.Close()
		t.Fatal("foreign database must be rejected")
	}

	futurePath := filepath.Join(dir, "future.db")
	db = rawDB(t, futurePath)
	if _, err := db.Exec("PRAGMA application_id = 1179864131; PRAGMA user_version = 999;"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err := Open(futurePath); err == nil {
		s.Close()
		t.Fatal("future schema version must be rejected")
	}

	// A database owned by the Rust reference implementation must not be adopted by the Go port.
	rustPath := filepath.Join(dir, "rust-reference.db")
	db = rawDB(t, rustPath)
	if _, err := db.Exec("PRAGMA application_id = 1179864130; PRAGMA user_version = 3; CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err := Open(rustPath); err == nil {
		s.Close()
		t.Fatal("another implementation's database must be rejected")
	}
}

func TestUnverifiedOrUnsafeEntryIsRejected(t *testing.T) {
	for _, path := range []string{"../escape", "C:/absolute", "NUL.txt", ".folder-sync-lab/x"} {
		if _, err := MatchingEntry(path, strPtr(hashA), strPtr(hashA)); err == nil {
			t.Errorf("unsafe path accepted: %q", path)
		}
	}
	if _, err := MatchingEntry("x.txt", strPtr("not a hash"), strPtr("not a hash")); err == nil {
		t.Fatal("invalid hash accepted")
	}
	if _, err := MatchingEntry("x.txt", strPtr(strings.Repeat("A", 64)), strPtr(strings.Repeat("A", 64))); err == nil {
		t.Fatal("uppercase hash accepted")
	}
}

func TestVerifiedAbsenceIsSavedWithoutFileOperations(t *testing.T) {
	s, _ := openTestStore(t)
	p := testProfile()
	_ = s.SaveProfile(p)
	_ = s.BeginRun("run-1", p.ID)
	entry := mustMatching(t, "gone.txt", nil, nil)
	if err := s.CommitVerified("run-1", []VerifiedEntry{entry}); err != nil {
		t.Fatalf("commit absence: %v", err)
	}
	baseline, err := s.LoadBaseline(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	value, ok := baseline.Hashes["gone.txt"]
	if !ok || value != nil {
		t.Fatalf("absence entry not stored as nil hash: %#v", baseline.Hashes)
	}
}

func testIntent() JournalIntent {
	return JournalIntent{
		OperationID:    "op-1",
		RunID:          "run",
		RelativePath:   "data/file.txt",
		TemporaryPath:  ".folder-sync-lab/tmp-1",
		ExpectedSHA256: hashA,
		Stage:          StageIntent,
	}
}

func journalFixture(t *testing.T) (*Store, string, model.Profile) {
	t.Helper()
	s, dbPath := openTestStore(t)
	p := testProfile()
	if err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRun("run", p.ID); err != nil {
		t.Fatal(err)
	}
	return s, dbPath, p
}

func TestIntentSurvivesRestartBeforeAnyWrite(t *testing.T) {
	s, dbPath, p := journalFixture(t)
	intent := testIntent()
	if err := s.RecordIntent(intent); err != nil {
		t.Fatalf("record intent: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	pending, err := reopened.PendingIntents(p.ID)
	if err != nil || len(pending) != 1 || pending[0] != intent {
		t.Fatalf("pending intent lost across restart: %+v err=%v", pending, err)
	}
}

func TestStageTransitionsAreOrderedAndDurable(t *testing.T) {
	s, dbPath, p := journalFixture(t)
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageIntent, StagePublished); err == nil {
		t.Fatal("skipping a stage must fail")
	}
	if err := s.AdvanceIntent("op-1", StageIntent, StageTemporaryVerified); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageIntent, StageTemporaryVerified); err == nil {
		t.Fatal("repeating a transition must fail")
	}
	_ = s.Close()
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0].Stage != StageTemporaryVerified {
		t.Fatalf("stage not durable: %+v", pending)
	}
	if err := s.AdvanceIntent("op-1", StageTemporaryVerified, StagePublished); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StagePublished, StageFinalized); err == nil {
		t.Fatal("finalization must go through FinalizeIntent")
	}
	pending, _ = s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0].Stage != StagePublished {
		t.Fatalf("expected published pending: %+v", pending)
	}
	wrong := mustMatching(t, "data/other.txt", strPtr(hashA), strPtr(hashA))
	if err := s.FinalizeIntent("op-1", wrong); err == nil {
		t.Fatal("mismatched verified entry must fail")
	}
	pending, _ = s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0].Stage != StagePublished {
		t.Fatalf("failed finalize must keep pending record: %+v", pending)
	}
	verified := mustMatching(t, "data/file.txt", strPtr(hashA), strPtr(hashA))
	if err := s.FinalizeIntent("op-1", verified); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	pending, _ = s.PendingIntents(p.ID)
	if len(pending) != 0 {
		t.Fatalf("intent should be finalized: %+v", pending)
	}
	baseline, _ := s.LoadBaseline(p.ID)
	if baseline.Hashes["data/file.txt"] == nil || *baseline.Hashes["data/file.txt"] != hashA {
		t.Fatalf("baseline not updated by finalize: %v", baseline.Hashes)
	}
}

func TestProfileCannotChangeWhileRecoveryIsPending(t *testing.T) {
	s, _, p := journalFixture(t)
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	p.RightVolume = "other"
	if err := s.SaveProfile(p); err == nil {
		t.Fatal("profile change must be refused while pending")
	}
	loaded, _ := s.LoadProfile(p.ID)
	if loaded == nil || loaded.RightVolume != "volume-b" {
		t.Fatalf("profile must stay unchanged: %+v", loaded)
	}
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0] != testIntent() {
		t.Fatalf("pending intent changed: %+v", pending)
	}
}

func TestOnlyOnePendingIntentPerProfilePreventsOverlap(t *testing.T) {
	s, _, p := journalFixture(t)
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRun("run-2", p.ID); err == nil {
		t.Fatal("new run must be blocked by pending intent")
	}
	second := testIntent()
	second.OperationID = "op-2"
	if err := s.RecordIntent(second); err == nil {
		t.Fatal("second pending intent must be rejected")
	}
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0] != testIntent() {
		t.Fatalf("pending set changed: %+v", pending)
	}
}

func TestPendingAndStaleRunsCannotChangeBaseline(t *testing.T) {
	s, _, p := journalFixture(t)
	v := mustMatching(t, "data/file.txt", strPtr(hashA), strPtr(hashA))
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitVerified("run", []VerifiedEntry{v}); err == nil {
		t.Fatal("commit must fail while journal is pending")
	}
	baseline, _ := s.LoadBaseline(p.ID)
	if len(baseline.Hashes) != 0 {
		t.Fatalf("baseline must stay empty: %v", baseline.Hashes)
	}
}

func TestStaleRunCannotChangeBaselineEvenWithoutPendingJournal(t *testing.T) {
	s, _, p := journalFixture(t)
	if err := s.BeginRun("newer", p.ID); err != nil {
		t.Fatal(err)
	}
	v := mustMatching(t, "data/file.txt", strPtr(hashA), strPtr(hashA))
	if err := s.CommitVerified("run", []VerifiedEntry{v}); err == nil {
		t.Fatal("stale run must not commit baseline")
	}
	baseline, _ := s.LoadBaseline(p.ID)
	if len(baseline.Hashes) != 0 {
		t.Fatalf("baseline must stay empty: %v", baseline.Hashes)
	}
}

func TestStaleRunCannotStartJournalOperation(t *testing.T) {
	s, _, p := journalFixture(t)
	if err := s.BeginRun("newer", p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordIntent(testIntent()); err == nil {
		t.Fatal("stale run must not start a journal operation")
	}
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 0 {
		t.Fatalf("pending intents must stay empty: %+v", pending)
	}
}

func TestFailedFinalizationKeepsPendingRecordAndOldBaseline(t *testing.T) {
	s, dbPath, p := journalFixture(t)
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageIntent, StageTemporaryVerified); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageTemporaryVerified, StagePublished); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, dbPath)
	if _, err := db.Exec("CREATE TRIGGER fail_baseline BEFORE INSERT ON baseline BEGIN SELECT RAISE(ABORT, 'injected'); END;"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	verified := mustMatching(t, "data/file.txt", strPtr(hashA), strPtr(hashA))
	if err := s.FinalizeIntent("op-1", verified); err == nil {
		t.Fatal("finalize must fail with injected trigger")
	}
	baseline, _ := s.LoadBaseline(p.ID)
	if len(baseline.Hashes) != 0 {
		t.Fatalf("baseline must stay empty after failed finalize: %v", baseline.Hashes)
	}
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0].Stage != StagePublished {
		t.Fatalf("published intent must remain pending: %+v", pending)
	}
}

func TestInvalidOrDuplicateIntentsAreRejected(t *testing.T) {
	s, _, p := journalFixture(t)
	mutations := []func(*JournalIntent){
		func(i *JournalIntent) { i.RelativePath = "../outside" },
		func(i *JournalIntent) { i.TemporaryPath = ".folder-sync-lab/nested/tmp-1" },
		func(i *JournalIntent) { i.TemporaryPath = "other/.temp-123" },
		func(i *JournalIntent) { i.TemporaryPath = ".folder-sync-lab/" },
		func(i *JournalIntent) { i.ExpectedSHA256 = "invalid" },
		func(i *JournalIntent) { i.Stage = StagePublished },
		func(i *JournalIntent) { i.OperationID = "  " },
		func(i *JournalIntent) { i.RelativePath = i.TemporaryPath },
	}
	for n, mutate := range mutations {
		intent := testIntent()
		mutate(&intent)
		if err := s.RecordIntent(intent); err == nil {
			t.Errorf("mutation %d should be rejected: %+v", n, intent)
		}
	}
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatalf("valid intent: %v", err)
	}
	if err := s.RecordIntent(testIntent()); err == nil {
		t.Fatal("duplicate intent must be rejected")
	}
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0] != testIntent() {
		t.Fatalf("pending set changed: %+v", pending)
	}
	ok, err := s.HasPending(p.ID)
	if err != nil || !ok {
		t.Fatalf("HasPending = %v, %v", ok, err)
	}
}

func TestAbandonIntentOnlyBeforePublish(t *testing.T) {
	s, _, p := journalFixture(t)
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageIntent, StageTemporaryVerified); err != nil {
		t.Fatal(err)
	}
	if err := s.AbandonIntent("op-1"); err != nil {
		t.Fatalf("abandon stage 1: %v", err)
	}
	if ok, _ := s.HasPending(p.ID); ok {
		t.Fatal("abandoned intent must not be pending")
	}
	if err := s.AbandonIntent("op-1"); err == nil {
		t.Fatal("abandoning missing intent must fail")
	}
	if err := s.RecordIntent(testIntent()); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageIntent, StageTemporaryVerified); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceIntent("op-1", StageTemporaryVerified, StagePublished); err != nil {
		t.Fatal(err)
	}
	if err := s.AbandonIntent("op-1"); err == nil {
		t.Fatal("published intent must never be abandonable")
	}
	pending, _ := s.PendingIntents(p.ID)
	if len(pending) != 1 || pending[0].Stage != StagePublished {
		t.Fatalf("published intent must remain pending: %+v", pending)
	}
}

func TestBaselineRoundtripAcrossReopen(t *testing.T) {
	s, dbPath := openTestStore(t)
	p := testProfile()
	_ = s.SaveProfile(p)
	_ = s.BeginRun("run-1", p.ID)
	entries := []VerifiedEntry{
		mustMatching(t, "a.txt", strPtr(hashA), strPtr(hashA)),
		mustMatching(t, "gone.txt", nil, nil),
	}
	if err := s.CommitVerified("run-1", entries); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	baseline, err := reopened.LoadBaseline(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*string{"a.txt": strPtr(hashA), "gone.txt": nil}
	if !reflect.DeepEqual(baseline.Hashes, want) {
		t.Fatalf("baseline roundtrip mismatch: got %#v want %#v", baseline.Hashes, want)
	}
}
