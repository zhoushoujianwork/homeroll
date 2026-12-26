package planner

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func newPlanID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "pln_" + hex.EncodeToString(b)
}

// BuildArchivePlan creates a non-destructive dry-run archive plan from canonical replicas.
func BuildArchivePlan(db *ledger.DB, targetKind domain.SourceKind, targetLocation string, persist bool) (domain.SyncPlan, error) {
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.SyncPlan{}, err
	}
	assets, err := db.ListAssets(100000)
	if err != nil {
		return domain.SyncPlan{}, err
	}

	plan := domain.SyncPlan{
		ID:             newPlanID(),
		FamilyID:       familyID,
		TargetKind:     targetKind,
		TargetLocation: targetLocation,
		Status:         "dry_run",
		CreatedAt:      time.Now().UTC(),
		Items:          []domain.SyncPlanItem{},
	}

	for _, a := range assets {
		if a.CanonicalReplicaID == "" {
			continue
		}
		rep, err := db.GetReplicaByID(a.CanonicalReplicaID)
		if err != nil {
			continue
		}

		var relPath string
		action := domain.ActionArchiveCopy
		reason := "canonical_master"

		if a.Category == domain.CategoryScreenshot || a.Category == domain.CategoryNonPhoto {
			action = domain.ActionQuarantine
			reason = "isolated_non_family_media"
			relPath = filepath.ToSlash(filepath.Join("Quarantine", string(a.Category), rep.OriginalName))
			plan.QuarantineCount++
		} else {
			folder := "UnknownDate"
			if a.CaptureTime != nil && !a.CaptureTime.IsZero() {
				folder = fmt.Sprintf("%04d/%02d", a.CaptureTime.Year(), a.CaptureTime.Month())
			}
			relPath = filepath.ToSlash(filepath.Join("FamilyArchive", folder, rep.OriginalName))
			plan.CopyCount++
			plan.TotalCopyBytes += rep.SizeBytes
		}

		plan.Items = append(plan.Items, domain.SyncPlanItem{
			AssetID:       a.ID,
			ReplicaID:     rep.ID,
			Action:        action,
			SourceURI:     rep.URI,
			TargetRelPath: relPath,
			SizeBytes:     rep.SizeBytes,
			Reason:        reason,
		})
	}

	// Count redundant replicas that will automatically be skipped.
	clusters, err := db.ListDuplicateClusters()
	if err == nil {
		for _, c := range clusters {
			for _, r := range c.Replicas {
				if r.ID == c.CanonicalID {
					continue
				}
				plan.SkipCount++
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:       c.AssetID,
					ReplicaID:     r.ID,
					Action:        domain.ActionSkipDuplicate,
					SourceURI:     r.URI,
					TargetRelPath: "",
					SizeBytes:     r.SizeBytes,
					Reason:        "exact_duplicate_of_canonical",
				})
			}
		}
	}

	plan.TotalItems = len(plan.Items)
	if persist {
		raw, _ := json.Marshal(plan.Items)
		if err := db.SavePlan(plan, string(raw)); err != nil {
			return plan, err
		}
	}
	return plan, nil
}
