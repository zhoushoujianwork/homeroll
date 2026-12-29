package server

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

func (s *Server) archiveResultThumbRoutes() {
	// Limit concurrent full-resolution decodes and external poster conversions.
	slots := make(chan struct{}, 2)
	s.mux.HandleFunc("GET /api/archive/results/thumb", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			http.Error(w, "仅允许本机访问", http.StatusForbidden)
			return
		}
		ctx := r.Context()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return
		}
		rec, err := s.db.LocalArchiveResult(ctx, r.URL.Query().Get("record_id"))
		if err != nil || !ledger.ValidTierArchivePath(rec.TargetLocation, rec.PrimarySHA256, rec.DestRelPath, rec.DestAbsPath) || !s.resultTargetOnline(rec.TargetLocation) {
			http.NotFound(w, r)
			return
		}
		// A removable drive may have been replaced since the row was recorded.
		root, err := filepath.EvalSymlinks(rec.TargetLocation)
		path, resolveErr := filepath.EvalSymlinks(rec.DestAbsPath)
		info, statErr := os.Lstat(rec.DestAbsPath)
		if err != nil || resolveErr != nil || path != filepath.Join(root, rec.DestRelPath) || statErr != nil || !info.Mode().IsRegular() || info.Size() != rec.WrittenBytes {
			http.NotFound(w, r)
			return
		}
		display, _, err := media.ResolveDisplayMediaContext(ctx, path, rec.PrimarySHA256)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		data, err := media.ReviewThumbnailContext(ctx, display)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(data)
	})
}

func (s *Server) resultTargetOnline(root string) bool {
	state, err := s.loadTierState()
	if err != nil || len(state.Layout.Levels) == 0 {
		return false
	}
	bottom := state.Layout.Levels[len(state.Layout.Levels)-1]
	for _, n := range state.Nodes {
		if n.Location == root && n.Kind == string(domain.SourceLocal) && n.Online && n.CanTarget && slices.Contains(bottom, n.ID) {
			return true
		}
	}
	return false
}
