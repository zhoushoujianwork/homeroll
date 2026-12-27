package ai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/ai"
	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestBYOKAdvisorOpenAICompatible(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dirA := filepath.Join(tmp, "a")
	dirB := filepath.Join(tmp, "b")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)
	_ = os.WriteFile(filepath.Join(dirA, "IMG_20260601.jpg"), []byte("photo-content"), 0o644)
	_ = os.WriteFile(filepath.Join(dirB, "IMG_20260601_copy.jpg"), []byte("photo-content"), 0o644)
	_, _ = connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, dirA)
	_, _ = connector.ScanLocalDirectory(db, "YiKe", domain.SourceYiKeImport, dirB)

	dups, _ := db.ListDuplicateClusters()
	if len(dups) != 1 {
		t.Fatalf("expected 1 dup cluster, got %d", len(dups))
	}

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		advicePayload, _ := json.Marshal(map[string]any{
			"summary": "建议保留主原件，安全移入 1 份重复副本至废纸篓。",
			"advices": []map[string]any{
				{
					"cluster_id":                  dups[0].AssetID,
					"recommended_keep_replica_id": dups[0].CanonicalID,
					"confidence":                  "high",
					"reason":                      "主库原图优先级高于导出副本",
					"suggest_trash_redundant":     true,
				},
			},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": string(advicePayload)}},
			},
		})
	}))
	defer mockSrv.Close()

	cfg := ai.BYOKConfig{
		BaseURL: mockSrv.URL + "/v1",
		APIKey:  "test-key",
		Model:   "gpt-4.1-mini",
	}
	res, err := ai.AdviseCleanup(context.Background(), db, cfg, "all", 8)
	if err != nil {
		t.Fatalf("AdviseCleanup: %v", err)
	}
	if len(res.Advices) != 1 || !res.Advices[0].SuggestTrashRedundant || res.Advices[0].RecommendedKeepReplica != dups[0].CanonicalID {
		t.Fatalf("unexpected BYOK advice result: %+v", res)
	}
}
