package ai

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

func TestCleanupReviewRoutesGroupsAndChecksSelection(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, err := db.UpsertSource("test", domain.SourceLocal, dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string, width int, phash string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		data := sceneJPEG(t, width)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		hash, err := media.HashFileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		_, rid, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: path, OriginalName: name, SizeBytes: int64(len(data)), SHA256: hash, PerceptualHash: phash, MediaType: domain.MediaPhoto})
		if err != nil {
			t.Fatal(err)
		}
		return rid
	}
	exact := create("sensitive-first.jpg", 65, "")
	copyID := create("sensitive-copy.jpg", 65, "")
	frame := create("sensitive-frame.jpg", 80, "5a2d49381e04bfde")
	other := create("sensitive-other.jpg", 81, "5a2d49381e04bfdf")
	// Exact-only review needs neither an endpoint nor a model.
	local, err := AdviseCleanup(t.Context(), db, BYOKConfig{}, "exact", 8)
	if err != nil || len(local.Advices) != 1 || !strings.Contains(local.Advices[0].Reason, "SHA-256") {
		t.Fatalf("unexpected exact result %+v err %v", local, err)
	}
	similar, err := db.ListSimilarClusters(8)
	if err != nil || len(similar) != 1 {
		t.Fatal("missing similar fixture")
	}
	group := similar[0].ClusterID
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Header.Get("Authorization") != "Bearer secret" || bytes.Count(body, []byte("data:image/jpeg;base64,")) != 2 {
			t.Error("expected two thumbnail comparisons")
		}
		for _, secret := range []string{dir, "sensitive-", exact, copyID, local.Advices[0].ClusterID} {
			if bytes.Contains(body, []byte(secret)) {
				t.Error("unnecessary metadata leaked")
			}
		}
		answer, _ := json.Marshal(CleanupAdviceResponse{Summary: "fabricated summary", Advices: []ClusterAdvice{
			{ClusterID: group, RecommendedKeepReplica: exact},
			{ClusterID: "bogus", RecommendedKeepReplica: frame},
			{ClusterID: group, RecommendedKeepReplica: frame, Reason: "有效建议", SuggestTrashRedundant: true},
			{ClusterID: group, RecommendedKeepReplica: other, Reason: "重复建议"},
		}})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(answer)}}}})
	}))
	defer srv.Close()
	cfg := BYOKConfig{BaseURL: srv.URL + "/v1", APIKey: "secret", Model: "test", SendThumbnails: true}
	all, err := AdviseCleanup(t.Context(), db, cfg, "all", 8)
	if err != nil || len(all.Advices) != 2 || all.Advices[0] != local.Advices[0] || all.Advices[1].RecommendedKeepReplica != frame || all.Advices[1].SuggestTrashRedundant || strings.Contains(all.Summary, "fabricated") {
		t.Fatalf("unexpected mixed response %+v err %v", all, err)
	}
	// Missing one image must not pass the remaining image as a full comparison.
	if err := os.Rename(filepath.Join(dir, "sensitive-frame.jpg"), filepath.Join(dir, "offline.jpg")); err != nil {
		t.Fatal(err)
	}
	incomplete, err := AdviseCleanup(t.Context(), db, cfg, "similar", 8)
	if err != nil || len(incomplete.Advices) != 0 || !strings.Contains(incomplete.Summary, "待复核") {
		t.Fatalf("unexpected partial comparison %+v err %v", incomplete, err)
	}
}
