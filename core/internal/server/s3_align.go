package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/s3oss"
)

type s3AlignPreviewState struct {
	ID             string
	Config         connector.S3AlignConfig
	TargetLocation string
	Items          []connector.S3AlignSample
	Report         connector.S3AlignReport
}

func newAlignPreviewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "aln_" + hex.EncodeToString(b)
}

func (s *Server) s3AlignRoutes() {
	s.mux.HandleFunc("POST /api/jobs/scan/s3", s.handleStartS3ScanJob)
	s.mux.HandleFunc("POST /api/s3/align/preview", s.handlePreviewS3Align)
	s.mux.HandleFunc("POST /api/s3/align/apply", s.handleApplyS3Align)
}

func (s *Server) handleStartS3ScanJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SourceName      string `json:"source_name"`
		Endpoint        string `json:"endpoint"`
		Region          string `json:"region"`
		Bucket          string `json:"bucket"`
		Prefix          string `json:"prefix"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
		PathStyle       bool   `json:"path_style"`
		MaxKeys         int    `json:"max_keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	req.Endpoint = strings.TrimSpace(req.Endpoint)
	req.Bucket = strings.TrimSpace(req.Bucket)
	if req.Endpoint == "" || req.Bucket == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "endpoint and bucket are required"})
		return
	}
	name := strings.TrimSpace(req.SourceName)
	if name == "" {
		name = fmt.Sprintf("S3/OSS: %s", req.Bucket)
	}
	location := fmt.Sprintf("s3://%s/%s", req.Bucket, strings.TrimPrefix(req.Prefix, "/"))
	job, ctx, already := s.hub.StartJob(string(domain.SourceS3OSS), name, location)
	if already {
		// A coalesced scan did not authenticate the new credentials.
		writeJSON(w, http.StatusAccepted, struct {
			hruntime.ScanJob
			Reused bool `json:"reused"`
		}{job, true})
		return
	}

	if strings.TrimSpace(req.AccessKeyID) == "" && strings.TrimSpace(req.SecretAccessKey) == "" {
		if vak, vsk, ok := s.s3Store().ResolveForDestination(connector.CloudSyncConfig{
			Endpoint:  req.Endpoint,
			Region:    req.Region,
			Bucket:    req.Bucket,
			Prefix:    req.Prefix,
			PathStyle: req.PathStyle,
		}); ok {
			req.AccessKeyID = vak
			req.SecretAccessKey = vsk
		}
	}

	cfg := s3oss.Bucket{
		SourceName:      name,
		Endpoint:        req.Endpoint,
		Region:          req.Region,
		Bucket:          req.Bucket,
		Prefix:          req.Prefix,
		AccessKeyID:     req.AccessKeyID,
		SecretAccessKey: req.SecretAccessKey,
		PathStyle:       req.PathStyle,
		MaxKeys:         req.MaxKeys,
	}

	go func() {
		stats, scanErr := cfg.Scan(ctx, scancatalog.Borrow(s.db), func(p source.Progress) {
			s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
				j.ScannedFiles = p.ScannedFiles
				j.MediaIndexed = p.MediaIndexed
				j.NewAssets = p.NewAssets
				j.DuplicateHits = p.DuplicateHits
				j.BytesHashed = p.BytesHashed
				j.CurrentFile = p.CurrentFile
			})
		})
		finalStatus := hruntime.JobCompleted
		errMsg := ""
		if errors.Is(scanErr, context.Canceled) {
			finalStatus = hruntime.JobCancelled
		} else if scanErr != nil {
			finalStatus = hruntime.JobFailed
			errMsg = scanErr.Error()
		}
		s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
			j.ScannedFiles = stats.ScannedFiles
			j.MediaIndexed = stats.MediaIndexed
			j.NewAssets = stats.NewAssets
			j.DuplicateHits = stats.DuplicateHits
			j.BytesHashed = stats.TotalBytesHashed
		})
		if finalStatus == hruntime.JobCompleted {
			s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
				"job_id":         job.ID,
				"source_id":      stats.SourceID,
				"source_name":    stats.SourceName,
				"media_indexed":  stats.MediaIndexed,
				"new_assets":     stats.NewAssets,
				"duplicate_hits": stats.DuplicateHits,
			})
		}
	}()

	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handlePreviewS3Align(w http.ResponseWriter, r *http.Request) {
	var req connector.S3AlignConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(req.AccessKeyID) == "" && strings.TrimSpace(req.SecretAccessKey) == "" {
		if vak, vsk, ok := s.s3Store().ResolveForDestination(req.CloudSyncConfig); ok {
			req.AccessKeyID = vak
			req.SecretAccessKey = vsk
		}
	}
	report, items, err := connector.PreviewS3ArchiveAlignment(r.Context(), s.db, req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	previewID := newAlignPreviewID()
	report.PreviewID = previewID

	// Retain only public routing config in the cached preview (never retain credentials).
	safeCfg := req
	safeCfg.AccessKeyID = ""
	safeCfg.SecretAccessKey = ""
	safeCfg.HTTPClient = nil

	s.s3AlignPreview.Store(&s3AlignPreviewState{
		ID:             previewID,
		Config:         safeCfg,
		TargetLocation: report.TargetLocation,
		Items:          items,
		Report:         report,
	})
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleApplyS3Align(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PreviewID                string `json:"preview_id"`
		Confirm                  bool   `json:"confirm"`
		IncludeMultipartNameSize bool   `json:"include_multipart_name_size"`
		IndexCloudOnly           bool   `json:"index_cloud_only"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.PreviewID) == "" || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preview_id and confirm=true are required"})
		return
	}
	prev := s.s3AlignPreview.Load()
	if prev == nil || prev.ID != req.PreviewID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "alignment preview expired or not found; preview again"})
		return
	}
	if !s.s3AlignPreview.CompareAndSwap(prev, nil) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "alignment preview already applied; preview again"})
		return
	}

	report, err := connector.ApplyS3ArchiveAlignment(
		s.db,
		prev.Config,
		prev.TargetLocation,
		prev.Items,
		req.IncludeMultipartNameSize,
		req.IndexCloudOnly,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	report.PreviewID = prev.ID
	s.hub.RecordLedgerMutation("s3_archive_aligned", "ui", map[string]any{
		"bucket":                 report.Bucket,
		"target_location":        report.TargetLocation,
		"total_matched":          report.TotalMatched,
		"archived_records_added": report.ArchivedRecordsAdded,
		"replicas_indexed":       report.ReplicasIndexed,
	})
	writeJSON(w, http.StatusOK, report)
}
