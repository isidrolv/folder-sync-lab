package control

import (
	"sync"
	"testing"
	"time"

	"folder-sync-lab/go-wails/internal/syncerr"
)

func TestCheckpointPassesWhenRunning(t *testing.T) {
	c := New()
	if err := c.Checkpoint(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPauseBlocksUntilResume(t *testing.T) {
	c := New()
	c.Pause()
	if !c.Paused() {
		t.Fatal("expected paused state")
	}
	done := make(chan error, 1)
	go func() {
		done <- c.Checkpoint()
	}()
	select {
	case err := <-done:
		t.Fatalf("checkpoint returned while paused: %v", err)
	case <-time.After(80 * time.Millisecond):
	}
	c.Resume()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unexpected error after resume: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("checkpoint did not resume")
	}
}

func TestCancelUnblocksPausedCheckpoint(t *testing.T) {
	c := New()
	c.Pause()
	done := make(chan error, 1)
	go func() { done <- c.Checkpoint() }()
	time.Sleep(50 * time.Millisecond)
	c.Cancel()
	select {
	case err := <-done:
		if !syncerr.IsCancelled(err) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not unblock paused checkpoint")
	}
	if err := c.Checkpoint(); !syncerr.IsCancelled(err) {
		t.Fatalf("cancellation must be sticky, got %v", err)
	}
}

func TestConcurrentCancelIsSafe(t *testing.T) {
	c := New()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Checkpoint()
			c.Cancel()
		}()
	}
	wg.Wait()
	if !c.Cancelled() {
		t.Fatal("expected cancelled state")
	}
}
