package ledger

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

type coverageScope struct {
	sourceID, deviceID, inboxDir string
	excludeRegistered, advice    bool
}

// Use the same snapshot and classification for the dashboard, mobile counts,
// and repair candidates. EXISTS avoids multiplying an input by duplicate
// records. When no target of a kind is selected, show historical records.
func (db *DB) visitCoverage(ctx context.Context, cfg domain.ArchiveConfig, scope coverageScope, visit func(domain.Asset, bool, bool, bool)) error {
	sourceID, deviceID, inboxDir := scope.sourceID, scope.deviceID, scope.inboxDir
	// Only the desktop selector needs to distinguish identically named phones.
	// Keep the original name for repair plans and authenticated device queries.
	name := "s.name"
	if sourceID == "" && deviceID == "" && !scope.advice {
		name = `CASE WHEN s.kind='local' AND json_valid(s.config_json)
			THEN COALESCE(upper(substr(nullif(json_extract(s.config_json,'$.mobile_device_id'),''),-8)) || ' · ', '') || s.name
			ELSE s.name END`
	}
	fields := "a.primary_sha256"
	if scope.advice {
		fields = `CASE WHEN a.primary_sha256=r.sha256 THEN a.primary_sha256 ELSE '' END, a.media_type,
   CASE WHEN s.kind='local' AND json_valid(s.config_json)
   THEN trim(coalesce(json_extract(s.config_json,'$.mobile_device_id'),''))<>'' ELSE 0 END`
	}
	query := `
		SELECT r.source_id,` + name + `,r.id,r.uri,r.original_name,r.size_bytes,
		a.id,a.family_id,a.category,` + fields + `,COALESCE(a.capture_time,''),
		EXISTS(SELECT 1 FROM archived_records l WHERE l.asset_id=a.id AND l.target_kind='local' AND (?1='' OR l.target_location=?1)),
		EXISTS(SELECT 1 FROM archived_records c WHERE c.asset_id=a.id AND c.target_kind='s3-oss' AND (?2='' OR c.target_location=?2))
		FROM replicas r JOIN sources s ON s.id=r.source_id JOIN assets a ON a.id=r.asset_id
		WHERE r.status='active' AND r.uri<>'' AND instr(r.uri,'://')=0
		AND s.kind IN ('local','yike-import','google-photos')`
	args := []any{cfg.TargetLocation, cfg.CloudLocation}
	if sourceID != "" {
		query += " AND r.source_id=? AND a.primary_sha256=r.sha256"
		if scope.excludeRegistered {
			// Match only the exact replica from this source. A registration
			// affects this opt-in filter, never the local coverage bit.
			query += ` AND NOT EXISTS (SELECT 1 FROM existing_backup_evidence e
				WHERE e.source_id=r.source_id AND e.asset_id=r.asset_id
				AND e.source_path=r.uri AND e.size_bytes=r.size_bytes AND e.sha256=r.sha256)`
		}
		query += " ORDER BY a.id,r.id"
		args = append(args, sourceID)
	}
	if deviceID != "" {
		query += " AND s.kind='local' AND json_extract(s.config_json,'$.mobile_device_id')=?"
		args = append(args, deviceID)
	}
	if scope.advice {
		query += " ORDER BY a.id,r.source_id,r.id"
	}
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a domain.Asset
		var local, cloud, mobile bool
		var capture string
		dest := []any{&a.SourceID, &a.SourceName, &a.CanonicalReplicaID, &a.CanonicalURI, &a.OriginalName, &a.SizeBytes, &a.ID, &a.FamilyID, &a.Category, &a.PrimarySHA256}
		if scope.advice {
			dest = append(dest, &a.MediaType, &mobile)
		}
		if err := rows.Scan(append(dest, &capture, &local, &cloud)...); err != nil {
			return err
		}
		if !filepath.IsAbs(a.CanonicalURI) {
			continue
		}
		if deviceID != "" && !isLocalPathInsideDir(a.CanonicalURI, inboxDir) {
			continue
		}
		if cfg.TargetLocation != "" {
			rel, err := filepath.Rel(cfg.TargetLocation, a.CanonicalURI)
			if err == nil && filepath.IsLocal(rel) {
				continue
			}
		}
		if sourceID != "" || scope.advice {
			if t, e := time.Parse(time.RFC3339, capture); e == nil {
				a.CaptureTime = &t
			}
		}
		visit(a, local, cloud, mobile)
	}
	return rows.Err()
}

func addCoverage(c *domain.ArchiveCoverage, n int64, local, cloud bool) {
	t := &c.Missing
	switch {
	case local && cloud:
		t = &c.Both
	case local:
		t = &c.LocalOnly
	case cloud:
		t = &c.CloudOnly
	}
	t.Count++
	t.Bytes += n
}

func (db *DB) SourceArchiveCoverage(ctx context.Context) ([]domain.SourceCoverage, error) {
	cfg, err := db.readArchiveConfig(false)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	out := []domain.SourceCoverage{}
	err = db.visitCoverage(ctx, cfg, coverageScope{}, func(a domain.Asset, local, cloud, _ bool) {
		i, ok := idx[a.SourceID]
		if !ok {
			i = len(out)
			idx[a.SourceID] = i
			out = append(out, domain.SourceCoverage{SourceID: a.SourceID, Name: a.SourceName})
		}
		addCoverage(&out[i].Coverage, a.SizeBytes, local, cloud)
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].SourceID < out[j].SourceID
		}
		return out[i].Name < out[j].Name
	})
	return out, err
}

func (db *DB) DeviceArchiveCoverage(cfg domain.ArchiveConfig, deviceID, inboxDir string) (*domain.ArchiveCoverage, error) {
	if strings.TrimSpace(deviceID) == "" || strings.TrimSpace(inboxDir) == "" {
		return nil, errors.New("missing device scope")
	}
	var out domain.ArchiveCoverage
	err := db.visitCoverage(context.Background(), cfg, coverageScope{deviceID: deviceID, inboxDir: inboxDir}, func(a domain.Asset, local, cloud, _ bool) {
		addCoverage(&out, a.SizeBytes, local, cloud)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Never substitute a global master outside the selected source.
func (db *DB) LocalRepairCandidates(ctx context.Context, cfg domain.ArchiveConfig, sourceID, group string) ([]domain.Asset, error) {
	if strings.TrimSpace(sourceID) == "" || !domain.ValidRepairGroup(group) || domain.IsAdviceGroup(group) {
		return nil, errors.New("invalid repair scope")
	}
	var out []domain.Asset
	unregistered := group == "unregistered"
	err := db.visitCoverage(ctx, cfg, coverageScope{sourceID: sourceID, excludeRegistered: unregistered}, func(a domain.Asset, local, cloud, _ bool) {
		if !local && (unregistered || cloud == (group == "cloud_only")) {
			out = append(out, a)
		}
	})
	return out, err
}

// AdviceInput is a potential original, not authority to copy it.
type AdviceInput struct {
	domain.Asset
	Mobile, CloudOnly bool
}

// Read the full set before any filesystem access so a slow disk cannot hold
// the catalog connection. A nil config uses the saved targets without stats.
func (db *DB) AdviceInputs(ctx context.Context, cfg *domain.ArchiveConfig) ([]AdviceInput, error) {
	if cfg == nil {
		saved, err := db.readArchiveConfig(false)
		if err != nil {
			return nil, err
		}
		cfg = &saved
	}
	var in []AdviceInput
	err := db.visitCoverage(ctx, *cfg, coverageScope{advice: true}, func(a domain.Asset, local, cloud, mobile bool) {
		if !local {
			in = append(in, AdviceInput{a, mobile || strings.HasPrefix(a.SourceName, "手机直传 · "), cloud})
		}
	})
	return in, err
}
