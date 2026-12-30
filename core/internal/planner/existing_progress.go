package planner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

// ExistingProgress reports physical work in this invocation only. Reused
// counts matched pairs restored from an earlier, complete two-sided read.
type ExistingProgress struct {
	Total, Matched, Reused int
	ReadBytes              int64
}

type existingRun struct {
	progress ExistingProgress
	report   func(ExistingProgress) error
	next     int64
	err      error
}

// PreviewExistingLarge checks only files above the default preview limit.
// Only completed pairs survive a restart. Apply always reads both files again.
func PreviewExistingLarge(ctx context.Context, db *ledger.DB, sourceID, root string, report func(ExistingProgress) error) (*ExistingPlan, error) {
	run := &existingRun{report: report, next: 1 << 20}
	return previewExisting(ctx, db, sourceID, root, true, run)
}

func (r *existingRun) notify(ctx context.Context) error {
	if r.report != nil {
		r.err = r.report(r.progress)
		if r.err != nil {
			return r.err
		}
	}
	return ctx.Err()
}

// Bind a checkpoint to the exact path, file identity (including change time),
// size, modification time, and, for the original, the selected catalog row.
func existingKey(path string, st os.FileInfo, scope ...string) string {
	id := existingIdentity(st)
	if id == "" {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "v1 %q %q %d %d %d %q", path, id, st.Size(), st.ModTime().Unix(), st.ModTime().Nanosecond(), scope)
	return hex.EncodeToString(h.Sum(nil))
}

func (p *ExistingPlan) sourceKey(a domain.Asset, st os.FileInfo) string {
	return existingKey(a.CanonicalURI, st, p.source.Location, string(p.source.Kind), p.source.FamilyID, p.source.MemberID, p.target, a.ID, a.CanonicalReplicaID, a.PrimarySHA256)
}

func (p *ExistingPlan) reuse(ctx context.Context, db *ledger.DB, key string, backup os.FileInfo, bucket map[string]domain.Asset) (string, os.FileInfo, error) {
	c, err := db.ExistingCheckpoint(ctx, p.SourceID, p.Root, key)
	if err != nil {
		return "", nil, err
	}
	a, ok := bucket[c.SHA256]
	if !ok || c.AssetID != a.ID || c.SourceKey == "" {
		return "", nil, nil
	}
	st, err := existingInfo(a.CanonicalURI, false)
	if err != nil || os.SameFile(st, backup) || p.sourceKey(a, st) != c.SourceKey {
		return "", nil, nil
	}
	return c.SHA256, st, nil
}
