// Package stream copies an open source handle into an unpublished temporary file,
// hashing while copying and then re-reading the temporary to verify it before publication.
package stream

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/winfs"
)

const bufferSize = 1024 * 1024

// Phase identifies copy or verification progress.
type Phase string

const (
	PhaseCopying   Phase = "copying"
	PhaseVerifying Phase = "verifying"
)

// Progress reports bounded streaming progress for one item.
type Progress struct {
	Phase Phase
	Bytes uint64
	Total uint64
}

// VerifiedCopy is the result of a verified temporary copy.
type VerifiedCopy struct {
	Bytes uint64
}

// CopyToUnpublished copies source (from offset 0) to the already-created, empty temporary file.
// The caller owns creation, sync/cleanup and publication of the temporary file.
func CopyToUnpublished(source windows.Handle, temporary *os.File, expectedBytes uint64, expectedHash string, ctrl *control.RunControl, emit func(Progress)) (VerifiedCopy, error) {
	if ctrl == nil {
		ctrl = control.New()
	}
	if emit == nil {
		emit = func(Progress) {}
	}
	if err := ctrl.Checkpoint(); err != nil {
		return VerifiedCopy{}, err
	}
	if !model.ValidSHA256(expectedHash) {
		return VerifiedCopy{}, syncerr.Changed("Invalid expected SHA-256")
	}
	info, err := temporary.Stat()
	if err != nil {
		return VerifiedCopy{}, syncerr.IO(err)
	}
	if info.Size() != 0 {
		return VerifiedCopy{}, syncerr.Changed("Temporary destination must be empty")
	}
	if err := winfs.SeekStart(source); err != nil {
		return VerifiedCopy{}, syncerr.IO(err)
	}
	buffer := make([]byte, bufferSize)
	hasher := sha256.New()
	var bytesCopied uint64
	for {
		if err := ctrl.Checkpoint(); err != nil {
			return VerifiedCopy{}, err
		}
		var read uint32
		if err := windows.ReadFile(source, buffer, &read, nil); err != nil {
			return VerifiedCopy{}, syncerr.IO(err)
		}
		if read == 0 {
			break
		}
		if ^uint64(0)-bytesCopied < uint64(read) {
			return VerifiedCopy{}, syncerr.Changed("Source size overflow")
		}
		bytesCopied += uint64(read)
		if bytesCopied > expectedBytes {
			return VerifiedCopy{}, syncerr.Changed("Source grew after preview")
		}
		if _, err := temporary.Write(buffer[:read]); err != nil {
			return VerifiedCopy{}, syncerr.IO(err)
		}
		_, _ = hasher.Write(buffer[:read])
		emit(Progress{Phase: PhaseCopying, Bytes: bytesCopied, Total: expectedBytes})
	}
	if bytesCopied != expectedBytes || hex.EncodeToString(hasher.Sum(nil)) != expectedHash {
		return VerifiedCopy{}, syncerr.Changed("Source content changed after preview")
	}
	if err := ctrl.Checkpoint(); err != nil {
		return VerifiedCopy{}, err
	}
	if err := temporary.Sync(); err != nil {
		return VerifiedCopy{}, syncerr.IO(err)
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		return VerifiedCopy{}, syncerr.IO(err)
	}
	verifyHasher := sha256.New()
	var verified uint64
	for {
		if err := ctrl.Checkpoint(); err != nil {
			return VerifiedCopy{}, err
		}
		read, err := temporary.Read(buffer)
		if err != nil && err != io.EOF {
			return VerifiedCopy{}, syncerr.IO(err)
		}
		if read == 0 {
			break
		}
		if ^uint64(0)-verified < uint64(read) {
			return VerifiedCopy{}, syncerr.Changed("Temporary size overflow")
		}
		verified += uint64(read)
		if verified > expectedBytes {
			return VerifiedCopy{}, syncerr.Changed("Temporary grew during verification")
		}
		_, _ = verifyHasher.Write(buffer[:read])
		emit(Progress{Phase: PhaseVerifying, Bytes: verified, Total: expectedBytes})
	}
	if verified != expectedBytes || hex.EncodeToString(verifyHasher.Sum(nil)) != expectedHash {
		return VerifiedCopy{}, syncerr.Changed("Temporary content failed verification")
	}
	if err := ctrl.Checkpoint(); err != nil {
		return VerifiedCopy{}, err
	}
	return VerifiedCopy{Bytes: bytesCopied}, nil
}
