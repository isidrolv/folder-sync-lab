// Package paths validates local Windows roots and guards against alias/nesting and reparse redirection.
package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/volume"
	"folder-sync-lab/go-wails/internal/winfs"
)

// ValidatedRoot is a canonical, real, existing directory with its volume identity.
type ValidatedRoot struct {
	Path     string
	Identity string
}

// ValidatedPair holds two distinct, non-nested validated roots.
type ValidatedPair struct {
	Left  ValidatedRoot
	Right ValidatedRoot
}

// ValidatePair canonicalizes both roots, rejects reparse components, same/nested roots
// and unsupported volumes or filesystems.
func ValidatePair(left, right string) (ValidatedPair, error) {
	l, err := validateRoot(left)
	if err != nil {
		return ValidatedPair{}, err
	}
	r, err := validateRoot(right)
	if err != nil {
		return ValidatedPair{}, err
	}
	a := strings.ToLower(l.Path)
	b := strings.ToLower(r.Path)
	aTrim := strings.TrimRight(a, `\`)
	bTrim := strings.TrimRight(b, `\`)
	if a == b || strings.HasPrefix(a, bTrim+`\`) || strings.HasPrefix(b, aTrim+`\`) {
		return ValidatedPair{}, syncerr.InvalidRoot("Roots must be distinct and not nested")
	}
	return ValidatedPair{Left: l, Right: r}, nil
}

func validateRoot(input string) (ValidatedRoot, error) {
	if strings.TrimSpace(input) == "" {
		return ValidatedRoot{}, syncerr.InvalidRoot("Root must be an existing directory")
	}
	absolute, err := filepath.Abs(input)
	if err != nil {
		return ValidatedRoot{}, syncerr.IO(err)
	}
	absolute = filepath.Clean(absolute)
	if err := VerifyComponents(absolute); err != nil {
		return ValidatedRoot{}, err
	}
	info, err := winfs.StatPath(absolute)
	if err != nil {
		return ValidatedRoot{}, syncerr.IO(err)
	}
	if !info.IsDir() || info.IsUnsupported() {
		return ValidatedRoot{}, syncerr.InvalidRoot("Root must be an existing directory")
	}
	handle, err := winfs.OpenDirectoryShared(absolute)
	if err != nil {
		return ValidatedRoot{}, syncerr.IO(err)
	}
	canonical, finalErr := winfs.FinalPath(handle)
	windows.CloseHandle(handle)
	if finalErr != nil {
		return ValidatedRoot{}, syncerr.IO(finalErr)
	}
	canonical = filepath.Clean(canonical)
	if err := VerifyComponents(canonical); err != nil {
		return ValidatedRoot{}, err
	}
	vol, err := volume.ForPath(canonical)
	if err != nil {
		return ValidatedRoot{}, err
	}
	return ValidatedRoot{Path: canonical, Identity: vol.Identity}, nil
}

// VerifyIdentity re-checks every path component and the volume identity before using a root.
func (r ValidatedRoot) VerifyIdentity(expected string) error {
	if err := VerifyComponents(r.Path); err != nil {
		return err
	}
	info, err := winfs.StatPath(r.Path)
	if err != nil {
		return syncerr.IO(err)
	}
	if !info.IsDir() || info.IsUnsupported() {
		return syncerr.Changed("Root is no longer a usable directory")
	}
	current, err := volume.ForPath(r.Path)
	if err != nil {
		return err
	}
	if current.Identity != expected || current.Identity != r.Identity {
		return syncerr.Changed("Volume identity differs from validated profile")
	}
	return nil
}

// VerifyComponents requires a local drive-letter path (C:\...) and rejects any reparse
// point (junction or symlink) in the path or its ancestors.
func VerifyComponents(path string) error {
	path = filepath.Clean(path)
	volName := filepath.VolumeName(path)
	if len(volName) != 2 || volName[1] != ':' || !isASCIILetter(volName[0]) {
		return syncerr.Unsupported("Only local drive-letter roots are supported")
	}
	rest := path[len(volName):]
	if !strings.HasPrefix(rest, `\`) {
		return syncerr.Unsupported("Only local drive-letter roots are supported")
	}
	current := path
	for {
		ptr, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return syncerr.IO(err)
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil {
			return syncerr.IO(err)
		}
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return syncerr.InvalidRoot("Reparse points in the root path are unsupported")
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return nil
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// InspectWithinRoot walks the existing components from root to target without following
// reparse points. It returns exists=false when target (or an intermediate directory) does
// not exist. Reparse points, unsupported attributes and non-directory intermediates fail closed.
func InspectWithinRoot(root, target string) (exists bool, info winfs.Info, err error) {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false, winfs.Info{}, syncerr.InvalidRoot("Path escapes the destination root")
	}
	if rel == "." || rel == "" {
		return false, winfs.Info{}, syncerr.InvalidRoot("Path refers to the root itself")
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false, winfs.Info{}, syncerr.InvalidRoot("Path escapes the destination root")
	}
	parts := strings.Split(rel, string(filepath.Separator))
	current := root
	for i, part := range parts {
		current = filepath.Join(current, part)
		st, statErr := winfs.StatPath(current)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, windows.ERROR_FILE_NOT_FOUND) || errors.Is(statErr, windows.ERROR_PATH_NOT_FOUND) {
				return false, winfs.Info{}, nil
			}
			return false, winfs.Info{}, syncerr.IO(statErr)
		}
		if st.IsUnsupported() {
			return false, winfs.Info{}, syncerr.Changed("Path contains an unsupported reparse, encrypted, offline or cloud entry: %s", filepath.ToSlash(rel))
		}
		last := i == len(parts)-1
		if !last && !st.IsDir() {
			return false, winfs.Info{}, syncerr.Changed("Path contains a non-directory ancestor: %s", filepath.ToSlash(rel))
		}
		if last {
			return true, st, nil
		}
	}
	return false, winfs.Info{}, nil
}

// JoinRelative joins a validated JSON relative path ("/" separated) under root using native separators.
func JoinRelative(root, relative string) string {
	return filepath.Join(root, filepath.FromSlash(relative))
}
