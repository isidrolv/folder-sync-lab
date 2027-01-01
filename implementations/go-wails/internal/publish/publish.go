// Package publish performs the final same-volume rename of a verified temporary file.
package publish

import (
	"errors"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/syncerr"
)

// File atomically publishes temporary over destination.
// replace=true uses MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH (the previous
// destination must already be retained in the versions area).
// replace=false omits REPLACE_EXISTING so an unexpected destination makes the call fail
// instead of overwriting it. The destination is never opened for truncation.
func File(temporary, destination string, replace bool) error {
	from, err := windows.UTF16PtrFromString(temporary)
	if err != nil {
		return syncerr.IO(err)
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return syncerr.IO(err)
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	if err := windows.MoveFileEx(from, to, flags); err != nil {
		return syncerr.IO(err)
	}
	return nil
}

// IsAlreadyExists reports whether err is a rename collision with an existing destination.
func IsAlreadyExists(err error) bool {
	return errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS)
}
