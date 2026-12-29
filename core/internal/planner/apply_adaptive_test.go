package planner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func seedParallelPlan(t *testing.T, count int, itemSize int, sameDest bool) (*ledger.DB, domain.SyncPlan, string) {
	t.Helper()
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	if err := os.MkdirAll(srcDir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := ledger.Open(filepath.Join(root, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	src, err := db.UpsertSource("Camera", domain.SourceLocal, srcDir, 100)
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.SyncPlan{
		ID:             "plan_parallel",
		TargetKind:     domain.SourceLocal,
		TargetLocation: dstDir,
	}
	for i := 0; i < count; i++ {
		payload := bytes.Repeat([]byte{byte('a' + (i % 26))}, itemSize)
		copy(payload[:min(len(payload), 8)], []byte(fmt.Sprintf("%08d", i)))
		name := fmt.Sprintf("img_%03d.jpg", i)
		full := filepath.Join(srcDir, name)
		if err := os.WriteFile(full, payload, 0600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(payload)
		assetID, repID, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     src.ID,
			URI:          full,
			OriginalName: name,
			SizeBytes:    int64(len(payload)),
			SHA256:       hex.EncodeToString(sum[:]),
			MediaType:    domain.MediaPhoto,
			Category:     domain.CategoryFamily,
		})
		if err != nil {
			t.Fatal(err)
		}
		rel := filepath.ToSlash(filepath.Join("2026", "12", name))
		if sameDest {
			rel = "2026/12/duplicate_name.jpg"
		}
		plan.Items = append(plan.Items, domain.SyncPlanItem{
			Action:        domain.ActionArchiveCopy,
			AssetID:       assetID,
			ReplicaID:     repID,
			SourceURI:     full,
			TargetRelPath: rel,
			SizeBytes:     int64(len(payload)),
		})
	}
	return db, plan, dstDir
}

func TestApplyLocalTargetAdaptiveParallelAndCollisions(t *testing.T) {
	t.Run("parallel_copy_and_progress", func(t *testing.T) {
		db, plan, dstDir := seedParallelPlan(t, 12, 4096, false)
		lim := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
			Kind:       hruntime.WorkloadLocalManual,
			TotalItems: len(plan.Items),
			ProbeSystem: func() hruntime.SystemMetrics {
				return hruntime.SystemMetrics{NumCPU: 12, LoadRatio: 0.1, BatteryPercent: -1}
			},
			ProbeStorage: func(string) hruntime.StorageKind { return hruntime.StorageSSD },
			EvalInterval: 5 * time.Millisecond,
		})
		ctx := hruntime.WithAdaptiveLimiter(context.Background(), lim)

		var (
			mu            sync.Mutex
			maxReportedC  int
			lastProcessed int
		)
		res, err := ApplyLocalTarget(ctx, db, plan, true, func(p ApplyProgress) {
			mu.Lock()
			if p.MaxConcurrency > maxReportedC {
				maxReportedC = p.MaxConcurrency
			}
			if p.ProcessedItems > lastProcessed {
				lastProcessed = p.ProcessedItems
			}
			mu.Unlock()
		})
		if err != nil {
			t.Fatalf("ApplyLocalTarget: %v", err)
		}
		if res.CopiedCount != 12 || len(res.Errors) != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
		if maxReportedC < 2 || lastProcessed != 12 {
			t.Fatalf("expected adaptive progress maxConcurrency>=2 processed=12, got maxC=%d processed=%d", maxReportedC, lastProcessed)
		}
		entries, err := os.ReadDir(filepath.Join(dstDir, "2026", "12"))
		if err != nil || len(entries) != 12 {
			t.Fatalf("expected 12 copied files, got %d (%v)", len(entries), err)
		}
	})

	t.Run("per_path_lock_handles_duplicate_dest_names", func(t *testing.T) {
		db, plan, dstDir := seedParallelPlan(t, 6, 2048, true)
		lim := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
			Kind:       hruntime.WorkloadLocalManual,
			TotalItems: len(plan.Items),
			ProbeSystem: func() hruntime.SystemMetrics {
				return hruntime.SystemMetrics{NumCPU: 12, LoadRatio: 0.1, BatteryPercent: -1}
			},
			ProbeStorage: func(string) hruntime.StorageKind { return hruntime.StorageSSD },
		})
		ctx := hruntime.WithAdaptiveLimiter(context.Background(), lim)

		res, err := ApplyLocalTarget(ctx, db, plan, true, nil)
		if err != nil {
			t.Fatalf("ApplyLocalTarget: %v", err)
		}
		if res.CopiedCount != 6 || len(res.Errors) != 0 {
			t.Fatalf("expected all 6 unique files archived without collision errors, got %+v", res)
		}
		entries, err := os.ReadDir(filepath.Join(dstDir, "2026", "12"))
		if err != nil || len(entries) != 6 {
			t.Fatalf("expected 6 distinct files (1 base + 5 hash-suffixed), got %d (%v)", len(entries), err)
		}
	})

	t.Run("inflight_bytes_enforces_exact_reserve", func(t *testing.T) {
		const itemSize = 1000
		const reserve = int64(50_000_000_000)
		// Headroom allows at most 3 items (3500 bytes), never 4.
		db, plan, dstDir := seedParallelPlan(t, 8, itemSize, false)
		lim := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
			Kind:       hruntime.WorkloadLocalManual,
			TotalItems: len(plan.Items),
			ProbeSystem: func() hruntime.SystemMetrics {
				return hruntime.SystemMetrics{NumCPU: 12, LoadRatio: 0.1, BatteryPercent: -1}
			},
			ProbeStorage: func(string) hruntime.StorageKind { return hruntime.StorageSSD },
			EvalInterval: 1 * time.Millisecond,
		})

		var maxWrittenOnDisk atomic.Int64
		space := func(string) (bool, int64, int64) {
			var used int64
			_ = filepath.Walk(dstDir, func(_ string, info os.FileInfo, err error) error {
				if err == nil && !info.IsDir() {
					used += info.Size()
				}
				return nil
			})
			for {
				prev := maxWrittenOnDisk.Load()
				if used <= prev || maxWrittenOnDisk.CompareAndSwap(prev, used) {
					break
				}
			}
			return true, reserve + 3500 - used, reserve + 1_000_000
		}

		ctx := WithAutoReserve(context.Background(), reserve, space)
		ctx = hruntime.WithAdaptiveLimiter(ctx, lim)

		res, err := ApplyLocalTarget(ctx, db, plan, true, nil)
		if !errors.Is(err, ErrAutoLowSpace) {
			t.Fatalf("expected ErrAutoLowSpace, got err=%v res=%+v", err, res)
		}
		if res.CopiedCount > 3 || res.BytesWritten > 3500 {
			t.Fatalf("reserve overshot: copied=%d bytesWritten=%d", res.CopiedCount, res.BytesWritten)
		}
		if maxWrittenOnDisk.Load() > 3500 {
			t.Fatalf("disk usage overshot headroom 3500: max=%d", maxWrittenOnDisk.Load())
		}
		// Ensure zero stray temp directories/files remain after cancellation.
		if err := filepath.Walk(dstDir, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			base := filepath.Base(p)
			if p != dstDir && len(base) > 0 && base[0] == '.' {
				t.Errorf("left stray temp entry: %s", p)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}
