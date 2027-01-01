package scanner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/paths"
	"folder-sync-lab/go-wails/internal/planner"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/volume"
)

func makeFolders(t *testing.T) (left, right string) {
	t.Helper()
	temp := t.TempDir()
	left = filepath.Join(temp, "left")
	right = filepath.Join(temp, "right")
	if err := os.Mkdir(left, 0o755); err != nil {
		t.Fatalf("mkdir left: %v", err)
	}
	if err := os.Mkdir(right, 0o755); err != nil {
		t.Fatalf("mkdir right: %v", err)
	}
	return left, right
}

func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	cmd := exec.Command("cmd.exe", "/D", "/C", "mklink", "/J", link, target)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("mklink /J not available in this environment: %v: %s", err, string(out))
	}
}

func TestRejectSameOrNestedRoot(t *testing.T) {
	left, right := makeFolders(t)
	child := filepath.Join(left, "child")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := paths.ValidatePair(left, left); err == nil {
		t.Fatal("same root must be rejected")
	}
	if _, err := paths.ValidatePair(left, child); err == nil {
		t.Fatal("nested right root must be rejected")
	}
	if _, err := paths.ValidatePair(child, left); err == nil {
		t.Fatal("nested left root must be rejected")
	}
	if _, err := paths.ValidatePair(left, right); err != nil {
		t.Fatalf("distinct roots should be accepted: %v", err)
	}
	if _, err := paths.ValidatePair(filepath.Join(left, "missing"), right); err == nil {
		t.Fatal("missing root must be rejected")
	}
	fileRoot := filepath.Join(left, "file.txt")
	if err := os.WriteFile(fileRoot, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := paths.ValidatePair(fileRoot, right); err == nil {
		t.Fatal("file as root must be rejected")
	}
}

func TestRejectJunctionAlias(t *testing.T) {
	left, right := makeFolders(t)
	alias := filepath.Join(filepath.Dir(left), "alias")
	makeJunction(t, alias, left)
	if _, err := paths.ValidatePair(alias, right); err == nil {
		t.Fatal("junction alias as root must be rejected")
	}
	if _, err := paths.ValidatePair(left, alias); err == nil {
		t.Fatal("junction alias as destination must be rejected")
	}
}

func TestVolumeIdentityChangeBlocks(t *testing.T) {
	left, right := makeFolders(t)
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate pair: %v", err)
	}
	info, err := volume.ForPath(pair.Left.Path)
	if err != nil {
		t.Fatalf("volume info: %v", err)
	}
	if info.Identity == "" {
		t.Fatal("volume identity must not be empty")
	}
	if info.TotalBytes == 0 {
		t.Fatal("volume total must be positive")
	}
	if info.TotalBytes != info.FreeBytes+info.UsedBytes {
		t.Fatalf("total %d != free %d + used %d", info.TotalBytes, info.FreeBytes, info.UsedBytes)
	}
	if info.Filesystem != "NTFS" && !strings.EqualFold(info.Filesystem, "exFAT") {
		t.Fatalf("unexpected filesystem %q", info.Filesystem)
	}
	again, err := volume.ForPath(pair.Left.Path)
	if err != nil || again.Identity != info.Identity {
		t.Fatalf("volume identity must be stable: %q vs %q (%v)", info.Identity, again.Identity, err)
	}
	if err := pair.Left.VerifyIdentity(info.Identity); err != nil {
		t.Fatalf("same identity must verify: %v", err)
	}
	if err := pair.Left.VerifyIdentity("different-volume"); err == nil {
		t.Fatal("changed volume identity must fail verification")
	}
}

func TestIncludesEmptyUnicodeHidden(t *testing.T) {
	left, right := makeFolders(t)
	if err := os.Mkdir(filepath.Join(left, "vacía_日本語"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "café.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "hidden.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "con espacios.txt"), []byte("xy"), 0o644); err != nil {
		t.Fatal(err)
	}
	hiddenPtr, _ := windows.UTF16PtrFromString(filepath.Join(left, "hidden.txt"))
	if err := windows.SetFileAttributes(hiddenPtr, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
		t.Fatalf("set hidden: %v", err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Issues) != 0 {
		t.Fatalf("unexpected issues: %v", result.Issues)
	}
	if len(result.Entries) != 4 {
		t.Fatalf("expected 4 entries, got %d: %+v", len(result.Entries), result.Entries)
	}
	byPath := map[string]model.Entry{}
	for _, entry := range result.Entries {
		byPath[entry.RelativePath] = entry
	}
	cafe, ok := byPath["café.txt"]
	if !ok || cafe.SizeBytes != 3 || cafe.SHA256 == nil || *cafe.SHA256 != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("unexpected café.txt entry: %+v", cafe)
	}
	hidden, ok := byPath["hidden.txt"]
	if !ok || hidden.SizeBytes != 0 || hidden.SHA256 == nil || *hidden.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("unexpected hidden.txt entry: %+v", hidden)
	}
	dir, ok := byPath["vacía_日本語"]
	if !ok || dir.Kind != model.KindDirectory || dir.SHA256 != nil {
		t.Fatalf("empty unicode directory missing or wrong: %+v", dir)
	}
	if _, ok := byPath["con espacios.txt"]; !ok {
		t.Fatal("file with spaces missing")
	}
	if result.Entries[0].RelativePath > result.Entries[1].RelativePath {
		t.Fatal("entries must be sorted by relative path")
	}
}

func TestInaccessibleIsIssue(t *testing.T) {
	left, right := makeFolders(t)
	locked := filepath.Join(left, "locked.txt")
	if err := os.WriteFile(locked, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	ptr, _ := windows.UTF16PtrFromString(locked)
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("open exclusive: %v", err)
	}
	defer windows.CloseHandle(handle)

	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, entry := range result.Entries {
		if entry.RelativePath == "locked.txt" {
			t.Fatalf("locked file must not appear as an entry: %+v", entry)
		}
	}
	found := false
	for _, issue := range result.Issues {
		if issue.RelativePath != nil && *issue.RelativePath == "locked.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("locked file must be reported as an issue: %v", result.Issues)
	}
}

func TestHashDetectsEqualMetadataChange(t *testing.T) {
	left, right := makeFolders(t)
	path := filepath.Join(left, "same.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixed := time.Unix(1_600_000_000, 0)
	if err := os.Chtimes(path, fixed, fixed); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	before, err := Scan(&pair.Left, control.New())
	if err != nil || len(before.Entries) != 1 {
		t.Fatalf("scan before: %v %+v", err, before)
	}
	if err := os.WriteFile(path, []byte("xyz"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fixed, fixed); err != nil {
		t.Fatalf("chtimes 2: %v", err)
	}
	after, err := Scan(&pair.Left, control.New())
	if err != nil || len(after.Entries) != 1 {
		t.Fatalf("scan after: %v %+v", err, after)
	}
	if before.Entries[0].ModifiedTime != after.Entries[0].ModifiedTime {
		t.Fatalf("test setup: modification times differ: %d vs %d", before.Entries[0].ModifiedTime, after.Entries[0].ModifiedTime)
	}
	if before.Entries[0].SizeBytes != after.Entries[0].SizeBytes {
		t.Fatal("test setup: sizes differ")
	}
	if *before.Entries[0].SHA256 == *after.Entries[0].SHA256 {
		t.Fatal("hash must change even with equal size and modification time")
	}
}

func TestInternalNameCollisionIsReportedWithoutWrites(t *testing.T) {
	left, right := makeFolders(t)
	internal := filepath.Join(left, ".folder-sync-lab")
	if err := os.Mkdir(internal, 0o755); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(internal, "user.txt")
	if err := os.WriteFile(userFile, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Issues) == 0 {
		t.Fatal("unowned .folder-sync-lab must be reported as an issue")
	}
	for _, entry := range result.Entries {
		if strings.Contains(entry.RelativePath, "user.txt") {
			t.Fatalf("internal area contents must not be scanned as user data: %+v", entry)
		}
	}
	data, err := os.ReadFile(userFile)
	if err != nil || string(data) != "keep" {
		t.Fatalf("foreign internal area was modified: %v %q", err, data)
	}
	rightItems, _ := os.ReadDir(right)
	if len(rightItems) != 0 {
		t.Fatalf("scan must not write to the other root: %v", rightItems)
	}
}

func TestOwnedInternalAreaIsSkipped(t *testing.T) {
	left, right := makeFolders(t)
	internal := filepath.Join(left, ".folder-sync-lab")
	if err := os.MkdirAll(filepath.Join(internal, "versions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(internal, "owner.json"), []byte("folder-sync-lab\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(internal, "versions", "old.bak"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Issues) != 0 {
		t.Fatalf("owned internal area must not raise issues: %v", result.Issues)
	}
	if len(result.Entries) != 1 || result.Entries[0].RelativePath != "a.txt" {
		t.Fatalf("owned internal area must be excluded: %+v", result.Entries)
	}
}

func TestNestedJunctionIsNotFollowed(t *testing.T) {
	left, right := makeFolders(t)
	outside := filepath.Join(filepath.Dir(left), "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "private.txt"), []byte("do not follow"), 0o644); err != nil {
		t.Fatal(err)
	}
	makeJunction(t, filepath.Join(left, "jump"), outside)
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Entries) != 0 {
		t.Fatalf("junction target must not be scanned: %+v", result.Entries)
	}
	found := false
	for _, issue := range result.Issues {
		if issue.RelativePath != nil && *issue.RelativePath == "jump" {
			found = true
		}
	}
	if !found {
		t.Fatalf("junction must be reported as an issue: %v", result.Issues)
	}
}

func TestInternalNameBelowRootIsUserData(t *testing.T) {
	left, right := makeFolders(t)
	userDir := filepath.Join(left, "project", ".folder-sync-lab")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "user.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Issues) != 0 {
		t.Fatalf("nested .folder-sync-lab is user data: %v", result.Issues)
	}
	found := false
	for _, entry := range result.Entries {
		if entry.RelativePath == "project/.folder-sync-lab/user.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("nested internal name missing from entries: %+v", result.Entries)
	}
	plan := planner.Plan(result, model.NewSnapshot(), nil, model.OneWay)
	if len(plan.Issues) != 0 {
		t.Fatalf("plan must accept nested internal name below root: %v", plan.Issues)
	}
	found = false
	for _, op := range plan.Operations {
		if op.RelativePath == "project/.folder-sync-lab/user.txt" && op.Kind == model.OpCopyNew {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected copy of nested user file: %+v", plan.Operations)
	}
}

func TestModifiedTimePreservesNtfsFraction(t *testing.T) {
	left, right := makeFolders(t)
	path := filepath.Join(left, "fraction.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := time.Unix(1_600_000_000, 750_000_000)
	if err := os.Chtimes(path, want, want); err != nil {
		t.Fatal(err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	result, err := Scan(&pair.Left, control.New())
	if err != nil || len(result.Entries) != 1 {
		t.Fatalf("scan: %v %+v", err, result)
	}
	if result.Entries[0].ModifiedTime != 1_600_000_000 || result.Entries[0].ModifiedTimeSubsecNanos != 750_000_000 {
		t.Fatalf("unexpected timestamp: %d.%09d", result.Entries[0].ModifiedTime, result.Entries[0].ModifiedTimeSubsecNanos)
	}
}

func TestCancelledScanStopsWithoutWrites(t *testing.T) {
	left, right := makeFolders(t)
	if err := os.WriteFile(filepath.Join(left, "a.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	ctrl := control.New()
	ctrl.Cancel()
	if _, err := Scan(&pair.Left, ctrl); !syncerr.IsCancelled(err) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	leftItems, _ := os.ReadDir(left)
	rightItems, _ := os.ReadDir(right)
	if len(leftItems) != 1 || len(rightItems) != 0 {
		t.Fatalf("cancelled scan must not write: left=%v right=%v", leftItems, rightItems)
	}
}
