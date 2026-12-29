package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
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

func TestDuplicatesOverviewPagination(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, nil)
	defer srv.Close()
	get := func(query string, status int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/duplicates/overview?"+query, nil))
		if w.Code != status {
			t.Fatalf("%s: status %d, want %d", query, w.Code, status)
		}
		return w.Body.Bytes()
	}
	for _, raw := range []string{"", "-1", "1.5", "text", "9223372036854775808", "1&offset=2"} {
		get("offset="+raw, http.StatusBadRequest)
	}
	for query, limit := range map[string]int{"": 60, "limit=0": 60, "limit=invalid": 60, "limit=201": 200} {
		var metadata struct {
			Limit  int
			Offset *int
		}
		if err := json.Unmarshal(get(query, http.StatusOK), &metadata); err != nil || metadata.Limit != limit || metadata.Offset == nil || *metadata.Offset != 0 {
			t.Fatalf("%s: invalid metadata %+v, err=%v", query, metadata, err)
		}
	}

	// Equal sizes and replica counts force the asset ID tie-breaker on all six pages.
	src, err := db.UpsertSource("Cloud", domain.SourceS3OSS, "s3://one", 30)
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.UpsertSource("Other", domain.SourceS3OSS, "s3://two", 30)
	if err != nil {
		t.Fatal(err)
	}
	local, err := db.UpsertSource("Local", domain.SourceLocal, "/local", 60)
	if err != nil {
		t.Fatal(err)
	}
	const groups, step = 414, 80
	var want []string
	err = db.WithIngestBatch(func(ingest ledger.IngestFunc) error {
		for i := 0; i < groups+2; i++ {
			source, bucket := src.ID, "one"
			if i == groups {
				source, bucket = other.ID, "two"
			}
			name := fmt.Sprintf("test-%d.jpg", i)
			for j := 0; j < 2; j++ {
				uri := fmt.Sprintf("s3://%s/%d/%s", bucket, j, name)
				if i == groups+1 && j == 1 {
					// This group matches the source filter but belongs to another category.
					source, uri = local.ID, "/local/"+name
				}
				id, _, _, err := ingest(ledger.IngestItem{
					SourceID: source, URI: uri, OriginalName: name, SizeBytes: 1000,
					SHA256: fmt.Sprintf("sha-%d", i), MediaType: domain.MediaPhoto,
					DateSource: domain.DateSourceEXIF, Category: domain.CategoryFamily,
				})
				if err != nil {
					return err
				}
				if j == 0 && i < groups {
					want = append(want, id)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	for offset := 0; offset <= groups+step; offset += step {
		query := fmt.Sprintf("source_id=%s&category=%%20cloud_intra_dup%%20&limit=%d&offset=%d", src.ID, step, offset)
		var page struct {
			Category      string
			Offset, Limit int
			Breakdown     domain.DedupeBreakdown
			Insights      []domain.DedupeInsightItem
		}
		if err := json.Unmarshal(get(query, http.StatusOK), &page); err != nil {
			t.Fatal(err)
		}
		if page.Offset != offset || page.Limit != step || page.Category != ledger.DedupeCatCloudIntraDup || page.Breakdown.TotalMultiAssets != groups+1 {
			t.Fatalf("offset %d: returned %d, limit %d, category %q, groups %d", offset, page.Offset, page.Limit, page.Category, page.Breakdown.TotalMultiAssets)
		}
		expected := want[min(offset, groups):min(offset+step, groups)]
		if page.Insights == nil || len(page.Insights) != len(expected) {
			t.Fatalf("offset %d: got %d items, want %d", offset, len(page.Insights), len(expected))
		}
		for j, item := range page.Insights {
			if item.AssetID != expected[j] || len(item.Replicas) != 2 {
				t.Fatalf("offset %d item %d: got %s with %d replicas, want %s with 2", offset, j, item.AssetID, len(item.Replicas), expected[j])
			}
		}
	}
}
