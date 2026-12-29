package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

func TestSimilarPreference(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	path := filepath.Join(t.TempDir(), "ledger.db")
	var db *ledger.DB
	var srv *Server
	open := func() {
		var err error
		db, err = ledger.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		srv = New(db, nil)
	}
	open()
	defer func() { srv.Close(); db.Close() }()
	src, err := db.UpsertSource("Local", domain.SourceLocal, "/photos", 60)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, hash string, width int) string {
		id, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "/photos/" + name, OriginalName: name, SHA256: name, PerceptualHash: hash, Width: width, Height: 100, SizeBytes: 125, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a := add("a.jpg", "5a2d49381e04bfde", 400)
	b := add("b.jpg", "5a2d49381e04bfdf", 300)
	other := add("other.jpg", "a5d2b6c7e1fb4021", 400)
	check := func(want string, n int) string {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/similar?max_distance=8", nil))
		var response struct{ Clusters []domain.SimilarCluster }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Clusters) != 1 {
			t.Fatalf("read %d %s", w.Code, w.Body)
		}
		group := response.Clusters[0]
		if group.PreferredAssetID != want || group.CanonicalAssetID != a || group.ReclaimableSize != 0 || len(group.Members) != n {
			t.Fatalf("unexpected preference or reference: %+v", group)
		}
		return group.ClusterID
	}
	cid := check("", 2)
	ids := []string{b, a}
	post := func(cluster string, members []string, pick any, confirm bool, code int) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"member_ids": members, "cluster_id": cluster, "preferred_asset_id": pick, "max_distance": 8, "confirm": confirm})
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/similar/preference", bytes.NewReader(raw)))
		if w.Code != code {
			t.Fatalf("want %d got %d %s", code, w.Code, w.Body)
		}
		var data map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if code == 200 {
			if data["cluster_id"] != cluster || data["preferred_asset_id"] != pick || data["applied"] != confirm {
				t.Fatalf("bad response: %v", data)
			}
		} else if data["error"] == nil {
			t.Fatalf("missing error: %v", data)
		}
	}
	post(cid, ids, b, false, 200)
	check("", 2)
	post(cid, ids, b, true, 200)
	srv.Close()
	db.Close()
	open()
	check(b, 2)
	post(cid, ids, nil, true, 400)
	post(cid, ids, other, true, 409)
	post("missing", ids, b, true, 409)
	post(cid, []string{a, a}, a, true, 409)
	post(cid, []string{a, other}, a, true, 409)
	post(cid, ids, "", false, 200)
	check(b, 2)
	plain, err := db.ListSimilarClusters(8)
	if err != nil || len(plain) != 1 || plain[0].PreferredAssetID != "" {
		t.Fatalf("leaked review state into planner input: %v %v", plain, err)
	}
	for _, scope := range []string{"similar", "exact"} {
		plan, err := planner.BuildCleanupPlan(db, scope, 8, nil)
		if err != nil || plan.TrashableCount != 0 || len(plan.Groups) != 0 {
			t.Fatalf("%s cleanup changed: %+v %v", scope, plan, err)
		}
	}
	post(cid, ids, a, true, 200)
	check(a, 2)
	post(cid, ids, "", true, 200)
	check("", 2)
	post(cid, ids, b, true, 200)
	add("third.jpg", "5a2d49381e04bfdc", 200)
	check("", 3)
	post(cid, ids, b, true, 409)
	check("", 3)
}
