package ledger

import (
	"database/sql"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

func isPathUnderDir(candidate, dir string) bool {
	if candidate == "" || dir == "" {
		return false
	}
	cleanCand := filepath.Clean(candidate)
	cleanDir := filepath.Clean(dir)
	if cleanCand == cleanDir {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(cleanDir, sep) {
		cleanDir += sep
	}
	return strings.HasPrefix(cleanCand, cleanDir)
}

// PruneExcludedSourceReplicas removes stale ledger replicas from sourceID that belong to
// nested child sources or macOS Photos library bundles (.photoslibrary etc.).
// It modifies ONLY SQLite metadata (never deletes or mutates files on disk), refreshes
// canonical replicas for shared assets, and deletes orphaned assets with zero active replicas.
func (db *DB) PruneExcludedSourceReplicas(
	sourceID string,
	excludedChildRoots []string,
	prunePhotoLibraries bool,
) (removedReplicas int, removedOrphanAssets int, err error) {
	if sourceID == "" || (!prunePhotoLibraries && len(excludedChildRoots) == 0) {
		return 0, 0, nil
	}

	cleanRoots := make([]string, 0, len(excludedChildRoots))
	for _, r := range excludedChildRoots {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			cleanRoots = append(cleanRoots, filepath.Clean(trimmed))
		}
	}
	if !prunePhotoLibraries && len(cleanRoots) == 0 {
		return 0, 0, nil
	}

	type pruneTarget struct {
		replicaID string
		assetID   string
	}
	var targets []pruneTarget
	affectedAssets := make(map[string]struct{})

	rows, err := db.sql.Query(`
		SELECT id, asset_id, uri
		FROM replicas
		WHERE source_id = ? AND status = 'active'
	`, sourceID)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var repID, assetID, uri string
		if scanErr := rows.Scan(&repID, &assetID, &uri); scanErr != nil {
			_ = rows.Close()
			return 0, 0, scanErr
		}
		if strings.Contains(uri, "://") {
			continue
		}
		lowerURI := strings.ToLower(uri)
		exclude := (prunePhotoLibraries && media.IsPhotoLibraryPath(uri)) ||
			strings.HasSuffix(lowerURI, ".d.mts") ||
			strings.HasSuffix(lowerURI, ".d.cts")
		if !exclude {
			for _, root := range cleanRoots {
				if isPathUnderDir(uri, root) {
					exclude = true
					break
				}
			}
		}
		if exclude {
			targets = append(targets, pruneTarget{replicaID: repID, assetID: assetID})
			affectedAssets[assetID] = struct{}{}
		}
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	if len(targets) == 0 {
		return 0, 0, nil
	}

	err = db.WithBatchTx(func() error {
		delRep, prepErr := db.sql.Prepare(`DELETE FROM replicas WHERE id = ?`)
		if prepErr != nil {
			return prepErr
		}
		defer delRep.Close()

		for _, t := range targets {
			res, execErr := delRep.Exec(t.replicaID)
			if execErr != nil {
				return execErr
			}
			if n, _ := res.RowsAffected(); n > 0 {
				removedReplicas += int(n)
			}
		}

		// Recompute canonical_replica_id, clean stale asset_origins for this source,
		// and remove assets that have no remaining active replicas anywhere.
		for assetID := range affectedAssets {
			var remainingInSource int
			if qErr := db.sql.QueryRow(`
				SELECT COUNT(*) FROM replicas
				WHERE asset_id = ? AND source_id = ? AND status = 'active'
			`, assetID, sourceID).Scan(&remainingInSource); qErr == nil && remainingInSource == 0 {
				_, _ = db.sql.Exec(`DELETE FROM asset_origins WHERE asset_id = ? AND source_id = ?`, assetID, sourceID)
			}

			var bestReplicaID string
			qErr := db.sql.QueryRow(`
				SELECT r.id
				FROM replicas r
				JOIN sources s ON s.id = r.source_id
				WHERE r.asset_id = ? AND r.status = 'active'
				ORDER BY r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC
				LIMIT 1
			`, assetID).Scan(&bestReplicaID)
			if qErr == sql.ErrNoRows {
				var anyReplica int
				if cntErr := db.sql.QueryRow(`SELECT COUNT(*) FROM replicas WHERE asset_id = ?`, assetID).Scan(&anyReplica); cntErr == nil && anyReplica == 0 {
					if _, delErr := db.sql.Exec(`DELETE FROM assets WHERE id = ?`, assetID); delErr == nil {
						removedOrphanAssets++
					}
				} else {
					_, _ = db.sql.Exec(`UPDATE assets SET canonical_replica_id = '' WHERE id = ?`, assetID)
				}
			} else if qErr == nil && bestReplicaID != "" {
				_, _ = db.sql.Exec(`UPDATE assets SET canonical_replica_id = ? WHERE id = ?`, bestReplicaID, assetID)
			}
		}
		return nil
	})
	return removedReplicas, removedOrphanAssets, err
}
