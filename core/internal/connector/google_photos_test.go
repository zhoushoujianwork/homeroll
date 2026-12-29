package connector_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestGoogleTakeoutScanAndAppendOnlySyncIdempotent(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	takeoutDir := filepath.Join(tmp, "Takeout", "Google Photos", "Family 2024")
	macDir := filepath.Join(tmp, "Mac")
	_ = os.MkdirAll(takeoutDir, 0o755)
	_ = os.MkdirAll(macDir, 0o755)

	// Existing photo already in Google Photos Takeout with sidecar timestamp 2024-05-01T00:00:00Z (1714521600)
	existingBytes := []byte("already-in-google-photos-2024")
	_ = os.WriteFile(filepath.Join(takeoutDir, "old_photo.jpg"), existingBytes, 0o644)
	_ = os.WriteFile(filepath.Join(takeoutDir, "old_photo.jpg.supplemental-metadata.json"),
		[]byte(`{"title":"old_photo.jpg","photoTakenTime":{"timestamp":"1714521600"}}`), 0o644)

	// Mac has the same existing photo + 1 brand-new family photo + 1 screenshot
	_ = os.WriteFile(filepath.Join(macDir, "IMG_20240501_000000.jpg"), existingBytes, 0o644)
	_ = os.WriteFile(filepath.Join(macDir, "IMG_20250910_180000.HEIC"), []byte("brand-new-family-photo"), 0o644)
	_ = os.WriteFile(filepath.Join(macDir, "Screenshot_20250911.png"), []byte("work-screenshot"), 0o644)

	tStats, err := connector.ScanGoogleTakeoutDirectory(db, "Takeout 2024", takeoutDir)
	if err != nil {
		t.Fatalf("ScanGoogleTakeoutDirectory: %v", err)
	}
	if tStats.MediaIndexed != 1 || tStats.NewAssets != 1 {
		t.Fatalf("unexpected takeout stats: %+v", tStats)
	}

	mStats, err := connector.ScanLocalDirectory(db, "Mac Archive", domain.SourceLocal, macDir)
	if err != nil {
		t.Fatalf("ScanLocalDirectory: %v", err)
	}
	if mStats.MediaIndexed != 3 || mStats.DuplicateHits != 1 || mStats.NewAssets != 2 {
		t.Fatalf("unexpected mac stats: %+v", mStats)
	}

	plan, err := planner.BuildArchivePlan(db, domain.SourceGooglePhotos, "GooglePhotos/Family", true)
	if err != nil {
		t.Fatal(err)
	}

	var uploadCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-oauth-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/albums":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "alb_family_2025"})
		case "/v1/uploads":
			n := uploadCalls.Add(1)
			_, _ = fmt.Fprintf(w, "tok_%d", n)
		case "/v1/mediaItems:batchCreate":
			var req struct {
				NewMediaItems []map[string]any `json:"newMediaItems"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			results := make([]map[string]any, 0, len(req.NewMediaItems))
			for i := range req.NewMediaItems {
				results = append(results, map[string]any{
					"mediaItem": map[string]any{"id": fmt.Sprintf("gp_item_%d", i+1)},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"newMediaItemResults": results})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// First sync: skips old_photo (already in Takeout!), skips Screenshot (quarantined), uploads ONLY brand-new family photo!
	res1, err := connector.SyncPlanToGooglePhotos(context.Background(), db, connector.GooglePhotosSyncConfig{
		PlanID:      plan.ID,
		AccessToken: "test-oauth-token",
		AlbumTitle:  "RollMori Family",
		BaseURL:     srv.URL,
		Confirm:     true,
		HTTPClient:  srv.Client(),
	})
	if err != nil {
		t.Fatalf("SyncPlanToGooglePhotos first run: %v", err)
	}
	if res1.UploadedCount != 1 || res1.SkippedAlreadyInGP != 1 || res1.AlbumID != "alb_family_2025" {
		t.Fatalf("unexpected first sync result: %+v", res1)
	}

	// Second sync: 100% idempotent — zero additional uploads!
	res2, err := connector.SyncPlanToGooglePhotos(context.Background(), db, connector.GooglePhotosSyncConfig{
		PlanID:      plan.ID,
		AccessToken: "test-oauth-token",
		BaseURL:     srv.URL,
		Confirm:     true,
		HTTPClient:  srv.Client(),
	})
	if err != nil {
		t.Fatalf("SyncPlanToGooglePhotos second run: %v", err)
	}
	if res2.UploadedCount != 0 || res2.SkippedAlreadyInGP != 2 {
		t.Fatalf("expected idempotent second sync (uploaded=0, skipped=2), got %+v", res2)
	}
}
