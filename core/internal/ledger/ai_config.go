package ledger

import (
	"database/sql"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

const defaultAIConfigID = "default"

// MaskAPIKey returns a redacted representation of an API key suitable for display/logs.
func MaskAPIKey(raw string) string {
	k := strings.TrimSpace(raw)
	if k == "" {
		return ""
	}
	runes := []rune(k)
	if len(runes) <= 4 {
		return "****"
	}
	if len(runes) <= 10 {
		return string(runes[:2]) + "..." + string(runes[len(runes)-2:])
	}
	return string(runes[:5]) + "..." + string(runes[len(runes)-4:])
}

func normalizeAIConfig(cfg domain.SavedAIConfig) domain.SavedAIConfig {
	cfg.ProviderID = strings.TrimSpace(cfg.ProviderID)
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.Model = strings.TrimSpace(cfg.Model)

	if cfg.ProviderID == "" {
		if cfg.BaseURL == "" || strings.Contains(cfg.BaseURL, ":11434") {
			cfg.ProviderID = "ollama"
		} else {
			cfg.ProviderID = "custom"
		}
	}
	if cfg.BaseURL == "" && cfg.ProviderID == "ollama" {
		cfg.BaseURL = "http://127.0.0.1:11434/v1"
	}
	return cfg
}

// GetAIConfig returns the persisted BYOK AI provider configuration (or defaults if none saved yet).
func (db *DB) GetAIConfig() (domain.SavedAIConfig, error) {
	cfg := domain.SavedAIConfig{
		Configured:     false,
		ProviderID:     "ollama",
		BaseURL:        "http://127.0.0.1:11434/v1",
		APIKey:         "",
		HasAPIKey:      false,
		Model:          "qwen2.5vl:7b",
		SendThumbnails: true,
	}

	var sendThumbs int
	var verifiedAt sql.NullString
	var updatedStr string
	err := db.sql.QueryRow(`
		SELECT provider_id, base_url, api_key, model, send_thumbnails,
		       verified_at, last_test_reply, updated_at
		FROM ai_configs WHERE id = ?
	`, defaultAIConfigID).Scan(
		&cfg.ProviderID, &cfg.BaseURL, &cfg.APIKey, &cfg.Model, &sendThumbs,
		&verifiedAt, &cfg.LastTestReply, &updatedStr,
	)
	if err == sql.ErrNoRows {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}

	cfg.SendThumbnails = sendThumbs == 1
	cfg.HasAPIKey = strings.TrimSpace(cfg.APIKey) != ""
	cfg.APIKeyMasked = MaskAPIKey(cfg.APIKey)
	cfg.Configured = strings.TrimSpace(cfg.BaseURL) != "" && strings.TrimSpace(cfg.Model) != ""
	if verifiedAt.Valid && verifiedAt.String != "" {
		if t, pErr := time.Parse(time.RFC3339, verifiedAt.String); pErr == nil {
			cfg.VerifiedAt = &t
		}
	}
	if updatedStr != "" {
		if t, pErr := time.Parse(time.RFC3339, updatedStr); pErr == nil {
			cfg.UpdatedAt = t
		}
	}
	return cfg, nil
}

// SaveAIConfig persists the BYOK AI provider configuration in SQLite.
func (db *DB) SaveAIConfig(cfg domain.SavedAIConfig) (domain.SavedAIConfig, error) {
	cfg = normalizeAIConfig(cfg)
	now := time.Now().UTC().Format(time.RFC3339)
	sendThumbs := 0
	if cfg.SendThumbnails {
		sendThumbs = 1
	}

	_, err := db.sql.Exec(`
		INSERT INTO ai_configs(
			id, provider_id, base_url, api_key, model, send_thumbnails,
			last_test_reply, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, '', ?)
		ON CONFLICT(id) DO UPDATE SET
			provider_id = excluded.provider_id,
			base_url = excluded.base_url,
			api_key = excluded.api_key,
			model = excluded.model,
			send_thumbnails = excluded.send_thumbnails,
			updated_at = excluded.updated_at
	`, defaultAIConfigID, cfg.ProviderID, cfg.BaseURL, cfg.APIKey, cfg.Model, sendThumbs, now)
	if err != nil {
		return domain.SavedAIConfig{}, err
	}
	return db.GetAIConfig()
}

// MarkAIConfigVerified records the timestamp and reply of the latest successful BYOK connection test.
func (db *DB) MarkAIConfigVerified(reply string) error {
	cleanReply := strings.TrimSpace(reply)
	if r := []rune(cleanReply); len(r) > 500 {
		cleanReply = string(r[:500])
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.sql.Exec(`
		INSERT INTO ai_configs(
			id, provider_id, base_url, api_key, model, send_thumbnails,
			verified_at, last_test_reply, updated_at
		) VALUES(?, 'ollama', 'http://127.0.0.1:11434/v1', '', 'qwen2.5vl:7b', 1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			verified_at = excluded.verified_at,
			last_test_reply = excluded.last_test_reply,
			updated_at = excluded.updated_at
	`, defaultAIConfigID, now, cleanReply, now)
	return err
}
