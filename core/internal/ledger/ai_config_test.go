package ledger_test

import (
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestAIConfigPersistenceAndMasking(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "ledger.db")

	db, err := ledger.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Default values when nothing is saved yet
	def, err := db.GetAIConfig()
	if err != nil {
		t.Fatalf("GetAIConfig default: %v", err)
	}
	if def.Configured || def.ProviderID != "ollama" || def.BaseURL != "http://127.0.0.1:11434/v1" || def.Model != "qwen2.5vl:7b" || !def.SendThumbnails || def.HasAPIKey {
		t.Fatalf("unexpected default AI config: %+v", def)
	}

	// 2. Save a cloud provider config with API key
	saved, err := db.SaveAIConfig(domain.SavedAIConfig{
		ProviderID:     "qwen",
		BaseURL:        "https://dashscope.aliyuncs.com/compatible-mode/v1",
		APIKey:         "sk-abcdef12345689xy",
		Model:          "qwen-vl-max-latest",
		SendThumbnails: true,
	})
	if err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}
	if !saved.Configured || !saved.HasAPIKey || saved.APIKey != "sk-abcdef12345689xy" {
		t.Fatalf("unexpected saved AI config: %+v", saved)
	}
	if saved.APIKeyMasked != "sk-ab...89xy" {
		t.Fatalf("expected masked key sk-ab...89xy, got %q", saved.APIKeyMasked)
	}

	// 3. Mark verified and confirm verified_at + last_test_reply persist across reopen
	if err := db.MarkAIConfigVerified("OK · qwen-vl-max-latest ready"); err != nil {
		t.Fatalf("MarkAIConfigVerified: %v", err)
	}
	_ = db.Close()

	db2, err := ledger.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen ledger: %v", err)
	}
	defer db2.Close()

	reloaded, err := db2.GetAIConfig()
	if err != nil {
		t.Fatalf("GetAIConfig after reopen: %v", err)
	}
	if !reloaded.Configured || reloaded.ProviderID != "qwen" || reloaded.Model != "qwen-vl-max-latest" || reloaded.APIKey != "sk-abcdef12345689xy" || reloaded.APIKeyMasked != "sk-ab...89xy" {
		t.Fatalf("AI config did not persist across restart: %+v", reloaded)
	}
	if reloaded.VerifiedAt == nil || reloaded.LastTestReply != "OK · qwen-vl-max-latest ready" {
		t.Fatalf("expected verified_at and last_test_reply to persist, got: %+v", reloaded)
	}

	// 4. Masking edge cases
	if got := ledger.MaskAPIKey(""); got != "" {
		t.Fatalf("expected empty mask, got %q", got)
	}
	if got := ledger.MaskAPIKey("1234"); got != "****" {
		t.Fatalf("expected **** for short key, got %q", got)
	}
	if got := ledger.MaskAPIKey("sk-123456"); got != "sk...56" {
		t.Fatalf("expected sk...56 for medium key, got %q", got)
	}
}
