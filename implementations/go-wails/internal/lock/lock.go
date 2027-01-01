// Package lock implements the cross-process Windows mutex shared by all Folder Sync Lab
// implementations: Global\FolderSyncLab.Execution.v1.
//
// The lock excludes concurrent analyze/execute/recovery operations across processes.
// It is not a recovery protocol: a process may terminate after publication while the
// mutex is released by the OS, so pending journal records are checked separately.
package lock

import (
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/syncerr"
)

// Name is the global mutex name shared with the other five implementations.
const Name = `Global\FolderSyncLab.Execution.v1`

// mutexName is the name used by Acquire; production code never changes it.
// Tests may override it only when an external process already holds the canonical mutex.
var mutexName = Name

const (
	waitObject0   = 0x00000000
	waitAbandoned = 0x00000080
	waitTimeout   = 0x00000102
	waitFailed    = 0xffffffff
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procCreateMutexW  = kernel32.NewProc("CreateMutexW")
	procWaitForSingle = kernel32.NewProc("WaitForSingleObject")

	heldMu      sync.Mutex
	heldThreads = map[uint32]struct{}{}
)

// Guard owns the Win32 mutex on one locked OS thread.
// It must be released on the same goroutine that acquired it; use `defer guard.Release()`.
type Guard struct {
	handle    windows.Handle
	tid       uint32
	abandoned bool
	released  bool
}

// WasAbandoned reports whether a previous owner terminated without releasing the mutex.
// Callers treat this as a hint to check pending recovery before writing.
func (g *Guard) WasAbandoned() bool { return g.abandoned }

// Acquire tries to take the lab mutex without waiting.
func Acquire() (*Guard, error) {
	return acquireWithin(0)
}

// AcquireWaiting waits up to timeout (milliseconds rounded down) for the lab mutex.
func AcquireWaiting(timeout time.Duration) (*Guard, error) {
	if timeout < 0 {
		timeout = 0
	}
	ms := timeout.Milliseconds()
	if ms > math.MaxUint32 {
		ms = math.MaxUint32
	}
	return acquireWithin(uint32(ms))
}

func acquireWithin(milliseconds uint32) (*Guard, error) {
	// Win32 mutexes are owned by OS threads; pin this goroutine until Release.
	runtime.LockOSThread()
	unlocked := true
	defer func() {
		if unlocked {
			runtime.UnlockOSThread()
		}
	}()

	tid := windows.GetCurrentThreadId()
	heldMu.Lock()
	_, alreadyHeld := heldThreads[tid]
	heldMu.Unlock()
	if alreadyHeld {
		return nil, syncerr.Changed("This thread already owns the synchronization lock")
	}

	name, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, syncerr.IO(err)
	}
	r1, _, createErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	handle := windows.Handle(r1)
	if handle == 0 {
		return nil, syncerr.IO(createErr)
	}

	event, _, waitErr := procWaitForSingle.Call(uintptr(handle), uintptr(milliseconds))
	result := uint32(event)
	if result == waitObject0 || result == waitAbandoned {
		heldMu.Lock()
		heldThreads[tid] = struct{}{}
		heldMu.Unlock()
		unlocked = false // ownership of the thread lock moves to the Guard
		return &Guard{
			handle:    handle,
			tid:       tid,
			abandoned: result == waitAbandoned,
		}, nil
	}
	windows.CloseHandle(handle)
	if result == waitTimeout {
		return nil, syncerr.Changed("Another synchronization is active")
	}
	if result == waitFailed {
		return nil, syncerr.IO(waitErr)
	}
	return nil, syncerr.IO(waitErr)
}

// Release releases the mutex, closes the handle and unlocks the OS thread.
// It is idempotent.
func (g *Guard) Release() error {
	if g == nil || g.released {
		return nil
	}
	g.released = true
	releaseErr := windows.ReleaseMutex(g.handle)
	closeErr := windows.CloseHandle(g.handle)
	heldMu.Lock()
	delete(heldThreads, g.tid)
	heldMu.Unlock()
	runtime.UnlockOSThread()
	if releaseErr != nil {
		return syncerr.IO(releaseErr)
	}
	if closeErr != nil {
		return syncerr.IO(closeErr)
	}
	return nil
}
