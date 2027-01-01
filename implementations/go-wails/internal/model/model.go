// Package model holds the serializable contracts shared with spec/scenarios.
package model

import (
	"bytes"
	"encoding/json"
	"strings"
)

// EntryKind is "file" or "directory".
type EntryKind string

const (
	KindFile      EntryKind = "file"
	KindDirectory EntryKind = "directory"
)

// Entry describes one regular file or directory relative to a root.
type Entry struct {
	RelativePath            string    `json:"relative_path"`
	Kind                    EntryKind `json:"kind"`
	SizeBytes               uint64    `json:"size_bytes"`
	ModifiedTime            int64     `json:"modified_time"`
	ModifiedTimeSubsecNanos uint32    `json:"modified_time_subsec_nanos"`
	SHA256                  *string   `json:"sha256"`
}

// Issue describes a blocking problem found while scanning or planning.
type Issue struct {
	RelativePath *string `json:"relative_path"`
	Reason       string  `json:"reason"`
}

// Snapshot is the result of scanning one root.
type Snapshot struct {
	Entries []Entry `json:"entries"`
	Issues  []Issue `json:"issues"`
}

// NewSnapshot returns an empty snapshot with non-nil JSON arrays.
func NewSnapshot() Snapshot {
	return Snapshot{Entries: []Entry{}, Issues: []Issue{}}
}

// Normalize replaces nil slices with empty ones so JSON output matches the schema.
func (s *Snapshot) Normalize() {
	if s.Entries == nil {
		s.Entries = []Entry{}
	}
	if s.Issues == nil {
		s.Issues = []Issue{}
	}
}

// SyncMode selects the synchronization direction policy.
type SyncMode string

const (
	OneWay SyncMode = "one_way"
	TwoWay SyncMode = "two_way"
)

// Baseline stores the last verified common hash per relative path.
// A nil hash means "verified absent on both sides".
type Baseline struct {
	Hashes map[string]*string `json:"hashes"`
}

// NewBaseline returns an empty baseline with a non-nil map.
func NewBaseline() Baseline {
	return Baseline{Hashes: map[string]*string{}}
}

// Direction is the transfer direction of an operation.
type Direction string

const (
	LeftToRight Direction = "left_to_right"
	RightToLeft Direction = "right_to_left"
)

// OperationKind is the action proposed for one relative path.
type OperationKind string

const (
	OpCopyNew         OperationKind = "copy_new"
	OpReplace         OperationKind = "replace"
	OpCreateDirectory OperationKind = "create_directory"
	OpUnchanged       OperationKind = "unchanged"
	OpConflict        OperationKind = "conflict"
	OpPendingAbsence  OperationKind = "pending_absence"
)

// Operation is one planned action. Direction is nil for non-writing operations.
type Operation struct {
	RelativePath string        `json:"relative_path"`
	Kind         OperationKind `json:"kind"`
	Direction    *Direction    `json:"direction"`
	Bytes        uint64        `json:"bytes"`
}

// IsWrite reports whether the operation would modify the destination.
func (o Operation) IsWrite() bool {
	return o.Kind == OpCopyNew || o.Kind == OpReplace || o.Kind == OpCreateDirectory
}

// SyncPlan is the complete analysis result.
type SyncPlan struct {
	Operations    []Operation `json:"operations"`
	Issues        []Issue     `json:"issues"`
	TransferBytes uint64      `json:"transfer_bytes"`
}

// NewPlan returns an empty plan with non-nil JSON arrays.
func NewPlan() SyncPlan {
	return SyncPlan{Operations: []Operation{}, Issues: []Issue{}, TransferBytes: 0}
}

// Summary counts operations by kind (handy for the CLI and future UI).
type PlanCounts struct {
	New            int
	Replace        int
	CreateDir      int
	Unchanged      int
	Conflict       int
	PendingAbsence int
}

// Counts returns the number of operations per kind.
func (p SyncPlan) Counts() PlanCounts {
	var c PlanCounts
	for _, op := range p.Operations {
		switch op.Kind {
		case OpCopyNew:
			c.New++
		case OpReplace:
			c.Replace++
		case OpCreateDirectory:
			c.CreateDir++
		case OpUnchanged:
			c.Unchanged++
		case OpConflict:
			c.Conflict++
		case OpPendingAbsence:
			c.PendingAbsence++
		}
	}
	return c
}

// Profile is one saved pair of roots with their volume identities.
type Profile struct {
	ID          string   `json:"id"`
	LeftPath    string   `json:"left_path"`
	RightPath   string   `json:"right_path"`
	LeftVolume  string   `json:"left_volume"`
	RightVolume string   `json:"right_volume"`
	Mode        SyncMode `json:"mode"`
}

// NewProfile creates a one-way profile with the given identities.
func NewProfile(id, leftPath, rightPath, leftVolume, rightVolume string) Profile {
	return Profile{
		ID:          id,
		LeftPath:    leftPath,
		RightPath:   rightPath,
		LeftVolume:  leftVolume,
		RightVolume: rightVolume,
		Mode:        OneWay,
	}
}

type profileAlias Profile

// UnmarshalJSON defaults a missing mode to one_way, mirroring the reference serde default.
func (p *Profile) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var alias profileAlias
	if err := dec.Decode(&alias); err != nil {
		return err
	}
	if alias.Mode == "" {
		alias.Mode = OneWay
	}
	*p = Profile(alias)
	return nil
}

// ValidSHA256 reports whether value is a lowercase 64-character hexadecimal digest.
func ValidSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// HasValidSHA256 reports whether the optional hash is present and valid.
func HasValidSHA256(value *string) bool {
	return value != nil && ValidSHA256(*value)
}

// EqualHashPtr compares two optional hashes by value.
func EqualHashPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// CloneHashPtr returns an independent copy of an optional hash.
func CloneHashPtr(h *string) *string {
	if h == nil {
		return nil
	}
	v := *h
	return &v
}

// IsValidMode reports whether mode is a known synchronization mode.
func IsValidMode(mode SyncMode) bool {
	return mode == OneWay || mode == TwoWay
}

// NormalizeMode maps the zero value to one_way.
func NormalizeMode(mode SyncMode) SyncMode {
	if mode == "" {
		return OneWay
	}
	return mode
}

// EqualFoldPath compares two relative paths case-insensitively (Windows semantics).
func EqualFoldPath(a, b string) bool {
	return strings.EqualFold(a, b)
}
