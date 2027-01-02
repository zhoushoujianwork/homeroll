package server

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestFirstLiveCopyStopsVerification(t *testing.T) {
	dir := t.TempDir()
	copies := []ledger.CopyLocation{
		{ReplicaID: "cloud", URI: filepath.Join(dir, "cloud"), SourceKind: domain.SourceS3OSS},
		{ReplicaID: "remote", URI: "apple-photos://asset"},
		{ReplicaID: "first", URI: filepath.Join(dir, "a.mov")},
		{ReplicaID: "second", URI: filepath.Join(dir, "b.mov")},
		{ReplicaID: "last", URI: filepath.Join(dir, "c.mov")},
	}
	for _, tc := range []struct {
		name, playable string
		reads          []string
	}{
		{"canonical", "first", []string{"first"}},
		{"changed", "second", []string{"first", "second"}},
		{"none", "", []string{"first", "second", "last"}},
		{"cancel", "", []string{"first"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var reads []string
			got := firstLiveCopy(ctx, copies, func(loc ledger.CopyLocation) bool {
				reads = append(reads, loc.ReplicaID)
				if tc.name == "cancel" {
					cancel()
				}
				return loc.ReplicaID == tc.playable
			})
			if !slices.Equal(reads, tc.reads) {
				t.Fatalf("verified %v, want %v", reads, tc.reads)
			}
			if tc.playable == "" {
				if len(got) != 0 {
					t.Fatal(got)
				}
			} else if len(got) != 1 || got[0].ReplicaID != tc.playable || got[0].Status != "verified" {
				t.Fatal(got)
			}
		})
	}
}
