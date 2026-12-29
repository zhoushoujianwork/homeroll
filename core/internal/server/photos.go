package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

var photoDimensions = []string{"year", "month", "day", "place", "camera", "lens", "media_type", "orientation", "date_source"}

func queryFlag(q url.Values, key string) bool {
	v := strings.TrimSpace(q.Get(key))
	return v == "1" || strings.EqualFold(v, "true")
}

// Keep the group count and its paginated drill-down on the same query.
func assetOptions(q url.Values) ledger.AssetQuery {
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	opts := ledger.AssetQuery{
		CollapseLive: queryFlag(q, "collapse_live"),
		Category:     q.Get("category"), Tag: q.Get("tag"), SourceID: strings.TrimSpace(q.Get("source_id")), Query: q.Get("q"),
		ExcludeClutter: queryFlag(q, "exclude_clutter"), ExcludeArchived: queryFlag(q, "exclude_archived"), OnlyArchived: queryFlag(q, "only_archived"),
		Limit: limit, Offset: max(0, offset), Facets: map[string]string{}, IncludeMetadata: true,
	}
	for _, key := range photoDimensions {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			opts.Facets[key] = v
		}
	}
	return opts
}

func (s *Server) photoRoutes() {
	s.mux.HandleFunc("GET /api/assets/{asset_id}/copies", s.assetCopies)
	s.mux.HandleFunc("GET /api/assets", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		assets, err := s.db.SearchAssets(assetOptions(r.URL.Query()))
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"assets": assets})
	})
	s.mux.HandleFunc("GET /api/assets/groups", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		dim := q.Get("dimension")
		if !slices.Contains(photoDimensions, dim) {
			writeJSON(w, 400, map[string]string{"error": "不支持的照片分组方式"})
			return
		}
		var (
			groups []ledger.PhotoGroup
			total  int
			err    error
		)
		if queryFlag(q, "counts_only") {
			groups = []ledger.PhotoGroup{}
			total, err = s.db.CountAssets(assetOptions(q))
		} else {
			groups, err = s.db.PhotoGroups(assetOptions(q), dim)
			for _, g := range groups {
				total += g.Count
			}
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		pending, err := s.db.PendingPhotoMetadataCount()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		apple, err := s.db.PendingAppleMetadataCount()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"dimension": dim, "groups": groups, "pending": pending, "apple_pending": apple, "total": total})
	})
	s.mux.HandleFunc("POST /api/jobs/photo-metadata", func(w http.ResponseWriter, r *http.Request) {
		if !allowedOrigin(r.Header.Get("Origin")) {
			writeJSON(w, 403, map[string]string{"error": "不允许的请求来源"})
			return
		}
		job, ctx, running := s.hub.StartJob("photo_metadata", "读取拍摄信息", "all-local")
		if !running {
			go s.indexPhotos(ctx, job.ID)
		}
		writeJSON(w, http.StatusAccepted, job)
	})
}

func (s *Server) indexPhotos(ctx context.Context, id string) {
	pending, _ := s.db.PendingPhotoMetadataCount()
	limiter := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
		Kind:            hruntime.WorkloadMetadata,
		TotalItems:      pending,
		OtherActiveJobs: func() int { return s.hub.ActiveJobCount(id) },
	})
	ctx = hruntime.WithAdaptiveLimiter(ctx, limiter)

	var progress connector.MetadataProgress
	update := func(j *hruntime.ScanJob) {
		snap := limiter.Snapshot()
		j.TotalItems = progress.Total
		j.ProcessedItems = progress.Processed
		j.ScannedFiles = progress.Processed
		j.MediaIndexed = progress.Indexed
		j.Concurrency = snap.Concurrency
		j.MaxConcurrency = snap.MaxConcurrency
		j.PacingReason = snap.Reason
	}
	progress, err := connector.BackfillPhotoMetadata(ctx, s.db, func(p connector.MetadataProgress) {
		progress = p
		s.hub.UpdateJob(id, update)
	})
	status, message := hruntime.JobCompleted, ""
	if errors.Is(err, context.Canceled) {
		status = hruntime.JobCancelled
	} else if err != nil {
		status, message = hruntime.JobFailed, err.Error()
	}
	s.hub.FinishJob(id, status, message, update)
	if progress.Indexed > 0 || status == hruntime.JobCompleted {
		s.hub.RecordLedgerMutation("scan_completed", "core", map[string]any{"job_id": id, "kind": "photo_metadata", "media_indexed": progress.Indexed})
	}
}
