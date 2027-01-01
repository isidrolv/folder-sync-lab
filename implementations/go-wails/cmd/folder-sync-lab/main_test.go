package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/engine"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/paths"
	"folder-sync-lab/go-wails/internal/store"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/volume"
)

func stubLock() (func(), error) { return func() {}, nil }

type cliResult struct {
	code   int
	stdout string
	stderr string
}

func runCLI(t *testing.T, lockFn labLocker, args ...string) cliResult {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := execute(args, &out, &errBuf, lockFn, control.New())
	return cliResult{code: code, stdout: out.String(), stderr: errBuf.String()}
}

func makePair(t *testing.T) (left, right string) {
	t.Helper()
	temp := t.TempDir()
	left = filepath.Join(temp, "A")
	right = filepath.Join(temp, "B")
	if err := os.Mkdir(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(right, 0o755); err != nil {
		t.Fatal(err)
	}
	return left, right
}

func write(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVersionHelpAndUsage(t *testing.T) {
	res := runCLI(t, stubLock, "--version")
	if res.code != 0 || !strings.Contains(res.stdout, "folder-sync-lab 0.1.0") {
		t.Fatalf("unexpected version result: %+v", res)
	}
	for _, arg := range []string{"--help", "-h", "help"} {
		res = runCLI(t, stubLock, arg)
		if res.code != 0 || !strings.Contains(res.stdout, "analyze <left> <right>") || !strings.Contains(res.stdout, "sync <left> <right>") {
			t.Fatalf("unexpected help result for %s: %+v", arg, res)
		}
	}
	res = runCLI(t, stubLock)
	if res.code != 0 || !strings.Contains(res.stdout, "Usage:") {
		t.Fatalf("no-arg invocation should show usage: %+v", res)
	}
	res = runCLI(t, stubLock, "bogus")
	if res.code != 2 || !strings.Contains(res.stderr, "unknown command") {
		t.Fatalf("unknown command: %+v", res)
	}
}

func TestAnalyzeJSONEnvelope(t *testing.T) {
	left, right := makePair(t)
	write(t, filepath.Join(left, "a.txt"), "abc")
	if err := os.Mkdir(filepath.Join(left, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(right, "keep.txt"), "keep")

	res := runCLI(t, stubLock, "analyze", left, right, "--json")
	if res.code != 0 {
		t.Fatalf("analyze failed: %+v", res)
	}
	var payload struct {
		Left        string         `json:"left"`
		Right       string         `json:"right"`
		LeftVolume  volume.Info    `json:"left_volume"`
		RightVolume volume.Info    `json:"right_volume"`
		Plan        model.SyncPlan `json:"plan"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &payload); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, res.stdout)
	}
	if payload.Left == "" || payload.Right == "" || payload.LeftVolume.Identity == "" || payload.RightVolume.TotalBytes == 0 {
		t.Fatalf("missing metadata in analyze output: %+v", payload)
	}
	if err := model.ValidatePlan(payload.Plan); err != nil {
		t.Fatalf("plan JSON does not satisfy contract: %v", err)
	}
	if payload.Plan.TransferBytes != 3 {
		t.Fatalf("transfer bytes = %d", payload.Plan.TransferBytes)
	}
	kinds := map[string]model.OperationKind{}
	for _, op := range payload.Plan.Operations {
		kinds[op.RelativePath] = op.Kind
	}
	if kinds["a.txt"] != model.OpCopyNew || kinds["empty"] != model.OpCreateDirectory || kinds["keep.txt"] != model.OpUnchanged {
		t.Fatalf("unexpected operations: %+v", payload.Plan.Operations)
	}
	// Analyze is read-only: destination must not contain the plan results or an internal area.
	if _, err := os.Stat(filepath.Join(right, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("analyze must not copy files")
	}
	if _, err := os.Stat(filepath.Join(right, ".folder-sync-lab")); !os.IsNotExist(err) {
		t.Fatal("analyze must not create the internal area")
	}
}

func TestAnalyzeTextOutput(t *testing.T) {
	left, right := makePair(t)
	write(t, filepath.Join(left, "a.txt"), "abc")
	res := runCLI(t, stubLock, "analyze", left, right)
	if res.code != 0 {
		t.Fatalf("analyze failed: %+v", res)
	}
	for _, want := range []string{"Left  (A):", "Right (B):", "Plan: new=1 replace=0", "copy_new", "left_to_right", "a.txt (3 bytes)"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("analyze text output missing %q:\n%s", want, res.stdout)
		}
	}
}

func TestAnalyzeRejectsNestedRoots(t *testing.T) {
	left, right := makePair(t)
	child := filepath.Join(left, "child")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	res := runCLI(t, stubLock, "analyze", left, child)
	if res.code != 1 || !strings.Contains(res.stderr, "Roots must be distinct and not nested") {
		t.Fatalf("nested roots should be rejected: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(right, ".folder-sync-lab")); !os.IsNotExist(err) {
		t.Fatal("rejected analysis must not write")
	}
}

func TestAnalyzeSurfacesIssuesForForeignInternalFolder(t *testing.T) {
	left, right := makePair(t)
	write(t, filepath.Join(left, "a.txt"), "a")
	if err := os.Mkdir(filepath.Join(right, ".folder-sync-lab"), 0o755); err != nil {
		t.Fatal(err)
	}
	res := runCLI(t, stubLock, "analyze", left, right, "--json")
	if res.code != 0 {
		t.Fatalf("analyze should succeed and report issues: %+v", res)
	}
	var payload struct {
		Plan model.SyncPlan `json:"plan"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &payload); err != nil {
		t.Fatalf("parse analyze JSON: %v", err)
	}
	if len(payload.Plan.Issues) == 0 || len(payload.Plan.Operations) != 0 {
		t.Fatalf("expected issues and no operations: %+v", payload.Plan)
	}
}

func TestSyncEndToEndAndSecondRun(t *testing.T) {
	left, right := makePair(t)
	dbPath := filepath.Join(t.TempDir(), "state.db")
	write(t, filepath.Join(left, "a.txt"), "version1")
	if err := os.Mkdir(filepath.Join(left, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(left, "sub", "b.txt"), "bee")

	res := runCLI(t, stubLock, "sync", left, right, "--db", dbPath)
	if res.code != 0 {
		t.Fatalf("first sync failed: %+v", res)
	}
	if !strings.Contains(res.stdout, "completed=3") || !strings.Contains(res.stdout, "copied_bytes=11") {
		t.Fatalf("unexpected first sync summary:\n%s", res.stdout)
	}
	data, err := os.ReadFile(filepath.Join(right, "sub", "b.txt"))
	if err != nil || string(data) != "bee" {
		t.Fatalf("nested file not copied: %q %v", data, err)
	}

	// Second run without changes: no copies.
	res = runCLI(t, stubLock, "sync", left, right, "--db", dbPath)
	if res.code != 0 || !strings.Contains(res.stdout, "copied_bytes=0") || !strings.Contains(res.stdout, "skipped=3") {
		t.Fatalf("second sync should skip everything: %+v", res)
	}

	// Third run after changing source: replace and keep previous version.
	write(t, filepath.Join(left, "a.txt"), "version2")
	res = runCLI(t, stubLock, "sync", left, right, "--db", dbPath)
	if res.code != 0 || !strings.Contains(res.stdout, "completed=1") {
		t.Fatalf("third sync failed: %+v", res)
	}
	data, _ = os.ReadFile(filepath.Join(right, "a.txt"))
	if string(data) != "version2" {
		t.Fatalf("destination not updated: %q", data)
	}
	versionDir := filepath.Join(right, ".folder-sync-lab", "versions")
	entries, err := os.ReadDir(versionDir)
	if err != nil {
		t.Fatalf("read versions dir: %v", err)
	}
	foundOld := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "a.txt.") && strings.HasSuffix(entry.Name(), ".bak") {
			old, _ := os.ReadFile(filepath.Join(versionDir, entry.Name()))
			if string(old) == "version1" {
				foundOld = true
			}
		}
	}
	if !foundOld {
		t.Fatalf("previous version not retained: %v", entries)
	}
}

func TestSyncWithPlanIssuesCopiesNothing(t *testing.T) {
	left, right := makePair(t)
	dbPath := filepath.Join(t.TempDir(), "state.db")
	write(t, filepath.Join(left, "a.txt"), "a")
	foreign := filepath.Join(right, ".folder-sync-lab")
	if err := os.Mkdir(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(foreign, "user.txt"), "ajeno")

	res := runCLI(t, stubLock, "sync", left, right, "--db", dbPath)
	if res.code != 1 || !strings.Contains(res.stdout, "Nothing was copied") || !strings.Contains(res.stdout, "Issues (block writes)") {
		t.Fatalf("plan with issues should block sync: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(right, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("nothing may be copied when the plan has issues")
	}
	if data, _ := os.ReadFile(filepath.Join(foreign, "user.txt")); string(data) != "ajeno" {
		t.Fatal("foreign internal area changed")
	}
	res = runCLI(t, stubLock, "analyze", left, right, "--json")
	var payload struct {
		Plan model.SyncPlan `json:"plan"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Plan.Issues) == 0 || len(payload.Plan.Operations) != 0 {
		t.Fatalf("expected blocking issues: %+v", payload.Plan)
	}
}

func TestSyncConflictSkipsOnlyConflictingItem(t *testing.T) {
	left, right := makePair(t)
	dbPath := filepath.Join(t.TempDir(), "state.db")
	write(t, filepath.Join(left, "parent"), "file on the left")
	write(t, filepath.Join(left, "independent.txt"), "ok")
	if err := os.Mkdir(filepath.Join(right, "parent"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(right, "parent", "child.txt"), "dir on the right")

	res := runCLI(t, stubLock, "sync", left, right, "--db", dbPath)
	if res.code != 1 || !strings.Contains(res.stdout, "needs decision: parent") {
		t.Fatalf("conflict must be reported as needing a decision: %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(right, "parent", "child.txt")); string(data) != "dir on the right" {
		t.Fatal("conflicting destination content changed")
	}
	if data, err := os.ReadFile(filepath.Join(right, "independent.txt")); err != nil || string(data) != "ok" {
		t.Fatalf("independent item should still be copied: %q %v", data, err)
	}
}

func TestSyncUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"analyze"},
		{"analyze", "only-one"},
		{"analyze", "--bogus", "a", "b"},
		{"sync", "only-one"},
		{"sync", "a", "b", "--db"},
		{"sync", "a", "b", "--bogus"},
	} {
		res := runCLI(t, stubLock, args...)
		if res.code != 2 || res.stderr == "" {
			t.Errorf("args %v should be a usage error: %+v", args, res)
		}
	}
}

func TestLockFailureIsReported(t *testing.T) {
	left, right := makePair(t)
	busyLock := func() (func(), error) { return nil, syncerr.Changed("Another synchronization is active") }
	res := runCLI(t, busyLock, "analyze", left, right)
	if res.code != 1 || !strings.Contains(res.stderr, "Another synchronization is active") {
		t.Fatalf("lock failure should be reported: %+v", res)
	}
	var out, errBuf bytes.Buffer
	code := execute([]string{"sync", left, right, "--db", filepath.Join(t.TempDir(), "x.db")}, &out, &errBuf, busyLock, control.New())
	if code != 1 || !strings.Contains(errBuf.String(), "Another synchronization is active") {
		t.Fatalf("sync lock failure should be reported: code=%d stderr=%s", code, errBuf.String())
	}
}

func TestProfileVolumeChangeBlocksSync(t *testing.T) {
	left, right := makePair(t)
	dbPath := filepath.Join(t.TempDir(), "state.db")
	write(t, filepath.Join(left, "a.txt"), "a")
	if res := runCLI(t, stubLock, "sync", left, right, "--db", dbPath); res.code != 0 {
		t.Fatalf("initial sync failed: %+v", res)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate pair: %v", err)
	}
	profileID := engine.ProfileIDFor(pair.Left.Path, pair.Right.Path)
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	prof, err := st.LoadProfile(profileID)
	if err != nil || prof == nil {
		t.Fatalf("load profile %s: %+v %v", profileID, prof, err)
	}
	prof.RightVolume = "different-volume"
	if err := st.SaveProfile(*prof); err != nil {
		t.Fatalf("save mutated profile: %v", err)
	}
	st.Close()

	write(t, filepath.Join(left, "b.txt"), "b")
	res := runCLI(t, stubLock, "sync", left, right, "--db", dbPath)
	if res.code != 1 || !strings.Contains(res.stderr, "Saved profile changed") {
		t.Fatalf("changed volume identity must block sync: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(right, "b.txt")); !os.IsNotExist(err) {
		t.Fatal("blocked profile must not copy new files")
	}
}

func TestSyncWithCancelledControlStops(t *testing.T) {
	left, right := makePair(t)
	dbPath := filepath.Join(t.TempDir(), "state.db")
	write(t, filepath.Join(left, "a.txt"), "a")
	ctrl := control.New()
	ctrl.Cancel()
	var out, errBuf bytes.Buffer
	// Sync acquires lock, analyzes (scan checks cancellation) and returns the cancellation error.
	code := execute([]string{"sync", left, right, "--db", dbPath}, &out, &errBuf, stubLock, ctrl)
	if code != 1 || !strings.Contains(errBuf.String(), "Operation cancelled") {
		t.Fatalf("cancelled control should abort analysis: code=%d stderr=%s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(right, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("cancelled run must not copy")
	}
}

func TestDefaultDBPathUsesLocalAppData(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("LOCALAPPDATA", temp)
	path, err := defaultDBPath()
	if err != nil {
		t.Fatalf("defaultDBPath: %v", err)
	}
	want := filepath.Join(temp, "FolderSyncLab", "go-wails", "state.db")
	if path != want {
		t.Fatalf("default DB path = %q, want %q", path, want)
	}
}

func TestErrorsAreTyped(t *testing.T) {
	var err error = errors.New("x")
	if syncerr.IsCancelled(err) {
		t.Fatal("plain error cannot be cancelled")
	}
}
