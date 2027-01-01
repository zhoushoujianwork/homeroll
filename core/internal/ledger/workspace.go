package ledger

import (
	"context"
	"database/sql"
)

// WorkspaceReady is an editing preference, never evidence of a backup.
func (db *DB) WorkspaceReady(ctx context.Context, workspace string) (map[string]string, error) {
	rows, err := db.sql.QueryContext(ctx, "SELECT asset_id,sha256 FROM workspace_ready WHERE source_id=?", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ready := map[string]string{}
	for rows.Next() {
		var id, sha string
		if err := rows.Scan(&id, &sha); err != nil {
			return nil, err
		}
		ready[id] = sha
	}
	return ready, rows.Err()
}

// Bind the update to the exact live replica checked by the planner, even if a
// scan updated the replica while its bytes were being read.
func (db *DB) MarkWorkspace(ctx context.Context, workspace, asset, sha, replica string, ready bool) error {
	if !ready {
		_, err := db.sql.ExecContext(ctx, "DELETE FROM workspace_ready WHERE source_id=? AND asset_id=? AND sha256=?", workspace, asset, sha)
		return err
	}
	res, err := db.sql.ExecContext(ctx, `INSERT INTO workspace_ready(source_id,asset_id,sha256)
		SELECT source_id,asset_id,sha256 FROM replicas
		WHERE source_id=? AND asset_id=? AND sha256=? AND id=? AND status='active'
		ON CONFLICT(source_id,asset_id) DO UPDATE SET sha256=excluded.sha256`, workspace, asset, sha, replica)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
