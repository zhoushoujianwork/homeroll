package planner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

type ApplyProgress struct {
	TotalItems      int    `json:"total_items"`
	ProcessedItems  int    `json:"processed_items"`
	CopiedCount     int    `json:"copied_count"`
	CompressedCount int    `json:"compressed_count"`
	SkippedExisting int    `json:"skipped_existing"`
	SkippedArchived int    `json:"skipped_archived,omitempty"`
	SkippedNonLocal int    `json:"skipped_non_local"`
	BytesWritten    int64  `json:"bytes_written"`
	BytesSaved      int64  `json:"bytes_saved"`
	CurrentFile     string `json:"current_file,omitempty"`
	Concurrency     int    `json:"concurrency,omitempty"`
	MaxConcurrency  int    `json:"max_concurrency,omitempty"`
	PacingReason    string `json:"pacing_reason,omitempty"`
}

// Pool 1 MiB streaming buffers to minimize read/write syscall overhead on large videos.
var copyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 1<<20)
		return &buf
	},
}

type pathLockEntry struct {
	mu   sync.Mutex
	refs int
}

type pathLocker struct {
	mu    sync.Mutex
	locks map[string]*pathLockEntry
}

func (pl *pathLocker) lock(key string) func() {
	pl.mu.Lock()
	if pl.locks == nil {
		pl.locks = make(map[string]*pathLockEntry)
	}
	entry, ok := pl.locks[key]
	if !ok {
		entry = &pathLockEntry{}
		pl.locks[key] = entry
	}
	entry.refs++
	pl.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		pl.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(pl.locks, key)
		}
		pl.mu.Unlock()
	}
}

// ApplyLocalPlan executes a previously generated dry-run plan to a local/external target directory.
// Source files are strictly read-only and never mutated or deleted. Re-running is idempotent.
func ApplyLocalPlan(db *ledger.DB, planID string, confirm bool) (domain.ApplyResult, error) {
	return ApplyLocalPlanWithProgress(context.Background(), db, planID, confirm, nil)
}

// ApplyLocalPlanWithProgress executes a dry-run plan with cancellable context and live progress reporting.
// Supports lossless copy, atomic screenshot JPEG compression, best-only burst skip, and clean non-local skip.
func ApplyLocalPlanWithProgress(ctx context.Context, db *ledger.DB, planID string, confirm bool, onProgress func(ApplyProgress)) (domain.ApplyResult, error) {
	if !confirm {
		return domain.ApplyResult{}, fmt.Errorf("explicit confirm=true is required to apply plan %s", planID)
	}
	plan, err := db.GetPlanByID(planID)
	if err != nil {
		return domain.ApplyResult{}, fmt.Errorf("load plan %s: %w", planID, err)
	}
	return applyLocal(ctx, db, plan, true, onProgress)
}

// ApplyLocalTarget is one leg of a confirmed archive. The batch owner marks
// the configuration aligned only after all destinations succeed.
func ApplyLocalTarget(ctx context.Context, db *ledger.DB, plan domain.SyncPlan, confirm bool, onProgress func(ApplyProgress)) (domain.ApplyResult, error) {
	if !confirm || plan.TargetKind != domain.SourceLocal || plan.ID == "" {
		return domain.ApplyResult{}, fmt.Errorf("a confirmed local preview is required")
	}
	return applyLocal(ctx, db, plan, false, onProgress)
}

func applyLocal(ctx context.Context, db *ledger.DB, plan domain.SyncPlan, persisted bool, onProgress func(ApplyProgress)) (domain.ApplyResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if plan.TargetKind != domain.SourceLocal && plan.TargetKind != domain.SourceGooglePhotos {
		return domain.ApplyResult{}, fmt.Errorf("direct apply currently supports local/staging targets, got %s", plan.TargetKind)
	}
	if strings.TrimSpace(plan.TargetLocation) == "" {
		return domain.ApplyResult{}, fmt.Errorf("plan target_location is empty")
	}

	absTarget, err := filepath.Abs(plan.TargetLocation)
	if err != nil {
		return domain.ApplyResult{}, err
	}
	if err := checkReserve(ctx, absTarget, 0); err != nil {
		return domain.ApplyResult{}, err
	}
	if err := ensureCleanupDir(absTarget); err != nil {
		return domain.ApplyResult{}, fmt.Errorf("create target root: %w", err)
	}

	limiter := hruntime.AdaptiveLimiterFromContext(ctx)
	res := domain.ApplyResult{
		PlanID:         plan.ID,
		TargetLocation: absTarget,
		Status:         "applied",
	}

	total := len(plan.Items)
	lastEmit := time.Time{}
	processedItems := 0
	emitProgressLocked := func(processed int, currentFile string, force bool) {
		processedItems = processed
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && (total > 50 || currentFile == "") && now.Sub(lastEmit) < 120*time.Millisecond {
			return
		}
		lastEmit = now
		prog := ApplyProgress{
			TotalItems:      total,
			ProcessedItems:  processed,
			CopiedCount:     res.CopiedCount + res.QuarantinedCount,
			CompressedCount: res.CompressedCount,
			SkippedExisting: res.SkippedExisting,
			SkippedArchived: res.SkippedArchived,
			SkippedNonLocal: res.SkippedNonLocal,
			BytesWritten:    res.BytesWritten,
			BytesSaved:      res.BytesSaved,
			CurrentFile:     currentFile,
		}
		if limiter != nil {
			snap := limiter.Snapshot()
			prog.Concurrency = snap.Concurrency
			prog.MaxConcurrency = snap.MaxConcurrency
			prog.PacingReason = snap.Reason
		}
		onProgress(prog)
	}

	var resMu sync.Mutex
	// Flush throttled counts on all exits, including cancellation during a copy.
	defer func() {
		resMu.Lock()
		emitProgressLocked(processedItems, "", true)
		resMu.Unlock()
	}()

	recordTargetLoc := plan.TargetLocation
	recordArchived := func(item domain.SyncPlanItem, primarySHA, destRelPath, destAbsPath string, compressed bool, writtenBytes, savedBytes int64) error {
		return db.UpsertArchivedRecord(domain.ArchivedRecord{
			AssetID:        item.AssetID,
			ReplicaID:      item.ReplicaID,
			PrimarySHA256:  primarySHA,
			TargetKind:     plan.TargetKind,
			TargetLocation: recordTargetLoc,
			DestRelPath:    destRelPath,
			DestAbsPath:    destAbsPath,
			Compressed:     compressed,
			SourceBytes:    item.SizeBytes,
			WrittenBytes:   writtenBytes,
			SavedBytes:     savedBytes,
			PlanID:         plan.ID,
			ArchivedAt:     time.Now().UTC(),
		})
	}

	handleSkipLocked := func(item domain.SyncPlanItem) bool {
		switch item.Action {
		case domain.ActionSkipNonLocal:
			res.SkippedNonLocal++
			return true
		case domain.ActionSkipDuplicate:
			res.SkippedDuplicates++
			return true
		case domain.ActionSkipBurst:
			res.SkippedBurst++
			return true
		case domain.ActionSkipScreenshot:
			return true
		case domain.ActionSkipArchived:
			res.SkippedArchived++
			return true
		}
		// Non-local URIs (e.g. apple-photos://, s3://) are cleanly skipped rather than polluting Errors.
		if strings.Contains(item.SourceURI, "://") {
			res.SkippedNonLocal++
			return true
		}
		return false
	}

	if limiter == nil || limiter.Max() <= 1 || total <= 1 {
		startedWrite := false
		for idx, item := range plan.Items {
			if ctx.Err() != nil {
				res.Status = "cancelled"
				if persisted {
					_ = db.UpdatePlanStatus(plan.ID, res.Status)
				}
				return res, ctx.Err()
			}
			if handleSkipLocked(item) {
				if limiter != nil {
					limiter.SetRemaining(total - (idx + 1))
				}
				emitProgressLocked(idx+1, "", false)
				continue
			}

			if !filepath.IsLocal(filepath.FromSlash(item.TargetRelPath)) {
				return res, fmt.Errorf("invalid archive path")
			}
			rep, err := db.GetReplicaByID(item.ReplicaID)
			if err != nil || rep.Status != "active" || rep.URI != item.SourceURI || rep.AssetID != item.AssetID || !filepath.IsAbs(rep.URI) {
				return res, fmt.Errorf("archive source changed, rescan before continuing")
			}
			// A long copy must not look like it is still working on the previous file.
			currentName := filepath.Base(item.TargetRelPath)
			emitProgressLocked(idx, currentName, !startedWrite || item.SizeBytes >= 32<<20)
			startedWrite = true
			destPath := filepath.Join(absTarget, filepath.FromSlash(item.TargetRelPath))
			if err := checkReserve(ctx, absTarget, item.SizeBytes); err != nil {
				return res, err
			}
			start := time.Now()
			output, err := writeLocalArchive(ctx, absTarget, destPath, item, rep)
			elapsed := time.Since(start)
			if err != nil {
				if limiter != nil {
					limiter.SetRemaining(total - (idx + 1))
					limiter.Release(0, elapsed, err)
				}
				if ctx.Err() != nil {
					res.Status = "cancelled"
					if persisted {
						_ = db.UpdatePlanStatus(plan.ID, res.Status)
					}
					return res, ctx.Err()
				}
				if err == ErrAutoOffline || err == ErrAutoLowSpace {
					return res, err
				}
				res.Errors = append(res.Errors, fmt.Sprintf("archive %s: %v", currentName, err))
				emitProgressLocked(idx+1, "", false)
				continue
			}
			saved := max(int64(0), item.SizeBytes-output.bytes)
			rel, err := filepath.Rel(absTarget, output.path)
			if err != nil {
				return res, err
			}
			if err := recordArchived(item, rep.SHA256, filepath.ToSlash(rel), output.path, output.compressed, output.bytes, saved); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("record archive: %v", err))
			}
			if output.existing {
				res.SkippedExisting++
			} else {
				res.BytesWritten += output.bytes
				res.BytesSaved += saved
				switch {
				case output.compressed:
					res.CompressedCount++
				case item.Action == domain.ActionQuarantine:
					res.QuarantinedCount++
				default:
					res.CopiedCount++
				}
			}
			if limiter != nil {
				limiter.SetRemaining(total - (idx + 1))
				limiter.Release(output.bytes, elapsed, nil)
			}
			emitProgressLocked(idx+1, "", false)
		}
	} else {
		runCtx, cancelRun := context.WithCancel(ctx)
		defer cancelRun()

		var (
			reserveMu     sync.Mutex
			inFlightBytes int64
			pathLocks     pathLocker
			wg            sync.WaitGroup
			firstFatalErr error
			startedWrite  bool
		)
		setFatal := func(err error) {
			resMu.Lock()
			if firstFatalErr == nil {
				firstFatalErr = err
			}
			resMu.Unlock()
			cancelRun()
		}

		for _, item := range plan.Items {
			if runCtx.Err() != nil {
				break
			}
			resMu.Lock()
			skipped := handleSkipLocked(item)
			if skipped {
				processedItems++
				limiter.SetRemaining(total - processedItems)
				emitProgressLocked(processedItems, "", false)
			}
			resMu.Unlock()
			if skipped {
				continue
			}

			if err := limiter.Acquire(runCtx); err != nil {
				break
			}
			wg.Add(1)
			go func(item domain.SyncPlanItem) {
				defer wg.Done()
				var (
					writtenBytes int64
					releaseErr   error
				)
				start := time.Now()
				defer func() {
					limiter.Release(writtenBytes, time.Since(start), releaseErr)
				}()

				if !filepath.IsLocal(filepath.FromSlash(item.TargetRelPath)) {
					releaseErr = fmt.Errorf("invalid archive path")
					setFatal(releaseErr)
					return
				}
				rep, err := db.GetReplicaByID(item.ReplicaID)
				if err != nil || rep.Status != "active" || rep.URI != item.SourceURI || rep.AssetID != item.AssetID || !filepath.IsAbs(rep.URI) {
					releaseErr = fmt.Errorf("archive source changed, rescan before continuing")
					setFatal(releaseErr)
					return
				}

				currentName := filepath.Base(item.TargetRelPath)
				resMu.Lock()
				force := !startedWrite || item.SizeBytes >= 32<<20
				startedWrite = true
				emitProgressLocked(processedItems, currentName, force)
				resMu.Unlock()

				destPath := filepath.Join(absTarget, filepath.FromSlash(item.TargetRelPath))

				reserveMu.Lock()
				err = checkReserve(runCtx, absTarget, inFlightBytes+item.SizeBytes)
				if err == nil {
					inFlightBytes += item.SizeBytes
				}
				reserveMu.Unlock()
				if err != nil {
					releaseErr = err
					setFatal(err)
					return
				}

				unlockPath := pathLocks.lock(strings.ToLower(destPath))
				output, writeErr := writeLocalArchive(runCtx, absTarget, destPath, item, rep)
				unlockPath()

				reserveMu.Lock()
				inFlightBytes -= item.SizeBytes
				reserveMu.Unlock()

				if writeErr != nil {
					releaseErr = writeErr
					if runCtx.Err() != nil {
						return
					}
					if writeErr == ErrAutoOffline || writeErr == ErrAutoLowSpace {
						setFatal(writeErr)
						return
					}
					resMu.Lock()
					res.Errors = append(res.Errors, fmt.Sprintf("archive %s: %v", currentName, writeErr))
					processedItems++
					limiter.SetRemaining(total - processedItems)
					emitProgressLocked(processedItems, "", false)
					resMu.Unlock()
					return
				}

				saved := max(int64(0), item.SizeBytes-output.bytes)
				rel, err := filepath.Rel(absTarget, output.path)
				if err != nil {
					releaseErr = err
					setFatal(err)
					return
				}
				recErr := recordArchived(item, rep.SHA256, filepath.ToSlash(rel), output.path, output.compressed, output.bytes, saved)

				resMu.Lock()
				if recErr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("record archive: %v", recErr))
				}
				if output.existing {
					res.SkippedExisting++
				} else {
					res.BytesWritten += output.bytes
					res.BytesSaved += saved
					switch {
					case output.compressed:
						res.CompressedCount++
					case item.Action == domain.ActionQuarantine:
						res.QuarantinedCount++
					default:
						res.CopiedCount++
					}
					writtenBytes = output.bytes
				}
				processedItems++
				limiter.SetRemaining(total - processedItems)
				emitProgressLocked(processedItems, "", false)
				resMu.Unlock()
			}(item)
		}

		wg.Wait()

		if ctx.Err() != nil {
			resMu.Lock()
			res.Status = "cancelled"
			resMu.Unlock()
			if persisted {
				_ = db.UpdatePlanStatus(plan.ID, "cancelled")
			}
			return res, ctx.Err()
		}
		if firstFatalErr != nil {
			return res, firstFatalErr
		}
	}

	if len(res.Errors) > 0 {
		res.Status = "applied_with_warnings"
	}
	if persisted {
		_ = db.UpdatePlanStatus(plan.ID, res.Status)
		if current, err := db.IsCurrentLocalArchive(plan.TargetLocation); len(res.Errors) == 0 && current && err == nil && plan.TargetKind == domain.SourceLocal {
			_ = db.MarkArchiveAligned(plan.ID)
		}
	}
	return res, nil
}

type localOutput struct {
	path                 string
	bytes                int64
	compressed, existing bool
}

// Compare the actual encoded bytes, including for JPEG screenshots. Publishing
// via a no-replace rename protects files created after the preview or stat.
func writeLocalArchive(ctx context.Context, root, dest string, item domain.SyncPlanItem, rep domain.Replica) (localOutput, error) {
	var out localOutput
	var dirs cleanupDirs
	before, err := dirs.archiveSource(rep)
	if err != nil || rep.SizeBytes != item.SizeBytes {
		return out, media.ErrCopyChanged
	}
	parent := filepath.Dir(dest)
	// A pre-existing symlink inside an archive must not redirect the write.
	rel, err := filepath.Rel(root, parent)
	if err != nil || !filepath.IsLocal(rel) {
		return out, fmt.Errorf("invalid archive directory")
	}
	dir := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
			return out, err
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return out, fmt.Errorf("unsafe archive directory")
		}
	}
	tmp, err := os.MkdirTemp(parent, ".homeroll-archive-*")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(tmp) // Private staging directory only.
	staged := filepath.Join(tmp, "file")
	digest := rep.SHA256
	if item.Action == domain.ActionArchiveCompress {
		if _, err := media.VerifyLocalCopy(ctx, rep.URI, rep.SizeBytes, rep.SHA256); err != nil {
			return out, err
		}
		out.bytes, out.compressed, err = media.CompressImageToJPEG(rep.URI, staged, item.Quality, item.MaxEdge)
		if err == nil {
			digest, err = media.HashFileSHA256(staged)
		}
	} else {
		out.bytes, err = stageOriginal(ctx, rep, staged)
	}
	if err != nil {
		return out, err
	}
	if !stillVerified(rep.URI, before) || out.bytes <= 0 {
		return out, media.ErrCopyChanged
	}
	ext := filepath.Ext(dest)
	alternate := strings.TrimSuffix(dest, ext) + "_" + digest[:8] + ext
	for _, path := range []string{dest, alternate} {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		out.path = path
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if err := checkReserve(ctx, root, 0); err != nil {
				return out, err
			}
			return out, moveChecked(staged, path)
		}
		if info, err := media.VerifyLocalCopy(ctx, path, out.bytes, digest); err == nil && !os.SameFile(before, info) {
			out.existing = true
			return out, nil
		}
	}
	return out, fmt.Errorf("both archive filenames are occupied by other files")
}

func stageOriginal(ctx context.Context, rep domain.Replica, path string) (int64, error) {
	in, err := os.Open(rep.URI)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return 0, err
	}
	hash := sha256.New()
	bufPtr := copyBufPool.Get().(*[]byte)
	defer copyBufPool.Put(bufPtr)
	n, err := io.CopyBuffer(io.MultiWriter(out, hash), cancellableReader{ctx, in}, *bufPtr)
	closeErr := out.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n != rep.SizeBytes || hex.EncodeToString(hash.Sum(nil)) != rep.SHA256 {
		return 0, media.ErrCopyChanged
	}
	return n, nil
}

type cancellableReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r cancellableReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}
