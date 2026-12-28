package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func TestMobileDeletionSnapshotAndLateIngest(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, hruntime.NewHub())
	defer s.Close()
	root := t.TempDir()
	s.SetMobileInboxDir(root)
	const token = "paired-device"
	dev, err := db.CreateMobileDevice("phone", "", "", "", "ios", "1", token)
	if err != nil {
		t.Fatal(err)
	}
	const content = "test-original"
	sha := sha256Hex([]byte(content))
	src, err := db.UpsertSource("Photos", domain.SourceLocal, t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	put := func(uri, digest string) string {
		t.Helper()
		_, id, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: uri, OriginalName: "private.jpg", SHA256: digest, SizeBytes: int64(len(content)), MediaType: domain.MediaPhoto})
		if err != nil {
			t.Fatal(err)
		}
		r, err := db.GetReplicaByID(id)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := db.MarkReplicaTrashed(r, "trash", "cleanup")
		if err != nil {
			t.Fatal(err)
		}
		return entry.ID
	}
	mark := func(log, scope string) {
		t.Helper()
		if err := db.SetDeletionScope(log, scope); err != nil {
			t.Fatal(err)
		}
	}
	check := func(local, cloud []string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/mobile/manifest", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.MobileHandler().ServeHTTP(w, req)
		var m MobileManifestResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil || m.DeletionMarks.Local == nil || m.DeletionMarks.Cloud == nil || !slices.Equal(m.DeletionMarks.Local, local) || !slices.Equal(m.DeletionMarks.Cloud, cloud) || m.AssetCount != 0 || strings.Contains(w.Body.String(), "private.jpg") {
			t.Fatalf("unexpected manifest %d %s", w.Code, w.Body)
		}
	}
	upload := func(want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/mobile/ingest", strings.NewReader(content))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-HomeRoll-Filename", "upload.jpg")
		req.Header.Set("X-HomeRoll-SHA256", sha)
		w := httptest.NewRecorder()
		s.MobileHandler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("got %d want %d %s", w.Code, want, w.Body)
		}
		if want == 409 {
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] != "deletion_marked" {
				t.Fatalf("unexpected error %v", body)
			}
			if entries, err := os.ReadDir(filepath.Join(root, ".tmp")); err != nil || len(entries) != 0 {
				t.Fatalf("stale files %v, error %v", entries, err)
			}
		}
	}
	first := put(filepath.Join(src.Location, "first.jpg"), sha)
	second := put(filepath.Join(src.Location, "second.jpg"), sha)
	check(nil, nil)
	// Remote placeholder hashes must never be sent as original content identities.
	mark(put("s3://cloud/private.jpg", sha256Hex([]byte("s3-etag:1234:5"))), "all_archives")
	mark(put(filepath.Join(src.Location, "invalid.jpg"), "bad"), "all_archives")
	check(nil, nil)
	mark(first, "local_archive")
	check([]string{sha}, nil)
	upload(409)
	mark(second, "all_archives")
	check([]string{sha}, []string{sha})
	mark(first, "replica")
	check([]string{sha}, []string{sha})
	if marks, err := db.MobileDeletionSnapshot(t.Context(), "other-"+dev.FamilyID); err != nil || len(marks.Local)+len(marks.Cloud) != 0 {
		t.Fatal(marks, err)
	}
	if _, err := db.MarkCleanupLogRestored(second); err != nil {
		t.Fatal(err)
	}
	if marks, err := db.MobileDeletionSnapshot(t.Context(), dev.FamilyID); err != nil || len(marks.Local)+len(marks.Cloud) != 0 {
		t.Fatal(marks, err)
	}
	mark(first, "cloud_archive")
	if marks, err := db.MobileDeletionSnapshot(t.Context(), dev.FamilyID); err != nil || len(marks.Local) != 0 || !slices.Equal(marks.Cloud, []string{sha}) {
		t.Fatal(marks, err)
	}
	// Removing a source does not discard the user's explicit decision.
	if _, _, err := db.DeleteSource(src.ID); err != nil {
		t.Fatal(err)
	}
	check(nil, []string{sha})
	upload(201)
	if !isMobileSyncEventType("cleanup_scope_changed") || !isMobileSyncEventType("cleanup_restored") {
		t.Fatal("mobile SSE dropped a scope update")
	}
}
