package ledger

import (
	"database/sql"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

const defaultArchiveConfigID = "default"

func normalizeArchiveConfig(cfg domain.ArchiveConfig) domain.ArchiveConfig {
	if cfg.TargetKind == "" {
		cfg.TargetKind = domain.SourceLocal
	}
	cfg.TargetLocation = strings.TrimSpace(cfg.TargetLocation)
	cfg.VolumeName = strings.TrimSpace(cfg.VolumeName)

	switch cfg.ScreenshotMode {
	case "compress", "original", "skip":
	default:
		cfg.ScreenshotMode = "compress"
	}

	if cfg.ScreenshotQuality <= 0 {
		cfg.ScreenshotQuality = 78
	} else if cfg.ScreenshotQuality < 55 {
		cfg.ScreenshotQuality = 55
	} else if cfg.ScreenshotQuality > 95 {
		cfg.ScreenshotQuality = 95
	}

	if cfg.ScreenshotMaxEdge < 0 {
		cfg.ScreenshotMaxEdge = 1920
	}

	switch cfg.BurstMode {
	case "best_only", "all":
	default:
		cfg.BurstMode = "best_only"
	}

	return cfg
}

// GetArchiveConfig returns the persisted archive alignment config (or defaults) enriched with live screenshot stats.
func (db *DB) GetArchiveConfig() (domain.ArchiveConfig, error) {
	cfg := domain.ArchiveConfig{
		Configured:        false,
		TargetKind:        domain.SourceLocal,
		ScreenshotMode:    "compress",
		ScreenshotQuality: 78,
		ScreenshotMaxEdge: 1920,
		BurstMode:         "best_only",
		KeepOneSource:     true,
	}

	var targetKind string
	var keepOneInt int
	var lastAligned sql.NullString
	var updatedStr string
	err := db.sql.QueryRow(`
		SELECT target_kind, target_location, volume_name,
		       screenshot_mode, screenshot_quality, screenshot_max_edge, burst_mode,
		       keep_one_source, last_aligned_at, last_plan_id, updated_at
		FROM archive_configs WHERE id = ?
	`, defaultArchiveConfigID).Scan(
		&targetKind, &cfg.TargetLocation, &cfg.VolumeName,
		&cfg.ScreenshotMode, &cfg.ScreenshotQuality, &cfg.ScreenshotMaxEdge, &cfg.BurstMode,
		&keepOneInt, &lastAligned, &cfg.LastPlanID, &updatedStr,
	)
	if err == nil {
		cfg.TargetKind = domain.SourceKind(targetKind)
		cfg.KeepOneSource = keepOneInt != 0
		cfg = normalizeArchiveConfig(cfg)
		cfg.Configured = cfg.TargetLocation != ""
		if lastAligned.Valid && lastAligned.String != "" {
			if t, pErr := time.Parse(time.RFC3339, lastAligned.String); pErr == nil {
				cfg.LastAlignedAt = &t
			}
		}
		if updatedStr != "" {
			if t, pErr := time.Parse(time.RFC3339, updatedStr); pErr == nil {
				cfg.UpdatedAt = t
			}
		}
	} else if err != sql.ErrNoRows {
		return cfg, err
	}

	// Enrich with live screenshot statistics from the active ledger.
	_ = db.sql.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(r.size_bytes), 0)
		FROM assets a
		JOIN replicas r ON r.id = a.canonical_replica_id AND r.status = 'active'
		WHERE a.category = 'screenshot'
	`).Scan(&cfg.ScreenshotCount, &cfg.ScreenshotBytes)

	if cfg.ScreenshotMode == "compress" && cfg.ScreenshotBytes > 0 {
		cfg.EstimatedScreenshotSavings = int64(float64(cfg.ScreenshotBytes) * 0.72)
	} else {
		cfg.EstimatedScreenshotSavings = 0
	}

	return cfg, nil
}

// SaveArchiveConfig validates, clamps, and persists the archive alignment configuration.
func (db *DB) SaveArchiveConfig(cfg domain.ArchiveConfig) (domain.ArchiveConfig, error) {
	cfg = normalizeArchiveConfig(cfg)
	now := time.Now().UTC().Format(time.RFC3339)
	keepOneInt := 0
	if cfg.KeepOneSource {
		keepOneInt = 1
	}

	_, err := db.sql.Exec(`
		INSERT INTO archive_configs(
			id, target_kind, target_location, volume_name,
			screenshot_mode, screenshot_quality, screenshot_max_edge, burst_mode,
			keep_one_source, last_plan_id, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)
		ON CONFLICT(id) DO UPDATE SET
			target_kind = excluded.target_kind,
			target_location = excluded.target_location,
			volume_name = excluded.volume_name,
			screenshot_mode = excluded.screenshot_mode,
			screenshot_quality = excluded.screenshot_quality,
			screenshot_max_edge = excluded.screenshot_max_edge,
			burst_mode = excluded.burst_mode,
			keep_one_source = excluded.keep_one_source,
			updated_at = excluded.updated_at
	`, defaultArchiveConfigID, string(cfg.TargetKind), cfg.TargetLocation, cfg.VolumeName,
		cfg.ScreenshotMode, cfg.ScreenshotQuality, cfg.ScreenshotMaxEdge, cfg.BurstMode, keepOneInt, now)
	if err != nil {
		return domain.ArchiveConfig{}, err
	}
	return db.GetArchiveConfig()
}

// MarkArchiveAligned records the last successful alignment timestamp and plan ID if a config row exists.
func (db *DB) MarkArchiveAligned(planID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.sql.Exec(`
		UPDATE archive_configs
		SET last_aligned_at = ?, last_plan_id = ?, updated_at = ?
		WHERE id = ?
	`, now, planID, now, defaultArchiveConfigID)
	return err
}
