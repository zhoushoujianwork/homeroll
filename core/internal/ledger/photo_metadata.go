package ledger

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// Extraction progress is per replica, since e.g. only the Takeout copy may
// have a sidecar. The merged fields belong to the asset, independent of which
// copy wins canonical selection. metadata_indexed = 0 means pending, 1 means
// read (even if empty), and -1 excludes legacy links until a regular file
// replaces them. GetReplicaQuickCheck must not reuse a link's stored size.
func (db *DB) migratePhotoMetadata() error {
	return db.WithBatchTx(func() error {
		var legacy bool
		if err := db.sql.QueryRow(`SELECT NOT EXISTS (SELECT 1 FROM pragma_table_info('assets') WHERE name='photo_metadata')`).Scan(&legacy); err != nil {
			return err
		}
		if err := db.ensureColumn("assets", "photo_metadata", "TEXT NOT NULL DEFAULT '{}'"); err != nil {
			return err
		}
		if err := db.ensureColumn("replicas", "metadata_indexed", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if legacy {
			// Older releases labeled PhotoKit creationDate and Takeout JSON
			// timestamps as EXIF. Correct only unambiguous single-source assets.
			_, err := db.sql.Exec(`
				UPDATE assets AS a SET date_source = CASE
					WHEN rsrc.kind='apple-photos' THEN 'photokit' ELSE 'takeout' END
				FROM (
					SELECT r.asset_id, MIN(s.kind) AS kind
					FROM replicas r JOIN sources s ON s.id=r.source_id
					WHERE r.status='active'
					GROUP BY r.asset_id
					HAVING MIN(s.kind)=MAX(s.kind) AND MIN(s.kind) IN ('apple-photos','google-photos')
				) rsrc WHERE rsrc.asset_id=a.id AND a.date_source='exif'`)
			if err != nil {
				return err
			}
		}
		_, err := db.sql.Exec(`CREATE INDEX IF NOT EXISTS idx_replica_metadata_pending
			ON replicas(id) WHERE metadata_indexed=0 AND status='active'`)
		return err
	})
}

var ErrMetadataStale = errors.New("replica changed or already indexed")

type MetadataCandidate struct {
	Width, Height                   int
	ReplicaID, AssetID, URI, SHA256 string
	SizeBytes                       int64
	Kind                            domain.SourceKind
}

// Restrict the queue to native absolute paths. In particular, a remote
// snapshot may have SourceLocal but its replicas use device:// URIs.
func pendingMetadataSQL() string {
	absolute := `substr(r.uri,1,1)='/' AND substr(r.uri,1,2)<>'//'`
	if runtime.GOOS == "windows" {
		absolute = `r.uri GLOB '[A-Za-z]:[\/]*'`
	}
	return ` FROM replicas r JOIN sources s ON s.id=r.source_id
		WHERE r.status='active' AND r.metadata_indexed=0
		AND s.kind IN ('local','yike-import','google-photos')
		AND instr(s.location,'://')=0 AND instr(r.uri,'://')=0 AND ` + absolute
}

func (db *DB) PendingPhotoMetadataCount() (int, error) {
	var n int
	err := db.sql.QueryRow(`SELECT COUNT(*)` + pendingMetadataSQL()).Scan(&n)
	return n, err
}

// SkipMetadataLink retires only the observed pending replica. An intervening
// scan that indexed a replacement file takes precedence over this update.
func (db *DB) SkipMetadataLink(c MetadataCandidate) error {
	_, err := db.sql.Exec(`UPDATE replicas SET metadata_indexed=-1 WHERE id=(SELECT r.id`+
		pendingMetadataSQL()+` AND r.id=? AND r.asset_id=? AND r.uri=? AND r.sha256=? AND r.size_bytes=? AND s.kind=?)`,
		c.ReplicaID, c.AssetID, c.URI, c.SHA256, c.SizeBytes, c.Kind)
	return err
}

func (db *DB) PendingAppleMetadataCount() (int, error) {
	var n int
	err := db.sql.QueryRow(`SELECT COUNT(*) FROM replicas r JOIN sources s ON s.id=r.source_id
		WHERE r.status='active' AND r.metadata_indexed=0 AND s.kind='apple-photos'
		AND r.uri LIKE 'apple-photos://%'`).Scan(&n)
	return n, err
}

func (db *DB) PendingPhotoMetadata(afterID string, limit int) ([]MetadataCandidate, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := db.sql.Query(`SELECT r.id, r.asset_id, r.uri, r.sha256, r.size_bytes, s.kind, r.width, r.height`+
		pendingMetadataSQL()+` AND r.id > ? ORDER BY r.id LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MetadataCandidate{}
	for rows.Next() {
		var c MetadataCandidate
		if err := rows.Scan(&c.ReplicaID, &c.AssetID, &c.URI, &c.SHA256, &c.SizeBytes, &c.Kind, &c.Width, &c.Height); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func datePriority(source domain.DateSource) int {
	switch source {
	case domain.DateSourceEXIF, domain.DateSourceQuickTime, domain.DateSourcePhotoKit:
		return 4
	case domain.DateSourceTakeout:
		return 3
	case domain.DateSourceFilename:
		return 2
	case domain.DateSourceMTime:
		return 1
	}
	return 0
}

// Preserve independent evidence across replicas. Never join the latitude of
// one record with the longitude, altitude or place of a different record.
func enrichMetadata(old *domain.PhotoMetadata, m domain.PhotoMetadata, prefer bool) {
	if old.Camera == "" || (prefer && m.Camera != "") {
		old.Camera = m.Camera
	}
	if old.Lens == "" || (prefer && m.Lens != "") {
		old.Lens = m.Lens
	}
	if old.ISO == 0 || (prefer && m.ISO > 0) {
		old.ISO = m.ISO
	}
	if old.Aperture == 0 || (prefer && m.Aperture > 0) {
		old.Aperture = m.Aperture
	}
	if old.FocalLength == 0 || (prefer && m.FocalLength > 0) {
		old.FocalLength = m.FocalLength
	}
	if old.Exposure == "" || (prefer && m.Exposure != "") {
		old.Exposure = m.Exposure
	}
	if m.Favorite != nil {
		// PhotoKit records carry the current full location state, including removal.
		if old.LocationSource == "photokit" && m.Latitude == nil {
			old.Latitude, old.Longitude, old.Altitude = nil, nil, nil
			old.LocationSource, old.Place = "", ""
		}
		old.Favorite = m.Favorite
	}
	if m.Latitude != nil && m.Longitude != nil &&
		(old.Latitude == nil || old.Longitude == nil || datePriority(domain.DateSource(m.LocationSource)) >= datePriority(domain.DateSource(old.LocationSource))) {
		old.Latitude, old.Longitude, old.Altitude = m.Latitude, m.Longitude, m.Altitude
		old.LocationSource, old.Place = m.LocationSource, m.Place
	} else if old.Place == "" && old.Latitude == nil {
		old.Place = m.Place
	}
}

// SavePhotoMetadata can be called inside WithBatchTx. Recheck replica identity
// at write time, as a scan or trash operation can race with reading the file.
func (db *DB) SavePhotoMetadata(c MetadataCandidate, meta domain.PhotoMetadata, taken time.Time, source domain.DateSource) error {
	return db.mergePhotoMetadata(c.AssetID, &meta, taken, source, datePriority(source) >= 2, &c)
}

func (db *DB) mergePhotoMetadata(assetID string, meta *domain.PhotoMetadata, taken time.Time, source domain.DateSource, reliable bool, pending *MetadataCandidate) error {
	db.photoMu.Lock()
	defer db.photoMu.Unlock()
	var raw string
	var oldTaken sql.NullString
	var oldSource domain.DateSource
	var oldReliable bool
	if err := db.sql.QueryRow(`SELECT photo_metadata, capture_time, date_source, date_reliable FROM assets WHERE id=?`,
		assetID).Scan(&raw, &oldTaken, &oldSource, &oldReliable); err != nil {
		if pending != nil && errors.Is(err, sql.ErrNoRows) {
			return ErrMetadataStale
		}
		return err
	}
	var merged domain.PhotoMetadata
	if err := json.Unmarshal([]byte(raw), &merged); err != nil {
		return err
	}
	priority, previous := datePriority(source), datePriority(oldSource)
	prefer := priority > previous
	if meta != nil {
		enrichMetadata(&merged, *meta, prefer)
	}
	// Keep UTC for ordering, with the corresponding original clock and offset
	// for display and grouping. A change to the instant must replace both.
	betterClock := meta != nil && (source == domain.DateSourcePhotoKit ||
		source == domain.DateSourceFilename && oldTaken.Valid && len(oldTaken.String) >= 19 && oldTaken.String[11:19] == "00:00:00" && taken.UTC().Format("15:04:05") != "00:00:00" ||
		merged.LocalTime == "" && meta.LocalTime != "" || merged.Offset == "" && meta.Offset != "" ||
		merged.TimeBasis != "" && meta.TimeBasis == "" && meta.LocalTime != "")
	useDate := !taken.IsZero() && (prefer || !oldTaken.Valid ||
		priority == previous && (reliable && !oldReliable || betterClock))
	if useDate {
		merged.LocalTime, merged.Offset, merged.TimeBasis = "", "", ""
		if meta != nil {
			merged.LocalTime, merged.Offset, merged.TimeBasis = meta.LocalTime, meta.Offset, meta.TimeBasis
		}
	}
	out, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	guard := ""
	var identity []any
	if pending != nil {
		guard = pendingMetadataSQL() + ` AND r.id=? AND r.asset_id=? AND r.uri=? AND r.sha256=? AND r.size_bytes=? AND s.kind=?`
		identity = []any{pending.ReplicaID, assetID, pending.URI, pending.SHA256, pending.SizeBytes, pending.Kind}
	}
	if useDate || string(out) != raw {
		if useDate {
			oldTaken = sql.NullString{String: taken.UTC().Format(time.RFC3339), Valid: true}
			oldSource, oldReliable = source, reliable
		}
		query := `UPDATE assets SET photo_metadata=?, capture_time=?, date_source=?, date_reliable=? WHERE id=?`
		args := []any{string(out), oldTaken, oldSource, oldReliable, assetID}
		if pending != nil {
			query += ` AND EXISTS (SELECT 1` + guard + `)`
			args = append(args, identity...)
		}
		if _, err := db.sql.Exec(query, args...); err != nil {
			return err
		}
	}
	if pending == nil {
		return nil
	}
	// Mark completion last. If interrupted, the remaining work is idempotent.
	width, height := meta.DisplaySize(pending.Width, pending.Height)
	res, err := db.sql.Exec(`UPDATE replicas SET metadata_indexed=1,width=?,height=? WHERE id=(SELECT r.id`+guard+`)`, append([]any{width, height}, identity...)...)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil {
		return err
	} else if count != 1 {
		return fmt.Errorf("%w: %s", ErrMetadataStale, pending.ReplicaID)
	}
	return nil
}
