// Package albums owns a private, local-only index. It contains no file paths
// and is deliberately separate from the family ledger and its snapshots.
package albums

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
	// Protect the anchor cache through commit. Queries use the database,
	// never the cache. Only one connection is needed for this local index.
	mu      sync.Mutex
	version int64
	anchors []anchor
}

type Face struct {
	Box    [4]float64 `json:"box"` // x, y, width, height relative to the oriented image
	Vector []float32  `json:"vector"`
}

type Person struct {
	ID, Name, AssetID string
	Count             int
	Box               [4]float64
}

type Hit struct {
	AssetID, FaceID string
	Box             [4]float64
	Score           float64
}

var (
	errInvalid = errors.New("invalid photo index input")
	errStale   = errors.New("photo index selection is no longer valid")
	errUnsafe  = errors.New("unsafe private index path")
)

const schema = `
CREATE TABLE IF NOT EXISTS images (
    asset_id TEXT PRIMARY KEY,
    sha TEXT NOT NULL,
    vector BLOB NOT NULL CHECK(length(vector)=3072)
);
CREATE TABLE IF NOT EXISTS people (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    anchor_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS faces (
    id TEXT PRIMARY KEY,
    asset_id TEXT NOT NULL REFERENCES images(asset_id) ON DELETE CASCADE,
    person_id TEXT NOT NULL REFERENCES people(id),
    x REAL NOT NULL, y REAL NOT NULL, w REAL NOT NULL, h REAL NOT NULL,
    vector BLOB NOT NULL CHECK(length(vector)=512),
    UNIQUE (person_id, asset_id)
);
CREATE INDEX IF NOT EXISTS faces_asset ON faces(asset_id);
CREATE VIEW IF NOT EXISTS representatives AS
    SELECT f.id,f.person_id,f.vector FROM people p JOIN faces f
    ON f.rowid=COALESCE(
        (SELECT rowid FROM faces WHERE id=p.anchor_id AND person_id=p.id),
        (SELECT min(rowid) FROM faces WHERE person_id=p.id));
`

// Open requires an absolute path inside a directory reserved exclusively for
// the private index. The caller selects a new filename for each model version.
func Open(path string) (*Store, error) {
	// Apply privacy and cascade settings on every connection, including
	// replacements after a canceled transaction.
	params := url.Values{"_pragma": {
		"busy_timeout(5000)", "foreign_keys(ON)", "secure_delete(ON)",
		"temp_store(MEMORY)", "journal_mode(DELETE)",
	}}
	if path != ":memory:" {
		if err := prepareFile(path); err != nil {
			return nil, err
		}
		// Escape literal '?' and '#' in the file path before passing it to SQLite.
		p := filepath.ToSlash(path)
		if runtime.GOOS == "windows" {
			p = "/" + p
		}
		params.Set("mode", "rw")
		path = (&url.URL{Scheme: "file", Path: p}).String()
	}
	db, err := sql.Open("sqlite", path+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func prepareFile(path string) error {
	dir := filepath.Dir(path)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(dir) == dir {
		return errUnsafe
	}
	for p := dir; p != filepath.Dir(p); p = filepath.Dir(p) {
		// macOS gives callers paths under /var/folders and /tmp, both
		// system links to /private. Never trust a user directory link.
		if runtime.GOOS == "darwin" && p != dir && (p == "/var" || p == "/tmp") {
			continue
		}
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !st.IsDir() || (p == dir && st.Mode()&os.ModeSticky != 0) {
			return errUnsafe
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		st, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return errUnsafe
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchors = nil
	return s.db.Close()
}

func (s *Store) Indexed(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT asset_id,sha FROM images")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var id, sha string
		if err := rows.Scan(&id, &sha); err != nil {
			return nil, err
		}
		out[id] = sha
	}
	return out, rows.Err()
}

// Put commits the image and all face decisions together. A retry for the same
// content must not disturb names, corrections, or stable face IDs.
func (s *Store) Put(ctx context.Context, assetID, sha string, vector []float32, faces []Face) error {
	if assetID == "" || sha == "" || !unit(vector, imageDim) || len(faces) > 256 {
		return errInvalid
	}
	for _, f := range faces {
		x, y, w, h := f.Box[0], f.Box[1], f.Box[2], f.Box[3]
		if !(x >= 0 && y >= 0 && w > 0 && h > 0 && x+w <= 1.000001 && y+h <= 1.000001) || !unit(f.Vector, faceDim) {
			return errInvalid
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRowContext(ctx, "SELECT sha FROM images WHERE asset_id=?", assetID).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old == sha {
		return nil
	}
	if old != "" {
		// Remove all prior face evidence before matching the replacement.
		s.anchors = nil
		if _, err := tx.ExecContext(ctx, "DELETE FROM images WHERE asset_id=?", assetID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM people WHERE NOT EXISTS (SELECT 1 FROM faces WHERE person_id=people.id)"); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO images(asset_id,sha,vector) VALUES(?,?,?)", assetID, sha, pack(vector)); err != nil {
		return err
	}
	if len(faces) == 0 {
		return tx.Commit()
	}
	anchors, version, err := s.loadAnchors(ctx, tx)
	if err != nil {
		return err
	}
	assigned := match(faces, anchors)
	for i, f := range faces {
		person := assigned[i]
		if person == "" {
			person = rand.Text()
			if _, err := tx.ExecContext(ctx, "INSERT INTO people(id) VALUES(?)", person); err != nil {
				return err
			}
			anchors = append(anchors, anchor{person, [faceDim]float32(f.Vector)})
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO faces(id,asset_id,person_id,x,y,w,h,vector)
             VALUES(?,?,?,?,?,?,?,?)`, rand.Text(), assetID, person, f.Box[0], f.Box[1], f.Box[2], f.Box[3], pack(f.Vector)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.anchors, s.version = anchors, version
	return nil
}

// Rename accepts a user-supplied display name only. Giving two albums the
// same name never merges their faces.
func (s *Store) Rename(ctx context.Context, personID, name string) error {
	name = strings.TrimSpace(name)
	if personID == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 40 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errInvalid
	}
	res, err := s.db.ExecContext(ctx, "UPDATE people SET name=? WHERE id=?", name, personID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errStale
	}
	return nil
}

// Split moves only the selected face. Replaying a stale correction, or
// splitting the only member of an album, must leave all names intact.
func (s *Store) Split(ctx context.Context, personID, faceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := rand.Text()
	if _, err := tx.ExecContext(ctx, "INSERT INTO people(id) VALUES(?)", id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE faces SET person_id=? WHERE id=? AND person_id=?
       AND EXISTS (SELECT 1 FROM faces WHERE person_id=? AND id<>?)`, id, faceID, personID, personID, faceID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errStale
	}
	s.anchors = nil
	return tx.Commit()
}

// Merge is only for a user-confirmed correction. Keep the target anchor
// even if the source was indexed earlier. Never overwrite a conflicting
// name or collapse two distinct faces in a single photograph.
func (s *Store) Merge(ctx context.Context, targetID, sourceID string) error {
	if targetID == sourceID || targetID == "" || sourceID == "" {
		return errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var target, source, keep string
	var overlap bool
	err = tx.QueryRowContext(ctx, `SELECT t.name,s.name,r.id,
	    EXISTS(SELECT 1 FROM faces a JOIN faces b USING(asset_id)
	           WHERE a.person_id=t.id AND b.person_id=s.id)
	    FROM people t JOIN representatives r ON r.person_id=t.id
	    CROSS JOIN people s WHERE t.id=? AND s.id=?`, targetID, sourceID).Scan(&target, &source, &keep, &overlap)
	if errors.Is(err, sql.ErrNoRows) {
		return errStale
	}
	if err != nil {
		return err
	}
	if overlap || (target != "" && source != "" && target != source) {
		return errInvalid
	}
	if target == "" {
		target = source
	}
	if _, err := tx.ExecContext(ctx, "UPDATE people SET name=?,anchor_id=? WHERE id=?", target, keep, targetID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE faces SET person_id=? WHERE person_id=?", targetID, sourceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM people WHERE id=?", sourceID); err != nil {
		return err
	}
	s.anchors = nil
	return tx.Commit()
}

func (s *Store) Clear(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM images; DELETE FROM people;"); err != nil {
		return err
	}
	s.anchors = nil
	return tx.Commit()
}
