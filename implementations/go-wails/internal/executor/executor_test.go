package executor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/engine"
	"folder-sync-lab/go-wails/internal/executor"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/paths"
	"folder-sync-lab/go-wails/internal/planner"
	"folder-sync-lab/go-wails/internal/store"
)

type fixture struct {
	left, right string
	store       *store.Store
	profile     model.Profile
	runID       string
	runSeq      int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	temp := t.TempDir()
	left := filepath.Join(temp, "origen")
	right := filepath.Join(temp, "destino")
	if err := os.Mkdir(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(right, 0o755); err != nil {
		t.Fatal(err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate pair: %v", err)
	}
	st, err := store.Open(filepath.Join(temp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	profile := model.NewProfile("p", pair.Left.Path, pair.Right.Path, pair.Left.Identity, pair.Right.Identity)
	if err := st.SaveProfile(profile); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	fx := &fixture{left: pair.Left.Path, right: pair.Right.Path, store: st, profile: profile}
	fx.beginRun(t)
	return fx
}

func (f *fixture) beginRun(t *testing.T) string {
	t.Helper()
	f.runSeq++
	f.runID = "run-" + string(rune('0'+f.runSeq))
	if err := f.store.BeginRun(f.runID, f.profile.ID); err != nil {
		t.Fatalf("begin run %s: %v", f.runID, err)
	}
	return f.runID
}

func (f *fixture) analyze(t *testing.T) engine.Analysis {
	t.Helper()
	analysis, err := engine.Analyze(f.left, f.right, control.New())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	return analysis
}

func (f *fixture) execute(t *testing.T, analysis engine.Analysis, ctrl *control.RunControl, emit func(executor.ProgressEvent)) (executor.RunSummary, error) {
	t.Helper()
	if ctrl == nil {
		ctrl = control.New()
	}
	return executor.Execute(executor.Execution{
		Plan:          &analysis.Plan,
		Store:         f.store,
		RunID:         f.runID,
		ProfileID:     f.profile.ID,
		Left:          f.left,
		Right:         f.right,
		Control:       ctrl,
		ExpectedLeft:  executor.FromSnapshot(analysis.Left),
		ExpectedRight: executor.FromSnapshot(analysis.Right),
		Emit:          emit,
	})
}

func (f *fixture) sync(t *testing.T) (executor.RunSummary, []executor.ProgressEvent) {
	t.Helper()
	analysis := f.analyze(t)
	if len(analysis.Plan.Issues) != 0 {
		t.Fatalf("unexpected plan issues: %v", analysis.Plan.Issues)
	}
	var events []executor.ProgressEvent
	summary, err := f.execute(t, analysis, control.New(), func(e executor.ProgressEvent) { events = append(events, e) })
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	return summary, events
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func versionFiles(t *testing.T, right, relative string) []string {
	t.Helper()
	dir := filepath.Join(right, ".folder-sync-lab", "versions", filepath.FromSlash(relative))
	parent := filepath.Dir(dir)
	items, err := os.ReadDir(parent)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read versions dir %s: %v", parent, err)
	}
	var files []string
	base := filepath.Base(dir)
	for _, item := range items {
		if strings.HasPrefix(item.Name(), base+".") && strings.HasSuffix(item.Name(), ".bak") {
			files = append(files, filepath.Join(parent, item.Name()))
		}
	}
	return files
}

func tempFiles(t *testing.T, right string) []string {
	t.Helper()
	items, err := os.ReadDir(filepath.Join(right, ".folder-sync-lab"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read internal dir: %v", err)
	}
	var temps []string
	for _, item := range items {
		if strings.HasPrefix(item.Name(), "tmp-") {
			temps = append(temps, item.Name())
		}
	}
	return temps
}

func TestCopiesNewFileAndVerifiesDestination(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "hola.txt"), []byte("abc"))
	summary, events := fx.sync(t)
	if len(summary.Completed) != 1 || len(summary.Failed) != 0 || summary.Cancelled {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.CopiedBytes != 3 {
		t.Fatalf("copied bytes = %d", summary.CopiedBytes)
	}
	if got := readFile(t, filepath.Join(fx.right, "hola.txt")); got != "abc" {
		t.Fatalf("destination content = %q", got)
	}
	seenCompleted := false
	for _, e := range events {
		if e.Phase == "completed" && e.Status != nil && *e.Status == executor.StatusCompleted {
			seenCompleted = true
		}
	}
	if !seenCompleted {
		t.Fatalf("expected completed progress event: %+v", events)
	}
	marker, err := os.ReadFile(filepath.Join(fx.right, ".folder-sync-lab", "owner.json"))
	if err != nil || strings.TrimSpace(string(marker)) != "folder-sync-lab" {
		t.Fatalf("ownership marker missing: %q %v", marker, err)
	}
	if len(tempFiles(t, fx.right)) != 0 {
		t.Fatalf("temporary files left behind: %v", tempFiles(t, fx.right))
	}
	baseline, err := fx.store.LoadBaseline(fx.profile.ID)
	if err != nil || baseline.Hashes["hola.txt"] == nil || *baseline.Hashes["hola.txt"] != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("baseline not updated correctly: %+v err=%v", baseline.Hashes, err)
	}
}

func TestReplaceKeepsPreviousVersion(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "doc.txt"), []byte("nuevo"))
	writeFile(t, filepath.Join(fx.right, "doc.txt"), []byte("anterior"))
	summary, _ := fx.sync(t)
	if len(summary.Completed) != 1 || len(summary.Failed) != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "doc.txt")); got != "nuevo" {
		t.Fatalf("destination content = %q", got)
	}
	versions := versionFiles(t, fx.right, "doc.txt")
	if len(versions) != 1 {
		t.Fatalf("expected exactly one retained version, got %v", versions)
	}
	if got := readFile(t, versions[0]); got != "anterior" {
		t.Fatalf("retained version content = %q", got)
	}
	if len(tempFiles(t, fx.right)) != 0 {
		t.Fatal("temporary files left behind")
	}
}

func TestSequentialReplacesRetainEveryPreviousVersion(t *testing.T) {
	fx := newFixture(t)
	doc := filepath.Join(fx.left, "doc.txt")
	writeFile(t, doc, []byte("v1"))
	writeFile(t, filepath.Join(fx.right, "doc.txt"), []byte("v0"))
	if summary, _ := fx.sync(t); len(summary.Completed) != 1 {
		t.Fatalf("first sync failed: %+v", summary)
	}
	fx.beginRun(t)
	writeFile(t, doc, []byte("v2"))
	if summary, _ := fx.sync(t); len(summary.Completed) != 1 {
		t.Fatalf("second sync failed: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "doc.txt")); got != "v2" {
		t.Fatalf("destination content = %q", got)
	}
	versions := versionFiles(t, fx.right, "doc.txt")
	if len(versions) != 2 {
		t.Fatalf("expected two retained versions, got %v", versions)
	}
	contents := map[string]bool{}
	for _, path := range versions {
		contents[readFile(t, path)] = true
	}
	if !contents["v0"] || !contents["v1"] {
		t.Fatalf("retained versions missing v0/v1: %v", contents)
	}
}

func TestDestinationOnlyFilesAreNeverDeleted(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("a"))
	writeFile(t, filepath.Join(fx.right, "solo-destino.txt"), []byte("conservar"))
	summary, _ := fx.sync(t)
	if summary.CopiedBytes != 1 || len(summary.Failed) != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "solo-destino.txt")); got != "conservar" {
		t.Fatalf("destination-only file changed: %q", got)
	}
	if got := readFile(t, filepath.Join(fx.right, "a.txt")); got != "a" {
		t.Fatalf("new file not copied: %q", got)
	}
	foundSkipped := false
	for _, item := range summary.Skipped {
		if item.RelativePath == "solo-destino.txt" {
			foundSkipped = true
		}
	}
	if !foundSkipped {
		t.Fatalf("destination-only file should be reported as skipped/unchanged: %+v", summary.Skipped)
	}
}

func TestChangedSourceKeepsDestinationUntouched(t *testing.T) {
	fx := newFixture(t)
	src := filepath.Join(fx.left, "x.txt")
	writeFile(t, src, []byte("abc"))
	analysis := fx.analyze(t)
	writeFile(t, src, []byte("xyz")) // same size, different content
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute returned fatal error: %v", err)
	}
	if len(summary.Failed) != 1 || len(summary.Completed) != 0 {
		t.Fatalf("expected one failed item: %+v", summary)
	}
	if !strings.Contains(summary.Failed[0].Error, "Source changed after preview") {
		t.Fatalf("unexpected error: %s", summary.Failed[0].Error)
	}
	if _, statErr := os.Stat(filepath.Join(fx.right, "x.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("destination must not be created: %v", statErr)
	}
	if len(tempFiles(t, fx.right)) != 0 {
		t.Fatalf("own temporary must be removed: %v", tempFiles(t, fx.right))
	}
	if pending, _ := fx.store.HasPending(fx.profile.ID); pending {
		t.Fatal("clean pre-publication failure must abandon its intent")
	}
	// A fresh run re-analyzes and copies the new content.
	fx.beginRun(t)
	writeFile(t, filepath.Join(fx.right, "unrelated.txt"), []byte("keep"))
	_ = os.Remove(filepath.Join(fx.right, "unrelated.txt"))
	summary2, _ := fx.sync(t)
	if len(summary2.Completed) != 1 || readFile(t, filepath.Join(fx.right, "x.txt")) != "xyz" {
		t.Fatalf("fresh run should copy the new content: %+v", summary2)
	}
}

func TestChangedSourcePreservesExistingDestination(t *testing.T) {
	fx := newFixture(t)
	src := filepath.Join(fx.left, "doc.txt")
	writeFile(t, src, []byte("nuevo1"))
	writeFile(t, filepath.Join(fx.right, "doc.txt"), []byte("anterior"))
	analysis := fx.analyze(t)
	writeFile(t, src, []byte("nuevo2"))
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(summary.Failed) != 1 {
		t.Fatalf("expected failure: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "doc.txt")); got != "anterior" {
		t.Fatalf("destination changed despite source change: %q", got)
	}
	if versions := versionFiles(t, fx.right, "doc.txt"); len(versions) != 0 {
		t.Fatalf("no version should be retained when source changed: %v", versions)
	}
	if pending, _ := fx.store.HasPending(fx.profile.ID); pending {
		t.Fatal("intent should be abandoned")
	}
}

func TestDestinationChangesBlocksReplace(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "doc.txt"), []byte("nuevo"))
	writeFile(t, filepath.Join(fx.right, "doc.txt"), []byte("anterior"))
	analysis := fx.analyze(t)
	writeFile(t, filepath.Join(fx.right, "doc.txt"), []byte("cambiada")) // same size 8 bytes
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(summary.Failed) != 1 || !strings.Contains(summary.Failed[0].Error, "Destination changed after preview") {
		t.Fatalf("expected destination-changed failure: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "doc.txt")); got != "cambiada" {
		t.Fatalf("destination overwritten despite concurrent change: %q", got)
	}
	if versions := versionFiles(t, fx.right, "doc.txt"); len(versions) != 0 {
		t.Fatalf("no version should be retained when destination changed: %v", versions)
	}
	if pending, _ := fx.store.HasPending(fx.profile.ID); pending {
		t.Fatal("intent should be abandoned")
	}
}

func TestDestinationAppearingBlocksCopyNew(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "new.txt"), []byte("abc"))
	analysis := fx.analyze(t)
	writeFile(t, filepath.Join(fx.right, "new.txt"), []byte("intruso"))
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(summary.Failed) != 1 || !strings.Contains(summary.Failed[0].Error, "Destination appeared after preview") {
		t.Fatalf("expected destination-appeared failure: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "new.txt")); got != "intruso" {
		t.Fatalf("unexpected destination content: %q", got)
	}
}

func TestForeignInternalFolderBlocksCleanPlanExecution(t *testing.T) {
	for name, marker := range map[string]*string{
		"without marker": nil,
		"wrong marker":   strPtr("another-app"),
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("a"))
			analysis := fx.analyze(t)
			internal := filepath.Join(fx.right, ".folder-sync-lab")
			if err := os.Mkdir(internal, 0o755); err != nil {
				t.Fatal(err)
			}
			if marker != nil {
				writeFile(t, filepath.Join(internal, "owner.json"), []byte(*marker))
			}
			foreign := filepath.Join(internal, "foreign.txt")
			writeFile(t, foreign, []byte("ajeno"))
			_, err := fx.execute(t, analysis, control.New(), nil)
			if err == nil {
				t.Fatal("foreign internal folder must block execution")
			}
			if _, statErr := os.Stat(filepath.Join(fx.right, "a.txt")); !os.IsNotExist(statErr) {
				t.Fatal("nothing may be copied when the internal folder is foreign")
			}
			if got := readFile(t, foreign); got != "ajeno" {
				t.Fatalf("foreign file changed: %q", got)
			}
		})
	}
}

func TestForeignInternalFolderIsReportedByScannerAndBlocksSync(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("a"))
	internal := filepath.Join(fx.right, ".folder-sync-lab")
	if err := os.Mkdir(internal, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(internal, "foreign.txt"), []byte("ajeno"))
	analysis := fx.analyze(t)
	if len(analysis.Plan.Issues) == 0 || len(analysis.Plan.Operations) != 0 {
		t.Fatalf("foreign internal folder must be a scan/plan issue: %+v", analysis.Plan)
	}
	_, err := fx.execute(t, analysis, control.New(), nil)
	if err == nil || !strings.Contains(err.Error(), "Plan contains issues") {
		t.Fatalf("expected plan-issues refusal, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(fx.right, "a.txt")); !os.IsNotExist(statErr) {
		t.Fatal("nothing may be copied with plan issues")
	}
}

func TestPlanWithIssuesCopiesNothing(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("a"))
	broken := planner.Plan(model.NewSnapshot(), model.NewSnapshot(), nil, model.OneWay)
	broken.Issues = append(broken.Issues, model.Issue{RelativePath: nil, Reason: "test"})
	_, err := executor.Execute(executor.Execution{
		Plan: &broken, Store: fx.store, RunID: fx.runID, ProfileID: fx.profile.ID,
		Left: fx.left, Right: fx.right, Control: control.New(),
	})
	if err == nil {
		t.Fatal("plan with issues must be refused")
	}
	if _, statErr := os.Stat(filepath.Join(fx.right, "a.txt")); !os.IsNotExist(statErr) {
		t.Fatal("plan with issues must not copy")
	}
	if _, statErr := os.Stat(filepath.Join(fx.right, ".folder-sync-lab")); !os.IsNotExist(statErr) {
		t.Fatal("plan with issues must not even create the internal area")
	}
}

func TestEmptyDirectoryIsCreated(t *testing.T) {
	fx := newFixture(t)
	if err := os.Mkdir(filepath.Join(fx.left, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	summary, _ := fx.sync(t)
	if len(summary.Completed) != 1 || summary.CopiedBytes != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	info, err := os.Stat(filepath.Join(fx.right, "empty"))
	if err != nil || !info.IsDir() {
		t.Fatalf("empty directory not created: %v", err)
	}
}

func TestNestedDirectoriesAndFilesAreCopied(t *testing.T) {
	fx := newFixture(t)
	if err := os.MkdirAll(filepath.Join(fx.left, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fx.left, "a", "b", "c.txt"), []byte("hola"))
	if err := os.Mkdir(filepath.Join(fx.left, "a", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	summary, _ := fx.sync(t)
	if len(summary.Failed) != 0 || len(summary.Completed) != 4 || summary.CopiedBytes != 4 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "a", "b", "c.txt")); got != "hola" {
		t.Fatalf("nested file content = %q", got)
	}
	if info, err := os.Stat(filepath.Join(fx.right, "a", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("nested empty directory missing: %v", err)
	}
}

func TestZeroBytesCompletesWithoutDivision(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "zero.txt"), []byte{})
	summary, events := fx.sync(t)
	if len(summary.Completed) != 1 || summary.CopiedBytes != 0 || len(summary.Failed) != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	info, err := os.Stat(filepath.Join(fx.right, "zero.txt"))
	if err != nil || info.Size() != 0 {
		t.Fatalf("zero-byte file missing or wrong size: %v", err)
	}
	seenCompleted := false
	for _, e := range events {
		if e.Phase == "completed" {
			seenCompleted = true
		}
	}
	if !seenCompleted {
		t.Fatal("zero-byte file must emit a completed event")
	}
}

func TestCancellationKeepsAlreadyPublishedFiles(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("1"))
	writeFile(t, filepath.Join(fx.left, "b.txt"), []byte("2"))
	analysis := fx.analyze(t)
	ctrl := control.New()
	summary, err := fx.execute(t, analysis, ctrl, func(event executor.ProgressEvent) {
		if event.Phase == "completed" && event.RelativePath == "a.txt" {
			ctrl.Cancel()
		}
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !summary.Cancelled {
		t.Fatalf("expected cancelled summary: %+v", summary)
	}
	if len(summary.Completed) != 1 || summary.Completed[0].RelativePath != "a.txt" {
		t.Fatalf("first file should be committed: %+v", summary.Completed)
	}
	if got := readFile(t, filepath.Join(fx.right, "a.txt")); got != "1" {
		t.Fatalf("published file must be kept: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(fx.right, "b.txt")); !os.IsNotExist(statErr) {
		t.Fatal("cancelled run must not publish the second file")
	}
	if len(tempFiles(t, fx.right)) != 0 {
		t.Fatalf("own temporary files must be cleaned: %v", tempFiles(t, fx.right))
	}
	if pending, _ := fx.store.HasPending(fx.profile.ID); pending {
		t.Fatal("cancellation before publication must not leave a pending intent")
	}
}

func TestPauseDoesNotPublishUntilResume(t *testing.T) {
	fx := newFixture(t)
	payload := make([]byte, 3*1024*1024+123)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	writeFile(t, filepath.Join(fx.left, "big.bin"), payload)
	analysis := fx.analyze(t)

	ctrl := control.New()
	firstCopy := make(chan struct{})
	var once bool
	done := make(chan struct{})
	var summary executor.RunSummary
	var execErr error
	go func() {
		defer close(done)
		summary, execErr = fx.execute(t, analysis, ctrl, func(event executor.ProgressEvent) {
			if event.Phase == "copying" && !once {
				once = true
				ctrl.Pause()
				close(firstCopy)
			}
		})
	}()

	select {
	case <-firstCopy:
	case <-time.After(10 * time.Second):
		t.Fatal("copy did not start")
	}
	time.Sleep(150 * time.Millisecond)
	if _, statErr := os.Stat(filepath.Join(fx.right, "big.bin")); !os.IsNotExist(statErr) {
		t.Fatal("paused copy must not publish the destination")
	}
	if len(tempFiles(t, fx.right)) == 0 {
		t.Fatal("paused copy should keep its own unpublished temporary")
	}
	select {
	case <-done:
		t.Fatal("execution finished while paused")
	default:
	}
	ctrl.Resume()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("execution did not finish after resume")
	}
	if execErr != nil {
		t.Fatalf("execute: %v", execErr)
	}
	if len(summary.Completed) != 1 || summary.CopiedBytes != uint64(len(payload)) {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	got, err := os.ReadFile(filepath.Join(fx.right, "big.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("large file content mismatch: err=%v len=%d", err, len(got))
	}
	if len(tempFiles(t, fx.right)) != 0 {
		t.Fatalf("temporary files left after resume: %v", tempFiles(t, fx.right))
	}
}

func TestRetainFailureKeepsOriginalAndAbandonsIntent(t *testing.T) {
	fx := newFixture(t)
	if err := os.Mkdir(filepath.Join(fx.left, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(fx.right, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fx.left, "sub", "doc.txt"), []byte("nuevo"))
	writeFile(t, filepath.Join(fx.right, "sub", "doc.txt"), []byte("anterior"))
	analysis := fx.analyze(t)
	// Sabotage the versions area with our own marker so Open succeeds but Retain fails.
	internal := filepath.Join(fx.right, ".folder-sync-lab")
	if err := os.MkdirAll(filepath.Join(internal, "versions"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(internal, "owner.json"), []byte("folder-sync-lab"))
	writeFile(t, filepath.Join(internal, "versions", "sub"), []byte("blocker"))
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(summary.Failed) != 1 {
		t.Fatalf("expected failure retaining version: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "sub", "doc.txt")); got != "anterior" {
		t.Fatalf("original destination must stay intact when retention fails: %q", got)
	}
	if len(tempFiles(t, fx.right)) != 0 {
		t.Fatalf("temporary should be removed after pre-publication failure: %v", tempFiles(t, fx.right))
	}
	if pending, _ := fx.store.HasPending(fx.profile.ID); pending {
		t.Fatal("pre-publication retention failure should abandon its intent")
	}
}

func TestSourceLockedAtExecutionFailsWithoutTouchingDestination(t *testing.T) {
	fx := newFixture(t)
	src := filepath.Join(fx.left, "locked.txt")
	writeFile(t, src, []byte("abc"))
	writeFile(t, filepath.Join(fx.right, "locked.txt"), []byte("anterior"))
	analysis := fx.analyze(t)
	ptr, _ := windows.UTF16PtrFromString(src)
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("lock source: %v", err)
	}
	defer windows.CloseHandle(handle)
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(summary.Failed) != 1 {
		t.Fatalf("expected failure on locked source: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "locked.txt")); got != "anterior" {
		t.Fatalf("destination changed despite locked source: %q", got)
	}
	if pending, _ := fx.store.HasPending(fx.profile.ID); pending {
		t.Fatal("failure before intent recording must not leave pending state")
	}
}

func TestCreateDirectoryDestinationChangedBlocks(t *testing.T) {
	fx := newFixture(t)
	if err := os.Mkdir(filepath.Join(fx.left, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	analysis := fx.analyze(t)
	writeFile(t, filepath.Join(fx.right, "empty"), []byte("now a file"))
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(summary.Failed) != 1 || !strings.Contains(summary.Failed[0].Error, "Destination") {
		t.Fatalf("expected destination-changed failure: %+v", summary)
	}
	if got := readFile(t, filepath.Join(fx.right, "empty")); got != "now a file" {
		t.Fatalf("file at directory path was modified: %q", got)
	}
}

func TestModificationTimeIsPreserved(t *testing.T) {
	fx := newFixture(t)
	src := filepath.Join(fx.left, "mtime.txt")
	writeFile(t, src, []byte("abc"))
	stamp := time.Unix(1_600_000_000, 250_000_000)
	if err := os.Chtimes(src, stamp, stamp); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	summary, _ := fx.sync(t)
	if len(summary.Completed) != 1 || len(summary.Failed) != 0 {
		t.Fatalf("sync failed: %+v", summary)
	}
	after := fx.analyze(t)
	var dst *model.Entry
	var source *model.Entry
	for i := range after.Left.Entries {
		if after.Left.Entries[i].RelativePath == "mtime.txt" {
			source = &after.Left.Entries[i]
		}
	}
	for i := range after.Right.Entries {
		if after.Right.Entries[i].RelativePath == "mtime.txt" {
			dst = &after.Right.Entries[i]
		}
	}
	if source == nil || dst == nil {
		t.Fatalf("missing entries after sync: left=%+v right=%+v", after.Left.Entries, after.Right.Entries)
	}
	if dst.ModifiedTime != source.ModifiedTime || dst.ModifiedTimeSubsecNanos != source.ModifiedTimeSubsecNanos {
		t.Fatalf("modification time not preserved: source=%d.%09d dest=%d.%09d",
			source.ModifiedTime, source.ModifiedTimeSubsecNanos, dst.ModifiedTime, dst.ModifiedTimeSubsecNanos)
	}
	if dst.ModifiedTime != 1_600_000_000 || dst.ModifiedTimeSubsecNanos != 250_000_000 {
		t.Fatalf("unexpected preserved timestamp: %d.%09d", dst.ModifiedTime, dst.ModifiedTimeSubsecNanos)
	}
}

func TestSecondRunReportsNoChanges(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("a"))
	if summary, _ := fx.sync(t); len(summary.Completed) != 1 {
		t.Fatalf("first sync failed: %+v", summary)
	}
	fx.beginRun(t)
	analysis := fx.analyze(t)
	if analysis.Plan.TransferBytes != 0 || len(analysis.Plan.Operations) != 1 || analysis.Plan.Operations[0].Kind != model.OpUnchanged {
		t.Fatalf("second analysis should report unchanged: %+v", analysis.Plan)
	}
	summary, err := fx.execute(t, analysis, control.New(), nil)
	if err != nil {
		t.Fatalf("second execute: %v", err)
	}
	if len(summary.Completed) != 0 || len(summary.Failed) != 0 || summary.CopiedBytes != 0 || len(summary.Skipped) != 1 {
		t.Fatalf("second run should skip unchanged file: %+v", summary)
	}
}

func TestUnsupportedPlanDirectionIsRejected(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, filepath.Join(fx.left, "a.txt"), []byte("a"))
	analysis := fx.analyze(t)
	wrong := model.RightToLeft
	analysis.Plan.Operations[0].Direction = &wrong
	if _, err := fx.execute(t, analysis, control.New(), nil); err == nil {
		t.Fatal("non left_to_right write must be rejected")
	}
	if _, statErr := os.Stat(filepath.Join(fx.right, "a.txt")); !os.IsNotExist(statErr) {
		t.Fatal("rejected plan must not write")
	}
}

func strPtr(value string) *string { return &value }
