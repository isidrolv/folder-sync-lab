// Package executor applies a one-way A -> B plan safely.
//
// Guarantees:
//   - a plan with issues never writes anything;
//   - the destination is never truncated: each copy goes to a unique temporary file
//     inside the destination volume's reserved area, is verified by re-reading, and is
//     published with a same-volume rename;
//   - the source is revalidated against the analysis snapshot before copying and while copying;
//   - the destination is revalidated against the analysis snapshot before publication;
//   - replaced files keep their previous version under .folder-sync-lab/versions;
//   - destination-only files are never deleted;
//   - cancellation keeps already published files and removes only our unpublished temporary;
//   - every file operation is journaled before publication; a clean pre-publication failure
//     abandons its own intent, while ambiguity after publication leaves a pending record that
//     blocks further runs until reconciled (reconciliation is not implemented in this port).
package executor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"folder-sync-lab/go-wails/internal/backup"
	"folder-sync-lab/go-wails/internal/control"
	"folder-sync-lab/go-wails/internal/model"
	"folder-sync-lab/go-wails/internal/paths"
	"folder-sync-lab/go-wails/internal/planner"
	"folder-sync-lab/go-wails/internal/publish"
	"folder-sync-lab/go-wails/internal/store"
	"folder-sync-lab/go-wails/internal/stream"
	"folder-sync-lab/go-wails/internal/syncerr"
	"folder-sync-lab/go-wails/internal/winfs"
)

const bufferSize = 1024 * 1024

// ItemStatus is the final status of one planned item.
type ItemStatus string

const (
	StatusCompleted ItemStatus = "completed"
	StatusSkipped   ItemStatus = "skipped"
	StatusFailed    ItemStatus = "failed"
	StatusCancelled ItemStatus = "cancelled"
)

// ItemOutcome is the final result for one item.
type ItemOutcome struct {
	RelativePath string     `json:"relativePath"`
	Status       ItemStatus `json:"status"`
	Bytes        uint64     `json:"bytes"`
	Error        string     `json:"error,omitempty"`
}

// RunSummary separates completed, failed and skipped items.
type RunSummary struct {
	Completed   []ItemOutcome `json:"completed"`
	Failed      []ItemOutcome `json:"failed"`
	Skipped     []ItemOutcome `json:"skipped"`
	CopiedBytes uint64        `json:"copiedBytes"`
	Cancelled   bool          `json:"cancelled"`
}

// NewRunSummary returns a summary with non-nil slices.
func NewRunSummary() RunSummary {
	return RunSummary{Completed: []ItemOutcome{}, Failed: []ItemOutcome{}, Skipped: []ItemOutcome{}}
}

// ProgressEvent reports bounded progress for one item.
type ProgressEvent struct {
	RelativePath string      `json:"relativePath"`
	Phase        string      `json:"phase"`
	BytesDone    uint64      `json:"bytesDone"`
	BytesTotal   uint64      `json:"bytesTotal"`
	Status       *ItemStatus `json:"status,omitempty"`
}

// ExpectedEntry describes the state of one path observed during analysis.
type ExpectedEntry struct {
	Exists    bool
	Kind      model.EntryKind
	SHA256    *string
	SizeBytes uint64
}

// ExpectedTree maps lowercased relative paths to the state observed during analysis.
type ExpectedTree map[string]ExpectedEntry

// FromSnapshot builds an ExpectedTree from a scanned snapshot.
func FromSnapshot(snapshot model.Snapshot) ExpectedTree {
	tree := make(ExpectedTree, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		tree[strings.ToLower(entry.RelativePath)] = ExpectedEntry{
			Exists:    true,
			Kind:      entry.Kind,
			SHA256:    model.CloneHashPtr(entry.SHA256),
			SizeBytes: entry.SizeBytes,
		}
	}
	return tree
}

// Execution is everything one run needs. Left is the source root, Right the destination root.
type Execution struct {
	Plan          *model.SyncPlan
	Store         *store.Store
	RunID         string
	ProfileID     string
	Left          string
	Right         string
	Control       *control.RunControl
	ExpectedLeft  ExpectedTree // optional analysis snapshot of the source
	ExpectedRight ExpectedTree // optional analysis snapshot of the destination
	Emit          func(ProgressEvent)
}

type runner struct {
	ex      Execution
	control *control.RunControl
	emit    func(ProgressEvent)
	left    string
	right   string
	summary RunSummary
}

// Execute applies plan. Fatal preconditions (issues, invalid roots, foreign internal area)
// return an error before any write. Per-item failures are reported in RunSummary.Failed.
func Execute(ex Execution) (RunSummary, error) {
	if ex.Plan == nil {
		return NewRunSummary(), syncerr.Changed("Plan is required")
	}
	if len(ex.Plan.Issues) > 0 {
		return NewRunSummary(), syncerr.Changed("Plan contains issues; nothing was copied")
	}
	for _, op := range ex.Plan.Operations {
		if !planner.ValidPath(op.RelativePath) {
			return NewRunSummary(), syncerr.InvalidRoot("Plan contains an unsafe path: %s", op.RelativePath)
		}
		switch op.Kind {
		case model.OpCopyNew, model.OpReplace, model.OpCreateDirectory:
			if op.Direction == nil || *op.Direction != model.LeftToRight {
				return NewRunSummary(), syncerr.Changed("Unsupported operation direction for %s", op.RelativePath)
			}
		case model.OpUnchanged, model.OpConflict, model.OpPendingAbsence:
		default:
			return NewRunSummary(), syncerr.Changed("Unknown operation kind for %s", op.RelativePath)
		}
	}
	if ex.Store == nil {
		return NewRunSummary(), syncerr.Changed("Store is required")
	}
	if strings.TrimSpace(ex.RunID) == "" {
		return NewRunSummary(), syncerr.Changed("Run id is required")
	}
	runProfile, err := ex.Store.RunProfile(ex.RunID)
	if err != nil {
		return NewRunSummary(), err
	}
	if runProfile != ex.ProfileID {
		return NewRunSummary(), syncerr.Changed("Run does not belong to the specified profile")
	}
	pair, err := paths.ValidatePair(ex.Left, ex.Right)
	if err != nil {
		return NewRunSummary(), err
	}
	ctrl := ex.Control
	if ctrl == nil {
		ctrl = control.New()
	}
	emit := ex.Emit
	if emit == nil {
		emit = func(ProgressEvent) {}
	}

	hasWrites := false
	for _, op := range ex.Plan.Operations {
		if op.IsWrite() {
			hasWrites = true
			break
		}
	}
	var versions *backup.Versions
	if hasWrites {
		// Refuse a foreign .folder-sync-lab before copying anything.
		versions, err = backup.Open(pair.Right.Path)
		if err != nil {
			return NewRunSummary(), err
		}
	}

	r := &runner{
		ex:      ex,
		control: ctrl,
		emit:    emit,
		left:    pair.Left.Path,
		right:   pair.Right.Path,
		summary: NewRunSummary(),
	}
	for _, operation := range ex.Plan.Operations {
		op := operation
		switch op.Kind {
		case model.OpUnchanged:
			r.summary.Skipped = append(r.summary.Skipped, ItemOutcome{
				RelativePath: op.RelativePath, Status: StatusSkipped, Bytes: 0,
			})
			continue
		case model.OpConflict, model.OpPendingAbsence:
			r.summary.Skipped = append(r.summary.Skipped, ItemOutcome{
				RelativePath: op.RelativePath, Status: StatusSkipped, Bytes: 0,
				Error: "Requires manual decision",
			})
			continue
		}
		if err := ctrl.Checkpoint(); err != nil {
			if syncerr.IsCancelled(err) {
				r.summary.Cancelled = true
				break
			}
			return r.summary, err
		}
		if op.Kind == model.OpCreateDirectory {
			if err := r.createDirectory(op); err != nil {
				if syncerr.IsCancelled(err) {
					r.summary.Cancelled = true
					break
				}
				r.summary.Failed = append(r.summary.Failed, ItemOutcome{
					RelativePath: op.RelativePath, Status: StatusFailed, Error: err.Error(),
				})
				continue
			}
			r.emitProgress(op.RelativePath, "completed", 0, 0, statusPtr(StatusCompleted))
			r.summary.Completed = append(r.summary.Completed, ItemOutcome{
				RelativePath: op.RelativePath, Status: StatusCompleted, Bytes: 0,
			})
			continue
		}
		bytesCopied, copyErr := r.copyOne(op, versions)
		switch {
		case copyErr == nil:
			r.summary.CopiedBytes += bytesCopied
			r.summary.Completed = append(r.summary.Completed, ItemOutcome{
				RelativePath: op.RelativePath, Status: StatusCompleted, Bytes: bytesCopied,
			})
		case syncerr.IsCancelled(copyErr):
			r.summary.Cancelled = true
		default:
			r.summary.Failed = append(r.summary.Failed, ItemOutcome{
				RelativePath: op.RelativePath, Status: StatusFailed, Error: copyErr.Error(),
			})
		}
		if r.summary.Cancelled {
			break
		}
	}
	return r.summary, nil
}

func statusPtr(status ItemStatus) *ItemStatus { return &status }

func (r *runner) emitProgress(relativePath, phase string, done, total uint64, status *ItemStatus) {
	r.emit(ProgressEvent{
		RelativePath: relativePath,
		Phase:        phase,
		BytesDone:    done,
		BytesTotal:   total,
		Status:       status,
	})
}

func (r *runner) createDirectory(op model.Operation) error {
	if err := r.control.Checkpoint(); err != nil {
		return err
	}
	key := strings.ToLower(op.RelativePath)
	if r.ex.ExpectedRight != nil {
		// Missing keys in the analysis tree mean the path did not exist at analysis time.
		if exp, ok := r.ex.ExpectedRight[key]; ok && exp.Exists {
			return syncerr.Changed("Destination changed after preview: %s", op.RelativePath)
		}
	}
	target := paths.JoinRelative(r.right, op.RelativePath)
	exists, info, err := paths.InspectWithinRoot(r.right, target)
	if err != nil {
		return err
	}
	if exists {
		if info.IsDir() {
			return nil
		}
		return syncerr.Changed("Destination path exists and is not a directory: %s", op.RelativePath)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return syncerr.IO(err)
	}
	return nil
}

func randomToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", syncerr.IO(err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// hashPathShared hashes a regular destination file without accepting reparse points
// and verifies its metadata did not change while hashing.
func hashPathShared(path string, ctrl *control.RunControl) (string, winfs.Info, error) {
	handle, info, err := winfs.OpenReadShared(path)
	if err != nil {
		return "", winfs.Info{}, syncerr.IO(err)
	}
	defer windows.CloseHandle(handle)
	if !info.IsRegularFile() {
		return "", winfs.Info{}, syncerr.Changed("Path is not a regular file: %s", path)
	}
	hasher := sha256.New()
	buffer := make([]byte, bufferSize)
	digest, bytesRead, err := winfs.HashHandle(handle, hasher, buffer, ctrl.Checkpoint)
	if err != nil {
		return "", winfs.Info{}, err
	}
	after, err := winfs.InfoFromHandle(handle)
	if err != nil {
		return "", winfs.Info{}, syncerr.IO(err)
	}
	if bytesRead != info.Size || !winfs.Unchanged(info, after) {
		return "", winfs.Info{}, syncerr.Changed("File changed while reading: %s", path)
	}
	return digest, after, nil
}

func (r *runner) copyOne(op model.Operation, versions *backup.Versions) (uint64, error) {
	if err := r.control.Checkpoint(); err != nil {
		return 0, err
	}
	relative := op.RelativePath
	key := strings.ToLower(relative)
	sourcePath := paths.JoinRelative(r.left, relative)
	targetPath := paths.JoinRelative(r.right, relative)

	// Source path must not contain reparse points or unsupported entries.
	sourceExists, sourceInfo, err := paths.InspectWithinRoot(r.left, sourcePath)
	if err != nil {
		return 0, err
	}
	if !sourceExists {
		return 0, syncerr.Changed("Source file no longer exists after preview: %s", relative)
	}
	if !sourceInfo.IsRegularFile() {
		return 0, syncerr.Changed("Source is not a regular file: %s", relative)
	}

	// Inspect destination components before doing any work (fail closed on junctions).
	targetExists, targetInfo, err := paths.InspectWithinRoot(r.right, targetPath)
	if err != nil {
		return 0, err
	}

	// Open the source read-only with FILE_SHARE_READ only: no writer can modify it while we copy.
	sourceHandle, opened, err := winfs.OpenReadNoWriteShare(sourcePath)
	if err != nil {
		return 0, syncerr.IO(err)
	}
	defer windows.CloseHandle(sourceHandle)
	if !opened.IsRegularFile() || !winfs.Unchanged(sourceInfo, opened) {
		return 0, syncerr.Changed("Source changed before copy: %s", relative)
	}

	// Revalidate the source content against the analysis snapshot.
	hasher := sha256.New()
	buffer := make([]byte, bufferSize)
	sourceHash, bytesRead, err := winfs.HashHandle(sourceHandle, hasher, buffer, r.control.Checkpoint)
	if err != nil {
		return 0, err
	}
	afterSource, err := winfs.InfoFromHandle(sourceHandle)
	if err != nil {
		return 0, syncerr.IO(err)
	}
	if bytesRead != opened.Size || !winfs.Unchanged(opened, afterSource) {
		return 0, syncerr.Changed("Source changed while validating: %s", relative)
	}
	sourceLastWrite := afterSource.LastWriteTime
	if bytesRead != op.Bytes {
		return 0, syncerr.Changed("Source size differs from preview: %s", relative)
	}
	if r.ex.ExpectedLeft != nil {
		expected, ok := r.ex.ExpectedLeft[key]
		if !ok || !expected.Exists || expected.Kind != model.KindFile || expected.SHA256 == nil || !model.ValidSHA256(*expected.SHA256) {
			return 0, syncerr.Changed("Source was not present as a file in the preview: %s", relative)
		}
		if bytesRead != expected.SizeBytes || sourceHash != *expected.SHA256 {
			return 0, syncerr.Changed("Source changed after preview: %s", relative)
		}
	}

	// Revalidate the destination against the plan and the optional analysis snapshot.
	switch op.Kind {
	case model.OpCopyNew:
		if targetExists {
			return 0, syncerr.Changed("Destination appeared after preview: %s", relative)
		}
	case model.OpReplace:
		if !targetExists || !targetInfo.IsRegularFile() {
			return 0, syncerr.Changed("Destination changed after preview: %s", relative)
		}
	}
	if r.ex.ExpectedRight != nil {
		// A missing key means the path did not exist in the destination snapshot at analysis time.
		expected, ok := r.ex.ExpectedRight[key]
		if !ok || !expected.Exists {
			if targetExists {
				return 0, syncerr.Changed("Destination changed after preview: %s", relative)
			}
		} else {
			if !targetExists || !targetInfo.IsRegularFile() || expected.Kind != model.KindFile || expected.SHA256 == nil || !model.ValidSHA256(*expected.SHA256) {
				return 0, syncerr.Changed("Destination changed after preview: %s", relative)
			}
			if targetInfo.Size != expected.SizeBytes {
				return 0, syncerr.Changed("Destination changed after preview: %s", relative)
			}
			destHash, destAfter, hashErr := hashPathShared(targetPath, r.control)
			if hashErr != nil {
				return 0, hashErr
			}
			if !winfs.Unchanged(targetInfo, destAfter) || destHash != *expected.SHA256 {
				return 0, syncerr.Changed("Destination changed after preview: %s", relative)
			}
			targetInfo = destAfter
		}
	}

	if versions == nil {
		return 0, syncerr.Changed("Internal area is not available for writing")
	}
	token, err := randomToken()
	if err != nil {
		return 0, err
	}
	temporaryRelative := ".folder-sync-lab/tmp-" + token + ".part"
	if !planner.ValidTemporaryPath(temporaryRelative) {
		return 0, syncerr.Changed("Invalid temporary path")
	}
	temporaryPath := paths.JoinRelative(r.right, temporaryRelative)
	operationID := r.ex.RunID + ":" + relative
	intent := store.JournalIntent{
		OperationID:    operationID,
		RunID:          r.ex.RunID,
		RelativePath:   relative,
		TemporaryPath:  temporaryRelative,
		ExpectedSHA256: sourceHash,
		Stage:          store.StageIntent,
	}
	if err := r.ex.Store.RecordIntent(intent); err != nil {
		return 0, err
	}
	published := false
	defer func() {
		if !published {
			// The destination was never modified: remove only our own unpublished temporary
			// and abandon the intent (stages Intent/TemporaryVerified only).
			_ = os.Remove(temporaryPath)
			_ = r.ex.Store.AbandonIntent(operationID)
		}
	}()

	temporaryFile, err := os.OpenFile(temporaryPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, syncerr.IO(err)
	}
	verified, err := stream.CopyToUnpublished(sourceHandle, temporaryFile, bytesRead, sourceHash, r.control, func(p stream.Progress) {
		r.emitProgress(relative, string(p.Phase), p.Bytes, p.Total, nil)
	})
	if err != nil {
		temporaryFile.Close()
		return 0, err
	}
	if err := temporaryFile.Close(); err != nil {
		return 0, syncerr.IO(err)
	}
	_ = verified // bytes were already confirmed to equal bytesRead

	if err := r.ex.Store.AdvanceIntent(operationID, store.StageIntent, store.StageTemporaryVerified); err != nil {
		return 0, err
	}

	// Re-inspect the destination immediately before retention/publication.
	existsNow, infoNow, err := paths.InspectWithinRoot(r.right, targetPath)
	if err != nil {
		return 0, err
	}
	switch op.Kind {
	case model.OpCopyNew:
		if existsNow {
			return 0, syncerr.Changed("Destination appeared before publication: %s", relative)
		}
		if err := publish.File(temporaryPath, targetPath, false); err != nil {
			if publish.IsAlreadyExists(err) {
				return 0, syncerr.Changed("Destination appeared before publication: %s", relative)
			}
			return 0, err
		}
		// Best-effort modification-time preservation; content verification below is authoritative.
		_ = winfs.SetLastWriteTime(targetPath, sourceLastWrite)
		published = true
	case model.OpReplace:
		if !existsNow || !infoNow.IsRegularFile() {
			return 0, syncerr.Changed("Destination changed before publication: %s", relative)
		}
		preHash, preInfo, err := hashPathShared(targetPath, r.control)
		if err != nil {
			return 0, err
		}
		if !winfs.Unchanged(infoNow, preInfo) {
			return 0, syncerr.Changed("Destination changed before publication: %s", relative)
		}
		retainedPath, err := versions.Retain(relative, targetPath)
		if err != nil {
			return 0, err
		}
		// Prove the destination did not change while its previous version was retained.
		// On any pre-publication failure, remove only the version file we just created;
		// the original destination stays untouched.
		existsAfter, infoAfter, err := paths.InspectWithinRoot(r.right, targetPath)
		if err != nil {
			_ = os.Remove(retainedPath)
			return 0, err
		}
		if !existsAfter || !infoAfter.IsRegularFile() || !winfs.Unchanged(preInfo, infoAfter) {
			_ = os.Remove(retainedPath)
			return 0, syncerr.Changed("Destination changed while retaining its previous version: %s", relative)
		}
		postHash, postInfo, err := hashPathShared(targetPath, r.control)
		if err != nil {
			_ = os.Remove(retainedPath)
			return 0, err
		}
		if !winfs.Unchanged(infoAfter, postInfo) || postHash != preHash {
			_ = os.Remove(retainedPath)
			return 0, syncerr.Changed("Destination changed while retaining its previous version: %s", relative)
		}
		if err := publish.File(temporaryPath, targetPath, true); err != nil {
			_ = os.Remove(retainedPath)
			return 0, err
		}
		// Best-effort modification-time preservation; content verification below is authoritative.
		_ = winfs.SetLastWriteTime(targetPath, sourceLastWrite)
		published = true
	default:
		return 0, syncerr.Changed("Unsupported operation kind for %s", relative)
	}

	if err := r.ex.Store.AdvanceIntent(operationID, store.StageTemporaryVerified, store.StagePublished); err != nil {
		return 0, err
	}
	publishedHash, publishedInfo, err := hashPathShared(targetPath, r.control)
	if err != nil {
		return 0, err
	}
	if publishedInfo.Size != bytesRead || publishedHash != sourceHash {
		return 0, syncerr.Changed("Published content differs: %s", relative)
	}
	verifiedEntry, err := store.MatchingEntry(relative, &sourceHash, &sourceHash)
	if err != nil {
		return 0, err
	}
	if err := r.ex.Store.FinalizeIntent(operationID, verifiedEntry); err != nil {
		return 0, err
	}
	r.emitProgress(relative, "completed", bytesRead, bytesRead, statusPtr(StatusCompleted))
	return bytesRead, nil
}
