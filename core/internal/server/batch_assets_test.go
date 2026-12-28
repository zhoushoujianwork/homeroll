package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func TestBatchAssetsEndpointsAndScopedCleanupPreview(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	srv := New(db, hub)
	defer srv.Close()

	dirA := filepath.Join(tmp, "dirA")
	dirB := filepath.Join(tmp, "dirB")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}

	srcA, err := db.UpsertSource("Main", domain.SourceLocal, dirA, 90)
	if err != nil {
		t.Fatal(err)
	}
	srcB, err := db.UpsertSource("Backup", domain.SourceLocal, dirB, 50)
	if err != nil {
		t.Fatal(err)
	}

	ingestFile := func(srcID, path, content string, quality int) string {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		sha, err := media.HashFileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		aid, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     srcID,
			URI:          path,
			OriginalName: filepath.Base(path),
			SizeBytes:    int64(len(content)),
			SHA256:       sha,
			MediaType:    domain.MediaPhoto,
			DateSource:   domain.DateSourceMTime,
			Category:     domain.CategoryFamily,
			QualityScore: quality,
		})
		if err != nil {
			t.Fatal(err)
		}
		return aid
	}

	// Single-copy assets for discarded batch triage
	a1 := ingestFile(srcA.ID, filepath.Join(dirA, "p1.jpg"), "photo-one-content", 90)
	a2 := ingestFile(srcA.ID, filepath.Join(dirA, "p2.jpg"), "photo-two-content", 90)
	a3 := ingestFile(srcA.ID, filepath.Join(dirA, "p3.jpg"), "photo-three-content", 90)

	// Exact-duplicate clusters
	dup1 := ingestFile(srcA.ID, filepath.Join(dirA, "dup1.jpg"), "dup-cluster-one", 90)
	_ = ingestFile(srcB.ID, filepath.Join(dirB, "dup1.jpg"), "dup-cluster-one", 60)
	dup2 := ingestFile(srcA.ID, filepath.Join(dirA, "dup2.jpg"), "dup-cluster-two", 90)
	_ = ingestFile(srcB.ID, filepath.Join(dirB, "dup2.jpg"), "dup-cluster-two", 60)

	postJSON := func(path string, body any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		return w
	}

	// 1. Validation 400 checks for /api/assets/batch-tags
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"invalid_json", "{not-json"},
		{"empty_asset_ids", `{"asset_ids":[],"add":["待清理"]}`},
		{"blank_asset_ids", `{"asset_ids":["","  "],"add":["待清理"]}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/assets/batch-tags", bytes.NewBufferString(tc.raw))
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("batch-tags %s: expected 400, got %d (%s)", tc.name, w.Code, w.Body.String())
		}
	}

	// 2. Valid batch-tags add (with duplicate IDs, blank ID, missing ID, and padded tags)
	w := postJSON("/api/assets/batch-tags", map[string]any{
		"asset_ids": []string{a1, a2, a3, a1, "", "ast_missing"},
		"add":       []string{" 待清理 ", "临时", "临时"},
		"source":    "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/assets/batch-tags failed: %d %s", w.Code, w.Body.String())
	}
	var tagResp struct {
		Updated int `json:"updated"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tagResp); err != nil {
		t.Fatal(err)
	}
	if tagResp.Updated != 3 {
		t.Fatalf("expected updated=3, got %d", tagResp.Updated)
	}
	tagsMap, err := db.GetTagsForAssets([]string{a1, a2, a3})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a1, a2, a3} {
		if !reflect.DeepEqual(tagsMap[id], []string{"临时", "待清理"}) {
			t.Fatalf("asset %s tags mismatch: %v", id, tagsMap[id])
		}
	}

	// Remove one tag in batch
	w = postJSON("/api/assets/batch-tags", map[string]any{
		"asset_ids": []string{a1, a2},
		"remove":    []string{"临时"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/assets/batch-tags remove failed: %d %s", w.Code, w.Body.String())
	}
	tagsMap, _ = db.GetTagsForAssets([]string{a1, a2, a3})
	if !reflect.DeepEqual(tagsMap[a1], []string{"待清理"}) || !reflect.DeepEqual(tagsMap[a2], []string{"待清理"}) || !reflect.DeepEqual(tagsMap[a3], []string{"临时", "待清理"}) {
		t.Fatalf("unexpected tags after batch remove: %+v", tagsMap)
	}

	// 3. Validation 400 checks for /api/assets/batch-category
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"invalid_json", "{broken"},
		{"empty_asset_ids", `{"asset_ids":[],"category":"non_photo"}`},
		{"blank_asset_ids", `{"asset_ids":["  "],"category":"non_photo"}`},
		{"empty_category", `{"asset_ids":["` + a1 + `"],"category":""}`},
		{"invalid_category", `{"asset_ids":["` + a1 + `"],"category":"bogus"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/assets/batch-category", bytes.NewBufferString(tc.raw))
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("batch-category %s: expected 400, got %d (%s)", tc.name, w.Code, w.Body.String())
		}
	}

	// 4. Valid batch-category update
	w = postJSON("/api/assets/batch-category", map[string]any{
		"asset_ids": []string{a1, a2, a1, "ast_missing"},
		"category":  "non_photo",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/assets/batch-category failed: %d %s", w.Code, w.Body.String())
	}
	var catResp struct {
		Updated  int    `json:"updated"`
		Category string `json:"category"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &catResp); err != nil {
		t.Fatal(err)
	}
	if catResp.Updated != 2 || catResp.Category != "non_photo" {
		t.Fatalf("unexpected batch-category response: %+v", catResp)
	}
	meta, err := db.GetAssetTriageMeta([]string{a1, a2, a3})
	if err != nil {
		t.Fatal(err)
	}
	if meta[a1].Category != domain.CategoryNonPhoto || meta[a2].Category != domain.CategoryNonPhoto || meta[a3].Category != domain.CategoryFamily {
		t.Fatalf("unexpected categories in DB: %+v", meta)
	}

	// 5. POST /api/cleanup/preview scoped by asset_ids for discarded scope
	w = postJSON("/api/cleanup/preview", map[string]any{
		"scope":     "discarded",
		"asset_ids": []string{a1, a3},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/cleanup/preview discarded failed: %d %s", w.Code, w.Body.String())
	}
	var discPlan planner.CleanupPlan
	if err := json.Unmarshal(w.Body.Bytes(), &discPlan); err != nil {
		t.Fatal(err)
	}
	if discPlan.Scope != "discarded" || discPlan.GroupCount != 2 || discPlan.TrashableCount != 2 {
		t.Fatalf("unexpected scoped discarded cleanup plan: %+v", discPlan)
	}
	for _, g := range discPlan.Groups {
		if g.ClusterID == a2 {
			t.Fatalf("unselected discarded asset %s leaked into scoped preview", a2)
		}
	}

	// 6. POST /api/cleanup/preview scoped by asset_ids for exact scope
	w = postJSON("/api/cleanup/preview", map[string]any{
		"scope":     "exact",
		"asset_ids": []string{dup2},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/cleanup/preview exact failed: %d %s", w.Code, w.Body.String())
	}
	var exactPlan planner.CleanupPlan
	if err := json.Unmarshal(w.Body.Bytes(), &exactPlan); err != nil {
		t.Fatal(err)
	}
	if exactPlan.Scope != "exact" || exactPlan.GroupCount != 1 || exactPlan.TrashableCount != 1 {
		t.Fatalf("unexpected scoped exact cleanup plan: %+v", exactPlan)
	}
	if exactPlan.Groups[0].ClusterID != dup2 {
		t.Fatalf("expected only cluster %s, got %s (dup1=%s)", dup2, exactPlan.Groups[0].ClusterID, dup1)
	}
}
