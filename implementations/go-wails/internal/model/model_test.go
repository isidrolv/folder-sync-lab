package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProfileJSONRoundtripAndModeDefault(t *testing.T) {
	p := NewProfile("p1", `C:\left`, `D:\right`, "vol-a", "vol-b")
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded Profile
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded != p {
		t.Fatalf("roundtrip mismatch: got %+v want %+v", decoded, p)
	}
	legacy := `{"id":"p2","left_path":"C:\\a","right_path":"D:\\b","left_volume":"va","right_volume":"vb"}`
	var fromLegacy Profile
	if err := json.Unmarshal([]byte(legacy), &fromLegacy); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if fromLegacy.Mode != OneWay {
		t.Fatalf("missing mode must default to one_way, got %q", fromLegacy.Mode)
	}
	if err := json.Unmarshal([]byte(`{"id":"p3","unknown":1}`), &fromLegacy); err == nil {
		t.Fatal("unknown profile fields must be rejected")
	}
}

func TestValidSHA256(t *testing.T) {
	valid := strings.Repeat("a1", 32)
	if !ValidSHA256(valid) || !IsHash(valid) {
		t.Fatal("valid lowercase hash rejected")
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat("a", 63), strings.Repeat("a", 65)} {
		if ValidSHA256(bad) {
			t.Errorf("invalid hash accepted: %q", bad)
		}
	}
}

func TestPlanCountsAndNormalization(t *testing.T) {
	plan := SyncPlan{
		Operations: []Operation{{Kind: OpCopyNew}, {Kind: OpReplace}, {Kind: OpReplace}, {Kind: OpUnchanged}, {Kind: OpConflict}, {Kind: OpPendingAbsence}, {Kind: OpCreateDirectory}},
	}
	counts := plan.Counts()
	if counts.New != 1 || counts.Replace != 2 || counts.Unchanged != 1 || counts.Conflict != 1 || counts.PendingAbsence != 1 || counts.CreateDir != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
	var snapshot Snapshot
	snapshot.Normalize()
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if string(data) != `{"entries":[],"issues":[]}` {
		t.Fatalf("normalized snapshot must serialize empty arrays, got %s", data)
	}
	if NormalizeMode("") != OneWay || NormalizeMode(TwoWay) != TwoWay || !IsValidMode(OneWay) || IsValidMode("mirror") {
		t.Fatal("mode normalization failed")
	}
}
