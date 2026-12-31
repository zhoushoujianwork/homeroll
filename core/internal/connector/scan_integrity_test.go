package connector

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestCancelledScanDoesNotPrune(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	parent := t.TempDir()
	child := filepath.Join(parent, "inbox")
	path := filepath.Join(child, "original.jpg")
	writeTestPhoto(t, path, "fixture")
	initial, err := ScanLocalDirectory(db, "parent", domain.SourceLocal, parent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertSource("inbox", domain.SourceLocal, child, 60); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = ScanLocalDirectoryWithProgress(ctx, db, "parent", domain.SourceLocal, parent, func(ScanProgress) {
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scan returned %v", err)
	}
	if _, _, ok := db.GetReplicaQuickCheck(initial.SourceID, path); !ok {
		t.Fatal("cancelled scan pruned previous replica")
	}
}
