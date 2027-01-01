// Package planner implements the pure planning rules. It never reads or writes a selected folder.
package planner

import (
	"sort"
	"strings"
	"unicode"

	"folder-sync-lab/go-wails/internal/model"
)

const InternalDirName = ".folder-sync-lab"

// Plan computes the operations for one-way A -> B (or reports that two-way is not implemented).
// Baseline is accepted for interface parity with the shared contract; the reference
// one-way planner does not consume it and two-way planning is explicitly blocked.
func Plan(left, right model.Snapshot, _ *model.Baseline, mode model.SyncMode) model.SyncPlan {
	result := model.NewPlan()
	result.Issues = append(result.Issues, left.Issues...)
	result.Issues = append(result.Issues, right.Issues...)
	if mode == "" {
		mode = model.OneWay
	}
	if mode == model.TwoWay {
		result.Issues = append(result.Issues, model.Issue{
			RelativePath: nil,
			Reason:       "Bidirectional planning is not implemented yet; no writes permitted",
		})
	} else if mode != model.OneWay {
		result.Issues = append(result.Issues, model.Issue{
			RelativePath: nil,
			Reason:       "Unsupported synchronization mode",
		})
	}

	a := index(&left, &result.Issues)
	b := index(&right, &result.Issues)
	if len(result.Issues) > 0 {
		return result
	}

	keySet := make(map[string]struct{}, len(a)+len(b))
	for key := range a {
		keySet[key] = struct{}{}
	}
	for key := range b {
		keySet[key] = struct{}{}
	}
	paths := make([]string, 0, len(keySet))
	for key := range keySet {
		paths = append(paths, key)
	}
	sort.Strings(paths)

	aKeys := sortedKeys(a)
	bKeys := sortedKeys(b)
	var blockedParents []string

	for _, path := range paths {
		if hasBlockedParent(blockedParents, path) {
			continue
		}
		source, hasSource := a[path]
		target, hasTarget := b[path]
		var entry *model.Entry
		if hasSource {
			entry = source
		} else {
			entry = target
		}
		if entry == nil {
			continue
		}

		implicitConflict := (hasSource && source.Kind == model.KindFile && hasDescendant(bKeys, path+"/")) ||
			(hasTarget && target.Kind == model.KindFile && hasDescendant(aKeys, path+"/"))

		var kind model.OperationKind
		if implicitConflict {
			kind = model.OpConflict
		} else {
			switch {
			case !hasSource && hasTarget:
				kind = model.OpUnchanged
			case hasSource && !hasTarget && source.Kind == model.KindDirectory:
				kind = model.OpCreateDirectory
			case hasSource && !hasTarget:
				kind = model.OpCopyNew
			case hasSource && hasTarget && source.Kind != target.Kind:
				kind = model.OpConflict
			case hasSource && hasTarget && source.Kind == model.KindDirectory:
				kind = model.OpUnchanged
			case hasSource && hasTarget && model.EqualHashPtr(source.SHA256, target.SHA256):
				kind = model.OpUnchanged
			case hasSource && hasTarget:
				kind = model.OpReplace
			}
		}

		if kind == model.OpConflict {
			blockedParents = append(blockedParents, path)
		}

		writes := kind == model.OpCopyNew || kind == model.OpReplace || kind == model.OpCreateDirectory
		var bytes uint64
		if kind == model.OpCopyNew || kind == model.OpReplace {
			bytes = entry.SizeBytes
		}
		if ^uint64(0)-result.TransferBytes < bytes {
			return model.SyncPlan{
				Operations:    []model.Operation{},
				Issues:        []model.Issue{{RelativePath: nil, Reason: "Transfer byte total exceeds supported range"}},
				TransferBytes: 0,
			}
		}
		result.TransferBytes += bytes
		var direction *model.Direction
		if writes {
			d := model.LeftToRight
			direction = &d
		}
		result.Operations = append(result.Operations, model.Operation{
			RelativePath: entry.RelativePath,
			Kind:         kind,
			Direction:    direction,
			Bytes:        bytes,
		})
	}
	return result
}

func index(snapshot *model.Snapshot, issues *[]model.Issue) map[string]*model.Entry {
	entries := make(map[string]*model.Entry, len(snapshot.Entries))
	for i := range snapshot.Entries {
		entry := &snapshot.Entries[i]
		validHash := model.HasValidSHA256(entry.SHA256)
		var validMetadata bool
		switch entry.Kind {
		case model.KindFile:
			validMetadata = validHash
		case model.KindDirectory:
			validMetadata = entry.SizeBytes == 0 && entry.SHA256 == nil
		default:
			validMetadata = false
		}
		key := strings.ToLower(entry.RelativePath)
		_, duplicate := entries[key]
		entries[key] = entry
		if !ValidPath(entry.RelativePath) || !validMetadata || duplicate || entry.ModifiedTimeSubsecNanos >= 1_000_000_000 {
			*issues = append(*issues, model.Issue{
				RelativePath: stringPtr(entry.RelativePath),
				Reason:       "Invalid path, content metadata, or case-insensitive duplicate",
			})
		}
	}
	// Detect files used as ancestors of other entries (inconsistent snapshot).
	paths := make([]string, 0, len(entries))
	for key := range entries {
		paths = append(paths, key)
	}
	sort.Strings(paths)
	for _, path := range paths {
		parent := path
		for {
			idx := strings.LastIndexByte(parent, '/')
			if idx < 0 {
				break
			}
			parent = parent[:idx]
			if ancestor, ok := entries[parent]; ok && ancestor.Kind == model.KindFile {
				*issues = append(*issues, model.Issue{
					RelativePath: stringPtr(path),
					Reason:       "Snapshot contains a file as an ancestor",
				})
				break
			}
		}
	}
	return entries
}

func stringPtr(value string) *string { return &value }

func sortedKeys(entries map[string]*model.Entry) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func hasDescendant(sortedKeys []string, prefix string) bool {
	idx := sort.SearchStrings(sortedKeys, prefix)
	return idx < len(sortedKeys) && strings.HasPrefix(sortedKeys[idx], prefix)
}

func hasBlockedParent(blockedParents []string, path string) bool {
	for _, parent := range blockedParents {
		if strings.HasPrefix(path, parent+"/") {
			return true
		}
	}
	return false
}

// ValidHash reports whether value is a lowercase 64-character SHA-256 hex digest.
func ValidHash(value string) bool { return model.ValidSHA256(value) }

// ValidTemporaryPath accepts only the internal-area temporary form `.folder-sync-lab/<file>`.
func ValidTemporaryPath(path string) bool {
	rest, ok := strings.CutPrefix(path, InternalDirName+"/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return false
	}
	return validComponent(rest)
}

// ValidPath validates a JSON relative path using Windows rules.
// It rejects traversal, absolute/alternate separators, reserved device names,
// control characters, trailing dots/spaces and the reserved root internal area.
func ValidPath(path string) bool {
	if path == "" {
		return false
	}
	parts := strings.Split(path, "/")
	if strings.EqualFold(parts[0], InternalDirName) {
		return false
	}
	for _, part := range parts {
		if !validComponent(part) {
			return false
		}
	}
	return true
}

func validComponent(part string) bool {
	if part == "" || part == "." || part == ".." {
		return false
	}
	if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return false
	}
	for _, r := range part {
		if unicode.IsControl(r) || strings.ContainsRune(`\:<>"|?*`, r) {
			return false
		}
	}
	stem := part
	if dot := strings.IndexByte(part, '.'); dot >= 0 {
		stem = part[:dot]
	}
	stem = asciiUpper(stem)
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return false
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) {
		if stem[3] >= '1' && stem[3] <= '9' {
			return false
		}
	}
	return true
}

func asciiUpper(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}
