package ledger

// A replica can change assets when a file is replaced at the same path.
// Repair the previous asset in the same statement, even for batch ingestion.
// An empty canonical ID retains history without pointing at unrelated content.
func (db *DB) migrateLocalVersions() error {
	if err := db.ensureColumn("replicas", "local_version", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	_, err := db.sql.Exec(`CREATE TRIGGER IF NOT EXISTS reselect_previous_canonical
		AFTER UPDATE OF asset_id ON replicas
		WHEN NEW.local_version <> '' AND OLD.asset_id <> NEW.asset_id
		BEGIN
			UPDATE assets SET canonical_replica_id = COALESCE((
				SELECT r.id FROM replicas r JOIN sources s ON s.id = r.source_id
				WHERE r.asset_id = OLD.asset_id AND r.status = 'active'
				ORDER BY ` + canonicalOrderSQL + `
				LIMIT 1), '')
			WHERE id = OLD.asset_id AND canonical_replica_id = OLD.id;
		END`)
	return err
}

// LocalReplicaUnchanged only permits reuse of a previously hashed regular file.
// Pre-migration rows have no version, so their first rescan refreshes the hash.
func (db *DB) LocalReplicaUnchanged(sourceID, uri string, size int64, version string) bool {
	if version == "" {
		return false
	}
	var found bool
	err := db.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM replicas
		WHERE source_id = ? AND uri = ? AND size_bytes = ? AND local_version = ?
		  AND status = 'active' AND sha256 <> '' AND metadata_indexed >= 0)`,
		sourceID, uri, size, version).Scan(&found)
	return err == nil && found
}
