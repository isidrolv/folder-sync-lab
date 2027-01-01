package backup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCreatesOwnedArea(t *testing.T) {
	dest := t.TempDir()
	versions, err := Open(dest)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	marker, err := os.ReadFile(filepath.Join(dest, ".folder-sync-lab", "owner.json"))
	if err != nil || strings.TrimSpace(string(marker)) != OwnerMarker {
		t.Fatalf("owner marker missing or wrong: %q err=%v", marker, err)
	}
	info, err := os.Stat(filepath.Join(dest, ".folder-sync-lab", "versions"))
	if err != nil || !info.IsDir() {
		t.Fatalf("versions dir missing: %v", err)
	}
	again, err := Open(dest)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	if again.Root() != versions.Root() {
		t.Fatalf("root mismatch: %q vs %q", again.Root(), versions.Root())
	}
	used, err := versions.UsedBytes()
	if err != nil || used != 0 {
		t.Fatalf("fresh versions used bytes = %d, %v", used, err)
	}
}

func TestOpenRejectsForeignDirectory(t *testing.T) {
	dest := t.TempDir()
	internal := filepath.Join(dest, ".folder-sync-lab")
	if err := os.Mkdir(internal, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(internal, "user.txt")
	if err := os.WriteFile(foreign, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dest); err == nil {
		t.Fatal("directory without marker must block")
	}
	data, err := os.ReadFile(foreign)
	if err != nil || string(data) != "keep me" {
		t.Fatalf("foreign content modified: %q err=%v", data, err)
	}
}

func TestOpenRejectsWrongMarker(t *testing.T) {
	dest := t.TempDir()
	internal := filepath.Join(dest, ".folder-sync-lab")
	if err := os.Mkdir(internal, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(internal, "owner.json"), []byte("another-app"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Open(dest)
	if err == nil || !strings.Contains(err.Error(), "belongs to another application") {
		t.Fatalf("expected ownership error, got %v", err)
	}
}

func TestOpenRejectsReparseInternalArea(t *testing.T) {
	dest := t.TempDir()
	outside := filepath.Join(filepath.Dir(dest), "outside-internal-"+filepath.Base(dest))
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd.exe", "/D", "/C", "mklink", "/J", filepath.Join(dest, ".folder-sync-lab"), outside).CombinedOutput(); err != nil {
		t.Skipf("mklink /J unavailable: %v %s", err, out)
	}
	if _, err := Open(dest); err == nil {
		t.Fatal("reparse point internal area must be rejected")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatalf("nothing may be written through a reparse point: %v", entries)
	}
}

func TestRetainCopiesContentAndUsedBytes(t *testing.T) {
	dest := t.TempDir()
	existing := filepath.Join(dest, "doc.txt")
	if err := os.WriteFile(existing, []byte("anterior"), 0o644); err != nil {
		t.Fatal(err)
	}
	versions, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	first, err := versions.Retain("doc.txt", existing)
	if err != nil {
		t.Fatalf("retain 1: %v", err)
	}
	second, err := versions.Retain("doc.txt", existing)
	if err != nil {
		t.Fatalf("retain 2: %v", err)
	}
	if first == second {
		t.Fatal("retained version names must be unique")
	}
	for _, path := range []string{first, second} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "anterior" {
			t.Fatalf("version %s content mismatch: %q err=%v", path, data, err)
		}
		if !strings.HasPrefix(filepath.Base(path), "doc.txt.") || !strings.HasSuffix(filepath.Base(path), ".bak") {
			t.Fatalf("unexpected version name %s", path)
		}
	}
	used, err := versions.UsedBytes()
	if err != nil || used != uint64(len("anterior")*2) {
		t.Fatalf("used bytes = %d err=%v", used, err)
	}
}

func TestRetainPreservesRelativeFolders(t *testing.T) {
	dest := t.TempDir()
	sub := filepath.Join(dest, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(sub, "file.txt")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	versions, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := versions.Retain("sub/file.txt", existing)
	if err != nil {
		t.Fatalf("retain nested: %v", err)
	}
	if filepath.Dir(kept) != filepath.Join(dest, ".folder-sync-lab", "versions", "sub") {
		t.Fatalf("unexpected nested version path %s", kept)
	}
	if data, _ := os.ReadFile(kept); string(data) != "old" {
		t.Fatalf("unexpected nested version content %q", data)
	}
}

func TestRetainRejectsUnsafePath(t *testing.T) {
	dest := t.TempDir()
	versions, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := versions.Retain("../escape.txt", filepath.Join(dest, "x")); err == nil {
		t.Fatal("unsafe relative path must be rejected")
	}
}
