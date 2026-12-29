package ai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ai"
	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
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

func TestBYOKAdvisorBurstScopePrompt(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	src, err := db.UpsertSource("Camera", domain.SourceLocal, tmp, 90)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	p1 := filepath.Join(tmp, "IMG_BURST_001.jpg")
	p2 := filepath.Join(tmp, "IMG_BURST_002.jpg")
	_ = os.WriteFile(p1, []byte("burst-frame-1"), 0o644)
	_ = os.WriteFile(p2, []byte("burst-frame-2-sharper"), 0o644)

	_, rep1, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:       src.ID,
		URI:            p1,
		OriginalName:   "IMG_BURST_001.jpg",
		SizeBytes:      1024,
		SHA256:         "sha_burst_1",
		PerceptualHash: "0000000000000000",
		Width:          4000,
		Height:         3000,
		MediaType:      domain.MediaPhoto,
		CaptureTime:    t0,
		DateSource:     domain.DateSourceEXIF,
		DateReliable:   true,
		BurstID:        "burst-group-1",
		Category:       domain.CategoryFamily,
		QualityScore:   80,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, rep2, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:       src.ID,
		URI:            p2,
		OriginalName:   "IMG_BURST_002.jpg",
		SizeBytes:      2048,
		SHA256:         "sha_burst_2",
		PerceptualHash: "0000000000000001",
		Width:          4000,
		Height:         3000,
		MediaType:      domain.MediaPhoto,
		CaptureTime:    t0.Add(1 * time.Second),
		DateSource:     domain.DateSourceEXIF,
		DateReliable:   true,
		BurstID:        "burst-group-1",
		Category:       domain.CategoryFamily,
		QualityScore:   95,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = rep1

	stacks, err := db.ListBurstStacks(8, 14)
	if err != nil || len(stacks) != 1 {
		t.Fatalf("expected 1 burst stack, got len=%d err=%v", len(stacks), err)
	}

	var capturedSysPrompt string
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if m.Role == "system" {
				if s, ok := m.Content.(string); ok {
					capturedSysPrompt = s
				}
			}
		}
		advicePayload, _ := json.Marshal(map[string]any{
			"summary": "已挑选第 2 张清晰度最高的连拍帧作为最佳封面。",
			"advices": []map[string]any{
				{
					"cluster_id":                  stacks[0].StackID,
					"recommended_keep_replica_id": rep2,
					"confidence":                  "high",
					"reason":                      "构图更稳且人物更清晰",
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

	res, err := ai.AdviseCleanup(context.Background(), db, ai.BYOKConfig{
		BaseURL: mockSrv.URL + "/v1",
		APIKey:  "k",
		Model:   "qwen-vl-max-latest",
	}, "bursts", 14)
	if err != nil {
		t.Fatalf("AdviseCleanup(bursts): %v", err)
	}
	if !strings.Contains(capturedSysPrompt, "连拍精选参谋") || !strings.Contains(capturedSysPrompt, "最佳封面") {
		t.Fatalf("expected burst-tuned system prompt, got: %q", capturedSysPrompt)
	}
	if len(res.Advices) != 1 || res.Advices[0].RecommendedKeepReplica != rep2 {
		t.Fatalf("unexpected burst advice response: %+v", res)
	}
}
