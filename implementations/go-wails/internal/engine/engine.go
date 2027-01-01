// Package engine orchestrates analysis and one-way synchronization without UI concerns.
package engine

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/executor"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/paths"
	"folder-sync-lab/go-wails/internal/planner"
	"folder-sync-lab/go-wails/internal/scanner"
	"folder-sync-lab/go-wails/internal/store"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/volume"
)

// Analysis is the read-only result of validating and scanning a pair of roots.
type Analysis struct {
	Pair        paths.ValidatedPair
	Left        model.Snapshot
	Right       model.Snapshot
	Plan        model.SyncPlan
	LeftVolume  volume.Info
	RightVolume volume.Info
}

// Analyze validates the pair, scans both roots (SHA-256 streaming) and plans one-way A -> B.
// It never writes to the selected folders.
func Analyze(left, right string, ctrl *control.RunControl) (Analysis, error) {
	if ctrl == nil {
		ctrl = control.New()
	}
	pair, err := paths.ValidatePair(left, right)
	if err != nil {
		return Analysis{}, err
	}
	leftSnapshot, err := scanner.Scan(&pair.Left, ctrl)
	if err != nil {
		return Analysis{}, err
	}
	rightSnapshot, err := scanner.Scan(&pair.Right, ctrl)
	if err != nil {
		return Analysis{}, err
	}
	plan := planner.Plan(leftSnapshot, rightSnapshot, nil, model.OneWay)
	leftVolume, err := volume.ForPath(pair.Left.Path)
	if err != nil {
		return Analysis{}, err
	}
	rightVolume, err := volume.ForPath(pair.Right.Path)
	if err != nil {
		return Analysis{}, err
	}
	return Analysis{
		Pair:        pair,
		Left:        leftSnapshot,
		Right:       rightSnapshot,
		Plan:        plan,
		LeftVolume:  leftVolume,
		RightVolume: rightVolume,
	}, nil
}

// SyncOptions configures one CLI-driven synchronization run.
type SyncOptions struct {
	Left    string
	Right   string
	DBPath  string
	Control *control.RunControl
	Emit    func(executor.ProgressEvent)
}

// SyncResult reports the analysis plan and execution summary.
type SyncResult struct {
	RunID           string
	ProfileID       string
	Plan            model.SyncPlan
	Summary         executor.RunSummary
	BlockedByIssues bool
	PendingRecovery bool
}

// ProfileIDFor derives a deterministic CLI profile id from the two canonical roots.
func ProfileIDFor(leftPath, rightPath string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(leftPath) + "\x00" + strings.ToLower(rightPath)))
	return "cli-" + hex.EncodeToString(sum[:8])
}

func randomRunID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", syncerr.IO(err)
	}
	return "run-" + time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + hex.EncodeToString(raw[:]), nil
}

// Sync analyzes and executes one-way A -> B using a persistent SQLite profile.
// The caller must hold the lab mutex (the CLI does this).
func Sync(opts SyncOptions) (SyncResult, error) {
	if opts.Control == nil {
		opts.Control = control.New()
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return SyncResult{}, syncerr.InvalidRoot("Database path is required")
	}
	pair, err := paths.ValidatePair(opts.Left, opts.Right)
	if err != nil {
		return SyncResult{}, err
	}
	leftVolume, err := volume.ForPath(pair.Left.Path)
	if err != nil {
		return SyncResult{}, err
	}
	rightVolume, err := volume.ForPath(pair.Right.Path)
	if err != nil {
		return SyncResult{}, err
	}
	profileID := ProfileIDFor(pair.Left.Path, pair.Right.Path)

	st, err := store.Open(opts.DBPath)
	if err != nil {
		return SyncResult{}, err
	}
	defer st.Close()

	profile, err := st.LoadProfile(profileID)
	if err != nil {
		return SyncResult{}, err
	}
	if profile == nil {
		p := model.NewProfile(profileID, pair.Left.Path, pair.Right.Path, leftVolume.Identity, rightVolume.Identity)
		if err := st.SaveProfile(p); err != nil {
			return SyncResult{}, err
		}
	} else {
		if profile.Mode != model.OneWay {
			return SyncResult{}, syncerr.Unsupported("Saved profile mode %q is not supported by this port", profile.Mode)
		}
		if !pathsEqual(profile.LeftPath, pair.Left.Path) ||
			!pathsEqual(profile.RightPath, pair.Right.Path) ||
			profile.LeftVolume != leftVolume.Identity ||
			profile.RightVolume != rightVolume.Identity {
			return SyncResult{}, syncerr.Changed("Saved profile changed (paths or volume identity); review it before synchronizing (no automatic reset)")
		}
	}

	pending, err := st.HasPending(profileID)
	if err != nil {
		return SyncResult{}, err
	}
	if pending {
		return SyncResult{}, syncerr.Changed("Profile has pending recovery operations; automatic reconciliation is not implemented")
	}

	leftSnapshot, err := scanner.Scan(&pair.Left, opts.Control)
	if err != nil {
		return SyncResult{}, err
	}
	rightSnapshot, err := scanner.Scan(&pair.Right, opts.Control)
	if err != nil {
		return SyncResult{}, err
	}
	plan := planner.Plan(leftSnapshot, rightSnapshot, nil, model.OneWay)
	if len(plan.Issues) > 0 {
		return SyncResult{ProfileID: profileID, Plan: plan, BlockedByIssues: true}, nil
	}

	runID, err := randomRunID()
	if err != nil {
		return SyncResult{}, err
	}
	if err := st.BeginRun(runID, profileID); err != nil {
		return SyncResult{}, err
	}
	summary, err := executor.Execute(executor.Execution{
		Plan:          &plan,
		Store:         st,
		RunID:         runID,
		ProfileID:     profileID,
		Left:          pair.Left.Path,
		Right:         pair.Right.Path,
		Control:       opts.Control,
		ExpectedLeft:  executor.FromSnapshot(leftSnapshot),
		ExpectedRight: executor.FromSnapshot(rightSnapshot),
		Emit:          opts.Emit,
	})
	result := SyncResult{RunID: runID, ProfileID: profileID, Plan: plan, Summary: summary}
	stillPending, pendingErr := st.HasPending(profileID)
	if pendingErr == nil {
		result.PendingRecovery = stillPending
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func pathsEqual(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, `\`), strings.TrimRight(b, `\`))
}
