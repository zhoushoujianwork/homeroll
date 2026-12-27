package albums

import (
	"context"
	"database/sql"
	"sort"
	"strings"
)

// FaceCounts looks up the semantic shortlist only. The search UI never
// needs biometric vectors or the identities of other people in a frame.
func (s *Store) FaceCounts(ctx context.Context, hits []Hit) (map[string]int, error) {
	counts := map[string]int{}
	if len(hits) == 0 {
		return counts, nil
	}
	args := make([]any, len(hits))
	for i, h := range hits {
		args[i] = h.AssetID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT asset_id,count(*) FROM faces WHERE asset_id IN (`+
		strings.Repeat("?,", len(args)-1)+"?) GROUP BY asset_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	return counts, rows.Err()
}

// People never returns a name or cover for a group with no remaining
// eligible image. Pick the largest visible crop, not a stale anchor.
func (s *Store) People(ctx context.Context, valid map[string]string) ([]Person, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.name,i.asset_id,i.sha,f.x,f.y,f.w,f.h
       FROM faces f JOIN people p ON p.id=f.person_id JOIN images i ON i.asset_id=f.asset_id
       ORDER BY f.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make(map[string]int)
	out := []Person{}
	for rows.Next() {
		var p Person
		var sha string
		if err := rows.Scan(&p.ID, &p.Name, &p.AssetID, &sha, &p.Box[0], &p.Box[1], &p.Box[2], &p.Box[3]); err != nil {
			return nil, err
		}
		if valid[p.AssetID] != sha {
			continue
		}
		idx, ok := groups[p.ID]
		if !ok {
			groups[p.ID] = len(out)
			p.Count = 1
			out = append(out, p)
			continue
		}
		prior := &out[idx]
		prior.Count++
		if p.Box[2]*p.Box[3] > prior.Box[2]*prior.Box[3] {
			prior.AssetID, prior.Box = p.AssetID, p.Box
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Name == "") != (out[j].Name == "") {
			return out[i].Name != ""
		}
		return out[i].Count > out[j].Count
	})
	return out, nil
}

// Find accepts a person, a normalized text embedding, or both. A limit of
// zero returns all hits. Person-only browsing avoids reading image vectors.
// The server can then apply its capture-time sort using the current ledger.
func (s *Store) Find(ctx context.Context, valid map[string]string, personID string, query []float32, limit int) ([]Hit, error) {
	if limit < 0 || (personID == "" && query == nil) || (query != nil && !unit(query, imageDim)) {
		return nil, errInvalid
	}
	fields, from, vector := "'',0,0,0,0", "images i", "i.vector"
	var args []any
	if personID != "" {
		fields = "f.id,f.x,f.y,f.w,f.h"
		from = "faces f JOIN images i ON i.asset_id=f.asset_id WHERE f.person_id=?"
		args = append(args, personID)
	}
	if query == nil {
		vector = "NULL"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT i.asset_id,i.sha,`+fields+","+vector+" FROM "+from+" ORDER BY i.rowid", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	var v [imageDim]float32
	for rows.Next() {
		var h Hit
		var sha string
		var b sql.RawBytes
		if err := rows.Scan(&h.AssetID, &sha, &h.FaceID, &h.Box[0], &h.Box[1], &h.Box[2], &h.Box[3], &b); err != nil {
			return nil, err
		}
		if valid[h.AssetID] != sha {
			continue
		}
		if query != nil {
			if err := unpack(v[:], b); err != nil {
				return nil, err
			}
			h.Score = dot(v[:], query)
		}
		out = append(out, h)
		if query == nil && len(out) == limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if query != nil {
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].Score > out[j].Score
		})
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
