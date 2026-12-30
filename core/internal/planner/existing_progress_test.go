package planner_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestExistingLargeResume(t *testing.T) {
	ctx := t.Context()
	dir, root := t.TempDir(), t.TempDir()
	const size = 50_000_001
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	src, backup := filepath.Join(dir, "original.mp4"), filepath.Join(root, "copy.mp4")
	for _, path := range []string{src, backup} {
		f, err := os.Create(path)
		must(err)
		must(f.Truncate(size))
		must(f.Close())
	}
	must(os.WriteFile(filepath.Join(dir, "small.jpg"), []byte("photo"), 0600))
	path := filepath.Join(t.TempDir(), "db")
	db, err := ledger.Open(path)
	must(err)
	defer func() { db.Close() }()
	_, err = connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, dir)
	must(err)
	sources, err := db.SourceArchiveCoverage(ctx)
	must(err)
	if len(sources) != 1 {
		t.Fatal(sources)
	}
	id := sources[0].SourceID
	// A pause/cancel request must reach the source read too, and a partial
	// match must not leave a checkpoint.
	stop := errors.New("interrupted")
	_, err = planner.PreviewExistingLarge(ctx, db, id, root, func(p planner.ExistingProgress) error {
		if p.Total != 1 {
			t.Fatalf("wrong total %+v", p)
		}
		if p.ReadBytes > size {
			if p.ReadBytes > size+(1<<20) {
				t.Fatal("late progress", p)
			}
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	// Simulate interruption immediately after a matched pair was reported.
	_, err = planner.PreviewExistingLarge(ctx, db, id, root, func(p planner.ExistingProgress) error {
		if p.Matched == 1 {
			if p.Reused != 0 || p.ReadBytes != size*2 {
				t.Fatal("partial hash reused", p)
			}
			return context.Canceled
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(db.Close())
	db, err = ledger.Open(path)
	must(err)
	check := func(matched, reused int, read int64) *planner.ExistingPlan {
		t.Helper()
		var last planner.ExistingProgress
		plan, err := planner.PreviewExistingLarge(ctx, db, id, root, func(p planner.ExistingProgress) error {
			if p.ReadBytes < last.ReadBytes || p.ReadBytes-last.ReadBytes > 1<<20 {
				t.Fatal(last, p)
			}
			last = p
			return nil
		})
		must(err)
		if plan.Deferred != 1 || last.Reused != reused || last.Matched != matched || len(plan.Items) != matched || last.ReadBytes != read {
			t.Fatalf("progress %+v plan %+v", last, plan)
		}
		return plan
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		check(1, 1, 0)
	} else {
		check(1, 0, size*2)
	}
	must(db.ClearExistingProgress(ctx, id, root+string(filepath.Separator)))
	plan := check(1, 0, size*2)
	// Restore the mtime, preserving size and inode. Both sides must invalidate.
	change := func(path string, b byte) {
		t.Helper()
		info, err := os.Stat(path)
		must(err)
		f, err := os.OpenFile(path, os.O_WRONLY, 0600)
		must(err)
		_, err = f.WriteAt([]byte{b}, size-1)
		must(err)
		must(f.Close())
		must(os.Chtimes(path, info.ModTime(), info.ModTime()))
	}
	change(backup, 1)
	check(0, 0, size)
	if _, err := plan.Apply(ctx, db, true); !errors.Is(err, ledger.ErrExistingChanged) {
		t.Fatal(err)
	}
	change(backup, 0)
	check(1, 0, size*2)
	change(src, 1)
	if check(0, 0, size*2).Skipped != 1 {
		t.Fatal("changed source accepted")
	}
	history, err := db.ExistingBackups(ctx, id)
	must(err)
	if len(history) != 0 {
		t.Fatal(history)
	}
}
