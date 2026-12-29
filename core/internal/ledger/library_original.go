package ledger

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

var errNoLibraryRoot = errors.New("原片库需要持久化的本机资料库")

// LibraryRoot returns the private collection for this on-disk profile, never
// an archive destination. Looking up the path does not create a directory.
func (db *DB) LibraryRoot() (string, error) {
	var path string
	if err := db.sql.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errNoLibraryRoot
	}
	if filepath.Base(path) == "ledger.db" {
		return filepath.Join(filepath.Dir(path), "Originals"), nil
	}
	return path + ".originals", nil
}

var errLibraryConflict = errors.New("原片库位置、文件或资产已变化，请重新核对")

// libraryPath checks every component below the profile's directory, including
// the library root. A symlink to a different directory must not become a source.
func libraryPath(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Clean(path) != path {
		return "", errLibraryConflict
	}
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		st, err := os.Lstat(parent)
		if err != nil || !st.IsDir() {
			return "", errLibraryConflict
		}
		if parent == root {
			break
		}
		if filepath.Dir(parent) == parent {
			return "", errLibraryConflict
		}
	}
	return NormalizeOriginDir(filepath.Dir(rel)), nil
}

// The scanner stores s3://bucket/prefix while archive-backed sources may
// use ArchiveS3Location. Both must cover the replica's exact bucket and prefix.
func libraryCloudSource(location, uri string) bool {
	if strings.HasPrefix(location, "s3://") {
		return strings.HasPrefix(uri, strings.TrimSuffix(location, "/")+"/")
	}
	u, err := url.Parse(location)
	if err != nil || (u.Scheme != "s3+https" && u.Scheme != "s3+http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	mode, rest, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if !ok || (mode != "virtual" && mode != "path") || !fs.ValidPath(rest) {
		return false
	}
	base, ok := strings.CutSuffix(rest, "/homeroll-archive")
	return ok && strings.HasPrefix(uri, "s3://"+base+"/")
}

// RegisterLibraryOriginal attaches a verified local original to its existing
// asset. The cloud replica retains its exact scan fingerprint. Neither copy
// proves that a separate backup was made, so no archive record is created.
func (db *DB) RegisterLibraryOriginal(rep domain.Replica, path, digest string) error {
	root, err := db.LibraryRoot()
	if err != nil {
		return err
	}
	dir, err := libraryPath(root, path)
	if err != nil || rep.SizeBytes <= 0 || rep.SHA256 == "" || !strings.HasPrefix(rep.URI, "s3://") {
		return errLibraryConflict
	}
	digest = strings.ToLower(digest)
	// Hash the file outside the write transaction. Recheck its identity at commit.
	file, err := media.VerifyLocalCopy(context.Background(), path, rep.SizeBytes, digest)
	if err != nil {
		return err
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	tx, err := db.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var family, member, primary, original, location string
	err = tx.QueryRow(`SELECT a.family_id, a.owner_member_id, a.primary_sha256, r.original_name, s.location
FROM replicas r JOIN assets a ON a.id=r.asset_id JOIN sources s ON s.id=r.source_id AND s.family_id=a.family_id
WHERE r.id=? AND r.asset_id=? AND r.source_id=? AND r.uri=? AND r.status='active'
 AND r.sha256=? AND r.size_bytes=? AND lower(r.md5)=lower(?)
 AND s.kind='s3-oss'`,
		rep.ID, rep.AssetID, rep.SourceID, rep.URI, rep.SHA256, rep.SizeBytes, rep.MD5).Scan(&family, &member, &primary, &original, &location)
	if errors.Is(err, sql.ErrNoRows) {
		return errLibraryConflict
	}
	if err != nil {
		return err
	}
	if !libraryCloudSource(location, rep.URI) || (primary != rep.SHA256 && primary != digest) {
		return errLibraryConflict
	}
	var conflict bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM assets WHERE family_id=? AND primary_sha256=? AND id<>?)
 OR EXISTS(SELECT 1 FROM replicas WHERE uri=? AND (asset_id<>? OR sha256<>? OR size_bytes<>? OR status<>'active'))`,
		family, digest, rep.AssetID, path, rep.AssetID, digest, rep.SizeBytes).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		return errLibraryConflict
	}

	now := time.Now().UTC().Format(time.RFC3339)
	const name = "RollMori 原片库"
	var source string
	err = tx.QueryRow(`INSERT INTO sources(id,family_id,member_id,name,kind,location,priority,read_only,config_json,last_scan_at,created_at)
 VALUES (?,?,?,?,'local',?,100,1,'{"library_originals":true}',?,?)
 ON CONFLICT(family_id,kind,location) DO UPDATE SET last_scan_at=excluded.last_scan_at
 WHERE sources.config_json='{"library_originals":true}'
 RETURNING id`, newID("src"), family, member, name, root, now, now).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		return errLibraryConflict
	}
	if err != nil {
		return err
	}
	var local string
	err = tx.QueryRow(`SELECT id FROM replicas WHERE source_id=? AND uri=?`, source, path).Scan(&local)
	if errors.Is(err, sql.ErrNoRows) {
		local = newID("rep")
		_, err = tx.Exec(sqlInsertReplica, local, rep.AssetID, source, path, dir, original, rep.SizeBytes, digest,
			rep.MD5, rep.PerceptualHash, rep.Width, rep.Height, rep.QualityScore+5, "", "", now, false)
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(sqlUpsertOrigin, newID("org"), rep.AssetID, source, dir, original, now); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE assets SET canonical_replica_id=?, primary_sha256=? WHERE id=?", local, digest, rep.AssetID); err != nil {
		return err
	}
	if _, err = libraryPath(root, path); err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(file, st) || st.Size() != file.Size() || !file.ModTime().Equal(st.ModTime()) {
		return errLibraryConflict
	}
	return tx.Commit()
}
