package planner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type AutoScope struct {
	Sources string `json:"sources"`
	Volume  string `json:"volume"`
}

var ErrAutoOffline = errors.New("automatic archive destination offline")
var errAutoTarget = errors.New("automatic archive requires a separate local folder outside all sources")

// A preview cannot create the destination. Resolve the nearest existing
// ancestor and bind approval to both the physical volume and resolved path.
func resolveAutoTarget(target string) (resolved, existing string, err error) {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target || filepath.Dir(target) == target || media.IsPhotoLibraryPath(target) {
		return "", "", errAutoTarget
	}
	for base := target; ; base = filepath.Dir(base) {
		st, e := os.Lstat(base)
		if os.IsNotExist(e) && base != filepath.Dir(base) {
			continue
		}
		if e != nil {
			return "", "", ErrAutoOffline
		}
		if !st.IsDir() {
			return "", "", errAutoTarget
		}
		real, e := filepath.EvalSymlinks(base)
		if e != nil {
			return "", "", ErrAutoOffline
		}
		tail, e := filepath.Rel(base, target)
		if e != nil || !filepath.IsLocal(tail) {
			return "", "", errAutoTarget
		}
		path := filepath.Join(real, tail)
		if media.IsPhotoLibraryPath(path) {
			return "", "", errAutoTarget
		}
		return path, real, nil
	}
}

func overlapsAutoTarget(a, b string) bool {
	a = strings.ToLower(filepath.Clean(a))
	b = strings.ToLower(filepath.Clean(b))
	within := func(root, path string) bool {
		rel, err := filepath.Rel(root, path)
		return err == nil && filepath.IsLocal(rel)
	}
	return within(a, b) || within(b, a)
}

// Ignore scan timestamps and display names. A newly attached source, a
// changed location, or a replacement drive must not inherit old consent.
func InspectAutoScope(db *ledger.DB, cfg domain.ArchiveConfig) (AutoScope, error) {
	if cfg.TargetKind != domain.SourceLocal || !cfg.Configured {
		return AutoScope{}, errAutoTarget
	}
	target, base, err := resolveAutoTarget(cfg.TargetLocation)
	if err != nil {
		return AutoScope{}, err
	}
	sources, err := db.ListSources()
	if err != nil {
		return AutoScope{}, err
	}
	keys := make([]string, 0, len(sources))
	for _, s := range sources {
		if filepath.IsAbs(s.Location) {
			real, err := filepath.EvalSymlinks(s.Location)
			if err != nil {
				real = s.Location
			}
			if overlapsAutoTarget(real, target) || overlapsAutoTarget(s.Location, cfg.TargetLocation) {
				return AutoScope{}, errAutoTarget
			}
		}
		keys = append(keys, fmt.Sprintf("%q %q %q %q", s.ID, s.Kind, s.Location, s.FamilyID))
	}
	slices.Sort(keys)
	volume, err := autoVolume(base, target)
	if err != nil {
		return AutoScope{}, err
	}
	return AutoScope{Sources: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(keys, "\n")))), Volume: fmt.Sprintf("%x", sha256.Sum256([]byte(volume+"\x00"+target)))}, nil
}

const (
	autoMaxItems = 32
	autoMaxBytes = 256 << 20
)

// Keep the planner's selection and transforms intact. Copies larger than
// the byte budget run alone. Count uncompressed source sizes for headroom.
func AutoBatch(plan domain.SyncPlan, offset int) (batch domain.SyncPlan, pending int, requiredBytes int64) {
	batch = domain.SyncPlan{ID: plan.ID, FamilyID: plan.FamilyID, TargetKind: plan.TargetKind, TargetLocation: plan.TargetLocation, Status: plan.Status, CreatedAt: plan.CreatedAt, ScreenshotMode: plan.ScreenshotMode, BurstMode: plan.BurstMode}
	if plan.TargetKind != domain.SourceLocal {
		return
	}
	eligible := func(x domain.SyncPlanItem) bool {
		switch x.Action {
		case domain.ActionArchiveCopy, domain.ActionArchiveCompress, domain.ActionQuarantine:
			return x.ReplicaID != "" && x.SizeBytes > 0 && filepath.IsAbs(x.SourceURI) && filepath.IsLocal(filepath.FromSlash(x.TargetRelPath)) && x.TargetRelPath != "."
		}
		return false
	}
	for _, x := range plan.Items {
		if eligible(x) {
			pending++
		}
	}
	if offset < 0 || offset >= pending {
		offset = 0
	}
	for _, x := range plan.Items {
		if !eligible(x) {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		if batch.TotalItems >= autoMaxItems || (batch.TotalItems > 0 && x.SizeBytes > autoMaxBytes-requiredBytes) {
			break
		}
		requiredBytes += x.SizeBytes
		batch.Items = append(batch.Items, x)
		batch.TotalItems++
		switch x.Action {
		case domain.ActionArchiveCopy:
			batch.CopyCount++
			batch.TotalCopyBytes += x.SizeBytes
		case domain.ActionArchiveCompress:
			batch.CompressCount++
		case domain.ActionQuarantine:
			batch.QuarantineCount++
		}
		estimate := x.SizeBytes
		if x.EstimatedBytes > 0 && x.EstimatedBytes < estimate {
			estimate = x.EstimatedBytes
		}
		batch.EstimatedWriteBytes += estimate
		batch.EstimatedSavedBytes += x.SizeBytes - estimate
	}
	return
}

// Background I/O carries its own reserve. Never accept a serialized plan
// field to authorize unattended work or change the reserve.
type autoReserve struct {
	bytes int64
	space func(string) (bool, int64, int64)
}
type reserveKey struct{}

func WithAutoReserve(ctx context.Context, bytes int64, space func(string) (bool, int64, int64)) context.Context {
	return context.WithValue(ctx, reserveKey{}, autoReserve{bytes, space})
}

var ErrAutoLowSpace = errors.New("insufficient space for automatic archive")

// Check again with the staged file on disk. A compressed screenshot can be
// larger than its input, and other applications can consume space mid-batch.
func checkReserve(ctx context.Context, target string, need int64) error {
	r, ok := ctx.Value(reserveKey{}).(autoReserve)
	if !ok {
		return nil
	}
	online, free, _ := r.space(target)
	if !online {
		return ErrAutoOffline
	}
	if r.bytes <= 0 || free < r.bytes || need < 0 || need > free-r.bytes {
		return ErrAutoLowSpace
	}
	return nil
}
