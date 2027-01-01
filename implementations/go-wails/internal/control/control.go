// Package control provides one-way cancellation and cooperative pause between streaming blocks.
package control

import (
	"sync"

	"folder-sync-lab/go-wails/internal/syncerr"
)

type state struct {
	paused    bool
	cancelled bool
}

// RunControl is safe for concurrent use by the scanner, the executor and the UI/CLI.
type RunControl struct {
	mu    sync.Mutex
	cond  *sync.Cond
	state state
}

// New creates an unpaused, uncancelled control.
func New() *RunControl {
	c := &RunControl{}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// Cancel is sticky: once cancelled, checkpoints keep failing.
func (c *RunControl) Cancel() {
	c.mu.Lock()
	c.state.cancelled = true
	c.mu.Unlock()
	c.cond.Broadcast()
}

// Pause blocks the next checkpoint until Resume or Cancel.
func (c *RunControl) Pause() {
	c.mu.Lock()
	c.state.paused = true
	c.mu.Unlock()
}

// Resume releases a paused checkpoint.
func (c *RunControl) Resume() {
	c.mu.Lock()
	c.state.paused = false
	c.mu.Unlock()
	c.cond.Broadcast()
}

// Paused reports whether the control is currently paused.
func (c *RunControl) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.paused
}

// Cancelled reports whether cancellation was requested.
func (c *RunControl) Cancelled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.cancelled
}

// Checkpoint waits while paused (unless cancelled) and returns ErrCancelled after cancellation.
func (c *RunControl) Checkpoint() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.state.paused && !c.state.cancelled {
		c.cond.Wait()
	}
	if c.state.cancelled {
		return syncerr.ErrCancelled
	}
	return nil
}
