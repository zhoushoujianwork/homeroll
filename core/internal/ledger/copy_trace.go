package ledger

import (
	"context"
	"database/sql"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

type CopyLocation struct {
	ReplicaID    string            `json:"replica_id"`
	SourceName   string            `json:"source_name"`
	SourceKind   domain.SourceKind `json:"source_kind,omitempty"`
	OriginDir    string            `json:"origin_dir,omitempty"`
	URI          string            `json:"uri"`
	OriginalName string            `json:"original_name"`
	SizeBytes    int64             `json:"size_bytes"`
	Status       string            `json:"status"`
}

type ArchiveLocation struct {
	URI        string `json:"uri"`
	Compressed bool   `json:"compressed"`
	Status     string `json:"status"`
	SizeBytes  int64  `json:"-"`
}

type CopyTrace struct {
	AssetID  string               `json:"asset_id"`
	SHA256   string               `json:"-"`
	Copies   []CopyLocation       `json:"copies"`
	Archives []ArchiveLocation    `json:"archives"`
	Origins  []domain.AssetOrigin `json:"origins,omitempty"`
}

// CopyLocations returns only locations for this exact asset, never neighbors
// from a similarity group. Release the SQLite connection before any disk I/O.
func (db *DB) CopyLocations(ctx context.Context, assetID string) (CopyTrace, error) {
	return db.copyLocations(ctx, assetID, false)
}

// LiveCopyCandidates reads only exact replica candidates, canonical first.
// The caller must still verify local bytes before offering playback.
func (db *DB) LiveCopyCandidates(ctx context.Context, assetID string) (CopyTrace, error) {
	return db.copyLocations(ctx, assetID, true)
}

func (db *DB) copyLocations(ctx context.Context, assetID string, liveOnly bool) (CopyTrace, error) {
	out := CopyTrace{AssetID: assetID, Copies: []CopyLocation{}, Archives: []ArchiveLocation{}}
	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var canonical string
	if err := tx.QueryRowContext(ctx, "SELECT primary_sha256, canonical_replica_id FROM assets WHERE id=?", assetID).Scan(&out.SHA256, &canonical); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT r.id, s.name, s.kind, s.location, s.config_json, COALESCE(r.origin_dir, ''), r.uri, r.original_name, r.size_bytes
		FROM replicas r JOIN sources s ON s.id=r.source_id
		WHERE r.asset_id=? AND r.status='active' AND r.sha256=?
		ORDER BY (r.id=?) DESC, r.quality_score DESC, r.size_bytes DESC, r.rowid`, assetID, out.SHA256, canonical)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var loc CopyLocation
		var skind, sloc, cfgJSON, originDir string
		if err := rows.Scan(&loc.ReplicaID, &loc.SourceName, &skind, &sloc, &cfgJSON, &originDir, &loc.URI, &loc.OriginalName, &loc.SizeBytes); err != nil {
			return out, err
		}
		loc.SourceKind = domain.SourceKind(skind)
		isMobile, _, _ := parseSourceMobileMeta(cfgJSON)
		if !isMobile && isLegacyMobileSource(loc.SourceName, sloc) {
			isMobile = true
		}
		normDir := NormalizeOriginDir(originDir)
		if normDir == "" && !isMobile {
			normDir = deriveFallbackOriginDir(loc.SourceKind, sloc, loc.URI, isMobile)
		}
		loc.OriginDir = normDir
		if !seen[loc.URI] {
			seen[loc.URI] = true
			out.Copies = append(out.Copies, loc)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	if liveOnly {
		return out, tx.Commit()
	}

	archives, err := tx.QueryContext(ctx, `
		SELECT dest_abs_path, compressed, written_bytes FROM archived_records
		WHERE asset_id=? ORDER BY archived_at DESC, rowid DESC`, assetID)
	if err != nil {
		return out, err
	}
	defer archives.Close()
	for archives.Next() {
		var loc ArchiveLocation
		if err := archives.Scan(&loc.URI, &loc.Compressed, &loc.SizeBytes); err != nil {
			return out, err
		}
		out.Archives = append(out.Archives, loc)
	}
	if err := archives.Err(); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	provMap, err := db.GetProvenanceForAssets([]string{assetID})
	if err != nil {
		return out, err
	}
	if origins := provMap[assetID]; len(origins) > 0 {
		out.Origins = origins
	}
	return out, nil
}
