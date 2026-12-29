package server

import (
	"net/http"
	"strconv"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

type archiveDisk struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Online     bool   `json:"online"`
	FreeBytes  int64  `json:"free_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	ledger.ArchiveTotals
}

type archiveResults struct {
	ledger.ArchiveResults
	Disks []archiveDisk `json:"disks"`
}

func (s *Server) archiveResults(w http.ResponseWriter, r *http.Request, state tierState) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	offset, limit := 0, 24
	var err error
	if q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
	}
	if err == nil && q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
	}
	if err != nil || offset < 0 || limit < 1 || limit > 100 {
		writeJSON(w, 400, map[string]string{"error": "无效的归档分页参数"})
		return
	}
	nodes := map[string]tierNode{}
	var sources, roots []string
	for _, n := range state.Nodes {
		if n.Kind == string(domain.SourceLocal) && n.CanTarget {
			nodes[n.ID] = n
			sources = append(sources, n.ID)
		}
	}
	disks := []archiveDisk{}
	seen := map[string]bool{}
	for _, id := range state.Layout.Levels[len(state.Layout.Levels)-1] {
		n, ok := nodes[id]
		if !ok || seen[n.Location] {
			continue
		}
		seen[n.Location] = true
		roots = append(roots, n.Location)
		disk := archiveDisk{Name: n.Name, Path: n.Location}
		if n.Online {
			disk.Online, disk.FreeBytes, disk.TotalBytes = connector.VolumeSpaceForPath(n.Location)
		}
		disks = append(disks, disk)
	}
	result, err := s.db.TierArchiveResults(r.Context(), sources, roots, offset, limit)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法读取分层归档记录"})
		return
	}
	for i, d := range disks {
		disks[i].ArchiveTotals = result.ByRoot[d.Path]
	}
	writeJSON(w, 200, archiveResults{result, disks})
}
