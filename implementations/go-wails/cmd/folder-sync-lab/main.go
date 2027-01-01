// Command folder-sync-lab is the Go engine + CLI port of Folder Sync Lab.
// The Wails desktop UI is not included in this delivery; see README.md.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/engine"
	"folder-sync-lab/go-wails/internal/executor"
	"folder-sync-lab/go-wails/internal/lock"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/volume"
)

const version = "0.1.0"

type labLocker func() (release func(), err error)

func main() {
	ctrl := control.New()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	done := make(chan struct{})
	go func() {
		select {
		case <-signals:
			ctrl.Cancel()
		case <-done:
		}
	}()
	code := execute(os.Args[1:], os.Stdout, os.Stderr, realLock, ctrl)
	signal.Stop(signals)
	close(done)
	os.Exit(code)
}

func realLock() (func(), error) {
	guard, err := lock.Acquire()
	if err != nil {
		return nil, err
	}
	return func() { _ = guard.Release() }, nil
}

func execute(args []string, stdout, stderr io.Writer, lockFn labLocker, ctrl *control.RunControl) int {
	if ctrl == nil {
		ctrl = control.New()
	}
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Fprintf(stdout, "folder-sync-lab %s (Go port: one-way engine + CLI; Wails UI not implemented)\n", version)
		return 0
	case "analyze":
		return runAnalyze(args[1:], stdout, stderr, lockFn, ctrl)
	case "sync":
		return runSync(args[1:], stdout, stderr, lockFn, ctrl)
	default:
		fmt.Fprintf(stderr, "error: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Folder Sync Lab (Go port) - one-way folder synchronization A -> B

Usage:
  folder-sync-lab analyze <left> <right> [--json]   Read-only analysis and plan
  folder-sync-lab sync <left> <right> [--db <file>] Analyze and execute one-way A -> B
  folder-sync-lab --version                         Show version
  folder-sync-lab --help                            Show this help

Safety properties:
  - A is authoritative: new/changed files are copied A -> B; B-only files are never deleted.
  - Replaced files keep their previous content under <right>\.folder-sync-lab\versions.
  - A plan with issues (conflicts, inaccessible entries, bounces, junctions) copies nothing.
  - Two-way mode is not implemented in this port and is blocked explicitly.
  - Ctrl+C cancels cooperatively between blocks; already published files are kept.

State database (sync only):
  %LOCALAPPDATA%\FolderSyncLab\go-wails\state.db  (override with --db)

Limit: only local NTFS/exFAT drive-letter folders on Windows 11 x64 are supported.
`)
}

func runAnalyze(args []string, stdout, stderr io.Writer, lockFn labLocker, ctrl *control.RunControl) int {
	jsonOutput := false
	var positional []string
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonOutput = true
		case "-h", "--help":
			fmt.Fprintln(stdout, "Usage: folder-sync-lab analyze <left> <right> [--json]")
			return 0
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(stderr, "error: unknown analyze option %q\n", arg)
				return 2
			}
			positional = append(positional, arg)
		}
	}
	if len(positional) != 2 {
		fmt.Fprintln(stderr, "error: analyze requires <left> and <right>")
		return 2
	}
	release, err := lockFn()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer release()

	analysis, err := engine.Analyze(positional[0], positional[1], ctrl)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if jsonOutput {
		payload := struct {
			Left        string         `json:"left"`
			Right       string         `json:"right"`
			LeftVolume  volume.Info    `json:"left_volume"`
			RightVolume volume.Info    `json:"right_volume"`
			Plan        model.SyncPlan `json:"plan"`
		}{
			Left:        analysis.Pair.Left.Path,
			Right:       analysis.Pair.Right.Path,
			LeftVolume:  analysis.LeftVolume,
			RightVolume: analysis.RightVolume,
			Plan:        analysis.Plan,
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(payload); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	printAnalysis(stdout, analysis)
	return 0
}

func printAnalysis(w io.Writer, analysis engine.Analysis) {
	fmt.Fprintf(w, "Left  (A): %s\n", analysis.Pair.Left.Path)
	printVolume(w, "        ", analysis.LeftVolume)
	fmt.Fprintf(w, "Right (B): %s\n", analysis.Pair.Right.Path)
	printVolume(w, "        ", analysis.RightVolume)
	counts := analysis.Plan.Counts()
	fmt.Fprintf(w, "Plan: new=%d replace=%d directories=%d unchanged=%d conflicts=%d pending_absence=%d transfer_bytes=%d issues=%d\n",
		counts.New, counts.Replace, counts.CreateDir, counts.Unchanged, counts.Conflict, counts.PendingAbsence,
		analysis.Plan.TransferBytes, len(analysis.Plan.Issues))
	if len(analysis.Plan.Operations) > 0 {
		fmt.Fprintln(w, "Operations:")
		for _, op := range analysis.Plan.Operations {
			direction := "-"
			if op.Direction != nil {
				direction = string(*op.Direction)
			}
			fmt.Fprintf(w, "  %-16s %-14s %s (%d bytes)\n", op.Kind, direction, op.RelativePath, op.Bytes)
		}
	}
	if len(analysis.Plan.Issues) > 0 {
		fmt.Fprintln(w, "Issues (block writes):")
		for _, issue := range analysis.Plan.Issues {
			path := "-"
			if issue.RelativePath != nil && *issue.RelativePath != "" {
				path = *issue.RelativePath
			}
			fmt.Fprintf(w, "  [%s] %s\n", path, issue.Reason)
		}
	}
}

func printVolume(w io.Writer, indent string, v volume.Info) {
	fmt.Fprintf(w, "%svolume=%s fs=%s total=%s used=%s free=%s available=%s\n",
		indent, v.Identity, v.Filesystem,
		formatBytes(v.TotalBytes), formatBytes(v.UsedBytes),
		formatBytes(v.FreeBytes), formatBytes(v.AvailableBytes))
}

func runSync(args []string, stdout, stderr io.Writer, lockFn labLocker, ctrl *control.RunControl) int {
	dbPath := ""
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--db":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "error: --db requires a file path")
				return 2
			}
			i++
			dbPath = args[i]
		case strings.HasPrefix(arg, "--db="):
			dbPath = strings.TrimPrefix(arg, "--db=")
		case arg == "-h" || arg == "--help":
			fmt.Fprintln(stdout, "Usage: folder-sync-lab sync <left> <right> [--db <file>]")
			return 0
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(stderr, "error: unknown sync option %q\n", arg)
			return 2
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) != 2 {
		fmt.Fprintln(stderr, "error: sync requires <left> and <right>")
		return 2
	}
	if dbPath == "" {
		resolved, err := defaultDBPath()
		if err != nil {
			fmt.Fprintf(stderr, "error: cannot resolve local state directory: %v\n", err)
			return 1
		}
		dbPath = resolved
	}
	release, err := lockFn()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer release()

	emit := func(event executor.ProgressEvent) {
		phase := event.Phase
		if event.Status != nil && phase != string(*event.Status) {
			phase = phase + "/" + string(*event.Status)
		}
		if phase == "copying" {
			fmt.Fprintf(stdout, "  %-9s %s (%d/%d bytes)\n", phase, event.RelativePath, event.BytesDone, event.BytesTotal)
		} else {
			fmt.Fprintf(stdout, "  %-9s %s\n", phase, event.RelativePath)
		}
	}
	result, err := engine.Sync(engine.SyncOptions{
		Left:    positional[0],
		Right:   positional[1],
		DBPath:  dbPath,
		Control: ctrl,
		Emit:    emit,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	counts := result.Plan.Counts()
	fmt.Fprintf(stdout, "Profile: %s\n", result.ProfileID)
	if result.BlockedByIssues {
		fmt.Fprintf(stdout, "Plan: new=%d replace=%d directories=%d unchanged=%d conflicts=%d pending_absence=%d issues=%d\n",
			counts.New, counts.Replace, counts.CreateDir, counts.Unchanged, counts.Conflict, counts.PendingAbsence, len(result.Plan.Issues))
		fmt.Fprintln(stdout, "Issues (block writes):")
		for _, issue := range result.Plan.Issues {
			path := "-"
			if issue.RelativePath != nil && *issue.RelativePath != "" {
				path = *issue.RelativePath
			}
			fmt.Fprintf(stdout, "  [%s] %s\n", path, issue.Reason)
		}
		fmt.Fprintln(stdout, "Nothing was copied because the plan contains issues.")
		return 1
	}
	fmt.Fprintf(stdout, "Run: %s\n", result.RunID)
	fmt.Fprintf(stdout, "Summary: completed=%d failed=%d skipped=%d copied_bytes=%d cancelled=%t pending_recovery=%t\n",
		len(result.Summary.Completed), len(result.Summary.Failed), len(result.Summary.Skipped),
		result.Summary.CopiedBytes, result.Summary.Cancelled, result.PendingRecovery)
	needsDecision := 0
	for _, item := range result.Summary.Skipped {
		if item.Error != "" {
			needsDecision++
			fmt.Fprintf(stdout, "  needs decision: %s: %s\n", item.RelativePath, item.Error)
		}
	}
	for _, item := range result.Summary.Failed {
		fmt.Fprintf(stdout, "  failed: %s: %s\n", item.RelativePath, item.Error)
	}
	if result.Summary.Cancelled {
		fmt.Fprintln(stdout, "Cancelled: already published files were kept; unpublished temporary files were removed.")
	}
	if result.PendingRecovery {
		fmt.Fprintln(stdout, "Pending recovery: the profile is blocked until the journal is reconciled (not implemented in this port).")
	}
	if len(result.Summary.Failed) > 0 || needsDecision > 0 || result.Summary.Cancelled || result.PendingRecovery {
		return 1
	}
	return 0
}

func defaultDBPath() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		base = dir
	}
	if base == "" {
		return "", errors.New("empty LOCALAPPDATA")
	}
	return filepath.Join(base, "FolderSyncLab", "go-wails", "state.db"), nil
}

func formatBytes(value uint64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	div, exp := uint64(unit), 0
	for n := value / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(value)/float64(div), "KMGTP"[exp])
}
