package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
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

// Preview needs one verified stream, not a full integrity report. Never
// reuse a previous verification or wake a second disk after success.
func firstLiveCopy(ctx context.Context, copies []ledger.CopyLocation, verify func(ledger.CopyLocation) bool) []ledger.CopyLocation {
	for _, loc := range copies {
		if ctx.Err() != nil {
			break
		}
		if loc.ReplicaID == "" || loc.SourceKind == domain.SourceS3OSS || !filepath.IsAbs(loc.URI) || strings.Contains(loc.URI, "://") {
			continue
		}
		if verify(loc) {
			loc.Status = "verified"
			return []ledger.CopyLocation{loc}
		}
	}
	return []ledger.CopyLocation{}
}

func (s *Server) assetCopies(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !allowedOrigin(r.Header.Get("Origin")) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许的请求来源"})
		return
	}
	ctx := r.Context()
	live := r.URL.Query().Get("purpose") == "live"
	lookup := s.db.CopyLocations
	if live {
		lookup = s.db.LiveCopyCandidates
	}
	trace, err := lookup(ctx, r.PathValue("asset_id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "未找到这项照片或视频"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取文件位置"})
		return
	}
	if live {
		trace.Copies = firstLiveCopy(ctx, trace.Copies, func(loc ledger.CopyLocation) bool {
			return locationStatus(ctx, loc.URI, loc.SizeBytes, trace.SHA256, false) == "verified"
		})
		if ctx.Err() == nil {
			writeJSON(w, http.StatusOK, trace)
		}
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
