package lock

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMutexNameIsTheSharedContract(t *testing.T) {
	if Name != `Global\FolderSyncLab.Execution.v1` {
		t.Fatalf("mutex name changed: %q", Name)
	}
}

// ensureTestMutex uses the canonical shared mutex when this machine has it free.
// If another Folder Sync Lab implementation currently holds it (which is correct
// cross-implementation exclusion), mechanics are verified on an isolated test mutex
// with the same prefix so the suite does not kill or wait for a foreign process.
func ensureTestMutex(t *testing.T) {
	t.Helper()
	if mutexName != Name {
		return
	}
	guard, err := Acquire()
	if err == nil {
		_ = guard.Release()
		return
	}
	if !strings.Contains(err.Error(), "Another synchronization is active") {
		t.Fatalf("unexpected error probing canonical mutex: %v", err)
	}
	isolated := fmt.Sprintf(`Global\FolderSyncLab.Execution.test-%d`, os.Getpid())
	mutexName = isolated
	t.Logf("canonical mutex %s is currently held by another process (fail-closed verified); using isolated %s for mechanics", Name, isolated)
}

// TestLockChildProbe is both a no-op in the normal suite and the helper process
// entry point for the cross-process assertions in TestCrossProcessExclusionReleaseAndAbandonedState.
func TestLockChildProbe(t *testing.T) {
	if override := os.Getenv("FSL_LOCK_MUTEX_NAME"); override != "" {
		mutexName = override
	}
	mode := os.Getenv("FSL_LOCK_CHILD")
	switch mode {
	case "":
		return
	case "blocked":
		guard, err := Acquire()
		if err == nil {
			_ = guard.Release()
			t.Fatal("child acquired the lock while the parent still held it")
		}
		if !strings.Contains(err.Error(), "Another synchronization is active") {
			t.Fatalf("unexpected blocked error: %v", err)
		}
	case "acquire":
		guard, err := Acquire()
		if err != nil {
			t.Fatalf("child could not acquire released lock: %v", err)
		}
		if guard.WasAbandoned() {
			t.Fatal("fresh lock must not report abandoned")
		}
		if err := guard.Release(); err != nil {
			t.Fatalf("child release: %v", err)
		}
	case "abandon":
		guard, err := Acquire()
		if err != nil {
			t.Fatalf("child could not acquire lock to abandon it: %v", err)
		}
		_ = guard
		// Terminate while owning the mutex: Windows marks the mutex as abandoned.
		os.Exit(0)
	case "recursive":
		guard, err := Acquire()
		if err != nil {
			t.Fatalf("first acquire: %v", err)
		}
		if second, err := Acquire(); err == nil {
			_ = second.Release()
			t.Fatal("recursive acquisition on the same thread must fail")
		}
		if err := guard.Release(); err != nil {
			t.Fatalf("release: %v", err)
		}
	default:
		t.Fatalf("unknown probe mode %q", mode)
	}
}

func runChild(t *testing.T, mode string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockChildProbe$", "-test.count=1")
	cmd.Env = append(os.Environ(), "FSL_LOCK_CHILD="+mode, "FSL_LOCK_MUTEX_NAME="+mutexName)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child probe %q failed: %v\n%s", mode, err, out)
	}
}

func TestCrossProcessExclusionReleaseAndAbandonedState(t *testing.T) {
	ensureTestMutex(t)
	guard, err := Acquire()
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if guard.WasAbandoned() {
		t.Fatal("fresh guard must not be abandoned")
	}
	if second, err := Acquire(); err == nil {
		_ = second.Release()
		t.Fatal("recursive acquisition in the same thread must fail")
	}
	runChild(t, "blocked")
	if err := guard.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := guard.Release(); err != nil {
		t.Fatalf("release must be idempotent: %v", err)
	}
	runChild(t, "acquire")

	// Keep a non-owning handle alive so the named mutex is not destroyed when the
	// owner exits; this makes the abandoned state observable for the next acquirer.
	name, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		t.Fatal(err)
	}
	observer, _, _ := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if observer == 0 {
		t.Fatal("could not create observer handle for the named mutex")
	}
	defer windows.CloseHandle(windows.Handle(observer))

	runChild(t, "abandon")
	abandoned, err := Acquire()
	if err != nil {
		t.Fatalf("acquire after owner crash: %v", err)
	}
	if !abandoned.WasAbandoned() {
		t.Fatal("crashed owner must make the mutex report abandoned")
	}
	if err := abandoned.Release(); err != nil {
		t.Fatalf("release abandoned guard: %v", err)
	}
}

func TestAcquireWaitingTimesOutAndThenSucceeds(t *testing.T) {
	ensureTestMutex(t)
	guard, err := Acquire()
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if other, err := AcquireWaiting(40 * time.Millisecond); err == nil {
		_ = other.Release()
		t.Fatal("waiting acquire must time out while another owner holds the mutex")
	}
	result := make(chan error, 1)
	go func() {
		waited, waitErr := AcquireWaiting(3 * time.Second)
		if waitErr != nil {
			result <- waitErr
			return
		}
		result <- waited.Release()
	}()
	time.Sleep(120 * time.Millisecond)
	if err := guard.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("waiting acquire failed after release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiting acquire did not complete")
	}
}
