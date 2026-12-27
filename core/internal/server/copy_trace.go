package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

// Only hash the requested asset on demand. A compressed archive has no
// stored output digest, so its presence cannot prove byte identity.
func locationStatus(ctx context.Context, path string, size int64, sha string, compressed bool) string {
	if !filepath.IsAbs(path) || media.IsPhotoLibraryPath(path) {
		return "unverified"
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "unavailable"
	}
	if media.IsPhotoLibraryPath(resolved) {
		return "unverified"
	}
	if compressed {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return "unavailable"
		}
		if size > 0 && st.Size() != size {
			return "changed"
		}
		return "unverified"
	}
	_, err = media.VerifyLocalCopy(ctx, path, size, sha)
	switch {
	case err == nil:
		return "verified"
	case errors.Is(err, media.ErrCopyChanged):
		return "changed"
	case errors.Is(err, media.ErrCopyUnverified):
		return "unverified"
	default:
		return "unavailable"
	}
}

func (s *Server) assetCopies(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !allowedOrigin(r.Header.Get("Origin")) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许的请求来源"})
		return
	}
	ctx := r.Context()
	trace, err := s.db.CopyLocations(ctx, r.PathValue("asset_id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "未找到这项照片或视频"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取文件位置"})
		return
	}
	for i := range trace.Copies {
		if ctx.Err() != nil {
			return
		}
		loc := &trace.Copies[i]
		loc.Status = locationStatus(ctx, loc.URI, loc.SizeBytes, trace.SHA256, false)
	}
	for i := range trace.Archives {
		if ctx.Err() != nil {
			return
		}
		loc := &trace.Archives[i]
		loc.Status = locationStatus(ctx, loc.URI, loc.SizeBytes, trace.SHA256, loc.Compressed)
	}
	writeJSON(w, http.StatusOK, trace)
}
