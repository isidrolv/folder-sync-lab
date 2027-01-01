package paths

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"folder-sync-lab/go-wails/internal/syncerr"
)

func TestVerifyComponentsRejectsNonLocalDrivePaths(t *testing.T) {
	for _, path := range []string{`\\server\share\folder`, `\\?\C:\folder`, `C:relative`, `relative\path`, `\rooted`} {
		if err := VerifyComponents(path); err == nil {
			t.Errorf("expected unsupported path %q", path)
		}
	}
}

func TestVerifyComponentsRejectsJunctionInAncestors(t *testing.T) {
	temp := t.TempDir()
	target := filepath.Join(temp, "target")
	child := filepath.Join(target, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(temp, "alias")
	out, err := exec.Command("cmd.exe", "/D", "/C", "mklink", "/J", alias, target).CombinedOutput()
	if err != nil {
		t.Skipf("mklink /J unavailable: %v %s", err, out)
	}
	if err := VerifyComponents(filepath.Join(alias, "child")); err == nil {
		t.Fatal("junction ancestor must be rejected")
	}
}

func TestInspectWithinRoot(t *testing.T) {
	temp := t.TempDir()
	root := filepath.Join(temp, "root")
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "dir", "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	exists, info, err := InspectWithinRoot(root, file)
	if err != nil || !exists || !info.IsRegularFile() {
		t.Fatalf("existing file: exists=%v info=%+v err=%v", exists, info, err)
	}
	exists, _, err = InspectWithinRoot(root, filepath.Join(root, "dir", "missing.txt"))
	if err != nil || exists {
		t.Fatalf("missing file: exists=%v err=%v", exists, err)
	}
	if _, _, err := InspectWithinRoot(root, filepath.Join(root, "dir", "file.txt", "child")); err == nil {
		t.Fatal("file ancestor must fail")
	}
	if _, _, err := InspectWithinRoot(root, temp); err == nil {
		t.Fatal("path outside root must fail")
	}
	if _, _, err := InspectWithinRoot(root, filepath.Join(root, "..", "escape")); err == nil {
		t.Fatal("traversal outside root must fail")
	}

	outside := filepath.Join(temp, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(root, "jump")
	if out, err := exec.Command("cmd.exe", "/D", "/C", "mklink", "/J", junction, outside).CombinedOutput(); err != nil {
		t.Skipf("mklink /J unavailable: %v %s", err, out)
	}
	if _, _, err := InspectWithinRoot(root, filepath.Join(junction, "anything.txt")); err == nil {
		t.Fatal("reparse component inside root must fail")
	}
	if err := VerifyComponents(root); err != nil {
		t.Fatalf("plain root should verify: %v", err)
	}
}

func TestValidatePairRejectsEmptyInput(t *testing.T) {
	if _, err := ValidatePair("", t.TempDir()); err == nil {
		t.Fatal("empty root must be rejected")
	}
}

func TestValidatePairReturnsCanonicalRealPaths(t *testing.T) {
	temp := t.TempDir()
	left := filepath.Join(temp, "left")
	right := filepath.Join(temp, "right")
	if err := os.Mkdir(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(right, 0o755); err != nil {
		t.Fatal(err)
	}
	// Mixed case and trailing separator resolve to the same real directory.
	pair, err := ValidatePair(left+`\`, right)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if pair.Left.Path != left || pair.Right.Path != right {
		t.Fatalf("unexpected canonical paths: %q %q", pair.Left.Path, pair.Right.Path)
	}
	if pair.Left.Identity == "" || pair.Right.Identity == "" {
		t.Fatal("volume identities must be populated")
	}
	child := filepath.Join(left, "child")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidatePair(left, child); !syncerr.IsKind(err, syncerr.KindInvalidRoot) {
		t.Fatalf("nested root must be rejected as invalid root, got %v", err)
	}
}
