package ledger

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const defaultArchiveConfigID = "default"

func normalizeArchiveConfig(cfg domain.ArchiveConfig) domain.ArchiveConfig {
	if cfg.TargetKind == "" {
		cfg.TargetKind = domain.SourceLocal
	}
	cfg.TargetLocation = strings.TrimSpace(cfg.TargetLocation)
	if cfg.TargetKind == domain.SourceLocal || cfg.TargetKind == domain.ArchiveBoth || cfg.TargetKind == domain.SourceS3OSS {
		cfg.TargetLocation = normalizeTargetLocation(cfg.TargetLocation)
	}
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
	return db.readArchiveConfig(true)
}

// Mobile ingest only needs routing. Avoid counting the entire library on every file.
func (db *DB) readArchiveConfig(includeStats bool) (domain.ArchiveConfig, error) {
	cfg := domain.ArchiveConfig{
		Configured:        false,
		TargetKind:        domain.SourceLocal,
		ScreenshotMode:    "compress",
		ScreenshotQuality: 78,
		ScreenshotMaxEdge: 1920,
		BurstMode:         "best_only",
		KeepOneSource:     true,
	}

	var targetKind, cloudJSON string
	var keepOneInt int
	var lastAligned sql.NullString
	var updatedStr string
	err := db.sql.QueryRow(`
		SELECT target_kind, target_location, volume_name, cloud_json, cloud_location,
		       screenshot_mode, screenshot_quality, screenshot_max_edge, burst_mode,
		       keep_one_source, last_aligned_at, last_plan_id, updated_at
		FROM archive_configs WHERE id = ?
	`, defaultArchiveConfigID).Scan(
		&targetKind, &cfg.TargetLocation, &cfg.VolumeName, &cloudJSON, &cfg.CloudLocation,
		&cfg.ScreenshotMode, &cfg.ScreenshotQuality, &cfg.ScreenshotMaxEdge, &cfg.BurstMode,
		&keepOneInt, &lastAligned, &cfg.LastPlanID, &updatedStr,
	)
	if err == nil {
		cfg.TargetKind = domain.SourceKind(targetKind)
		cfg.KeepOneSource = keepOneInt != 0
		cfg = normalizeArchiveConfig(cfg)
		if cloudJSON != "" {
			if err := json.Unmarshal([]byte(cloudJSON), &cfg.Cloud); err != nil {
				return cfg, fmt.Errorf("load archive cloud: %w", err)
			}
		}
		cfg.Configured = cfg.TargetLocation != ""
		switch cfg.TargetKind {
		case domain.SourceS3OSS:
			cfg.Configured = cfg.CloudLocation != "" && cfg.Cloud != nil
		case domain.ArchiveBoth:
			cfg.Configured = cfg.Configured && cfg.CloudLocation != "" && cfg.Cloud != nil
		}
		if !includeStats {
			return cfg, nil
		}
		if err := db.archiveCounts(&cfg); err != nil {
			return cfg, err
		}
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
	} else if !includeStats {
		return cfg, nil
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

	cloud, err := json.Marshal(cfg.Cloud)
	if err != nil {
		return domain.ArchiveConfig{}, err
	}
	if cfg.Cloud == nil {
		cfg.CloudLocation = ""
	}
	_, err = db.sql.Exec(`
		INSERT INTO archive_configs(
			id, target_kind, target_location, volume_name, cloud_json, cloud_location,
			screenshot_mode, screenshot_quality, screenshot_max_edge, burst_mode,
			keep_one_source, last_plan_id, updated_at
		 ) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)
		ON CONFLICT(id) DO UPDATE SET
			target_kind = excluded.target_kind,
			target_location = excluded.target_location,
			volume_name = excluded.volume_name,
			cloud_json = excluded.cloud_json,
			cloud_location = excluded.cloud_location,
			last_aligned_at = CASE WHEN target_kind = excluded.target_kind AND (target_kind = 's3-oss' OR target_location = excluded.target_location)
				AND (target_kind = 'local' OR cloud_location = excluded.cloud_location) THEN last_aligned_at END,
			last_plan_id = CASE WHEN target_kind = excluded.target_kind AND (target_kind = 's3-oss' OR target_location = excluded.target_location)
				AND (target_kind = 'local' OR cloud_location = excluded.cloud_location) THEN last_plan_id ELSE '' END,
			screenshot_mode = excluded.screenshot_mode,
			screenshot_quality = excluded.screenshot_quality,
			screenshot_max_edge = excluded.screenshot_max_edge,
			burst_mode = excluded.burst_mode,
			keep_one_source = excluded.keep_one_source,
			updated_at = excluded.updated_at
	`, defaultArchiveConfigID, string(cfg.TargetKind), cfg.TargetLocation, cfg.VolumeName, string(cloud), cfg.CloudLocation,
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
		WHERE id = ? AND target_kind = 'local'
	`, now, planID, now, defaultArchiveConfigID)
	return err
}

// Preserve the historical "any archive" view for a ledger without a configured
// destination. A dual backup is complete only for the intersection of the two
// selected targets. Feed the same predicate to filters, badges and totals.
func (db *DB) migrateArchiveTargets() error {
	for _, col := range []string{"cloud_json", "cloud_location"} {
		if err := db.ensureColumn("archive_configs", col, "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	_, err := db.sql.Exec(`
		CREATE VIEW IF NOT EXISTS completed_archive_records AS
		SELECT ar.rowid AS rowid, ar.* FROM archived_records ar
		LEFT JOIN archive_configs cfg ON cfg.id='default'
		WHERE cfg.id IS NULL OR (cfg.target_kind='local' AND cfg.target_location='')
		   OR (cfg.target_kind='local' AND ar.target_kind='local' AND ar.target_location=cfg.target_location)
		   OR (cfg.target_kind='s3-oss' AND ar.target_kind='s3-oss' AND ar.target_location=cfg.cloud_location)
		   OR (cfg.target_kind='both' AND ar.target_kind='local' AND ar.target_location=cfg.target_location
			   AND EXISTS (SELECT 1 FROM archived_records cloud
				   WHERE cloud.asset_id=ar.asset_id AND cloud.target_kind='s3-oss' AND cloud.target_location=cfg.cloud_location))
		   OR (cfg.target_kind='google-photos' AND ar.target_location=cfg.target_location)
	`)
	return err
}

func (db *DB) archiveCounts(cfg *domain.ArchiveConfig) error {
	return db.sql.QueryRow(`
		SELECT
			(SELECT COUNT(*) FROM archived_records WHERE target_location=?1 AND target_kind='local'),
			(SELECT COUNT(*) FROM archived_records WHERE target_location=?2 AND target_kind='s3-oss'),
			(SELECT COUNT(*) FROM archived_records a JOIN archived_records b ON a.asset_id=b.asset_id
			 WHERE a.target_location=?1 AND a.target_kind='local' AND b.target_location=?2 AND b.target_kind='s3-oss')
	`, cfg.TargetLocation, cfg.CloudLocation).Scan(&cfg.LocalArchivedCount, &cfg.CloudArchivedCount, &cfg.BothArchivedCount)
}

// MarkTargetsAligned leaves a newly edited configuration untouched if its
// destinations changed while the confirmed batch was in flight.
func (db *DB) MarkTargetsAligned(cfg domain.ArchiveConfig, batchID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.sql.Exec(`UPDATE archive_configs SET last_aligned_at=?, last_plan_id=?, updated_at=?
		WHERE id=? AND target_kind=? AND target_location=? AND cloud_location=?
		  AND screenshot_mode=? AND screenshot_quality=? AND screenshot_max_edge=? AND burst_mode=?`,
		now, batchID, now, defaultArchiveConfigID, string(cfg.TargetKind), cfg.TargetLocation, cfg.CloudLocation,
		cfg.ScreenshotMode, cfg.ScreenshotQuality, cfg.ScreenshotMaxEdge, cfg.BurstMode)
	return err
}

// IsCurrentLocalArchive checks the destination again on confirmed cleanup.
// Older ledgers with explicit local plans may have no saved configuration.
func (db *DB) IsCurrentLocalArchive(target string) (bool, error) {
	var ok bool
	err := db.sql.QueryRow("SELECT NOT EXISTS (SELECT 1 FROM archive_configs WHERE id=? AND (target_kind!='local' OR target_location NOT IN ('',?)))",
		defaultArchiveConfigID, normalizeTargetLocation(target)).Scan(&ok)
	return ok, err
}
