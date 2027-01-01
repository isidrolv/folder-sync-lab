// Package winfs wraps the Windows file APIs used by the paths, scanner and executor packages.
package winfs

import (
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"math"
	"syscall"

	"golang.org/x/sys/windows"
)

// Attributes that make an entry unsupported for synchronization:
// reparse points (symlinks, junctions, cloud placeholders), EFS encrypted files,
// offline files and cloud recall-on-open / recall-on-data-access placeholders.
const UnsupportedAttributes = windows.FILE_ATTRIBUTE_REPARSE_POINT |
	windows.FILE_ATTRIBUTE_ENCRYPTED |
	windows.FILE_ATTRIBUTE_OFFLINE |
	windows.FILE_ATTRIBUTE_RECALL_ON_OPEN |
	windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

// Share modes used when locking down read sources or directory guards.
const (
	shareRead       = windows.FILE_SHARE_READ
	shareAll        = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	openExisting    = windows.OPEN_EXISTING
	flagOpenReparse = windows.FILE_FLAG_OPEN_REPARSE_POINT
	flagBackup      = windows.FILE_FLAG_BACKUP_SEMANTICS
	flagSequential  = windows.FILE_FLAG_SEQUENTIAL_SCAN
)

// Info is the metadata snapshot used to detect changes between checks.
type Info struct {
	Attributes    uint32
	Size          uint64
	CreationTime  windows.Filetime
	LastWriteTime windows.Filetime
}

// IsDir reports whether the entry is a directory.
func (i Info) IsDir() bool { return i.Attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 }

// IsUnsupported reports reparse points, EFS, offline and cloud placeholder attributes.
func (i Info) IsUnsupported() bool { return i.Attributes&UnsupportedAttributes != 0 }

// IsRegularFile reports whether the entry is a non-directory without unsupported attributes.
func (i Info) IsRegularFile() bool { return !i.IsDir() && !i.IsUnsupported() }

// Unchanged compares the fields used to detect concurrent modification.
func Unchanged(a, b Info) bool {
	return a.Size == b.Size &&
		a.LastWriteTime == b.LastWriteTime &&
		a.CreationTime == b.CreationTime &&
		a.Attributes == b.Attributes
}

func infoFromFileTime(attrs uint32, creation, lastWrite windows.Filetime, size uint64) Info {
	return Info{Attributes: attrs, Size: size, CreationTime: creation, LastWriteTime: lastWrite}
}

func infoFromByHandle(data *windows.ByHandleFileInformation) Info {
	size := uint64(data.FileSizeHigh)<<32 | uint64(data.FileSizeLow)
	return infoFromFileTime(data.FileAttributes, data.CreationTime, data.LastWriteTime, size)
}

// InfoFromHandle reads metadata for an open handle.
func InfoFromHandle(handle windows.Handle) (Info, error) {
	var data windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &data); err != nil {
		return Info{}, err
	}
	return infoFromByHandle(&data), nil
}

// StatPath reads metadata without following a final reparse point.
// It uses a reparse-aware handle instead of a path-only FindFirstFile call.
func StatPath(path string) (Info, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return Info{}, err
	}
	handle, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, shareAll, nil, openExisting, flagOpenReparse|flagBackup, 0)
	if err != nil {
		return Info{}, err
	}
	defer windows.CloseHandle(handle)
	return InfoFromHandle(handle)
}

// OpenReadNoWriteShare opens a regular file for reading with FILE_SHARE_READ only.
// While the handle is open, other processes cannot write to or delete the file.
// FILE_FLAG_OPEN_REPARSE_POINT avoids following symlinks or junctions.
func OpenReadNoWriteShare(path string) (windows.Handle, Info, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, Info{}, err
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ, shareRead, nil, openExisting, flagOpenReparse|flagSequential, 0)
	if err != nil {
		return 0, Info{}, err
	}
	info, err := InfoFromHandle(handle)
	if err != nil {
		windows.CloseHandle(handle)
		return 0, Info{}, err
	}
	return handle, info, nil
}

// OpenReadShared opens a regular file for reading with share read/write/delete (used for destination checks).
func OpenReadShared(path string) (windows.Handle, Info, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, Info{}, err
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ, shareAll, nil, openExisting, flagOpenReparse|flagSequential, 0)
	if err != nil {
		return 0, Info{}, err
	}
	info, err := InfoFromHandle(handle)
	if err != nil {
		windows.CloseHandle(handle)
		return 0, Info{}, err
	}
	return handle, info, nil
}

// OpenDirectoryGuard opens a directory without following reparse points and with
// FILE_SHARE_READ only, keeping ancestors from being renamed or deleted while scanning.
func OpenDirectoryGuard(path string) (windows.Handle, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, shareRead, nil, openExisting, flagOpenReparse|flagBackup, 0)
	if err != nil {
		return 0, err
	}
	info, err := InfoFromHandle(handle)
	if err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	if !info.IsDir() || info.IsUnsupported() {
		windows.CloseHandle(handle)
		return 0, errors.New("Directory is a reparse point or unavailable")
	}
	return handle, nil
}

// OpenDirectoryShared opens a directory handle without following reparse points and
// without blocking concurrent access; used for final-path resolution.
func OpenDirectoryShared(path string) (windows.Handle, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, shareAll, nil, openExisting, flagOpenReparse|flagBackup, 0)
	if err != nil {
		return 0, err
	}
	info, err := InfoFromHandle(handle)
	if err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	if !info.IsDir() || info.IsUnsupported() {
		windows.CloseHandle(handle)
		return 0, errors.New("Directory is a reparse point or unavailable")
	}
	return handle, nil
}

// FinalPath returns the volume-qualified final path of an open handle, without the \\?\ prefix
// when the path uses a drive letter. UNC and device paths are returned unchanged.
func FinalPath(handle windows.Handle) (string, error) {
	buf := make([]uint16, 1024)
	for {
		n, callErr := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0 /* VOLUME_NAME_DOS */)
		if callErr != nil {
			return "", callErr
		}
		if int(n) < len(buf) {
			name := windows.UTF16ToString(buf[:n])
			// GetFinalPathNameByHandle returns VOLUME_NAME_DOS as \\?\C:\...
			if len(name) >= 4 && name[:4] == `\\?\` && !(len(name) >= 8 && name[:8] == `\\?\UNC\`) {
				name = name[4:]
			}
			return name, nil
		}
		buf = make([]uint16, n+1)
	}
}

// SetLastWriteTime applies the source modification time to a published regular file.
// The handle is opened with FILE_WRITE_ATTRIBUTES and without following reparse points.
func SetLastWriteTime(path string, lastWrite windows.Filetime) error {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(ptr, windows.FILE_WRITE_ATTRIBUTES, shareAll, nil, openExisting, flagOpenReparse, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	info, err := InfoFromHandle(handle)
	if err != nil {
		return err
	}
	if !info.IsRegularFile() {
		return errors.New("not a regular file")
	}
	return windows.SetFileTime(handle, nil, nil, &lastWrite)
}

// SeekStart rewinds an open file handle to offset zero.
func SeekStart(handle windows.Handle) error {
	_, err := syscall.Seek(syscall.Handle(handle), 0, io.SeekStart)
	return err
}

// HashHandle streams the whole handle through SHA-256 using a bounded buffer.
// checkpoint is called before every block and may return ErrCancelled.
func HashHandle(handle windows.Handle, h hash.Hash, buf []byte, checkpoint func() error) (string, uint64, error) {
	if err := SeekStart(handle); err != nil {
		return "", 0, err
	}
	var total uint64
	for {
		if checkpoint != nil {
			if err := checkpoint(); err != nil {
				return "", total, err
			}
		}
		var read uint32
		if err := windows.ReadFile(handle, buf, &read, nil); err != nil {
			return "", total, err
		}
		if read == 0 {
			break
		}
		if total > math.MaxUint64-uint64(read) {
			return "", total, errors.New("file size overflow")
		}
		total += uint64(read)
		_, _ = h.Write(buf[:read])
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}

// UnixTime converts a Windows FILETIME to (seconds, nanoseconds) since the Unix epoch.
func UnixTime(ft windows.Filetime) (int64, uint32, error) {
	ticks := uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
	const epochTicks = 116444736000000000
	if ticks >= epochTicks {
		delta := ticks - epochTicks
		seconds := delta / 10_000_000
		if seconds > math.MaxInt64 {
			return 0, 0, errors.New("Timestamp outside i64")
		}
		nanos := (delta % 10_000_000) * 100
		return int64(seconds), uint32(nanos), nil
	}
	delta := epochTicks - ticks
	seconds := delta / 10_000_000
	rem := delta % 10_000_000
	if seconds > math.MaxInt64 {
		return 0, 0, errors.New("Timestamp outside i64")
	}
	if rem == 0 {
		return -int64(seconds), 0, nil
	}
	return -int64(seconds) - 1, uint32((10_000_000 - rem) * 100), nil
}
