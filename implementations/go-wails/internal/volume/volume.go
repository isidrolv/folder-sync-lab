// Package volume reads local Windows volume identity, filesystem and space information.
package volume

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/syncerr"
)

// Info describes one local volume.
type Info struct {
	Identity       string `json:"identity"`
	Filesystem     string `json:"filesystem"`
	TotalBytes     uint64 `json:"total_bytes"`
	FreeBytes      uint64 `json:"free_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
}

// ForPath reads volume information for an arbitrary existing local path.
func ForPath(path string) (Info, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return Info{}, syncerr.IO(err)
	}
	mountBuf := make([]uint16, 32768)
	if err := windows.GetVolumePathName(pathPtr, &mountBuf[0], uint32(len(mountBuf))); err != nil {
		return Info{}, syncerr.IO(err)
	}
	mount := windows.UTF16ToString(mountBuf)
	mountPtr, err := windows.UTF16PtrFromString(mount)
	if err != nil {
		return Info{}, syncerr.IO(err)
	}
	driveType := windows.GetDriveType(mountPtr)
	if driveType != windows.DRIVE_FIXED && driveType != windows.DRIVE_REMOVABLE {
		return Info{}, syncerr.Unsupported("Only fixed/removable local volumes are supported")
	}
	guidBuf := make([]uint16, 128)
	if err := windows.GetVolumeNameForVolumeMountPoint(mountPtr, &guidBuf[0], uint32(len(guidBuf))); err != nil {
		return Info{}, syncerr.IO(err)
	}
	fsBuf := make([]uint16, 64)
	var serial, maxComponent, flags uint32
	if err := windows.GetVolumeInformation(
		mountPtr,
		nil, 0,
		&serial,
		&maxComponent,
		&flags,
		&fsBuf[0],
		uint32(len(fsBuf)),
	); err != nil {
		return Info{}, syncerr.IO(err)
	}
	filesystem := windows.UTF16ToString(fsBuf)
	if !strings.EqualFold(filesystem, "NTFS") && !strings.EqualFold(filesystem, "exFAT") {
		return Info{}, syncerr.Unsupported("Unsupported filesystem: %s", filesystem)
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(mountPtr, &available, &total, &free); err != nil {
		return Info{}, syncerr.IO(err)
	}
	used := uint64(0)
	if total > free {
		used = total - free
	}
	return Info{
		Identity:       fmt.Sprintf("%s:%08x", strings.ToLower(windows.UTF16ToString(guidBuf)), serial),
		Filesystem:     filesystem,
		TotalBytes:     total,
		FreeBytes:      free,
		AvailableBytes: available,
		UsedBytes:      used,
	}, nil
}
