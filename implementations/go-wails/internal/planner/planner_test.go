package planner

import (
	"strings"
	"testing"

	"folder-sync-lab/go-wails/internal/model"
)

func hashOf(c byte) string { return strings.Repeat(string(c), 64) }

func hashPtr(c byte) *string {
	h := hashOf(c)
	return &h
}

func fileEntry(path string, hash byte, modified int64) model.Entry {
	return model.Entry{
		RelativePath: path,
		Kind:         model.KindFile,
		SizeBytes:    4,
		ModifiedTime: modified,
		SHA256:       hashPtr(hash),
	}
}

func dirEntry(path string) model.Entry {
	return model.Entry{RelativePath: path, Kind: model.KindDirectory}
}

func snapshot(entries ...model.Entry) model.Snapshot {
	if entries == nil {
		entries = []model.Entry{}
	}
	return model.Snapshot{Entries: entries, Issues: []model.Issue{}}
}

func runOneWay(left, right model.Snapshot) model.SyncPlan {
	return Plan(left, right, nil, model.OneWay)
}

func TestOneWayRetainsDestinationOnly(t *testing.T) {
	p := runOneWay(snapshot(), snapshot(fileEntry("keep.txt", 'a', 1)))
	if len(p.Operations) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(p.Operations))
	}
	op := p.Operations[0]
	if op.Kind != model.OpUnchanged || op.Direction != nil || p.TransferBytes != 0 {
		t.Fatalf("unexpected destination-only operation: %+v transfer=%d", op, p.TransferBytes)
	}
}

func TestOneWaySourceWins(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("x.txt", 'a', 1)), snapshot(fileEntry("x.txt", 'b', 99)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpReplace {
		t.Fatalf("expected replace, got %+v", p.Operations)
	}
	op := p.Operations[0]
	if op.Direction == nil || *op.Direction != model.LeftToRight || p.TransferBytes != 4 {
		t.Fatalf("unexpected direction/bytes: %+v transfer=%d", op, p.TransferBytes)
	}
}

func TestSameSizeTimeDifferentHashIsChanged(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("x.txt", 'a', 1)), snapshot(fileEntry("x.txt", 'b', 1)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpReplace {
		t.Fatalf("expected replace, got %+v", p.Operations)
	}
}

func TestIdenticalContentUnchangedDespiteTimestamp(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("x.txt", 'a', 1)), snapshot(fileEntry("x.txt", 'a', 99)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpUnchanged || p.TransferBytes != 0 {
		t.Fatalf("expected unchanged, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestNewFileCountsBytes(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("日本語/x.txt", 'a', 1)), snapshot())
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpCopyNew || p.TransferBytes != 4 {
		t.Fatalf("expected copy_new 4 bytes, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestEmptyDirectoryIsCreated(t *testing.T) {
	p := runOneWay(snapshot(dirEntry("empty")), snapshot())
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpCreateDirectory || p.TransferBytes != 0 {
		t.Fatalf("expected create_directory, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestDirectoryDirectoryIsUnchanged(t *testing.T) {
	p := runOneWay(snapshot(dirEntry("d")), snapshot(dirEntry("d")))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpUnchanged || p.Operations[0].Direction != nil {
		t.Fatalf("expected unchanged directory, got %+v", p.Operations)
	}
}

func TestFileDirectoryCollisionIsConflict(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("folder", 'a', 1)), snapshot(dirEntry("folder")))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpConflict || p.Operations[0].Direction != nil || p.TransferBytes != 0 {
		t.Fatalf("expected conflict, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestUnsafeOrReservedPathsBlockPlan(t *testing.T) {
	for _, path := range []string{
		"../escape", "C:/absolute", `a\b`, "/root", "a/../b", "NUL.txt", "a.",
		".folder-sync-lab/data", "a//b", "a ", "CON", "com1.log", "LPT9", "a:stream",
		"a\x01b", "a/b.", "a/b ",
	} {
		p := runOneWay(snapshot(fileEntry(path, 'a', 1)), snapshot())
		if len(p.Issues) == 0 || len(p.Operations) != 0 {
			t.Errorf("path %q should block planning: issues=%v ops=%v", path, p.Issues, p.Operations)
		}
	}
}

func TestCaseCollisionWithinSnapshotBlocksPlan(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("A.txt", 'a', 1), fileEntry("a.txt", 'b', 1)), snapshot())
	if len(p.Issues) == 0 || len(p.Operations) != 0 {
		t.Fatalf("expected case collision issue, got issues=%v ops=%v", p.Issues, p.Operations)
	}
}

func TestWindowsCaseMatchIsNotASecondFile(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("A.txt", 'a', 1)), snapshot(fileEntry("a.txt", 'b', 1)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpReplace {
		t.Fatalf("expected replace, got %+v", p.Operations)
	}
	// The operation reports the source casing, matching the reference planner.
	if p.Operations[0].RelativePath != "A.txt" {
		t.Fatalf("expected source casing A.txt, got %q", p.Operations[0].RelativePath)
	}
}

func TestInvalidTimestampFractionBlocksPlan(t *testing.T) {
	entry := fileEntry("x.txt", 'a', 1)
	entry.ModifiedTimeSubsecNanos = 1_000_000_000
	p := runOneWay(snapshot(entry), snapshot())
	if len(p.Issues) == 0 || len(p.Operations) != 0 {
		t.Fatalf("expected timestamp issue, got %v %v", p.Issues, p.Operations)
	}
}

func TestMissingHashBlocksPlan(t *testing.T) {
	entry := fileEntry("x.txt", 'a', 1)
	entry.SHA256 = nil
	p := runOneWay(snapshot(entry), snapshot())
	if len(p.Issues) == 0 || len(p.Operations) != 0 {
		t.Fatalf("expected missing hash issue, got %v %v", p.Issues, p.Operations)
	}
}

func TestDirectoryMetadataMustBeEmpty(t *testing.T) {
	entry := dirEntry("d")
	entry.SizeBytes = 1
	p := runOneWay(snapshot(entry), snapshot())
	if len(p.Issues) == 0 || len(p.Operations) != 0 {
		t.Fatalf("expected directory metadata issue, got %v %v", p.Issues, p.Operations)
	}
}

func TestScannerIssueBlocksWrites(t *testing.T) {
	left := model.Snapshot{
		Entries: []model.Entry{fileEntry("x.txt", 'a', 1)},
		Issues:  []model.Issue{{RelativePath: strPtr("locked"), Reason: "access denied"}},
	}
	p := Plan(left, snapshot(), nil, model.OneWay)
	if len(p.Issues) != 1 || len(p.Operations) != 0 {
		t.Fatalf("scanner issue must block plan: %v %v", p.Issues, p.Operations)
	}
}

func TestUnfinishedTwoWayNeverFallsBackToOneWay(t *testing.T) {
	p := Plan(snapshot(fileEntry("x", 'a', 1)), snapshot(), nil, model.TwoWay)
	if len(p.Issues) == 0 || len(p.Operations) != 0 || p.TransferBytes != 0 {
		t.Fatalf("two-way must be blocked explicitly: %v %v", p.Issues, p.Operations)
	}
	found := false
	for _, issue := range p.Issues {
		if strings.Contains(issue.Reason, "Bidirectional planning is not implemented") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected explicit two-way issue, got %v", p.Issues)
	}
}

func TestConflictingParentNeverPlansChildWrite(t *testing.T) {
	p := runOneWay(snapshot(dirEntry("parent"), fileEntry("parent/child", 'a', 1)), snapshot(fileEntry("parent", 'b', 1)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpConflict || p.Operations[0].RelativePath != "parent" || p.TransferBytes != 0 {
		t.Fatalf("expected single parent conflict, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestImplicitSourceDirectoryConflictsWithDestinationFile(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("parent/child.txt", 'a', 1)), snapshot(fileEntry("parent", 'b', 1)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpConflict || p.Operations[0].RelativePath != "parent" || p.TransferBytes != 0 {
		t.Fatalf("expected conflict on parent, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestSourceFileConflictsWithImplicitDestinationDirectory(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("parent", 'a', 1)), snapshot(fileEntry("parent/child.txt", 'b', 1)))
	if len(p.Operations) != 1 || p.Operations[0].Kind != model.OpConflict || p.Operations[0].RelativePath != "parent" || p.TransferBytes != 0 {
		t.Fatalf("expected conflict on parent, got %+v transfer=%d", p.Operations, p.TransferBytes)
	}
}

func TestInconsistentSnapshotBlocksWrites(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("parent", 'a', 1), fileEntry("parent/child", 'b', 1)), snapshot())
	if len(p.Issues) == 0 || len(p.Operations) != 0 {
		t.Fatalf("expected file-as-ancestor issue, got %v %v", p.Issues, p.Operations)
	}
}

func TestByteTotalOverflowBlocksWrites(t *testing.T) {
	first := fileEntry("first", 'a', 1)
	first.SizeBytes = ^uint64(0)
	p := runOneWay(snapshot(first, fileEntry("second", 'a', 1)), snapshot())
	if len(p.Issues) != 1 || len(p.Operations) != 0 || p.TransferBytes != 0 {
		t.Fatalf("expected overflow issue with empty plan, got %+v", p)
	}
}

func TestOperationsAreOrderedCaseInsensitivelyAndDirectoryBeforeChild(t *testing.T) {
	src := snapshot(fileEntry("b.txt", 'a', 1), dirEntry("Dir"), fileEntry("Dir/x.txt", 'b', 1), fileEntry("a.txt", 'c', 1))
	p := runOneWay(src, snapshot())
	got := make([]string, 0, len(p.Operations))
	for _, op := range p.Operations {
		got = append(got, op.RelativePath)
	}
	want := []string{"a.txt", "b.txt", "Dir", "Dir/x.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("unexpected order: got %v want %v", got, want)
	}
	if p.TransferBytes != 12 {
		t.Fatalf("expected 12 transfer bytes, got %d", p.TransferBytes)
	}
}

func TestValidPathAcceptReject(t *testing.T) {
	valid := []string{"a", "a/b.txt", "日本語/x.txt", "café.txt", "a b/c d.txt", "COM0", "COM10", "project/.folder-sync-lab/user.txt", "a.b", "a..b"}
	for _, path := range valid {
		if !ValidPath(path) {
			t.Errorf("expected valid path %q", path)
		}
	}
	invalid := []string{"", ".", "..", "a/.", "a/..", ".folder-sync-lab", ".FOLDER-SYNC-LAB/x", "a/", "\\a", "a:b", "a*b", "a?b", "a\"b", "a<b", "a>b", "a|b", "CON", "prn.txt", "AUX", "nul.tar.gz", "COM1", "lpt9.txt", "a./b", "a /b", "a\x7fb", "a\u0085b"}
	for _, path := range invalid {
		if ValidPath(path) {
			t.Errorf("expected invalid path %q", path)
		}
	}
}

func TestValidTemporaryPath(t *testing.T) {
	for _, path := range []string{".folder-sync-lab/tmp-abc.part", ".folder-sync-lab/tmp-1"} {
		if !ValidTemporaryPath(path) {
			t.Errorf("expected valid temporary path %q", path)
		}
	}
	for _, path := range []string{"", ".folder-sync-lab/", ".folder-sync-lab/nested/tmp", ".folder-sync-lab/..", ".folder-sync-lab/.", "other/tmp", ".folder-sync-lab/tmp.", ".folder-sync-lab/tmp ", ".folder-sync-lab/a\\b", ".folder-sync-lab/CON"} {
		if ValidTemporaryPath(path) {
			t.Errorf("expected invalid temporary path %q", path)
		}
	}
}

func TestPlanOutputValidatesAgainstScenarioSchema(t *testing.T) {
	p := runOneWay(snapshot(fileEntry("a.txt", 'a', 1), dirEntry("empty")), snapshot(fileEntry("keep.txt", 'b', 1)))
	if len(p.Issues) != 0 {
		t.Fatalf("unexpected issues: %v", p.Issues)
	}
	if err := model.ValidatePlan(p); err != nil {
		t.Fatalf("plan does not satisfy schema: %v", err)
	}
}

func TestEmptyPlanSerializesArraysNotNull(t *testing.T) {
	p := Plan(snapshot(), snapshot(), nil, model.OneWay)
	if p.Operations == nil || p.Issues == nil {
		t.Fatalf("empty plan must have non-nil slices: %+v", p)
	}
	if err := model.ValidatePlan(p); err != nil {
		t.Fatalf("empty plan must validate: %v", err)
	}
}

func strPtr(value string) *string { return &value }
