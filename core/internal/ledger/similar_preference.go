package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

var ErrSimilarGroupChanged = errors.New("相似分组已变化，请刷新后重试。")

// Identity depends on the full set, not the comparison reference or display order.
// The IDs come from the ledger, not untrusted filenames or paths.
func preferenceKey(ids []string) string {
	slices.Sort(ids)
	data, _ := json.Marshal(ids)
	return "similar_preference:" + string(data)
}

// SimilarReview adds desktop-only choices without modifying planner or MCP inputs.
func (db *DB) SimilarReview(ctx context.Context, distance int) ([]domain.SimilarCluster, error) {
	clusters, err := db.ListSimilarClustersContext(ctx, distance)
	if err != nil || len(clusters) == 0 {
		return clusters, err
	}
	byKey := make(map[string]int, len(clusters))
	keys := make([]string, len(clusters))
	for i, c := range clusters {
		ids := make([]string, len(c.Members))
		for j, m := range c.Members {
			ids[j] = m.AssetID
		}
		keys[i] = preferenceKey(ids)
		byKey[keys[i]] = i
	}
	raw, _ := json.Marshal(keys)
	rows, err := db.sql.QueryContext(ctx, `SELECT key,value FROM app_settings WHERE key IN (SELECT value FROM json_each(?))`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, id string
		if err := rows.Scan(&key, &id); err != nil {
			return nil, err
		}
		c := &clusters[byKey[key]]
		for _, m := range c.Members {
			if m.AssetID == id {
				c.PreferredAssetID = id
				break
			}
		}
	}
	return clusters, rows.Err()
}

// Check the same grouping on both preview and confirmation. A confirmed edit
// keeps the membership check and setting update in a single SQLite snapshot.
func (db *DB) SetSimilarPreference(ctx context.Context, distance int, clusterID string, members []string, preferred string, confirm bool) error {
	if clusterID == "" || len(members) < 2 || (preferred != "" && !slices.Contains(members, preferred)) {
		return ErrSimilarGroupChanged
	}
	var q visualQuery = db.sql
	var tx *sql.Tx
	if confirm {
		var err error
		tx, err = db.sql.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		q = tx
	}
	photos, groups, err := visualGroups(ctx, q, distance)
	if err != nil {
		return err
	}
	for _, g := range groups {
		if "sim_"+photos[g[0]].assetID != clusterID || len(g) != len(members) {
			continue
		}
		ids := make([]string, len(g))
		for i, n := range g {
			ids[i] = photos[n].assetID
		}
		key := preferenceKey(ids)
		if key != preferenceKey(slices.Clone(members)) {
			return ErrSimilarGroupChanged
		}
		if !confirm {
			return nil
		}
		if preferred == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key=?`, key)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?)
   ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, preferred, time.Now().UTC().Format(time.RFC3339))
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	return ErrSimilarGroupChanged
}
