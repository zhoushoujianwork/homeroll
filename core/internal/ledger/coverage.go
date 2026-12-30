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

// Use the same snapshot and classification for the dashboard, mobile counts,
// and repair candidates. EXISTS avoids multiplying an input by duplicate
// records. When no target of a kind is selected, show historical records.
func (db *DB) visitCoverage(ctx context.Context, cfg domain.ArchiveConfig, sourceID, deviceID, inboxDir string, visit func(domain.Asset, bool, bool)) error {
	// Only the desktop selector needs to distinguish identically named phones.
	// Keep the original name for repair plans and authenticated device queries.
	name := "s.name"
	if sourceID == "" && deviceID == "" {
		name = `CASE WHEN s.kind='local' AND json_valid(s.config_json)
			THEN COALESCE(upper(substr(nullif(json_extract(s.config_json,'$.mobile_device_id'),''),-8)) || ' · ', '') || s.name
			ELSE s.name END`
	}
	query := `
		SELECT r.source_id,` + name + `,r.id,r.uri,r.original_name,r.size_bytes,
		a.id,a.family_id,a.category,a.primary_sha256,COALESCE(a.capture_time,''),
		EXISTS(SELECT 1 FROM archived_records l WHERE l.asset_id=a.id AND l.target_kind='local' AND (?1='' OR l.target_location=?1)),
		EXISTS(SELECT 1 FROM archived_records c WHERE c.asset_id=a.id AND c.target_kind='s3-oss' AND (?2='' OR c.target_location=?2))
		FROM replicas r JOIN sources s ON s.id=r.source_id JOIN assets a ON a.id=r.asset_id
		WHERE r.status='active' AND r.uri<>'' AND instr(r.uri,'://')=0
		AND s.kind IN ('local','yike-import','google-photos')`
	args := []any{cfg.TargetLocation, cfg.CloudLocation}
	if sourceID != "" {
		query += " AND r.source_id=? AND a.primary_sha256=r.sha256 ORDER BY a.id,r.id"
		args = append(args, sourceID)
	}
	if deviceID != "" {
		query += " AND s.kind='local' AND json_extract(s.config_json,'$.mobile_device_id')=?"
		args = append(args, deviceID)
	}
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a domain.Asset
		var local, cloud bool
		var capture string
		if err := rows.Scan(&a.SourceID, &a.SourceName, &a.CanonicalReplicaID, &a.CanonicalURI, &a.OriginalName, &a.SizeBytes, &a.ID, &a.FamilyID, &a.Category, &a.PrimarySHA256, &capture, &local, &cloud); err != nil {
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
		if sourceID != "" {
			if t, e := time.Parse(time.RFC3339, capture); e == nil {
				a.CaptureTime = &t
			}
		}
		visit(a, local, cloud)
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
	err = db.visitCoverage(ctx, cfg, "", "", "", func(a domain.Asset, local, cloud bool) {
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
	err := db.visitCoverage(context.Background(), cfg, "", deviceID, inboxDir, func(a domain.Asset, local, cloud bool) {
		addCoverage(&out, a.SizeBytes, local, cloud)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Never substitute a global master outside the selected source.
func (db *DB) LocalRepairCandidates(ctx context.Context, cfg domain.ArchiveConfig, sourceID, group string) ([]domain.Asset, error) {
	if strings.TrimSpace(sourceID) == "" || (group != "missing" && group != "cloud_only") {
		return nil, errors.New("invalid repair scope")
	}
	var out []domain.Asset
	err := db.visitCoverage(ctx, cfg, sourceID, "", "", func(a domain.Asset, local, cloud bool) {
		if !local && cloud == (group == "cloud_only") {
			out = append(out, a)
		}
	})
	return out, err
}
