// Package scanner walks a validated Windows root and produces a content snapshot.
// It never writes to the scanned folders and never follows reparse points.
package scanner

import (
	"crypto/sha256"
	"os"

	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/paths"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/winfs"
)

const (
	hashBufferSize = 1024 * 1024
	ownerFileName  = "owner.json"
	ownerMarker    = "folder-sync-lab"
)

// Scan returns a snapshot of root (entries sorted by relative path) or an error.
// Per-entry problems (unreadable, locked, changed, unsupported) are reported as issues;
// cancellation stops immediately with syncerr.ErrCancelled.
func Scan(root *paths.ValidatedRoot, ctrl *control.RunControl) (model.Snapshot, error) {
	if ctrl == nil {
		ctrl = control.New()
	}
	if err := ctrl.Checkpoint(); err != nil {
		return model.Snapshot{}, err
	}
	if err := root.VerifyIdentity(root.Identity); err != nil {
		return model.Snapshot{}, err
	}
	guards, err := openAncestorGuards(root.Path)
	if err != nil {
		return model.Snapshot{}, err
	}
	defer func() {
		for _, handle := range guards {
			windows.CloseHandle(handle)
		}
	}()
	result := model.NewSnapshot()
	if err := visit(root.Path, root.Path, ctrl, &result); err != nil {
		return model.Snapshot{}, err
	}
	if err := root.VerifyIdentity(root.Identity); err != nil {
		return model.Snapshot{}, err
	}
	sort.Slice(result.Entries, func(i, j int) bool {
		return result.Entries[i].RelativePath < result.Entries[j].RelativePath
	})
	return result, nil
}

func openAncestorGuards(root string) ([]windows.Handle, error) {
	var guards []windows.Handle
	current := root
	for {
		handle, err := winfs.OpenDirectoryGuard(current)
		if err != nil {
			for _, h := range guards {
				windows.CloseHandle(h)
			}
			return nil, syncerr.Unsupported("Directory is a reparse point or unavailable: %s", current)
		}
		guards = append(guards, handle)
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return guards, nil
}

// OwnedInternalArea reports whether path/.folder-sync-lab carries our ownership marker.
// It never follows reparse points and never writes.
func OwnedInternalArea(path string) bool {
	info, err := winfs.StatPath(path)
	if err != nil || !info.IsDir() || info.IsUnsupported() {
		return false
	}
	ownerPath := filepath.Join(path, ownerFileName)
	ownerInfo, err := winfs.StatPath(ownerPath)
	if err != nil || !ownerInfo.IsRegularFile() {
		return false
	}
	content, err := os.ReadFile(ownerPath)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(content)) == ownerMarker
}

func relative(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func report(result *model.Snapshot, root, path, reason string) {
	var relPtr *string
	if rel, ok := relative(root, path); ok {
		relPtr = &rel
	}
	result.Issues = append(result.Issues, model.Issue{RelativePath: relPtr, Reason: reason})
}

func visit(root, directory string, ctrl *control.RunControl, result *model.Snapshot) error {
	if err := ctrl.Checkpoint(); err != nil {
		return err
	}
	guard, err := winfs.OpenDirectoryGuard(directory)
	if err != nil {
		report(result, root, directory, err.Error())
		return nil
	}
	defer windows.CloseHandle(guard)

	items, err := os.ReadDir(directory)
	if err != nil {
		report(result, root, directory, err.Error())
		return nil
	}
	for _, item := range items {
		if err := ctrl.Checkpoint(); err != nil {
			return err
		}
		name := item.Name()
		path := filepath.Join(directory, name)
		rel, ok := relative(root, path)
		if !ok {
			report(result, root, path, "Non-Unicode path unsupported")
			continue
		}
		if directory == root && strings.EqualFold(name, ".folder-sync-lab") {
			if OwnedInternalArea(path) {
				continue
			}
			report(result, root, path, "Reserved internal directory requires an application ownership marker")
			continue
		}
		meta, err := winfs.StatPath(path)
		if err != nil {
			report(result, root, path, err.Error())
			continue
		}
		if meta.IsUnsupported() {
			report(result, root, path, "Reparse, encrypted, offline or cloud files are unsupported")
			continue
		}
		switch {
		case meta.IsDir():
			seconds, nanos, tsErr := winfs.UnixTime(meta.LastWriteTime)
			if tsErr != nil {
				report(result, root, path, tsErr.Error())
				continue
			}
			result.Entries = append(result.Entries, model.Entry{
				RelativePath:            rel,
				Kind:                    model.KindDirectory,
				SizeBytes:               0,
				ModifiedTime:            seconds,
				ModifiedTimeSubsecNanos: nanos,
				SHA256:                  nil,
			})
			if err := visit(root, path, ctrl, result); err != nil {
				return err
			}
		case meta.IsRegularFile():
			entry, err := readEntry(path, rel, meta, ctrl)
			if err != nil {
				if syncerr.IsCancelled(err) {
					return err
				}
				report(result, root, path, err.Error())
				continue
			}
			result.Entries = append(result.Entries, entry)
		default:
			report(result, root, path, "Not a regular file or directory")
		}
	}
	return nil
}

func readEntry(path, relativePath string, before winfs.Info, ctrl *control.RunControl) (model.Entry, error) {
	handle, opened, err := winfs.OpenReadNoWriteShare(path)
	if err != nil {
		return model.Entry{}, err
	}
	defer windows.CloseHandle(handle)
	if !opened.IsRegularFile() || !winfs.Unchanged(before, opened) {
		return model.Entry{}, syncerr.Changed("File changed before reading: %s", relativePath)
	}
	hasher := sha256.New()
	buffer := make([]byte, hashBufferSize)
	digest, bytesRead, err := winfs.HashHandle(handle, hasher, buffer, ctrl.Checkpoint)
	if err != nil {
		return model.Entry{}, err
	}
	after, err := winfs.InfoFromHandle(handle)
	if err != nil {
		return model.Entry{}, err
	}
	pathAfter, err := winfs.StatPath(path)
	if err != nil {
		return model.Entry{}, err
	}
	if bytesRead != opened.Size || !winfs.Unchanged(opened, after) || !winfs.Unchanged(after, pathAfter) {
		return model.Entry{}, syncerr.Changed("File changed while reading: %s", relativePath)
	}
	seconds, nanos, err := winfs.UnixTime(after.LastWriteTime)
	if err != nil {
		return model.Entry{}, err
	}
	hashCopy := digest
	return model.Entry{
		RelativePath:            relativePath,
		Kind:                    model.KindFile,
		SizeBytes:               bytesRead,
		ModifiedTime:            seconds,
		ModifiedTimeSubsecNanos: nanos,
		SHA256:                  &hashCopy,
	}, nil
}
