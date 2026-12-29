package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func (s *Server) similarPreference(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClusterID   string   `json:"cluster_id"`
		MemberIDs   []string `json:"member_ids"`
		Preferred   *string  `json:"preferred_asset_id"`
		MaxDistance int      `json:"max_distance"`
		Confirm     bool     `json:"confirm"`
	}
	// Require an explicit empty string for "clear". A missing field is not a clear.
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || json.Unmarshal(raw, &req) != nil || req.ClusterID == "" || len(req.MemberIDs) < 2 || req.Preferred == nil || req.MaxDistance < 1 || req.MaxDistance > 24 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "相似照片优选参数无效。"})
		return
	}
	err = s.db.SetSimilarPreference(r.Context(), req.MaxDistance, req.ClusterID, req.MemberIDs, *req.Preferred, req.Confirm)
	if errors.Is(err, ledger.ErrSimilarGroupChanged) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cluster_id": req.ClusterID, "preferred_asset_id": *req.Preferred, "applied": req.Confirm})
}
