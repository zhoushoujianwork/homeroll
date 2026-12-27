package ledger

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type DB struct {
	sql     *sql.DB
	mu      sync.Mutex
	photoMu sync.Mutex // serializes metadata merges during concurrent scans and backfill
}

// WithBatchTx runs fn inside a single SQLite IMMEDIATE transaction (safe because MaxOpenConns=1),
// turning thousands of per-row upserts into one fast atomic commit (~200x faster).
func (db *DB) WithBatchTx(fn func() error) error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if _, err := db.sql.Exec(`BEGIN IMMEDIATE`); err != nil {
		return err
	}
	if err := fn(); err != nil {
		_, _ = db.sql.Exec(`ROLLBACK`)
		return err
	}
	_, err := db.sql.Exec(`COMMIT`)
	return err
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func Open(dbPath string) (*DB, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create ledger dir: %w", err)
		}
	}
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	conn.SetMaxOpenConns(1)

	db := &DB{sql: conn}
	if err := db.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, _, err := db.EnsureDefaultFamily(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() error {
	return db.sql.Close()
}

func (db *DB) migrate() error {
	const schema = `
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA busy_timeout = 5000;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS families (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS members (
	id TEXT PRIMARY KEY,
	family_id TEXT NOT NULL REFERENCES families(id),
	name TEXT NOT NULL,
	role TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sources (
	id TEXT PRIMARY KEY,
	family_id TEXT NOT NULL REFERENCES families(id),
	member_id TEXT NOT NULL REFERENCES members(id),
	name TEXT NOT NULL,
	kind TEXT NOT NULL,
	location TEXT NOT NULL,
	priority INTEGER NOT NULL DEFAULT 50,
	read_only INTEGER NOT NULL DEFAULT 1,
	config_json TEXT NOT NULL DEFAULT '{}',
	last_scan_at TEXT,
	created_at TEXT NOT NULL,
	UNIQUE(family_id, kind, location)
);

CREATE TABLE IF NOT EXISTS assets (
	id TEXT PRIMARY KEY,
	family_id TEXT NOT NULL REFERENCES families(id),
	owner_member_id TEXT NOT NULL REFERENCES members(id),
	media_type TEXT NOT NULL,
	capture_time TEXT,
	date_source TEXT NOT NULL,
	date_reliable INTEGER NOT NULL DEFAULT 0,
	pair_group TEXT NOT NULL DEFAULT '',
	pair_role TEXT NOT NULL DEFAULT '',
	category TEXT NOT NULL DEFAULT 'unclassified',
	canonical_replica_id TEXT NOT NULL DEFAULT '',
	primary_sha256 TEXT NOT NULL,
	created_at TEXT NOT NULL,
	UNIQUE(family_id, primary_sha256)
);

CREATE TABLE IF NOT EXISTS replicas (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL REFERENCES assets(id),
	source_id TEXT NOT NULL REFERENCES sources(id),
	uri TEXT NOT NULL,
	original_name TEXT NOT NULL,
	size_bytes INTEGER NOT NULL,
	sha256 TEXT NOT NULL,
	perceptual_hash TEXT NOT NULL DEFAULT '',
	width INTEGER NOT NULL DEFAULT 0,
	height INTEGER NOT NULL DEFAULT 0,
	quality_score INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'active',
	discovered_at TEXT NOT NULL,
	UNIQUE(source_id, uri)
);

CREATE TABLE IF NOT EXISTS sync_plans (
	id TEXT PRIMARY KEY,
	family_id TEXT NOT NULL REFERENCES families(id),
	target_kind TEXT NOT NULL,
	target_location TEXT NOT NULL,
	status TEXT NOT NULL,
	total_items INTEGER NOT NULL,
	copy_count INTEGER NOT NULL,
	skip_count INTEGER NOT NULL,
	quarantine_count INTEGER NOT NULL,
	total_copy_bytes INTEGER NOT NULL,
	items_json TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cleanup_logs (
	id TEXT PRIMARY KEY,
	replica_id TEXT NOT NULL,
	asset_id TEXT NOT NULL,
	original_name TEXT NOT NULL,
	original_uri TEXT NOT NULL,
	trashed_uri TEXT NOT NULL,
	size_bytes INTEGER NOT NULL,
	reason TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'trashed',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS archive_configs (
	id TEXT PRIMARY KEY,
	target_kind TEXT NOT NULL DEFAULT 'local',
	target_location TEXT NOT NULL DEFAULT '',
	volume_name TEXT NOT NULL DEFAULT '',
	screenshot_mode TEXT NOT NULL DEFAULT 'compress',
	screenshot_quality INTEGER NOT NULL DEFAULT 78,
	screenshot_max_edge INTEGER NOT NULL DEFAULT 1920,
	burst_mode TEXT NOT NULL DEFAULT 'best_only',
	keep_one_source INTEGER NOT NULL DEFAULT 1,
	last_aligned_at TEXT,
	last_plan_id TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS ai_configs (
	id TEXT PRIMARY KEY,
	provider_id TEXT NOT NULL DEFAULT 'ollama',
	base_url TEXT NOT NULL DEFAULT 'http://127.0.0.1:11434/v1',
	api_key TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT 'qwen2.5vl:7b',
	send_thumbnails INTEGER NOT NULL DEFAULT 1,
	verified_at TEXT,
	last_test_reply TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS asset_tags (
	asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
	tag TEXT NOT NULL,
	source TEXT NOT NULL DEFAULT 'rule',
	confidence REAL NOT NULL DEFAULT 1.0,
	created_at TEXT NOT NULL,
	PRIMARY KEY (asset_id, tag)
);

CREATE TABLE IF NOT EXISTS archived_records (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
	replica_id TEXT NOT NULL,
	primary_sha256 TEXT NOT NULL DEFAULT '',
	target_kind TEXT NOT NULL,
	target_location TEXT NOT NULL,
	dest_rel_path TEXT NOT NULL,
	dest_abs_path TEXT NOT NULL,
	compressed INTEGER NOT NULL DEFAULT 0,
	source_bytes INTEGER NOT NULL DEFAULT 0,
	written_bytes INTEGER NOT NULL DEFAULT 0,
	saved_bytes INTEGER NOT NULL DEFAULT 0,
	plan_id TEXT NOT NULL DEFAULT '',
	archived_at TEXT NOT NULL,
	UNIQUE(asset_id, target_location)
);

CREATE TABLE IF NOT EXISTS app_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_replicas_asset ON replicas(asset_id);
CREATE INDEX IF NOT EXISTS idx_replicas_sha256 ON replicas(sha256);
CREATE INDEX IF NOT EXISTS idx_assets_capture ON assets(capture_time DESC);
CREATE INDEX IF NOT EXISTS idx_asset_tags_tag ON asset_tags(tag);
CREATE INDEX IF NOT EXISTS idx_archived_records_asset ON archived_records(asset_id);
CREATE INDEX IF NOT EXISTS idx_archived_records_target ON archived_records(target_location);
CREATE INDEX IF NOT EXISTS idx_archived_records_sha ON archived_records(primary_sha256, target_location);
`
	_, err := db.sql.Exec(schema)
	if err != nil {
		return err
	}
	// Idempotent column migrations for existing SQLite ledgers
	if err := db.ensureColumn("assets", "burst_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("assets", "ocr_text", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("assets", "vision_indexed", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := db.ensureColumn("archive_configs", "keep_one_source", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	if err := db.migrateArchiveTargets(); err != nil {
		return err
	}
	return db.migratePhotoMetadata()
}

func (db *DB) ensureColumn(table, column, definition string) error {
	rows, err := db.sql.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.sql.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, definition))
	return err
}

func (db *DB) EnsureDefaultFamily() (familyID string, memberID string, err error) {
	err = db.sql.QueryRow(`SELECT id FROM families ORDER BY created_at ASC LIMIT 1`).Scan(&familyID)
	if err == sql.ErrNoRows {
		now := time.Now().UTC().Format(time.RFC3339)
		familyID = "fam_default"
		memberID = "mem_owner"
		if _, err = db.sql.Exec(`INSERT INTO families(id, name, created_at) VALUES(?, ?, ?)`, familyID, "我的家庭", now); err != nil {
			return "", "", err
		}
		if _, err = db.sql.Exec(`INSERT INTO members(id, family_id, name, role, created_at) VALUES(?, ?, ?, ?, ?)`, memberID, familyID, "主管理员", "owner", now); err != nil {
			return "", "", err
		}
		return familyID, memberID, nil
	}
	if err != nil {
		return "", "", err
	}
	err = db.sql.QueryRow(`SELECT id FROM members WHERE family_id = ? ORDER BY created_at ASC LIMIT 1`, familyID).Scan(&memberID)
	if err == sql.ErrNoRows {
		now := time.Now().UTC().Format(time.RFC3339)
		memberID = "mem_owner"
		_, err = db.sql.Exec(`INSERT INTO members(id, family_id, name, role, created_at) VALUES(?, ?, ?, ?, ?)`, memberID, familyID, "主管理员", "owner", now)
	}
	return familyID, memberID, err
}

func (db *DB) UpsertSource(name string, kind domain.SourceKind, location string, priority int) (domain.Source, error) {
	familyID, memberID, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.Source{}, err
	}

	var existing domain.Source
	var readOnlyInt int
	var createdStr string
	var lastScan sql.NullString
	err = db.sql.QueryRow(`
		SELECT id, family_id, member_id, name, kind, location, priority, read_only, config_json, last_scan_at, created_at
		FROM sources WHERE family_id = ? AND kind = ? AND location = ?
	`, familyID, string(kind), location).Scan(
		&existing.ID, &existing.FamilyID, &existing.MemberID, &existing.Name,
		&existing.Kind, &existing.Location, &existing.Priority, &readOnlyInt,
		&existing.ConfigJSON, &lastScan, &createdStr,
	)
	if err == nil {
		existing.ReadOnly = readOnlyInt == 1
		existing.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		if lastScan.Valid && lastScan.String != "" {
			t, _ := time.Parse(time.RFC3339, lastScan.String)
			existing.LastScanAt = &t
		}
		return existing, nil
	}
	if err != sql.ErrNoRows {
		return domain.Source{}, err
	}

	now := time.Now().UTC()
	src := domain.Source{
		ID:         newID("src"),
		FamilyID:   familyID,
		MemberID:   memberID,
		Name:       name,
		Kind:       kind,
		Location:   location,
		Priority:   priority,
		ReadOnly:   true,
		ConfigJSON: "{}",
		CreatedAt:  now,
	}
	_, err = db.sql.Exec(`
		INSERT INTO sources(id, family_id, member_id, name, kind, location, priority, read_only, config_json, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, 1, '{}', ?)
	`, src.ID, src.FamilyID, src.MemberID, src.Name, string(src.Kind), src.Location, src.Priority, now.Format(time.RFC3339))
	return src, err
}

func (db *DB) MarkSourceScanned(sourceID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.sql.Exec(`UPDATE sources SET last_scan_at = ? WHERE id = ?`, now, sourceID)
	return err
}

// GetReplicaQuickCheck checks whether (source_id, uri) is already indexed with its stored size and sha256.
func (db *DB) GetReplicaQuickCheck(sourceID, uri string) (sizeBytes int64, sha string, found bool) {
	err := db.sql.QueryRow(`
		SELECT size_bytes, sha256 FROM replicas WHERE source_id = ? AND uri = ? AND status = 'active'
			AND metadata_indexed >= 0
	`, sourceID, uri).Scan(&sizeBytes, &sha)
	if err != nil {
		return 0, "", false
	}
	return sizeBytes, sha, true
}

func (db *DB) GetSourceByID(sourceID string) (domain.Source, error) {
	var s domain.Source
	var readOnlyInt int
	var lastScan sql.NullString
	var createdStr string
	err := db.sql.QueryRow(`
		SELECT id, family_id, member_id, name, kind, location, priority, read_only, config_json, last_scan_at, created_at
		FROM sources WHERE id = ?
	`, sourceID).Scan(
		&s.ID, &s.FamilyID, &s.MemberID, &s.Name, &s.Kind, &s.Location,
		&s.Priority, &readOnlyInt, &s.ConfigJSON, &lastScan, &createdStr,
	)
	if err != nil {
		return domain.Source{}, err
	}
	s.ReadOnly = readOnlyInt == 1
	s.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	if lastScan.Valid && lastScan.String != "" {
		t, _ := time.Parse(time.RFC3339, lastScan.String)
		s.LastScanAt = &t
	}
	return s, nil
}

// DeleteSource removes a source and its indexed replicas from the SQLite ledger ONLY (never touches user files),
// cleans up orphaned assets, and recalculates canonical replicas for any remaining shared assets.
func (db *DB) DeleteSource(sourceID string) (removedReplicas int, removedOrphanAssets int, err error) {
	rows, err := db.sql.Query(`SELECT DISTINCT asset_id FROM replicas WHERE source_id = ?`, sourceID)
	if err != nil {
		return 0, 0, err
	}
	var affectedAssets []string
	for rows.Next() {
		var aid string
		if rows.Scan(&aid) == nil {
			affectedAssets = append(affectedAssets, aid)
		}
	}
	_ = rows.Close()

	res, err := db.sql.Exec(`DELETE FROM replicas WHERE source_id = ?`, sourceID)
	if err != nil {
		return 0, 0, err
	}
	nRep, _ := res.RowsAffected()
	removedReplicas = int(nRep)

	srcRes, err := db.sql.Exec(`DELETE FROM sources WHERE id = ?`, sourceID)
	if err != nil {
		return removedReplicas, 0, err
	}
	nSrc, _ := srcRes.RowsAffected()
	if nSrc == 0 {
		return 0, 0, fmt.Errorf("source not found: %s", sourceID)
	}

	for _, aid := range affectedAssets {
		var bestReplicaID string
		qErr := db.sql.QueryRow(`
			SELECT r.id
			FROM replicas r
			JOIN sources s ON s.id = r.source_id
			WHERE r.asset_id = ? AND r.status = 'active'
			ORDER BY r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC
			LIMIT 1
		`, aid).Scan(&bestReplicaID)
		if qErr == sql.ErrNoRows {
			if _, delErr := db.sql.Exec(`DELETE FROM assets WHERE id = ?`, aid); delErr == nil {
				removedOrphanAssets++
			}
		} else if qErr == nil && bestReplicaID != "" {
			_, _ = db.sql.Exec(`UPDATE assets SET canonical_replica_id = ? WHERE id = ?`, bestReplicaID, aid)
		}
	}
	return removedReplicas, removedOrphanAssets, nil
}

type IngestItem struct {
	Metadata       *domain.PhotoMetadata
	SourceID       string
	URI            string
	OriginalName   string
	SizeBytes      int64
	SHA256         string
	PerceptualHash string
	Width          int
	Height         int
	MediaType      domain.MediaType
	CaptureTime    time.Time
	DateSource     domain.DateSource
	DateReliable   bool
	PairGroup      string
	PairRole       string
	BurstID        string
	Category       domain.AssetCategory
	QualityScore   int
}

// UpsertAssetReplica deduplicates exact SHA-256 assets across sources and maintains canonical_replica_id.
func (db *DB) UpsertAssetReplica(item IngestItem) (assetID string, replicaID string, isDuplicate bool, err error) {
	familyID, memberID, err := db.EnsureDefaultFamily()
	if err != nil {
		return "", "", false, err
	}
	return db.upsertAssetReplica(item, familyID, memberID, false)
}

type IngestFunc func(IngestItem) (string, string, bool, error)

// WithIngestBatch resolves the family once for a single transaction. A new
// asset with its first new replica need not run a ranking query in that batch.
func (db *DB) WithIngestBatch(fn func(IngestFunc) error) error {
	return db.WithBatchTx(func() error {
		familyID, memberID, err := db.EnsureDefaultFamily()
		if err != nil {
			return err
		}
		return fn(func(item IngestItem) (string, string, bool, error) {
			return db.upsertAssetReplica(item, familyID, memberID, true)
		})
	})
}

func (db *DB) upsertAssetReplica(item IngestItem, familyID, memberID string, batch bool) (assetID string, replicaID string, isDuplicate bool, err error) {

	now := time.Now().UTC().Format(time.RFC3339)
	var captureStr sql.NullString
	if !item.CaptureTime.IsZero() {
		captureStr = sql.NullString{String: item.CaptureTime.UTC().Format(time.RFC3339), Valid: true}
	}

	metadata := "{}"
	var firstReplica string
	if item.Metadata != nil {
		raw, err := json.Marshal(item.Metadata)
		if err != nil {
			return "", "", false, err
		}
		metadata = string(raw)
	}
	err = db.sql.QueryRow(`SELECT id FROM replicas WHERE source_id = ? AND uri = ?`, item.SourceID, item.URI).Scan(&replicaID)
	newReplica := err == sql.ErrNoRows
	if newReplica {
		replicaID = newID("rep")
	} else if err != nil {
		return "", "", false, err
	}
	err = db.sql.QueryRow(`SELECT id FROM assets WHERE family_id = ? AND primary_sha256 = ?`, familyID, item.SHA256).Scan(&assetID)
	if err == sql.ErrNoRows {
		assetID = newID("ast")
		if batch && newReplica {
			firstReplica = replicaID
		}
		relInt := 0
		if item.DateReliable {
			relInt = 1
		}
		_, err = db.sql.Exec(`
			INSERT INTO assets(
				id, family_id, owner_member_id, media_type, capture_time,
				date_source, date_reliable, pair_group, pair_role, burst_id, category,
				canonical_replica_id, primary_sha256, created_at, photo_metadata
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, assetID, familyID, memberID, string(item.MediaType), captureStr,
			string(item.DateSource), relInt, item.PairGroup, item.PairRole, item.BurstID, string(item.Category),
			firstReplica, item.SHA256, now, metadata)
		if err != nil {
			return "", "", false, fmt.Errorf("insert asset: %w", err)
		}
	} else if err != nil {
		return "", "", false, err
	} else {
		isDuplicate = true
		if item.Metadata != nil || captureStr.Valid {
			if err := db.mergePhotoMetadata(assetID, item.Metadata, item.CaptureTime, item.DateSource, item.DateReliable, nil); err != nil {
				return "", "", false, err
			}
		}
	}

	if newReplica {
		_, err = db.sql.Exec(`
			INSERT INTO replicas(
				id, asset_id, source_id, uri, original_name, size_bytes,
				sha256, perceptual_hash, width, height, quality_score, status, discovered_at, metadata_indexed
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)
		`, replicaID, assetID, item.SourceID, item.URI, item.OriginalName, item.SizeBytes,
			item.SHA256, item.PerceptualHash, item.Width, item.Height, item.QualityScore, now, item.Metadata != nil)
		if err != nil {
			return "", "", false, fmt.Errorf("insert replica: %w", err)
		}
	} else {
		_, err = db.sql.Exec(`
			UPDATE replicas SET asset_id = ?, size_bytes = ?, sha256 = ?, perceptual_hash = ?, width = ?, height = ?, quality_score = ?, discovered_at = ?,
				metadata_indexed = CASE WHEN ? THEN 1 WHEN asset_id <> ? OR size_bytes <> ? OR sha256 <> ? THEN 0 ELSE metadata_indexed END
			WHERE id = ?
		`, assetID, item.SizeBytes, item.SHA256, item.PerceptualHash, item.Width, item.Height, item.QualityScore, now,
			item.Metadata != nil, assetID, item.SizeBytes, item.SHA256, replicaID)
		if err != nil {
			return "", "", false, fmt.Errorf("update replica: %w", err)
		}
	}

	if firstReplica == "" {
		// Recompute best canonical_replica_id for this asset based on quality_score + source priority.
		var bestReplicaID string
		err = db.sql.QueryRow(`
		SELECT r.id
		FROM replicas r
		JOIN sources s ON s.id = r.source_id
		WHERE r.asset_id = ? AND r.status = 'active'
		ORDER BY r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC
		LIMIT 1
	`, assetID).Scan(&bestReplicaID)
		if err == nil && bestReplicaID != "" {
			_, _ = db.sql.Exec(`UPDATE assets SET canonical_replica_id = ? WHERE id = ?`, bestReplicaID, assetID)
		}
	}

	if item.BurstID != "" {
		_, _ = db.sql.Exec(`UPDATE assets SET burst_id = ? WHERE id = ? AND burst_id = ''`, item.BurstID, assetID)
	}

	// Instant cross-platform rule tagging (INSERT OR IGNORE preserves user/vision tags).
	if ruleTags := media.InferRuleTags(item.OriginalName, item.URI, item.MediaType, item.Category); len(ruleTags) > 0 {
		for _, tag := range ruleTags {
			_, _ = db.sql.Exec(`
				INSERT OR IGNORE INTO asset_tags(asset_id, tag, source, confidence, created_at)
				VALUES(?, ?, 'rule', 0.9, ?)
			`, assetID, tag, now)
		}
	}

	return assetID, replicaID, isDuplicate, nil
}

func (db *DB) ListSources() ([]domain.Source, error) {
	rows, err := db.sql.Query(`
		SELECT id, family_id, member_id, name, kind, location, priority, read_only, config_json, last_scan_at, created_at
		FROM sources ORDER BY priority DESC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Source
	for rows.Next() {
		var s domain.Source
		var readOnlyInt int
		var lastScan sql.NullString
		var createdStr string
		if err := rows.Scan(&s.ID, &s.FamilyID, &s.MemberID, &s.Name, &s.Kind, &s.Location, &s.Priority, &readOnlyInt, &s.ConfigJSON, &lastScan, &createdStr); err != nil {
			return nil, err
		}
		s.ReadOnly = readOnlyInt == 1
		s.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		if lastScan.Valid && lastScan.String != "" {
			t, _ := time.Parse(time.RFC3339, lastScan.String)
			s.LastScanAt = &t
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (db *DB) ListDuplicateClusters() ([]domain.DedupeCluster, error) {
	// Keep each asset's copies together, including when several groups have
	// equal counts and creation timestamps. Avoid one SQL query per group.
	rows, err := db.sql.Query(`
		WITH duplicates AS (
			SELECT asset_id, COUNT(*) AS cnt FROM replicas
			WHERE status='active' GROUP BY asset_id HAVING COUNT(*) > 1
		)
		SELECT a.primary_sha256, a.canonical_replica_id, d.cnt,
		       r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes, r.sha256,
		       r.perceptual_hash, r.width, r.height, r.quality_score, r.status, r.discovered_at
		FROM duplicates d
		JOIN assets a ON a.id=d.asset_id
		JOIN replicas r ON r.asset_id=d.asset_id AND r.status='active'
		ORDER BY d.cnt DESC, a.created_at DESC, a.id, r.quality_score DESC, r.size_bytes DESC, r.rowid
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clusters []domain.DedupeCluster
	for rows.Next() {
		var sha, canonical, discStr string
		var count int
		var rep domain.Replica
		if err := rows.Scan(&sha, &canonical, &count, &rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI,
			&rep.OriginalName, &rep.SizeBytes, &rep.SHA256, &rep.PerceptualHash, &rep.Width, &rep.Height,
			&rep.QualityScore, &rep.Status, &discStr); err != nil {
			return nil, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		if len(clusters) == 0 || clusters[len(clusters)-1].AssetID != rep.AssetID {
			clusters = append(clusters, domain.DedupeCluster{
				AssetID: rep.AssetID, SHA256: sha, CanonicalID: canonical, ReplicaCount: count,
				Replicas: make([]domain.Replica, 0, count),
			})
		}
		group := &clusters[len(clusters)-1]
		group.Replicas = append(group.Replicas, rep)
		if rep.ID != group.CanonicalID {
			group.ReclaimableSize += rep.SizeBytes
		}
	}
	return clusters, rows.Err()
}

func (db *DB) ListAssets(limit int) ([]domain.Asset, error) {
	return db.ListAssetsFiltered("", "", limit)
}

func (db *DB) ListAssetsFiltered(mediaType string, category string, limit int) ([]domain.Asset, error) {
	return db.SearchAssets(AssetQuery{
		MediaType: mediaType,
		Category:  category,
		Limit:     limit,
	})
}

func (db *DB) SetAssetCategory(assetID string, category domain.AssetCategory) error {
	res, err := db.sql.Exec(`UPDATE assets SET category = ? WHERE id = ?`, string(category), assetID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("asset not found: %s", assetID)
	}
	return nil
}

func (db *DB) GetReplicaByID(replicaID string) (domain.Replica, error) {
	var rep domain.Replica
	var discStr string
	err := db.sql.QueryRow(`
		SELECT id, asset_id, source_id, uri, original_name, size_bytes, sha256, perceptual_hash, width, height, quality_score, status, discovered_at
		FROM replicas WHERE id = ?
	`, replicaID).Scan(
		&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginalName, &rep.SizeBytes,
		&rep.SHA256, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status, &discStr,
	)
	if err == nil {
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
	}
	return rep, err
}

func (db *DB) Summary() (domain.LedgerSummary, error) {
	summary := domain.LedgerSummary{
		ByMediaType:  map[string]int{},
		BySourceKind: map[string]int{},
	}
	_ = db.sql.QueryRow(`SELECT name FROM families ORDER BY created_at ASC LIMIT 1`).Scan(&summary.FamilyName)
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM members`).Scan(&summary.MembersCount)
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM sources`).Scan(&summary.SourcesCount)
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM assets a WHERE EXISTS (SELECT 1 FROM replicas ra WHERE ra.asset_id = a.id AND ra.status = 'active')`).Scan(&summary.AssetsCount)
	if archivedCnt, err := db.CountArchivedAssets(); err == nil {
		summary.ArchivedAssetsCount = archivedCnt
	}
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM replicas WHERE status = 'active'`).Scan(&summary.ReplicasCount)

	mRows, err := db.sql.Query(`SELECT media_type, COUNT(*) FROM assets GROUP BY media_type`)
	if err == nil {
		for mRows.Next() {
			var k string
			var v int
			if mRows.Scan(&k, &v) == nil {
				summary.ByMediaType[k] = v
			}
		}
		_ = mRows.Close()
	}

	sRows, err := db.sql.Query(`
		SELECT s.kind, COUNT(r.id)
		FROM sources s
		LEFT JOIN replicas r ON r.source_id = s.id AND r.status = 'active'
		GROUP BY s.kind
	`)
	if err == nil {
		for sRows.Next() {
			var k string
			var v int
			if sRows.Scan(&k, &v) == nil {
				summary.BySourceKind[k] = v
			}
		}
		_ = sRows.Close()
	}

	// Match the detail view's active-only, non-canonical byte calculation
	// without materializing paths, hashes or full replica lists.
	err = db.sql.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(reclaim), 0) FROM (
			SELECT SUM(CASE WHEN r.id <> a.canonical_replica_id THEN r.size_bytes ELSE 0 END) AS reclaim
			FROM assets a JOIN replicas r ON r.asset_id = a.id
			WHERE r.status = 'active'
			GROUP BY a.id HAVING COUNT(*) > 1
		)
	`).Scan(&summary.DuplicateGroups, &summary.ReclaimableByte)
	if err != nil {
		return summary, err
	}

	members, err := db.ListMembers()
	if err == nil {
		summary.Members = members
	}
	sources, err := db.ListSources()
	if err == nil {
		summary.Sources = sources
	}
	return summary, nil
}

func (db *DB) SavePlan(plan domain.SyncPlan, itemsJSON string) error {
	_, err := db.sql.Exec(`
		INSERT INTO sync_plans(
			id, family_id, target_kind, target_location, status,
			total_items, copy_count, skip_count, quarantine_count, total_copy_bytes,
			items_json, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, plan.ID, plan.FamilyID, string(plan.TargetKind), plan.TargetLocation, plan.Status,
		plan.TotalItems, plan.CopyCount, plan.SkipCount, plan.QuarantineCount, plan.TotalCopyBytes,
		itemsJSON, plan.CreatedAt.UTC().Format(time.RFC3339))
	return err
}

func (db *DB) GetPlanByID(planID string) (domain.SyncPlan, error) {
	var p domain.SyncPlan
	var targetKind, itemsJSON, createdStr string
	err := db.sql.QueryRow(`
		SELECT id, family_id, target_kind, target_location, status,
		       total_items, copy_count, skip_count, quarantine_count, total_copy_bytes,
		       items_json, created_at
		FROM sync_plans WHERE id = ?
	`, planID).Scan(
		&p.ID, &p.FamilyID, &targetKind, &p.TargetLocation, &p.Status,
		&p.TotalItems, &p.CopyCount, &p.SkipCount, &p.QuarantineCount, &p.TotalCopyBytes,
		&itemsJSON, &createdStr,
	)
	if err != nil {
		return domain.SyncPlan{}, err
	}
	p.TargetKind = domain.SourceKind(targetKind)
	p.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	_ = json.Unmarshal([]byte(itemsJSON), &p.Items)
	for _, it := range p.Items {
		if it.Action == domain.ActionSkipArchived {
			p.AlreadyArchivedCount++
		}
	}
	return p, nil
}

func (db *DB) UpdatePlanStatus(planID, status string) error {
	_, err := db.sql.Exec(`UPDATE sync_plans SET status = ? WHERE id = ?`, status, planID)
	return err
}

// AssetHasSourceKind returns true if an active replica of assetID already exists on any source of the given kind.
func (db *DB) AssetHasSourceKind(assetID string, kind domain.SourceKind) (bool, error) {
	var cnt int
	err := db.sql.QueryRow(`
		SELECT COUNT(*)
		FROM replicas r
		JOIN sources s ON s.id = r.source_id
		WHERE r.asset_id = ? AND r.status = 'active' AND s.kind = ?
	`, assetID, string(kind)).Scan(&cnt)
	return cnt > 0, err
}

// Same validation as media.HammingDistanceHex, once per row rather than
// once per comparison. All-zero is a valid dHash, not a missing value.
func parseDHash(value string) (uint64, bool) {
	if len(value) != 16 {
		return 0, false
	}
	h, err := strconv.ParseUint(value, 16, 64)
	return h, err == nil
}

// ListSimilarClusters finds distinct assets whose canonical replicas are visually similar by 64-bit dHash.
func (db *DB) ListSimilarClusters(maxDistance int) ([]domain.SimilarCluster, error) {
	if maxDistance <= 0 {
		maxDistance = 8
	}
	rows, err := db.sql.Query(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes, r.sha256,
		       r.perceptual_hash, r.width, r.height, r.quality_score, r.status, r.discovered_at
		FROM assets a
		JOIN replicas r ON r.id = a.canonical_replica_id
		WHERE r.status = 'active' AND length(r.perceptual_hash) = 16
		ORDER BY r.quality_score DESC, r.size_bytes DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var reps []domain.Replica
	var hashes []uint64
	for rows.Next() {
		var rep domain.Replica
		var discStr string
		if err := rows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginalName, &rep.SizeBytes, &rep.SHA256,
			&rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status, &discStr,
		); err != nil {
			return nil, err
		}
		hash, valid := parseDHash(rep.PerceptualHash)
		if !valid {
			continue
		}
		hashes = append(hashes, hash)
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		reps = append(reps, rep)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	n := len(reps)
	if n < 2 {
		return []domain.SimilarCluster{}, nil
	}

	// A negative root entry holds the component size. Keep hashes contiguous
	// in the pairwise loop and only touch the larger replica records for matches.
	parent := make([]int, n)
	for i := range parent {
		parent[i] = -1
	}
	find := func(x int) int {
		for parent[x] >= 0 {
			x = parent[x]
		}
		return x
	}
	for i, hash := range hashes {
		for j := i + 1; j < n; j++ {
			if bits.OnesCount64(hash^hashes[j]) > maxDistance || reps[i].AssetID == reps[j].AssetID {
				continue
			}
			ra, rb := find(i), find(j)
			if ra != rb {
				if parent[ra] > parent[rb] {
					ra, rb = rb, ra
				}
				parent[ra] += parent[rb]
				parent[rb] = ra
			}
		}
	}

	groups := map[int][]int{}
	for i := range parent {
		if parent[i] == -1 {
			continue
		}
		root := find(i)
		groups[root] = append(groups[root], i)
	}

	clusters := []domain.SimilarCluster{}
	for _, list := range groups {
		sort.Slice(list, func(i, j int) bool {
			a, b := &reps[list[i]], &reps[list[j]]
			if a.QualityScore != b.QualityScore {
				return a.QualityScore > b.QualityScore
			}
			pixI := a.Width * a.Height
			pixJ := b.Width * b.Height
			if pixI != pixJ {
				return pixI > pixJ
			}
			return a.SizeBytes > b.SizeBytes
		})

		master := reps[list[0]]
		cluster := domain.SimilarCluster{
			ClusterID:          "sim_" + master.PerceptualHash[:10],
			CanonicalAssetID:   master.AssetID,
			CanonicalReplicaID: master.ID,
			Members:            make([]domain.SimilarMember, 0, len(list)),
		}
		for idx, i := range list {
			rep := reps[i]
			dist := bits.OnesCount64(hashes[list[0]] ^ hashes[i])
			if idx > 0 {
				if dist > cluster.MaxDistance {
					cluster.MaxDistance = dist
				}
				cluster.ReclaimableSize += rep.SizeBytes
			}
			cluster.Members = append(cluster.Members, domain.SimilarMember{
				AssetID:       rep.AssetID,
				Replica:       rep,
				Distance:      dist,
				IsRecommended: idx == 0,
			})
		}
		clusters = append(clusters, cluster)
	}

	sort.Slice(clusters, func(i, j int) bool {
		return clusters[i].ReclaimableSize > clusters[j].ReclaimableSize
	})
	return clusters, nil
}

type CleanupLog struct {
	ID           string    `json:"id"`
	ReplicaID    string    `json:"replica_id"`
	AssetID      string    `json:"asset_id"`
	OriginalName string    `json:"original_name"`
	OriginalURI  string    `json:"original_uri"`
	TrashedURI   string    `json:"trashed_uri"`
	SizeBytes    int64     `json:"size_bytes"`
	Reason       string    `json:"reason"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
}

func (db *DB) recomputeCanonical(assetID string) {
	var bestReplicaID string
	err := db.sql.QueryRow(`
		SELECT r.id
		FROM replicas r
		JOIN sources s ON s.id = r.source_id
		WHERE r.asset_id = ? AND r.status = 'active'
		ORDER BY r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC
		LIMIT 1
	`, assetID).Scan(&bestReplicaID)
	if err == nil && bestReplicaID != "" {
		_, _ = db.sql.Exec(`UPDATE assets SET canonical_replica_id = ? WHERE id = ?`, bestReplicaID, assetID)
	}
}

// MarkReplicaTrashed records a reversible Trash move in cleanup_logs and marks the replica status='trashed'.
func (db *DB) MarkReplicaTrashed(rep domain.Replica, trashedURI, reason string) (CleanupLog, error) {
	now := time.Now().UTC()
	entry := CleanupLog{
		ID:           newID("cln"),
		ReplicaID:    rep.ID,
		AssetID:      rep.AssetID,
		OriginalName: rep.OriginalName,
		OriginalURI:  rep.URI,
		TrashedURI:   trashedURI,
		SizeBytes:    rep.SizeBytes,
		Reason:       reason,
		Status:       "trashed",
		CreatedAt:    now,
	}
	if _, err := db.sql.Exec(`UPDATE replicas SET status = 'trashed' WHERE id = ?`, rep.ID); err != nil {
		return CleanupLog{}, err
	}
	_, err := db.sql.Exec(`
		INSERT INTO cleanup_logs(id, replica_id, asset_id, original_name, original_uri, trashed_uri, size_bytes, reason, status, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, 'trashed', ?)
	`, entry.ID, entry.ReplicaID, entry.AssetID, entry.OriginalName, entry.OriginalURI, entry.TrashedURI, entry.SizeBytes, entry.Reason, now.Format(time.RFC3339))
	if err != nil {
		return CleanupLog{}, err
	}
	db.recomputeCanonical(rep.AssetID)
	return entry, nil
}

func (db *DB) GetCleanupLogByID(logID string) (CleanupLog, error) {
	var entry CleanupLog
	var createdStr string
	err := db.sql.QueryRow(`
		SELECT id, replica_id, asset_id, original_name, original_uri, trashed_uri, size_bytes, reason, status, created_at
		FROM cleanup_logs WHERE id = ?
	`, logID).Scan(
		&entry.ID, &entry.ReplicaID, &entry.AssetID, &entry.OriginalName, &entry.OriginalURI,
		&entry.TrashedURI, &entry.SizeBytes, &entry.Reason, &entry.Status, &createdStr,
	)
	if err == nil {
		entry.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	}
	return entry, err
}

func (db *DB) MarkCleanupLogRestored(logID string) (CleanupLog, error) {
	entry, err := db.GetCleanupLogByID(logID)
	if err != nil {
		return CleanupLog{}, err
	}
	if _, err := db.sql.Exec(`UPDATE cleanup_logs SET status = 'restored' WHERE id = ?`, logID); err != nil {
		return CleanupLog{}, err
	}
	if _, err := db.sql.Exec(`UPDATE replicas SET status = 'active' WHERE id = ?`, entry.ReplicaID); err != nil {
		return CleanupLog{}, err
	}
	db.recomputeCanonical(entry.AssetID)
	entry.Status = "restored"
	return entry, nil
}

func (db *DB) ListCleanupLogs(limit int) ([]CleanupLog, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.sql.Query(`
		SELECT id, replica_id, asset_id, original_name, original_uri, trashed_uri, size_bytes, reason, status, created_at
		FROM cleanup_logs
		WHERE status = 'trashed'
		ORDER BY created_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CleanupLog{}
	for rows.Next() {
		var entry CleanupLog
		var createdStr string
		if err := rows.Scan(
			&entry.ID, &entry.ReplicaID, &entry.AssetID, &entry.OriginalName, &entry.OriginalURI,
			&entry.TrashedURI, &entry.SizeBytes, &entry.Reason, &entry.Status, &createdStr,
		); err != nil {
			return nil, err
		}
		entry.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		out = append(out, entry)
	}
	return out, rows.Err()
}

// RemovedAssetIDs checks the successful moves together at the end of a cleanup.
// A frame may still have another active replica, or have been restored mid-job.
func (db *DB) RemovedAssetIDs(logs []CleanupLog) ([]string, error) {
	if len(logs) == 0 {
		return []string{}, nil
	}
	ids := make([]string, len(logs))
	for i, entry := range logs {
		ids[i] = entry.AssetID
	}
	// A single JSON parameter avoids SQLite's bind limit for large jobs.
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := db.sql.Query(`
		SELECT DISTINCT item.value FROM json_each(?) AS item
		WHERE NOT EXISTS (
			SELECT 1 FROM replicas r WHERE r.asset_id = item.value AND r.status = 'active'
		)
	`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	removed := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		removed = append(removed, id)
	}
	return removed, rows.Err()
}

// GetSetting reads a persisted key-value setting from app_settings.
func (db *DB) GetSetting(key string) (string, bool, error) {
	var val string
	err := db.sql.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetSetting upserts a persisted key-value setting in app_settings.
func (db *DB) SetSetting(key, value string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.sql.Exec(`
		INSERT INTO app_settings(key, value, updated_at)
		VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, now)
	return err
}
