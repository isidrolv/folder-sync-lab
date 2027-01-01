// Package backup manages the reserved .folder-sync-lab area and retained previous versions.
package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/planner"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/winfs"
)

const (
	// InternalDirName is the reserved directory at the destination root.
	InternalDirName = ".folder-sync-lab"
	// OwnerFileName proves the internal area belongs to this application.
	OwnerFileName = "owner.json"
	// OwnerMarker is the exact marker content.
	OwnerMarker = "folder-sync-lab"
)

// Versions manages `.folder-sync-lab` under one destination root.
type Versions struct {
	root string
}

// Open creates the internal area when missing or verifies our ownership marker.
// It refuses to adopt an existing directory without our marker or belonging to another application.
func Open(destinationRoot string) (*Versions, error) {
	root := filepath.Join(destinationRoot, InternalDirName)
	info, err := winfs.StatPath(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, syncerr.IO(err)
		}
		versionsDir := filepath.Join(root, "versions")
		if err := os.MkdirAll(versionsDir, 0o755); err != nil {
			return nil, syncerr.IO(err)
		}
		marker := filepath.Join(root, OwnerFileName)
		if err := writeMarker(marker); err != nil {
			return nil, err
		}
		return &Versions{root: root}, nil
	}
	if !info.IsDir() || info.IsUnsupported() {
		return nil, syncerr.InvalidRoot("%s is not a usable application directory", InternalDirName)
	}
	marker := filepath.Join(root, OwnerFileName)
	markerInfo, err := winfs.StatPath(marker)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, syncerr.InvalidRoot("%s exists without an ownership marker; move it aside before synchronizing", InternalDirName)
		}
		return nil, syncerr.IO(err)
	}
	if !markerInfo.IsRegularFile() || markerInfo.IsUnsupported() {
		return nil, syncerr.InvalidRoot("%s exists without an ownership marker; move it aside before synchronizing", InternalDirName)
	}
	content, err := os.ReadFile(marker)
	if err != nil {
		return nil, syncerr.IO(err)
	}
	if strings.TrimSpace(string(content)) != OwnerMarker {
		return nil, syncerr.InvalidRoot("%s belongs to another application", InternalDirName)
	}
	versionsDir := filepath.Join(root, "versions")
	versionsInfo, err := winfs.StatPath(versionsDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, syncerr.IO(err)
		}
		if err := os.MkdirAll(versionsDir, 0o755); err != nil {
			return nil, syncerr.IO(err)
		}
	} else if !versionsInfo.IsDir() || versionsInfo.IsUnsupported() {
		return nil, syncerr.InvalidRoot("%s/versions is not a usable directory", InternalDirName)
	}
	return &Versions{root: root}, nil
}

func writeMarker(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return syncerr.IO(err)
	}
	if _, err := f.WriteString(OwnerMarker); err != nil {
		f.Close()
		return syncerr.IO(err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return syncerr.IO(err)
	}
	if err := f.Close(); err != nil {
		return syncerr.IO(err)
	}
	return nil
}

// Root returns the `.folder-sync-lab` directory path.
func (v *Versions) Root() string { return v.root }

// VersionsDir returns the retained-versions directory path.
func (v *Versions) VersionsDir() string { return filepath.Join(v.root, "versions") }

// Retain copies the current destination file into versions/<relative>.<stamp>.bak.
// The copy is written to a uniquely named new file, flushed and closed. On failure the
// partial version file is removed and the caller must not publish the replacement.
func (v *Versions) Retain(relativePath, existing string) (string, error) {
	if !planner.ValidPath(relativePath) {
		return "", syncerr.Changed("Invalid relative path for version retention")
	}
	versionsDir := v.VersionsDir()
	folder := filepath.Join(versionsDir, filepath.FromSlash(relativePath))
	exists, info, err := pathsInspect(versionsDir, folder)
	if err != nil {
		return "", err
	}
	if exists && (!info.IsDir() || info.IsUnsupported()) {
		return "", syncerr.Changed("Version destination path is not a directory")
	}
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		return "", syncerr.IO(err)
	}
	parent := filepath.Dir(folder)
	base := filepath.Base(folder)
	stamp := time.Now().UnixNano()
	for attempt := 0; attempt < 1000; attempt++ {
		name := fmt.Sprintf("%s.%d.bak", base, stamp)
		if attempt > 0 {
			name = fmt.Sprintf("%s.%d-%d.bak", base, stamp, attempt)
		}
		target := filepath.Join(parent, name)
		if err := copyToNewFile(existing, target); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		return target, nil
	}
	return "", syncerr.Changed("Unable to allocate a unique version name")
}

func pathsInspect(root, target string) (bool, winfs.Info, error) {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, winfs.Info{}, syncerr.Changed("Version path escapes the internal area")
	}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, statErr := winfs.StatPath(current)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return false, winfs.Info{}, nil
			}
			return false, winfs.Info{}, syncerr.IO(statErr)
		}
		if info.IsUnsupported() {
			return false, winfs.Info{}, syncerr.Changed("Version area contains a reparse or unsupported entry")
		}
		if current == target {
			return true, info, nil
		}
		if !info.IsDir() {
			return false, winfs.Info{}, syncerr.Changed("Version area contains a non-directory ancestor")
		}
	}
	return false, winfs.Info{}, nil
}

func copyToNewFile(sourcePath, targetPath string) error {
	handle, info, err := winfs.OpenReadShared(sourcePath)
	if err != nil {
		return syncerr.IO(err)
	}
	defer windows.CloseHandle(handle)
	if !info.IsRegularFile() {
		return syncerr.Changed("Existing destination is not a regular file")
	}
	target, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		return syncerr.IO(err)
	}
	buffer := make([]byte, 1024*1024)
	var written uint64
	for {
		var read uint32
		if err := windows.ReadFile(handle, buffer, &read, nil); err != nil {
			target.Close()
			os.Remove(targetPath)
			return syncerr.IO(err)
		}
		if read == 0 {
			break
		}
		if _, err := target.Write(buffer[:read]); err != nil {
			target.Close()
			os.Remove(targetPath)
			return syncerr.IO(err)
		}
		written += uint64(read)
	}
	if written != info.Size {
		target.Close()
		os.Remove(targetPath)
		return syncerr.Changed("Destination changed while retaining version")
	}
	if err := target.Sync(); err != nil {
		target.Close()
		os.Remove(targetPath)
		return syncerr.IO(err)
	}
	if err := target.Close(); err != nil {
		os.Remove(targetPath)
		return syncerr.IO(err)
	}
	return nil
}

// UsedBytes sums the size of retained versions.
func (v *Versions) UsedBytes() (uint64, error) {
	var total uint64
	err := walkSum(v.VersionsDir(), &total)
	return total, err
}

func walkSum(dir string, total *uint64) error {
	info, err := winfs.StatPath(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return syncerr.IO(err)
	}
	if !info.IsDir() || info.IsUnsupported() {
		return syncerr.Changed("Version area is not a regular directory")
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return syncerr.IO(err)
	}
	for _, item := range items {
		path := filepath.Join(dir, item.Name())
		child, err := winfs.StatPath(path)
		if err != nil {
			return syncerr.IO(err)
		}
		if child.IsUnsupported() {
			continue
		}
		if child.IsDir() {
			if err := walkSum(path, total); err != nil {
				return err
			}
		} else {
			*total += child.Size
		}
	}
	return nil
}
