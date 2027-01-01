package ledger

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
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

CREATE TABLE IF NOT EXISTS workspace_ready (
    source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    sha256 TEXT NOT NULL,
    PRIMARY KEY (source_id, asset_id)
);

CREATE TABLE IF NOT EXISTS replicas (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL REFERENCES assets(id),
	source_id TEXT NOT NULL REFERENCES sources(id),
	uri TEXT NOT NULL,
	origin_dir TEXT NOT NULL DEFAULT '',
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

CREATE TABLE IF NOT EXISTS verified_live_exports (
 photo_id TEXT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
 video_id TEXT NOT NULL UNIQUE REFERENCES assets(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS asset_origins (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
	source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	origin_dir TEXT NOT NULL DEFAULT '',
	origin_name TEXT NOT NULL DEFAULT '',
	discovered_at TEXT NOT NULL,
	UNIQUE(asset_id, source_id, origin_dir)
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
	batch_id TEXT NOT NULL DEFAULT '',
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

CREATE TABLE IF NOT EXISTS archive_deletion_events (
    revision INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id TEXT NOT NULL REFERENCES cleanup_logs(id),
    family_id TEXT NOT NULL DEFAULT '',
    asset_id TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    scope TEXT NOT NULL CHECK(scope IN ('replica','local_archive','cloud_archive','all_archives')),
    marked_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS deletion_events_log ON archive_deletion_events(log_id,revision);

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

CREATE TABLE IF NOT EXISTS existing_backup_progress (
	source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	root TEXT NOT NULL,
	asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
	backup_key TEXT NOT NULL,
	source_key TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	PRIMARY KEY(source_id, root, backup_key)
);

CREATE TABLE IF NOT EXISTS existing_backup_evidence (
	source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
	source_path TEXT NOT NULL,
	backup_path TEXT NOT NULL,
	size_bytes INTEGER NOT NULL,
	sha256 TEXT NOT NULL,
	verified_at TEXT NOT NULL,
	PRIMARY KEY(source_id, asset_id, backup_path)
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

CREATE TABLE IF NOT EXISTS mobile_devices (
	id TEXT PRIMARY KEY,
	member_id TEXT NOT NULL DEFAULT '',
	family_id TEXT NOT NULL,
	name TEXT NOT NULL,
	device_model TEXT NOT NULL DEFAULT '',
	device_model_id TEXT NOT NULL DEFAULT '',
	os_version TEXT NOT NULL DEFAULT '',
	platform TEXT NOT NULL,
	app_version TEXT NOT NULL DEFAULT '',
	token_hash TEXT NOT NULL UNIQUE,
	uploaded_count INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	last_seen_at TEXT NOT NULL,
	revoked_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_replicas_asset ON replicas(asset_id);
CREATE INDEX IF NOT EXISTS idx_replicas_sha256 ON replicas(sha256);
CREATE INDEX IF NOT EXISTS idx_asset_origins_asset ON asset_origins(asset_id);
CREATE INDEX IF NOT EXISTS idx_asset_origins_source ON asset_origins(source_id);
CREATE INDEX IF NOT EXISTS idx_assets_live ON assets(family_id,pair_group,pair_role,media_type,id) WHERE pair_group GLOB 'lp_?*';
CREATE INDEX IF NOT EXISTS idx_assets_capture ON assets(capture_time DESC);
CREATE INDEX IF NOT EXISTS idx_asset_tags_tag ON asset_tags(tag);
CREATE INDEX IF NOT EXISTS idx_archived_records_asset ON archived_records(asset_id);
CREATE INDEX IF NOT EXISTS idx_archived_records_target ON archived_records(target_location);
CREATE INDEX IF NOT EXISTS idx_archived_records_sha ON archived_records(primary_sha256, target_location);
CREATE INDEX IF NOT EXISTS idx_mobile_devices_token ON mobile_devices(token_hash);
`
	_, err := db.sql.Exec(schema)
	if err != nil {
		return err
	}
	// Idempotent column migrations for existing SQLite ledgers
	if err := db.migrateMobileDeletionMarks(); err != nil {
		return err
	}
	if err := db.ensureColumn("cleanup_logs", "batch_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := db.sql.Exec("CREATE INDEX IF NOT EXISTS idx_cleanup_batch ON cleanup_logs(batch_id,status)"); err != nil {
		return err
	}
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
	if err := db.ensureColumn("mobile_devices", "member_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("mobile_devices", "device_model", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("mobile_devices", "device_model_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("mobile_devices", "os_version", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("replicas", "origin_dir", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("replicas", "md5", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("replicas", "storage_class", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("replicas", "restore_status", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := db.ensureColumn("archived_records", "storage_class", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := db.sql.Exec(`CREATE INDEX IF NOT EXISTS idx_replicas_size_md5 ON replicas(size_bytes, md5)`); err != nil {
		return err
	}
	if err := db.migrateArchiveTargets(); err != nil {
		return err
	}
	if err := db.migrateLocalVersions(); err != nil {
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
	var protected bool
	if err := db.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM sources s WHERE s.id=? AND `+librarySourceSQL+`)`, sourceID).Scan(&protected); err != nil {
		return 0, 0, err
	}
	if protected {
		return 0, 0, fmt.Errorf("不能移除 RollMori 原片库")
	}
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
	LocalVersion   string // Opaque filesystem version. Empty disables hash reuse.
	Metadata       *domain.PhotoMetadata
	SourceID       string
	URI            string
	OriginDir      string
	OriginalName   string
	SizeBytes      int64
	SHA256         string
	MD5            string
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
	StorageClass   string
	RestoreStatus  string
}

// UpsertAssetReplica deduplicates exact SHA-256 assets across sources and maintains canonical_replica_id.
func (db *DB) UpsertAssetReplica(item IngestItem) (assetID string, replicaID string, isDuplicate bool, err error) {
	familyID, memberID, err := db.EnsureDefaultFamily()
	if err != nil {
		return "", "", false, err
	}
	return db.upsertAssetReplica(item, familyID, memberID, nil)
}

type IngestFunc func(IngestItem) (string, string, bool, error)

type pendingOrigin struct {
	id         string
	assetID    string
	sourceID   string
	originDir  string
	originName string
	now        string
}

type ingestStmts struct {
	findExisting   *sql.Stmt
	insertAsset    *sql.Stmt
	insertReplica  *sql.Stmt
	upsertOrigin   *sql.Stmt
	insertRuleTag  *sql.Stmt
	now            string
	randBuf        [1024]byte
	randPos        int
	fastEmpty      bool
	seenReplicas   map[string]string
	seenAssets     map[string]string
	pendingOrigins []pendingOrigin
}

func (s *ingestStmts) nextID(prefix string) string {
	if s == nil {
		return newID(prefix)
	}
	if s.randPos+8 > len(s.randBuf) {
		_, _ = rand.Read(s.randBuf[:])
		s.randPos = 0
	}
	var dst [16]byte
	hex.Encode(dst[:], s.randBuf[s.randPos:s.randPos+8])
	s.randPos += 8
	return prefix + "_" + string(dst[:])
}

func (s *ingestStmts) flushOrigins(db *DB) error {
	if s == nil || len(s.pendingOrigins) == 0 {
		return nil
	}
	const chunkSize = 100
	for start := 0; start < len(s.pendingOrigins); start += chunkSize {
		end := start + chunkSize
		if end > len(s.pendingOrigins) {
			end = len(s.pendingOrigins)
		}
		chunk := s.pendingOrigins[start:end]
		if len(chunk) == 1 && s.upsertOrigin != nil {
			o := chunk[0]
			if _, err := s.upsertOrigin.Exec(o.id, o.assetID, o.sourceID, o.originDir, o.originName, o.now); err != nil {
				return err
			}
			continue
		}
		var sb strings.Builder
		sb.WriteString(`INSERT INTO asset_origins(id, asset_id, source_id, origin_dir, origin_name, discovered_at) VALUES `)
		args := make([]any, 0, len(chunk)*6)
		for i, o := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(`(?,?,?,?,?,?)`)
			args = append(args, o.id, o.assetID, o.sourceID, o.originDir, o.originName, o.now)
		}
		sb.WriteString(` ON CONFLICT(asset_id, source_id, origin_dir) DO UPDATE SET origin_name = CASE WHEN excluded.origin_name <> '' THEN excluded.origin_name ELSE asset_origins.origin_name END`)
		if _, err := db.sql.Exec(sb.String(), args...); err != nil {
			return err
		}
	}
	s.pendingOrigins = s.pendingOrigins[:0]
	return nil
}

func (s *ingestStmts) Close() {
	if s == nil {
		return
	}
	for _, st := range []*sql.Stmt{s.findExisting, s.insertAsset, s.insertReplica, s.upsertOrigin, s.insertRuleTag} {
		if st != nil {
			_ = st.Close()
		}
	}
}

const (
	sqlFindExisting   = `SELECT COALESCE((SELECT id FROM replicas WHERE source_id = ? AND uri = ?), ''), COALESCE((SELECT id FROM assets WHERE family_id = ? AND primary_sha256 = ?), '')`
	sqlInsertAsset    = `INSERT INTO assets(id, family_id, owner_member_id, media_type, capture_time, date_source, date_reliable, pair_group, pair_role, burst_id, category, canonical_replica_id, primary_sha256, created_at, photo_metadata) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	canonicalOrderSQL = librarySourceSQL + ` DESC, r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC`
	sqlReplicaPrefix  = `INSERT INTO replicas(id, asset_id, source_id, uri, origin_dir, original_name, size_bytes, sha256, md5, perceptual_hash, width, height, quality_score, status, storage_class, restore_status, discovered_at, metadata_indexed, local_version) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, `
	sqlInsertReplica  = sqlReplicaPrefix + `'')` // Managed originals have no scan version.
	sqlIngestReplica  = sqlReplicaPrefix + `?)`
	sqlUpsertOrigin   = `INSERT INTO asset_origins(id, asset_id, source_id, origin_dir, origin_name, discovered_at) VALUES(?, ?, ?, ?, ?, ?) ON CONFLICT(asset_id, source_id, origin_dir) DO UPDATE SET origin_name = CASE WHEN excluded.origin_name <> '' THEN excluded.origin_name ELSE asset_origins.origin_name END`
	sqlInsertRuleTag  = `INSERT OR IGNORE INTO asset_tags(asset_id, tag, source, confidence, created_at) VALUES(?, ?, 'rule', 0.9, ?)`
)

func (db *DB) prepareIngestStmts(familyID string) (*ingestStmts, error) {
	s := &ingestStmts{
		now:     time.Now().UTC().Format(time.RFC3339),
		randPos: 1024, // force initial fill on first nextID
	}
	var existingCount int
	if err := db.sql.QueryRow(`SELECT (SELECT COUNT(*) FROM assets WHERE family_id = ?) + (SELECT COUNT(*) FROM replicas)`, familyID).Scan(&existingCount); err == nil && existingCount == 0 {
		s.fastEmpty = true
		s.seenReplicas = make(map[string]string, 256)
		s.seenAssets = make(map[string]string, 256)
	}
	var err error
	if !s.fastEmpty {
		if s.findExisting, err = db.sql.Prepare(sqlFindExisting); err != nil {
			s.Close()
			return nil, err
		}
	}
	if s.insertAsset, err = db.sql.Prepare(sqlInsertAsset); err != nil {
		s.Close()
		return nil, err
	}
	if s.insertReplica, err = db.sql.Prepare(sqlIngestReplica); err != nil {
		s.Close()
		return nil, err
	}
	if s.upsertOrigin, err = db.sql.Prepare(sqlUpsertOrigin); err != nil {
		s.Close()
		return nil, err
	}
	if s.insertRuleTag, err = db.sql.Prepare(sqlInsertRuleTag); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// WithIngestBatch resolves the family once and prepares hot statements for a
// single transaction. A new asset with its first new replica need not run a
// ranking query in that batch.
func (db *DB) WithIngestBatch(fn func(IngestFunc) error) error {
	return db.WithBatchTx(func() error {
		familyID, memberID, err := db.EnsureDefaultFamily()
		if err != nil {
			return err
		}
		stmts, err := db.prepareIngestStmts(familyID)
		if err != nil {
			return err
		}
		defer stmts.Close()
		if err := fn(func(item IngestItem) (string, string, bool, error) {
			return db.upsertAssetReplica(item, familyID, memberID, stmts)
		}); err != nil {
			return err
		}
		return stmts.flushOrigins(db)
	})
}

func (db *DB) upsertAssetReplica(item IngestItem, familyID, memberID string, stmts *ingestStmts) (assetID string, replicaID string, isDuplicate bool, err error) {
	batch := stmts != nil
	now := ""
	if stmts != nil {
		now = stmts.now
	} else {
		now = time.Now().UTC().Format(time.RFC3339)
	}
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
	repKey := ""
	if stmts != nil && stmts.fastEmpty {
		repKey = item.SourceID + "\x00" + item.URI
		replicaID = stmts.seenReplicas[repKey]
		assetID = stmts.seenAssets[item.SHA256]
	} else if stmts != nil {
		err = stmts.findExisting.QueryRow(item.SourceID, item.URI, familyID, item.SHA256).Scan(&replicaID, &assetID)
		if err != nil {
			return "", "", false, err
		}
	} else {
		err = db.sql.QueryRow(sqlFindExisting, item.SourceID, item.URI, familyID, item.SHA256).Scan(&replicaID, &assetID)
		if err != nil {
			return "", "", false, err
		}
	}
	// A restored cloud listing still carries the scanner's ETag fingerprint
	// after its asset was promoted to a verified content SHA. Reuse that
	// binding only for the unchanged remote replica, never for a new version.
	if replicaID != "" && strings.HasPrefix(item.URI, "s3://") {
		var boundID, fingerprint string
		err = db.sql.QueryRow(`SELECT a.id,r.sha256 FROM replicas r JOIN assets a ON a.id=r.asset_id
			WHERE r.id=? AND a.family_id=? AND r.size_bytes=? AND r.sha256<>a.primary_sha256
			AND (r.sha256=? OR (a.primary_sha256=? AND r.md5<>'' AND lower(r.md5)=lower(?)))`,
			replicaID, familyID, item.SizeBytes, item.SHA256, item.SHA256, item.MD5).Scan(&boundID, &fingerprint)
		if err == nil {
			assetID, item.SHA256 = boundID, fingerprint
		} else if err != sql.ErrNoRows {
			return "", "", false, err
		}
	}
	// A trashed replica is still needed to undo cleanup. Do not attach it to
	// a replacement file or create a new asset that cannot own the path.
	if replicaID != "" && item.LocalVersion != "" {
		var status string
		if err := db.sql.QueryRow("SELECT status FROM replicas WHERE id=?", replicaID).Scan(&status); err != nil {
			return "", "", false, err
		}
		if status != "active" {
			return "", "", false, fmt.Errorf("路径仍有待恢复的清理记录，请先检查回收站：%s", item.URI)
		}
	}
	newReplica := replicaID == ""
	if newReplica {
		replicaID = stmts.nextID("rep")
	}
	if assetID == "" {
		assetID = stmts.nextID("ast")
		if batch && newReplica {
			firstReplica = replicaID
		}
		relInt := 0
		if item.DateReliable {
			relInt = 1
		}
		if stmts != nil {
			_, err = stmts.insertAsset.Exec(assetID, familyID, memberID, string(item.MediaType), captureStr,
				string(item.DateSource), relInt, item.PairGroup, item.PairRole, item.BurstID, string(item.Category),
				firstReplica, item.SHA256, now, metadata)
		} else {
			_, err = db.sql.Exec(sqlInsertAsset, assetID, familyID, memberID, string(item.MediaType), captureStr,
				string(item.DateSource), relInt, item.PairGroup, item.PairRole, item.BurstID, string(item.Category),
				firstReplica, item.SHA256, now, metadata)
		}
		if err != nil {
			return "", "", false, fmt.Errorf("insert asset: %w", err)
		}
		if stmts != nil && stmts.fastEmpty {
			stmts.seenAssets[item.SHA256] = assetID
		}
	} else {
		isDuplicate = true
		if item.Metadata != nil || captureStr.Valid {
			if err := db.mergePhotoMetadata(assetID, item.Metadata, item.CaptureTime, item.DateSource, item.DateReliable, nil); err != nil {
				return "", "", false, err
			}
		}
	}

	originDir := NormalizeOriginDir(item.OriginDir)
	md5Val := strings.ToLower(strings.TrimSpace(item.MD5))
	storageClass := strings.TrimSpace(item.StorageClass)
	restoreStatus := strings.TrimSpace(item.RestoreStatus)
	if newReplica {
		if stmts != nil {
			_, err = stmts.insertReplica.Exec(replicaID, assetID, item.SourceID, item.URI, originDir, item.OriginalName, item.SizeBytes,
				item.SHA256, md5Val, item.PerceptualHash, item.Width, item.Height, item.QualityScore, storageClass, restoreStatus, now, item.Metadata != nil, item.LocalVersion)
		} else {
			_, err = db.sql.Exec(sqlIngestReplica, replicaID, assetID, item.SourceID, item.URI, originDir, item.OriginalName, item.SizeBytes,
				item.SHA256, md5Val, item.PerceptualHash, item.Width, item.Height, item.QualityScore, storageClass, restoreStatus, now, item.Metadata != nil, item.LocalVersion)
		}
		if err != nil {
			return "", "", false, fmt.Errorf("insert replica: %w", err)
		}
		if stmts != nil && stmts.fastEmpty {
			stmts.seenReplicas[repKey] = replicaID
		}
	} else {
		_, err = db.sql.Exec(`
			UPDATE replicas SET asset_id = ?, size_bytes = ?, sha256 = ?, local_version = ?,
				md5 = CASE WHEN ? <> '' OR uri LIKE 's3://%' OR (? <> '' AND sha256 <> ?) THEN ? ELSE md5 END,
				perceptual_hash = ?, width = ?, height = ?, quality_score = ?,
				storage_class = CASE WHEN ? <> '' THEN ? ELSE storage_class END,
				restore_status = CASE WHEN ? <> '' THEN ? ELSE restore_status END,
				discovered_at = ?,
				metadata_indexed = CASE WHEN ? THEN 1 WHEN asset_id <> ? OR size_bytes <> ? OR sha256 <> ? THEN 0 ELSE metadata_indexed END,
				origin_dir = CASE WHEN ? <> '' THEN ? ELSE origin_dir END
			WHERE id = ?
		`, assetID, item.SizeBytes, item.SHA256, item.LocalVersion,
			md5Val, item.LocalVersion, item.SHA256, md5Val,
			item.PerceptualHash, item.Width, item.Height, item.QualityScore,
			storageClass, storageClass,
			restoreStatus, restoreStatus,
			now,
			item.Metadata != nil, assetID, item.SizeBytes, item.SHA256, originDir, originDir, replicaID)
		if err != nil {
			return "", "", false, fmt.Errorf("update replica: %w", err)
		}
	}

	if stmts != nil {
		stmts.pendingOrigins = append(stmts.pendingOrigins, pendingOrigin{
			id:         stmts.nextID("org"),
			assetID:    assetID,
			sourceID:   item.SourceID,
			originDir:  originDir,
			originName: item.OriginalName,
			now:        now,
		})
		if len(stmts.pendingOrigins) >= 100 {
			if err = stmts.flushOrigins(db); err != nil {
				return "", "", false, fmt.Errorf("upsert asset origin: %w", err)
			}
		}
	} else {
		if _, err = db.sql.Exec(sqlUpsertOrigin, newID("org"), assetID, item.SourceID, originDir, item.OriginalName, now); err != nil {
			return "", "", false, fmt.Errorf("upsert asset origin: %w", err)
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
		ORDER BY `+canonicalOrderSQL+`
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
			if stmts != nil {
				_, _ = stmts.insertRuleTag.Exec(assetID, tag, now)
			} else {
				_, _ = db.sql.Exec(sqlInsertRuleTag, assetID, tag, now)
			}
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

// ListSourceStats computes per-source indexed total, unique, contributed, duplicate,
// exclusive asset counts, and total bytes across active replicas in a single-pass CTE.
func (db *DB) ListSourceStats() (map[string]domain.SourceStats, error) {
	rows, err := db.sql.Query(`
		WITH active_reps AS (
			SELECT asset_id, source_id, size_bytes,
			       FIRST_VALUE(source_id) OVER (PARTITION BY asset_id ORDER BY rowid ASC) AS first_source_id,
			       MIN(source_id) OVER (PARTITION BY asset_id) AS min_source_id,
			       MAX(source_id) OVER (PARTITION BY asset_id) AS max_source_id
			FROM replicas
			WHERE status = 'active'
		)
		SELECT source_id,
		       COUNT(*) AS total_items,
		       COUNT(DISTINCT asset_id) AS unique_assets,
		       COUNT(DISTINCT CASE WHEN first_source_id = source_id THEN asset_id END) AS contributed_assets,
		       COUNT(DISTINCT CASE WHEN min_source_id = max_source_id THEN asset_id END) AS exclusive_assets,
		       COALESCE(SUM(size_bytes), 0) AS total_bytes
		FROM active_reps
		GROUP BY source_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]domain.SourceStats)
	for rows.Next() {
		var sourceID string
		var st domain.SourceStats
		if err := rows.Scan(
			&sourceID,
			&st.TotalItems,
			&st.UniqueAssets,
			&st.ContributedAssets,
			&st.ExclusiveAssets,
			&st.TotalBytes,
		); err != nil {
			return nil, err
		}
		st.DuplicateItems = st.TotalItems - st.ContributedAssets
		if st.DuplicateItems < 0 {
			st.DuplicateItems = 0
		}
		out[sourceID] = st
	}
	return out, rows.Err()
}

func (db *DB) ListDuplicateClusters() ([]domain.DedupeCluster, error) {
	return db.ListDuplicateClustersForAsset("")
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

func isValidAssetCategory(category domain.AssetCategory) bool {
	switch category {
	case domain.CategoryFamily, domain.CategoryNonPhoto, domain.CategoryScreenshot, domain.CategoryUnclassified:
		return true
	default:
		return false
	}
}

// BatchSetAssetCategory validates category and updates multiple assets inside one atomic batch transaction.
func (db *DB) BatchSetAssetCategory(assetIDs []string, category domain.AssetCategory) (int, error) {
	if !isValidAssetCategory(category) {
		return 0, fmt.Errorf("invalid category: %s", category)
	}
	uniqueIDs := normalizeAssetIDs(assetIDs)
	if len(uniqueIDs) == 0 {
		return 0, nil
	}
	updated := 0
	err := db.WithBatchTx(func() error {
		stmt, err := db.sql.Prepare(`UPDATE assets SET category = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, id := range uniqueIDs {
			res, err := stmt.Exec(string(category), id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			updated += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// AssetTriageMeta summarizes category and device-attribution fields for batch lookups.
type AssetTriageMeta struct {
	Category      domain.AssetCategory
	HandledBy     string
	HandledAction string
	HandledAt     string
}

// RecordAssetHandledBy merges device-attribution metadata into assets.photo_metadata without overwriting EXIF/GPS fields.
func (db *DB) RecordAssetHandledBy(assetID, handledBy, handledAction string) error {
	assetID = strings.TrimSpace(assetID)
	handledBy = strings.TrimSpace(handledBy)
	if assetID == "" || handledBy == "" {
		return nil
	}
	db.photoMu.Lock()
	defer db.photoMu.Unlock()
	var rawMeta sql.NullString
	if err := db.sql.QueryRow(`SELECT photo_metadata FROM assets WHERE id = ?`, assetID).Scan(&rawMeta); err != nil {
		return err
	}
	meta := map[string]any{}
	if rawMeta.Valid && strings.TrimSpace(rawMeta.String) != "" && strings.TrimSpace(rawMeta.String) != "{}" {
		_ = json.Unmarshal([]byte(rawMeta.String), &meta)
	}
	meta["handled_by"] = handledBy
	if strings.TrimSpace(handledAction) != "" {
		meta["handled_action"] = strings.TrimSpace(handledAction)
	}
	meta["handled_at"] = time.Now().UTC().Format(time.RFC3339)
	encoded, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = db.sql.Exec(`UPDATE assets SET photo_metadata = ? WHERE id = ?`, string(encoded), assetID)
	return err
}

// GetAssetTriageMeta returns category and device-attribution metadata for a batch of asset IDs.
func (db *DB) GetAssetTriageMeta(assetIDs []string) (map[string]AssetTriageMeta, error) {
	out := make(map[string]AssetTriageMeta, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(assetIDs))
	args := make([]any, len(assetIDs))
	for i, id := range assetIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := db.sql.Query(
		`SELECT id, category, photo_metadata FROM assets WHERE id IN (`+strings.Join(placeholders, ",")+`)`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, cat string
		var rawMeta sql.NullString
		if err := rows.Scan(&id, &cat, &rawMeta); err != nil {
			continue
		}
		info := AssetTriageMeta{Category: domain.AssetCategory(cat)}
		if rawMeta.Valid && strings.TrimSpace(rawMeta.String) != "" && strings.TrimSpace(rawMeta.String) != "{}" {
			var pm domain.PhotoMetadata
			if json.Unmarshal([]byte(rawMeta.String), &pm) == nil {
				info.HandledBy = pm.HandledBy
				info.HandledAction = pm.HandledAction
				info.HandledAt = pm.HandledAt
			}
		}
		out[id] = info
	}
	return out, nil
}

func (db *DB) GetReplicaByID(replicaID string) (domain.Replica, error) {
	return db.GetReplicaByIDContext(context.Background(), replicaID)
}

func (db *DB) GetReplicaByIDContext(ctx context.Context, replicaID string) (domain.Replica, error) {
	var rep domain.Replica
	var discStr string
	err := db.sql.QueryRowContext(ctx, `
		SELECT id, asset_id, source_id, uri, COALESCE(origin_dir, ''), original_name, size_bytes, sha256, COALESCE(md5, ''), perceptual_hash, width, height, quality_score, status, COALESCE(storage_class, ''), COALESCE(restore_status, ''), discovered_at
		FROM replicas WHERE id = ?
	`, replicaID).Scan(
		&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName, &rep.SizeBytes,
		&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status, &rep.StorageClass, &rep.RestoreStatus, &discStr,
	)
	if err == nil {
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
	}
	return rep, err
}

func (db *DB) Summary() (domain.LedgerSummary, error) {
	library, err := db.librarySummary()
	if err != nil {
		return domain.LedgerSummary{}, err
	}
	summary := domain.LedgerSummary{
		Library:      library,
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

	// Family snapshots carry content hashes but the other device is not
	// locally verifiable. Count these matches in the family summary only.
	err = db.sql.QueryRow(`
		WITH local_groups AS (`+exactGroupSQL("")+`),
		device_groups AS (
			SELECT r.asset_id FROM replicas r JOIN assets a ON a.id = r.asset_id
			WHERE `+indexedPathFilter+` AND r.asset_id IN (
				SELECT asset_id FROM replicas WHERE status='active' AND uri LIKE 'device://%'
			) AND (instr(r.uri, '://') = 0 OR r.uri LIKE 'device://%')
			GROUP BY r.asset_id HAVING COUNT(DISTINCT r.uri) > 1 AND MIN(r.size_bytes) = MAX(r.size_bytes)
		)
		SELECT (SELECT COUNT(*) FROM (SELECT asset_id FROM local_groups UNION SELECT asset_id FROM device_groups)),
		       COUNT(*), COALESCE(SUM((cnt - 1) * file_size), 0)
		FROM local_groups
	`).Scan(&summary.DuplicateGroups, &summary.LocalDuplicateGroups, &summary.ReclaimableByte)
	if err != nil {
		return summary, err
	}
	if bd, bdErr := db.DedupeBreakdown(""); bdErr == nil {
		summary.DedupeBreakdown = &bd
	}

	members, err := db.ListMembers()
	if err == nil {
		summary.Members = members
	}
	sources, err := db.ListSources()
	if err == nil {
		statsBySource, statsErr := db.ListSourceStats()
		if statsErr != nil {
			return summary, statsErr
		}
		for i := range sources {
			st := statsBySource[sources[i].ID]
			sources[i].Stats = &st
		}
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

type CleanupLog struct {
	BatchID        string    `json:"batch_id,omitempty"`
	ArchiveTrashed bool      `json:"archive_trashed,omitempty"`
	DeletionScope  string    `json:"deletion_scope"`
	LocalState     string    `json:"local_state,omitempty"`
	CloudState     string    `json:"cloud_state,omitempty"`
	MarkedAt       string    `json:"marked_at,omitempty"`
	ID             string    `json:"id"`
	ReplicaID      string    `json:"replica_id"`
	AssetID        string    `json:"asset_id"`
	OriginalName   string    `json:"original_name"`
	OriginalURI    string    `json:"original_uri"`
	TrashedURI     string    `json:"trashed_uri"`
	SizeBytes      int64     `json:"size_bytes"`
	Reason         string    `json:"reason"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

// A move changes the status of every index entry for the same asset and
// path. Update those entries, the canonical choice and the log atomically.
func (db *DB) recordLocationChange(entry CleanupLog, restore bool) error {
	db.mu.Lock()
	defer db.mu.Unlock()
	tx, err := db.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, after := "active", "trashed"
	if restore {
		before, after = after, before
	}
	result, err := tx.Exec(`UPDATE replicas SET status = ?
		WHERE asset_id = ? AND uri = ? AND status = ?
		AND EXISTS (SELECT 1 FROM replicas WHERE id = ? AND asset_id = ? AND uri = ? AND status = ?)`,
		after, entry.AssetID, entry.OriginalURI, before, entry.ReplicaID, entry.AssetID, entry.OriginalURI, before)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("replica changed before cleanup was recorded")
	}
	if restore {
		_, err = tx.Exec("UPDATE cleanup_logs SET status = 'restored' WHERE id = ?", entry.ID)
	} else {
		_, err = tx.Exec(`
			INSERT INTO cleanup_logs(id, replica_id, asset_id, original_name, original_uri, trashed_uri, size_bytes, reason, status, created_at, batch_id)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, 'trashed', ?, ?)
		`, entry.ID, entry.ReplicaID, entry.AssetID, entry.OriginalName, entry.OriginalURI, entry.TrashedURI, entry.SizeBytes, entry.Reason, entry.CreatedAt.Format(time.RFC3339), entry.BatchID)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE assets SET canonical_replica_id = COALESCE((
		SELECT r.id FROM replicas r JOIN sources s ON s.id = r.source_id
		WHERE r.asset_id = ? AND r.status = 'active'
		ORDER BY r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC, r.rowid
		LIMIT 1), '') WHERE id = ?`, entry.AssetID, entry.AssetID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// MarkReplicaTrashed records a reversible Trash move in cleanup_logs and marks the replica status='trashed'.
func (db *DB) MarkReplicaTrashed(rep domain.Replica, trashedURI, reason string) (CleanupLog, error) {
	return db.MarkReplicaTrashedInBatch(rep, trashedURI, reason, NewCleanupBatchID())
}

func NewCleanupBatchID() string { return newID("batch") }

func (db *DB) MarkReplicaTrashedInBatch(rep domain.Replica, trashedURI, reason, batchID string) (CleanupLog, error) {
	if batchID == "" {
		batchID = NewCleanupBatchID()
	}
	now := time.Now().UTC()
	entry := CleanupLog{
		BatchID:       batchID,
		DeletionScope: "replica",
		ID:            newID("cln"),
		ReplicaID:     rep.ID,
		AssetID:       rep.AssetID,
		OriginalName:  rep.OriginalName,
		OriginalURI:   rep.URI,
		TrashedURI:    trashedURI,
		SizeBytes:     rep.SizeBytes,
		Reason:        reason,
		Status:        "trashed",
		CreatedAt:     now,
	}
	if err := db.recordLocationChange(entry, false); err != nil {
		return CleanupLog{}, err
	}
	return entry, nil
}

func (db *DB) GetCleanupLogByID(logID string) (CleanupLog, error) {
	var entry CleanupLog
	entry.DeletionScope = "replica"
	var createdStr string
	err := db.sql.QueryRow(`
		SELECT id, replica_id, asset_id, original_name, original_uri, trashed_uri, size_bytes, reason, status, created_at, batch_id
		FROM cleanup_logs WHERE id = ?
	`, logID).Scan(
		&entry.ID, &entry.ReplicaID, &entry.AssetID, &entry.OriginalName, &entry.OriginalURI,
		&entry.TrashedURI, &entry.SizeBytes, &entry.Reason, &entry.Status, &createdStr, &entry.BatchID,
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
	if entry.Status == "restored" {
		return entry, nil
	}
	if err := db.recordLocationChange(entry, true); err != nil {
		return CleanupLog{}, err
	}
	entry.Status = "restored"
	return entry, nil
}

func (db *DB) ListCleanupLogs(limit int) ([]CleanupLog, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.sql.Query(`
		SELECT id, replica_id, asset_id, original_name, original_uri, trashed_uri, size_bytes, reason, status, created_at, batch_id
		FROM cleanup_logs
		WHERE status = 'trashed'
        ORDER BY COALESCE((SELECT e.scope <> 'replica' FROM archive_deletion_events e
            WHERE e.log_id=cleanup_logs.id ORDER BY e.revision DESC LIMIT 1),0) DESC, created_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CleanupLog{}
	for rows.Next() {
		var entry CleanupLog
		entry.DeletionScope = "replica"
		var createdStr string
		if err := rows.Scan(
			&entry.ID, &entry.ReplicaID, &entry.AssetID, &entry.OriginalName, &entry.OriginalURI,
			&entry.TrashedURI, &entry.SizeBytes, &entry.Reason, &entry.Status, &createdStr, &entry.BatchID,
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

// InitSetting remembers a default without overwriting a concurrent user choice.
func (db *DB) InitSetting(key, value string) error {
	_, err := db.sql.Exec(`INSERT INTO app_settings(key, value, updated_at)
		VALUES (?, ?, ?) ON CONFLICT(key) DO NOTHING`, key, value, time.Now().UTC().Format(time.RFC3339))
	return err
}

// ReplaceSettingIfUnchanged migrates a legacy setting without racing a newer choice.
func (db *DB) ReplaceSettingIfUnchanged(key, oldValue, value string) error {
	_, err := db.sql.Exec(`UPDATE app_settings SET value=?,updated_at=? WHERE key=? AND value=?`, value, time.Now().UTC().Format(time.RFC3339), key, oldValue)
	return err
}
