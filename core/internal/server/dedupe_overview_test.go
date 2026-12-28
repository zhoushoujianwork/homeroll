package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestDuplicatesOverviewEndpoint(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	srv := New(db, nil)
	defer srv.Close()

	// 1. Empty ledger returns non-null empty insights array and zeroed 6 categories.
	req := httptest.NewRequest(http.MethodGet, "/api/duplicates/overview", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/duplicates/overview empty: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"insights":[]`) {
		t.Fatalf("expected empty JSON array for insights, got: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"cloud_backed_groups":0`) {
		t.Fatalf("expected JSON key cloud_backed_groups, got: %s", w.Body.String())
	}

	// 2. Seed reclaimable local + cloud backed up + photos library.
	srcLocal, err := db.UpsertSource("Local", domain.SourceLocal, "/photos", 60)
	if err != nil {
		t.Fatal(err)
	}
	srcS3, err := db.UpsertSource("OSS", domain.SourceS3OSS, "s3://fam/photos", 30)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []ledger.IngestItem{
		{SourceID: srcLocal.ID, URI: "/photos/dup1.jpg", OriginalName: "dup1.jpg", SizeBytes: 1000, SHA256: "sha_d", MediaType: domain.MediaPhoto, DateSource: domain.DateSourceEXIF, Category: domain.CategoryFamily},
		{SourceID: srcLocal.ID, URI: "/photos/dup2.jpg", OriginalName: "dup2.jpg", SizeBytes: 1000, SHA256: "sha_d", MediaType: domain.MediaPhoto, DateSource: domain.DateSourceEXIF, Category: domain.CategoryFamily},
		{SourceID: srcLocal.ID, URI: "/photos/cloud.jpg", OriginalName: "cloud.jpg", SizeBytes: 2500, SHA256: "sha_c", MediaType: domain.MediaPhoto, DateSource: domain.DateSourceEXIF, Category: domain.CategoryFamily},
		{SourceID: srcS3.ID, URI: "s3://fam/photos/cloud.jpg", OriginalName: "cloud.jpg", SizeBytes: 2500, SHA256: "sha_c", MediaType: domain.MediaPhoto, DateSource: domain.DateSourceEXIF, Category: domain.CategoryFamily},
	} {
		if _, _, _, err := db.UpsertAssetReplica(it); err != nil {
			t.Fatal(err)
		}
	}

	// 3. Query unfiltered overview.
	req = httptest.NewRequest(http.MethodGet, "/api/duplicates/overview?limit=10", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/duplicates/overview: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		SourceID  string                     `json:"source_id"`
		Breakdown domain.DedupeBreakdown     `json:"breakdown"`
		Insights  []domain.DedupeInsightItem `json:"insights"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Breakdown.TotalMultiAssets != 2 || resp.Breakdown.ReclaimableGroups != 1 || resp.Breakdown.CloudBackedGroups != 1 {
		t.Fatalf("unexpected breakdown: %+v", resp.Breakdown)
	}
	if len(resp.Insights) != 1 || resp.Insights[0].Category != ledger.DedupeCatCloudBackedUp || len(resp.Insights[0].Replicas) != 2 {
		t.Fatalf("unexpected insights: %+v", resp.Insights)
	}

	// 4. Query filtered by source_id & category.
	req = httptest.NewRequest(http.MethodGet, "/api/duplicates/overview?source_id="+srcS3.ID+"&category=cloud_backed_up&limit=5", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/duplicates/overview filtered: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode filtered response: %v", err)
	}
	if resp.SourceID != srcS3.ID || resp.Breakdown.TotalMultiAssets != 1 || resp.Breakdown.CloudBackedGroups != 1 {
		t.Fatalf("unexpected filtered breakdown: %+v", resp)
	}
	if len(resp.Insights) != 1 || resp.Insights[0].OriginalName != "cloud.jpg" {
		t.Fatalf("unexpected filtered insights: %+v", resp.Insights)
	}
}
