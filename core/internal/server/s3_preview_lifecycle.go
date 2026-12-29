package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

const defaultCloudPreviewBudgetBytes int64 = 50 * 1024 * 1024 // 50 MiB default session budget

type cloudPreviewState struct {
	enabled          bool
	budgetBytes      int64
	bytesDownloaded  int64
	fetchedCount     int
	cacheHits        int
	blockedColdCount int
	accessKeyID      string
	secretAccessKey  string
	endpoint         string
	region           string
	bucket           string
	prefix           string
	pathStyle        bool
	hasPathStyle     bool
}

type CloudPreviewStatus struct {
	Enabled          bool   `json:"enabled"`
	HasCredentials   bool   `json:"has_credentials"`
	HasSessionKeys   bool   `json:"has_session_keys"`
	BudgetBytes      int64  `json:"budget_bytes"`
	BudgetMB         int    `json:"budget_mb"`
	BytesDownloaded  int64  `json:"bytes_downloaded"`
	FetchedCount     int    `json:"fetched_count"`
	CacheHits        int    `json:"cache_hits"`
	BlockedColdCount int    `json:"blocked_cold_count"`
	CacheFiles       int    `json:"cache_files"`
	CacheBytes       int64  `json:"cache_bytes"`
	LocalCacheCount  int    `json:"local_cache_count"`
	LocalCacheBytes  int64  `json:"local_cache_bytes"`
	Bucket           string `json:"bucket,omitempty"`
	Endpoint         string `json:"endpoint,omitempty"`
}

type S3LifecycleInspectResult struct {
	Bucket                      string                            `json:"bucket"`
	Endpoint                    string                            `json:"endpoint"`
	Region                      string                            `json:"region"`
	Prefix                      string                            `json:"prefix"`
	ArchivePrefix               string                            `json:"archive_prefix"`
	ThumbPrefix                 string                            `json:"thumb_prefix"`
	RemoteInspected             bool                              `json:"remote_inspected"`
	RemoteChecked               bool                              `json:"remote_checked"`
	RemoteError                 string                            `json:"remote_error,omitempty"`
	RemoteRules                 []connector.S3LifecycleRemoteRule `json:"remote_rules"`
	ManagedRules                []connector.S3LifecycleRemoteRule `json:"managed_rules"`
	ExternalRules               []connector.S3LifecycleRemoteRule `json:"external_rules"`
	TotalCloudAssets            int                               `json:"total_cloud_assets"`
	PreviewReadyCount           int                               `json:"preview_ready_count"`
	LocalOrCachedPreviewCount   int                               `json:"local_or_cached_preview_count"`
	MissingPreviewStandardCount int                               `json:"missing_preview_standard_count"`
	MissingPreviewColdCount     int                               `json:"missing_preview_cold_count"`
}

type S3LifecyclePreviewResult struct {
	PreviewID                    string                            `json:"preview_id"`
	Bucket                       string                            `json:"bucket"`
	Endpoint                     string                            `json:"endpoint"`
	Region                       string                            `json:"region"`
	Prefix                       string                            `json:"prefix"`
	ArchivePrefix                string                            `json:"archive_prefix"`
	ThumbPrefix                  string                            `json:"thumb_prefix"`
	Rules                        []domain.CloudTierRule            `json:"rules"`
	PreservedExternalRules       int                               `json:"preserved_external_rules"`
	ExternalRulesPreserved       []connector.S3LifecycleRemoteRule `json:"external_rules_preserved"`
	XMLPreview                   string                            `json:"xml_preview"`
	ProposedXML                  string                            `json:"proposed_xml"`
	Warnings                     []string                          `json:"warnings,omitempty"`
	RequireLocalPreview          bool                              `json:"require_local_preview"`
	TotalCloudAssets             int                               `json:"total_cloud_assets"`
	PreviewReadyCount            int                               `json:"preview_ready_count"`
	LocalOrCachedPreviewCount    int                               `json:"local_or_cached_preview_count"`
	MissingPreviewStandardCount  int                               `json:"missing_preview_standard_count"`
	MissingPreviewColdCount      int                               `json:"missing_preview_cold_count"`
	BlockedByMissingLocalPreview bool                              `json:"blocked_by_missing_local_preview"`
}

type s3LifecyclePreviewState struct {
	ID                           string
	Config                       connector.CloudSyncConfig // NO credentials retained
	TargetLocation               string
	ArchivePrefix                string
	Rules                        []domain.CloudTierRule
	ProposedXML                  string
	BlockedByMissingLocalPreview bool
}

type S3RestorePreviewResult struct {
	LibraryPath    string         `json:"library_path,omitempty"`
	LibraryOnly    bool           `json:"library_only,omitempty"`
	LibraryReason  string         `json:"library_reason,omitempty"`
	PreviewID      string         `json:"preview_id"`
	Count          int            `json:"count"`
	TotalBytes     int64          `json:"total_bytes"`
	StorageClasses map[string]int `json:"storage_classes"`
	Tier           string         `json:"tier"`
	Days           int            `json:"days"`
	EstimatedHours string         `json:"estimated_hours"`
	Warnings       []string       `json:"warnings,omitempty"`
}

type s3RestoreItem struct {
	ReplicaID    string
	AssetID      string
	Bucket       string
	Key          string
	StorageClass string
	SizeBytes    int64
}

type s3RestorePreviewState struct {
	Library      *libraryPreview
	LibraryOnly  bool
	ID           string
	Endpoint     string
	Region       string
	PathStyle    bool
	HasPathStyle bool
	Tier         string
	Days         int
	Items        []s3RestoreItem
}

// SetS3PreviewHTTPClientForTest overrides the HTTP client used by S3 preview, lifecycle,
// and restore handlers in hermetic tests.
func (s *Server) SetS3PreviewHTTPClientForTest(client *http.Client) {
	s.s3PreviewHTTPClient = client
}

func newPrefixedPreviewID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func (s *Server) s3PreviewLifecycleRoutes() {
	s.libraryRoutes()
	s.mux.HandleFunc("GET /api/s3/preview/status", s.handleGetS3PreviewStatus)
	s.mux.HandleFunc("POST /api/s3/preview/settings", s.handleUpdateS3PreviewSettings)
	s.mux.HandleFunc("POST /api/jobs/s3/warmup-previews", s.handleStartS3WarmupPreviews)
	s.mux.HandleFunc("POST /api/s3/lifecycle/inspect", s.handleInspectS3Lifecycle)
	s.mux.HandleFunc("POST /api/s3/lifecycle/preview", s.handlePreviewS3Lifecycle)
	s.mux.HandleFunc("POST /api/s3/lifecycle/apply", s.handleApplyS3Lifecycle)
	s.mux.HandleFunc("POST /api/s3/restore/preview", s.handlePreviewS3Restore)
	s.mux.HandleFunc("POST /api/s3/restore/apply", s.handleApplyS3Restore)
}

func parseS3URI(uri string) (bucket, key string, ok bool) {
	if !strings.HasPrefix(uri, "s3://") {
		return "", "", false
	}
	rest := strings.TrimPrefix(uri, "s3://")
	bucket, key, found := strings.Cut(rest, "/")
	if !found || strings.TrimSpace(bucket) == "" || strings.TrimSpace(key) == "" {
		return "", "", false
	}
	return bucket, key, true
}

func (s *Server) cloudPreviewStatusSnapshot() CloudPreviewStatus {
	s.cloudPreviewMu.Lock()
	st := s.cloudPreview
	s.cloudPreviewMu.Unlock()

	if st.budgetBytes <= 0 {
		st.budgetBytes = defaultCloudPreviewBudgetBytes
	}
	endpoint := st.endpoint
	bucket := st.bucket
	if endpoint == "" || bucket == "" {
		if cfg, err := s.db.GetArchiveConfig(); err == nil && cfg.Cloud != nil {
			if endpoint == "" {
				endpoint = cfg.Cloud.Endpoint
			}
			if bucket == "" {
				bucket = cfg.Cloud.Bucket
			}
		}
	}
	files, bytes := media.CloudThumbCacheStats()
	budgetMB := int(st.budgetBytes / (1024 * 1024))
	if budgetMB <= 0 && st.budgetBytes > 0 {
		budgetMB = 1
	}
	hasSessionKeys := st.accessKeyID != "" && st.secretAccessKey != ""
	hasKeys := hasSessionKeys
	if !hasKeys {
		if cfg, ok := s.resolveCloudPreviewConfig("", "", "", "", nil, "", ""); ok && cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
			hasKeys = true
		}
	}
	return CloudPreviewStatus{
		Enabled:          st.enabled,
		HasCredentials:   hasKeys,
		HasSessionKeys:   hasSessionKeys,
		BudgetBytes:      st.budgetBytes,
		BudgetMB:         budgetMB,
		BytesDownloaded:  st.bytesDownloaded,
		FetchedCount:     st.fetchedCount,
		CacheHits:        st.cacheHits,
		BlockedColdCount: st.blockedColdCount,
		CacheFiles:       files,
		CacheBytes:       bytes,
		LocalCacheCount:  files,
		LocalCacheBytes:  bytes,
		Bucket:           bucket,
		Endpoint:         endpoint,
	}
}

func (s *Server) handleGetS3PreviewStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cloudPreviewStatusSnapshot())
}

func (s *Server) handleUpdateS3PreviewSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled          *bool  `json:"enabled"`
		BudgetMB         *int   `json:"budget_mb"`
		BudgetBytes      *int64 `json:"budget_bytes"`
		ResetUsage       bool   `json:"reset_usage"`
		ClearCredentials bool   `json:"clear_credentials"`
		AccessKeyID      string `json:"access_key_id"`
		SecretAccessKey  string `json:"secret_access_key"`
		Endpoint         string `json:"endpoint"`
		Region           string `json:"region"`
		Bucket           string `json:"bucket"`
		Prefix           string `json:"prefix"`
		PathStyle        *bool  `json:"path_style"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	s.cloudPreviewMu.Lock()
	if s.cloudPreview.budgetBytes <= 0 {
		s.cloudPreview.budgetBytes = defaultCloudPreviewBudgetBytes
	}
	destChanged := false
	if ep := strings.TrimRight(strings.TrimSpace(req.Endpoint), "/"); ep != "" {
		if s.cloudPreview.endpoint != "" && s.cloudPreview.endpoint != ep {
			destChanged = true
		}
		s.cloudPreview.endpoint = ep
	}
	if b := strings.TrimSpace(req.Bucket); b != "" {
		if s.cloudPreview.bucket != "" && s.cloudPreview.bucket != b {
			destChanged = true
		}
		s.cloudPreview.bucket = b
	}
	if reg := strings.TrimSpace(req.Region); reg != "" {
		s.cloudPreview.region = reg
	}
	if req.Prefix != "" {
		s.cloudPreview.prefix = strings.TrimSuffix(strings.TrimSpace(req.Prefix), "/")
	}
	if req.PathStyle != nil {
		s.cloudPreview.pathStyle = *req.PathStyle
		s.cloudPreview.hasPathStyle = true
	}
	if destChanged && req.AccessKeyID == "" && req.SecretAccessKey == "" {
		s.cloudPreview.accessKeyID = ""
		s.cloudPreview.secretAccessKey = ""
	}
	if req.Enabled != nil {
		s.cloudPreview.enabled = *req.Enabled
		if !*req.Enabled && req.ClearCredentials {
			s.cloudPreview.accessKeyID = ""
			s.cloudPreview.secretAccessKey = ""
		}
	}
	if req.ClearCredentials {
		s.cloudPreview.accessKeyID = ""
		s.cloudPreview.secretAccessKey = ""
	}
	if strings.TrimSpace(req.AccessKeyID) != "" || strings.TrimSpace(req.SecretAccessKey) != "" {
		s.cloudPreview.accessKeyID = strings.TrimSpace(req.AccessKeyID)
		s.cloudPreview.secretAccessKey = strings.TrimSpace(req.SecretAccessKey)
	}
	if req.BudgetBytes != nil && *req.BudgetBytes > 0 {
		s.cloudPreview.budgetBytes = *req.BudgetBytes
	} else if req.BudgetMB != nil && *req.BudgetMB > 0 {
		s.cloudPreview.budgetBytes = int64(*req.BudgetMB) * 1024 * 1024
	}
	if req.ResetUsage {
		s.cloudPreview.bytesDownloaded = 0
		s.cloudPreview.fetchedCount = 0
	}
	s.cloudPreviewMu.Unlock()

	writeJSON(w, http.StatusOK, s.cloudPreviewStatusSnapshot())
}

func (s *Server) resolveCloudPreviewConfig(uriBucket string, reqEndpoint, reqRegion, reqPrefix string, reqPathStyle *bool, reqAK, reqSK string) (connector.CloudSyncConfig, bool) {
	s.cloudPreviewMu.Lock()
	st := s.cloudPreview
	s.cloudPreviewMu.Unlock()

	var cfg connector.CloudSyncConfig
	if arch, err := s.db.GetArchiveConfig(); err == nil && arch.Cloud != nil {
		cfg = cloudConnection(arch.Cloud, "", "")
	}
	if st.endpoint != "" {
		cfg.Endpoint = st.endpoint
	}
	if st.region != "" {
		cfg.Region = st.region
	}
	if st.bucket != "" {
		cfg.Bucket = st.bucket
	}
	if st.prefix != "" {
		cfg.Prefix = st.prefix
	}
	if st.hasPathStyle {
		cfg.PathStyle = st.pathStyle
	}
	if st.accessKeyID != "" && st.secretAccessKey != "" {
		cfg.AccessKeyID = st.accessKeyID
		cfg.SecretAccessKey = st.secretAccessKey
	}

	if ep := strings.TrimRight(strings.TrimSpace(reqEndpoint), "/"); ep != "" {
		cfg.Endpoint = ep
	}
	if reg := strings.TrimSpace(reqRegion); reg != "" {
		cfg.Region = reg
	}
	if p := strings.TrimSuffix(strings.TrimSpace(reqPrefix), "/"); p != "" {
		cfg.Prefix = p
	}
	if reqPathStyle != nil {
		cfg.PathStyle = *reqPathStyle
	}
	if strings.TrimSpace(uriBucket) != "" {
		cfg.Bucket = strings.TrimSpace(uriBucket)
	}
	if strings.TrimSpace(reqAK) != "" || strings.TrimSpace(reqSK) != "" {
		cfg.AccessKeyID = strings.TrimSpace(reqAK)
		cfg.SecretAccessKey = strings.TrimSpace(reqSK)
	}
	connector.DefaultCloudRegion(&cfg)
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		if vak, vsk, ok := s.s3Store().ResolveForDestination(cfg); ok {
			cfg.AccessKeyID = vak
			cfg.SecretAccessKey = vsk
		}
	}
	if s.s3PreviewHTTPClient != nil {
		cfg.HTTPClient = s.s3PreviewHTTPClient
	}
	return cfg, cfg.Endpoint != "" && cfg.Bucket != ""
}

func (s *Server) serveS3MediaPreview(w http.ResponseWriter, r *http.Request, rep domain.Replica) {
	// 1. Permanent local cloud-thumbs disk cache (0 cloud traffic).
	if rep.SHA256 != "" {
		if cachePath, ct, ok := media.FindCachedCloudPreview(rep.SHA256); ok {
			s.cloudPreviewMu.Lock()
			s.cloudPreview.cacheHits++
			s.cloudPreviewMu.Unlock()
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("X-HomeRoll-Preview-Source", "local-cache")
			http.ServeFile(w, r, cachePath)
			return
		}
	}

	// 2. Same-asset or pair_group local companion replica (0 cloud traffic, e.g. RAW+JPEG pair).
	if localRep, found, err := s.db.FindBestLocalOrCachedReplicaForAsset(rep.AssetID); err == nil && found {
		if servePath, ct, rErr := media.ResolveDisplayMediaContext(r.Context(), localRep.URI, localRep.SHA256); rErr == nil {
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.Header().Set("X-HomeRoll-Preview-Source", "pair-companion")
			http.ServeFile(w, r, servePath)
			return
		}
	}

	// 3. On-demand low-traffic cloud preview (opt-in + traffic budget + cold-tier safety).
	s.cloudPreviewMu.Lock()
	enabled := s.cloudPreview.enabled
	budgetBytes := s.cloudPreview.budgetBytes
	if budgetBytes <= 0 {
		budgetBytes = defaultCloudPreviewBudgetBytes
	}
	bytesUsed := s.cloudPreview.bytesDownloaded
	s.cloudPreviewMu.Unlock()

	if !enabled {
		w.Header().Set("X-HomeRoll-Preview-Blocked", "disabled")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if bytesUsed >= budgetBytes {
		w.Header().Set("X-HomeRoll-Preview-Blocked", "budget_exceeded")
		w.WriteHeader(http.StatusNotFound)
		return
	}

	bucket, objectKey, ok := parseS3URI(rep.URI)
	if !ok {
		http.NotFound(w, r)
		return
	}
	cfg, cfgOK := s.resolveCloudPreviewConfig(bucket, "", "", "", nil, "", "")
	if !cfgOK {
		w.Header().Set("X-HomeRoll-Preview-Blocked", "disabled")
		w.WriteHeader(http.StatusNotFound)
		return
	}

	// Concurrency cap (max 3 simultaneous cloud preview fetches).
	select {
	case s.cloudPreviewSem <- struct{}{}:
		defer func() { <-s.cloudPreviewSem }()
	case <-r.Context().Done():
		return
	}

	// Re-check disk cache after semaphore wait in case an identical request just filled it.
	if rep.SHA256 != "" {
		if cachePath, ct, ok := media.FindCachedCloudPreview(rep.SHA256); ok {
			s.cloudPreviewMu.Lock()
			s.cloudPreview.cacheHits++
			s.cloudPreviewMu.Unlock()
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("X-HomeRoll-Preview-Source", "local-cache")
			http.ServeFile(w, r, cachePath)
			return
		}
	}

	// Re-check budget right before network I/O.
	s.cloudPreviewMu.Lock()
	if s.cloudPreview.bytesDownloaded >= budgetBytes {
		s.cloudPreviewMu.Unlock()
		w.Header().Set("X-HomeRoll-Preview-Blocked", "budget_exceeded")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.cloudPreviewMu.Unlock()

	data, ct, src, err := connector.FetchS3Thumbnail(r.Context(), cfg, objectKey, rep.SHA256, rep.StorageClass, rep.RestoreStatus)
	if errors.Is(err, connector.ErrColdArchiveNotRestored) {
		s.cloudPreviewMu.Lock()
		s.cloudPreview.blockedColdCount++
		s.cloudPreviewMu.Unlock()
		w.Header().Set("X-HomeRoll-Preview-Blocked", "cold_archive")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}

	if rep.SHA256 != "" {
		_, _ = media.SaveCachedCloudPreview(rep.SHA256, data, ".jpg")
	}

	s.cloudPreviewMu.Lock()
	s.cloudPreview.bytesDownloaded += int64(len(data))
	s.cloudPreview.fetchedCount++
	s.cloudPreviewMu.Unlock()

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-HomeRoll-Preview-Source", src)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleStartS3WarmupPreviews(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode            string `json:"mode"` // "local_only" | "standard_cloud"
		MaxItems        int    `json:"max_items"`
		BudgetMB        int    `json:"budget_mb"`
		Bucket          string `json:"bucket"`
		Endpoint        string `json:"endpoint"`
		Region          string `json:"region"`
		Prefix          string `json:"prefix"`
		PathStyle       *bool  `json:"path_style"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "local_only"
	}
	if mode != "local_only" && mode != "standard_cloud" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be local_only or standard_cloud"})
		return
	}
	maxItems := req.MaxItems
	if maxItems <= 0 {
		maxItems = 500
	}
	budgetBytes := defaultCloudPreviewBudgetBytes
	if req.BudgetMB > 0 {
		budgetBytes = int64(req.BudgetMB) * 1024 * 1024
	}

	var cloudCfg connector.CloudSyncConfig
	if mode == "standard_cloud" {
		var ok bool
		cloudCfg, ok = s.resolveCloudPreviewConfig(req.Bucket, req.Endpoint, req.Region, req.Prefix, req.PathStyle, req.AccessKeyID, req.SecretAccessKey)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cloud endpoint and bucket are required for standard_cloud warmup"})
			return
		}
		if cloudCfg.AccessKeyID == "" || cloudCfg.SecretAccessKey == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required for standard_cloud warmup"})
			return
		}
	}

	label := "本地低清预览预热"
	loc := "local-previews"
	if mode == "standard_cloud" {
		label = "云端标准层预览预热 · " + cloudCfg.Bucket
		loc = "cloud-previews:" + cloudCfg.Bucket
	}
	job, ctx, already := s.hub.StartJob("s3_preview_warmup", label, loc)
	if already {
		writeJSON(w, http.StatusAccepted, job)
		return
	}

	go func() {
		var (
			total, processed, generated, skippedExisting, skippedCold int
			bytesWritten                                              int64
			jobErr                                                    error
		)
		update := func(cur string) {
			s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
				j.TotalItems = total
				j.ProcessedItems = processed
				j.CopiedCount = generated
				j.SkippedExisting = skippedExisting
				j.SkippedCount = skippedCold
				j.BytesWritten = bytesWritten
				j.CurrentFile = cur
			})
		}

		if mode == "local_only" {
			reps, err := s.db.ListLocalReplicasForPreviewWarmup(maxItems)
			if err != nil {
				jobErr = err
			} else {
				total = len(reps)
				update("")
				for _, rep := range reps {
					if ctx.Err() != nil {
						jobErr = ctx.Err()
						break
					}
					if media.HasCachedCloudPreview(rep.SHA256) {
						skippedExisting++
						processed++
						update(rep.OriginalName)
						continue
					}
					_, sz, err := media.EnsureLocalPreviewForFile(ctx, rep.URI, rep.SHA256, 480, 75)
					if err == nil {
						generated++
						bytesWritten += sz
					}
					processed++
					update(rep.OriginalName)
				}
			}
		} else {
			reps, err := s.db.ListStandardS3ReplicasForPreviewWarmup(cloudCfg.Bucket, maxItems)
			if err != nil {
				jobErr = err
			} else {
				total = len(reps)
				update("")
				for _, rep := range reps {
					if ctx.Err() != nil {
						jobErr = ctx.Err()
						break
					}
					if media.HasCachedCloudPreview(rep.SHA256) {
						skippedExisting++
						processed++
						update(rep.OriginalName)
						continue
					}
					// Never touch un-restored cold archive objects during warmup!
					if connector.IsColdStorageClass(rep.StorageClass) && !connector.IsRestoredInfo(rep.RestoreStatus) {
						skippedCold++
						processed++
						update(rep.OriginalName)
						continue
					}
					if bytesWritten >= budgetBytes {
						break
					}
					bucket, objectKey, ok := parseS3URI(rep.URI)
					if !ok {
						processed++
						continue
					}
					itemCfg := cloudCfg
					itemCfg.Bucket = bucket
					data, _, _, err := connector.FetchS3Thumbnail(ctx, itemCfg, objectKey, rep.SHA256, rep.StorageClass, rep.RestoreStatus)
					if err == nil && len(data) > 0 {
						if _, sErr := media.SaveCachedCloudPreview(rep.SHA256, data, ".jpg"); sErr == nil {
							generated++
							bytesWritten += int64(len(data))
							s.cloudPreviewMu.Lock()
							s.cloudPreview.bytesDownloaded += int64(len(data))
							s.cloudPreview.fetchedCount++
							s.cloudPreviewMu.Unlock()
						}
					} else if errors.Is(err, connector.ErrColdArchiveNotRestored) {
						skippedCold++
					}
					processed++
					update(rep.OriginalName)
				}
			}
		}

		finalStatus := hruntime.JobCompleted
		errMsg := ""
		if errors.Is(jobErr, context.Canceled) || ctx.Err() != nil {
			finalStatus = hruntime.JobCancelled
		} else if jobErr != nil {
			finalStatus = hruntime.JobFailed
			errMsg = jobErr.Error()
		}
		s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
			j.TotalItems = total
			j.ProcessedItems = processed
			j.CopiedCount = generated
			j.SkippedExisting = skippedExisting
			j.SkippedCount = skippedCold
			j.BytesWritten = bytesWritten
		})
		if finalStatus == hruntime.JobCompleted {
			s.hub.RecordLedgerMutation("s3_preview_warmup_completed", "core", map[string]any{
				"job_id":           job.ID,
				"mode":             mode,
				"generated":        generated,
				"skipped_existing": skippedExisting,
				"skipped_cold":     skippedCold,
				"bytes_written":    bytesWritten,
			})
		}
	}()

	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) computeBucketPreviewCoverage(bucket, targetLocation string) (total, localOrCached, missingStandard, missingCold int, err error) {
	rows, err := s.db.ListCloudPreviewCoverageForBucket(bucket, targetLocation)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	total = len(rows)
	for _, row := range rows {
		if row.HasLocalReplica || media.HasCachedCloudPreview(row.PrimarySHA256) {
			localOrCached++
			continue
		}
		if connector.IsColdStorageClass(row.StorageClass) && !connector.IsRestoredInfo(row.RestoreStatus) {
			missingCold++
		} else {
			missingStandard++
		}
	}
	return total, localOrCached, missingStandard, missingCold, nil
}

func splitLifecycleRules(rules []connector.S3LifecycleRemoteRule) (managed, external []connector.S3LifecycleRemoteRule) {
	managed = []connector.S3LifecycleRemoteRule{}
	external = []connector.S3LifecycleRemoteRule{}
	for _, r := range rules {
		if r.ManagedByHomeRoll {
			managed = append(managed, r)
		} else {
			external = append(external, r)
		}
	}
	return managed, external
}

func (s *Server) resolveLifecycleTargetConfig(endpoint, region, bucket, prefix string, pathStyle *bool, ak, sk string) (connector.CloudSyncConfig, string, error) {
	cfg := connector.CloudSyncConfig{
		Endpoint:        strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		Region:          strings.TrimSpace(region),
		Bucket:          strings.TrimSpace(bucket),
		Prefix:          strings.TrimSuffix(strings.TrimSpace(prefix), "/"),
		AccessKeyID:     strings.TrimSpace(ak),
		SecretAccessKey: strings.TrimSpace(sk),
	}
	if pathStyle != nil {
		cfg.PathStyle = *pathStyle
	}
	if cfg.Endpoint == "" || cfg.Bucket == "" {
		if arch, err := s.db.GetArchiveConfig(); err == nil && arch.Cloud != nil {
			if cfg.Endpoint == "" {
				cfg.Endpoint = arch.Cloud.Endpoint
			}
			if cfg.Bucket == "" {
				cfg.Bucket = arch.Cloud.Bucket
			}
			if cfg.Region == "" {
				cfg.Region = arch.Cloud.Region
			}
			if cfg.Prefix == "" && prefix == "" {
				cfg.Prefix = arch.Cloud.Prefix
			}
			if pathStyle == nil {
				cfg.PathStyle = arch.Cloud.PathStyle
			}
		}
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	if cfg.AccessKeyID == "" && cfg.SecretAccessKey == "" {
		if vak, vsk, ok := s.s3Store().ResolveForDestination(cfg); ok {
			cfg.AccessKeyID = vak
			cfg.SecretAccessKey = vsk
		}
	}
	if s.s3PreviewHTTPClient != nil {
		cfg.HTTPClient = s.s3PreviewHTTPClient
	}
	loc, err := connector.ArchiveS3Location(cfg)
	if err != nil {
		return connector.CloudSyncConfig{}, "", err
	}
	return cfg, loc, nil
}

func (s *Server) handleInspectS3Lifecycle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint        string `json:"endpoint"`
		Region          string `json:"region"`
		Bucket          string `json:"bucket"`
		Prefix          string `json:"prefix"`
		PathStyle       *bool  `json:"path_style"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	cfg, targetLoc, err := s.resolveLifecycleTargetConfig(req.Endpoint, req.Region, req.Bucket, req.Prefix, req.PathStyle, req.AccessKeyID, req.SecretAccessKey)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	remoteRules := []connector.S3LifecycleRemoteRule{}
	remoteInspected := false
	remoteError := ""
	if cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
		fetched, err := connector.GetS3BucketLifecycle(r.Context(), cfg)
		if err != nil {
			remoteError = err.Error()
		} else {
			remoteRules = fetched
			remoteInspected = true
		}
	}
	managed, external := splitLifecycleRules(remoteRules)

	total, localOrCached, missingStd, missingCold, err := s.computeBucketPreviewCoverage(cfg.Bucket, targetLoc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, S3LifecycleInspectResult{
		Bucket:                      cfg.Bucket,
		Endpoint:                    cfg.Endpoint,
		Region:                      cfg.Region,
		Prefix:                      cfg.Prefix,
		ArchivePrefix:               connector.ArchivePrefix(cfg),
		ThumbPrefix:                 connector.ThumbPrefix(cfg),
		RemoteInspected:             remoteInspected,
		RemoteChecked:               remoteInspected,
		RemoteError:                 remoteError,
		RemoteRules:                 remoteRules,
		ManagedRules:                managed,
		ExternalRules:               external,
		TotalCloudAssets:            total,
		PreviewReadyCount:           localOrCached,
		LocalOrCachedPreviewCount:   localOrCached,
		MissingPreviewStandardCount: missingStd,
		MissingPreviewColdCount:     missingCold,
	})
}

func (s *Server) handlePreviewS3Lifecycle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint            string                 `json:"endpoint"`
		Region              string                 `json:"region"`
		Bucket              string                 `json:"bucket"`
		Prefix              string                 `json:"prefix"`
		PathStyle           *bool                  `json:"path_style"`
		AccessKeyID         string                 `json:"access_key_id"`
		SecretAccessKey     string                 `json:"secret_access_key"`
		Rules               []domain.CloudTierRule `json:"rules"`
		RequireLocalPreview *bool                  `json:"require_local_preview"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	cfg, targetLoc, err := s.resolveLifecycleTargetConfig(req.Endpoint, req.Region, req.Bucket, req.Prefix, req.PathStyle, req.AccessKeyID, req.SecretAccessKey)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required to preview lifecycle changes"})
		return
	}

	warnings, err := connector.ValidateLifecycleRules(req.Rules)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	remoteRules, err := connector.GetS3BucketLifecycle(r.Context(), cfg)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_, externalRules := splitLifecycleRules(remoteRules)

	archivePrefix := connector.ArchivePrefix(cfg)
	proposedXML, err := connector.BuildS3LifecycleXML(externalRules, req.Rules, archivePrefix)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	total, localOrCached, missingStd, missingCold, err := s.computeBucketPreviewCoverage(cfg.Bucket, targetLoc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	requireLocal := req.RequireLocalPreview == nil || *req.RequireLocalPreview
	blocked := requireLocal && missingStd > 0
	if blocked {
		warnings = append(warnings, fmt.Sprintf("检测到 %d 张云端标准层照片尚未生成本地低清预览；请先执行预览预热，再启用冷归档沉降规则。", missingStd))
	}

	previewID := newPrefixedPreviewID("lcf")
	safeCfg := cfg
	safeCfg.AccessKeyID = ""
	safeCfg.SecretAccessKey = ""
	safeCfg.HTTPClient = nil

	s.s3LifecyclePreview.Store(&s3LifecyclePreviewState{
		ID:                           previewID,
		Config:                       safeCfg,
		TargetLocation:               targetLoc,
		ArchivePrefix:                archivePrefix,
		Rules:                        slices.Clone(req.Rules),
		ProposedXML:                  proposedXML,
		BlockedByMissingLocalPreview: blocked,
	})

	writeJSON(w, http.StatusOK, S3LifecyclePreviewResult{
		PreviewID:                    previewID,
		Bucket:                       cfg.Bucket,
		Endpoint:                     cfg.Endpoint,
		Region:                       cfg.Region,
		Prefix:                       cfg.Prefix,
		ArchivePrefix:                archivePrefix,
		ThumbPrefix:                  connector.ThumbPrefix(cfg),
		Rules:                        req.Rules,
		PreservedExternalRules:       len(externalRules),
		ExternalRulesPreserved:       externalRules,
		XMLPreview:                   proposedXML,
		ProposedXML:                  proposedXML,
		Warnings:                     warnings,
		RequireLocalPreview:          requireLocal,
		TotalCloudAssets:             total,
		PreviewReadyCount:            localOrCached,
		LocalOrCachedPreviewCount:    localOrCached,
		MissingPreviewStandardCount:  missingStd,
		MissingPreviewColdCount:      missingCold,
		BlockedByMissingLocalPreview: blocked,
	})
}

func (s *Server) handleApplyS3Lifecycle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PreviewID       string `json:"preview_id"`
		Confirm         bool   `json:"confirm"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.PreviewID) == "" || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preview_id and confirm=true are required"})
		return
	}
	prev := s.s3LifecyclePreview.Load()
	if prev == nil || prev.ID != req.PreviewID {
		if strings.TrimSpace(req.AccessKeyID) == "" || strings.TrimSpace(req.SecretAccessKey) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required"})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "lifecycle preview expired or not found; preview again"})
		return
	}
	ak := strings.TrimSpace(req.AccessKeyID)
	sk := strings.TrimSpace(req.SecretAccessKey)
	if ak == "" || sk == "" {
		if vak, vsk, ok := s.s3Store().ResolveForDestination(prev.Config); ok {
			ak, sk = vak, vsk
		}
	}
	if ak == "" || sk == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required"})
		return
	}
	if prev.BlockedByMissingLocalPreview {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "blocked by missing local previews; warm up local previews before applying cold lifecycle rules"})
		return
	}
	if !s.s3LifecyclePreview.CompareAndSwap(prev, nil) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "lifecycle preview already applied; preview again"})
		return
	}

	applyCfg := prev.Config
	applyCfg.AccessKeyID = ak
	applyCfg.SecretAccessKey = sk
	if s.s3PreviewHTTPClient != nil {
		applyCfg.HTTPClient = s.s3PreviewHTTPClient
	}

	if err := connector.PutS3BucketLifecycle(r.Context(), applyCfg, prev.ProposedXML); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Persist applied lifecycle rules into archive_config.cloud when targeting the same bucket.
	if arch, err := s.db.GetArchiveConfig(); err == nil && arch.Cloud != nil && arch.Cloud.Bucket == prev.Config.Bucket {
		arch.Cloud.LifecycleRules = slices.Clone(prev.Rules)
		if err := validateDestinations(&arch); err == nil {
			_, _ = s.db.SaveArchiveConfig(arch)
		}
	}

	s.hub.RecordLedgerMutation("s3_lifecycle_applied", "ui", map[string]any{
		"bucket":         prev.Config.Bucket,
		"archive_prefix": prev.ArchivePrefix,
		"rules_count":    len(prev.Rules),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"applied":        true,
		"bucket":         prev.Config.Bucket,
		"archive_prefix": prev.ArchivePrefix,
		"rules":          prev.Rules,
	})
}

func estimateRestoreHours(classes map[string]int, tier string) string {
	normTier := strings.ToLower(strings.TrimSpace(tier))
	if classes["DeepColdArchive"] > 0 || classes["DEEP_ARCHIVE"] > 0 {
		if normTier == "expedited" {
			return "12h"
		}
		return "48h"
	}
	if classes["ColdArchive"] > 0 || classes["GLACIER"] > 0 {
		switch normTier {
		case "expedited":
			return "1h"
		case "bulk":
			return "5-12h"
		default:
			return "2-5h"
		}
	}
	return "1m-1h"
}

func (s *Server) handlePreviewS3Restore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Save      bool     `json:"save_to_library"`
		AssetIDs  []string `json:"asset_ids"`
		Tier      string   `json:"tier"`
		Days      int      `json:"days"`
		Endpoint  string   `json:"endpoint"`
		Region    string   `json:"region"`
		PathStyle *bool    `json:"path_style"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.AssetIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "asset_ids is required"})
		return
	}

	if req.Save && (!localAutoRequest(r) || len(req.AssetIDs) != 1) {
		writeJSON(w, 400, map[string]string{"error": "请在本机逐个预览取回的原片"})
		return
	}
	days := req.Days
	if days <= 0 {
		days = 3
	}
	tier := strings.TrimSpace(req.Tier)
	if tier == "" {
		tier = "Standard"
	}
	switch strings.ToLower(tier) {
	case "expedited":
		tier = "Expedited"
	case "standard":
		tier = "Standard"
	case "bulk":
		tier = "Bulk"
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tier must be Expedited, Standard, or Bulk"})
		return
	}

	reps, err := s.db.ListActiveS3ReplicasByAssetIDs(req.AssetIDs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	items := make([]s3RestoreItem, 0, len(reps))
	storageClasses := make(map[string]int)
	var totalBytes int64
	hasArchive := false
	hasDeepCold := false

	var library *libraryPreview
	var reason, root string
	var libraryOnly bool
	for _, rep := range reps {
		if !connector.IsColdStorageClass(rep.StorageClass) || (!req.Save && alreadyRequested(rep)) {
			continue
		}
		bucket, key, ok := parseS3URI(rep.URI)
		if !ok {
			continue
		}
		if req.Save {
			if len(items) > 0 {
				writeJSON(w, 409, map[string]string{"error": "存在多个云端副本，请先核对来源"})
				return
			}
			libraryOnly = alreadyRequested(rep)
			var e error
			library, _, e = s.prepareLibrary(rep)
			if e != nil {
				reason = e.Error()
			} else {
				root = library.Root
			}
		}
		items = append(items, s3RestoreItem{
			ReplicaID:    rep.ID,
			AssetID:      rep.AssetID,
			Bucket:       bucket,
			Key:          key,
			StorageClass: rep.StorageClass,
			SizeBytes:    rep.SizeBytes,
		})
		storageClasses[rep.StorageClass]++
		totalBytes += rep.SizeBytes
		if strings.EqualFold(rep.StorageClass, "Archive") {
			hasArchive = true
		}
		if strings.EqualFold(rep.StorageClass, "DeepColdArchive") || strings.EqualFold(rep.StorageClass, "DEEP_ARCHIVE") {
			hasDeepCold = true
		}
	}

	if hasArchive && days > 7 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Archive objects support restore duration between 1 and 7 days"})
		return
	}
	if days > 30 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "restore duration must be between 1 and 30 days"})
		return
	}

	var warnings []string
	if !libraryOnly && hasDeepCold && tier == "Bulk" {
		warnings = append(warnings, "DeepColdArchive 不支持 Bulk 批量解冻，将自动使用 Standard（约 48 小时）模式提交。")
	}
	if len(items) > 0 && !libraryOnly {
		warnings = append(warnings, "解冻冷归档原图将产生取回费用及临时可读副本存储费用，请在确认后提交。")
	}

	previewID := ""
	if len(items) > 0 {
		previewID = newPrefixedPreviewID("rst")
		state := &s3RestorePreviewState{
			Library: library, LibraryOnly: libraryOnly,
			ID:       previewID,
			Endpoint: strings.TrimRight(strings.TrimSpace(req.Endpoint), "/"),
			Region:   strings.TrimSpace(req.Region),
			Tier:     tier,
			Days:     days,
			Items:    items,
		}
		if req.PathStyle != nil {
			state.PathStyle = *req.PathStyle
			state.HasPathStyle = true
		}
		s.s3RestorePreview.Store(state)
	} else {
		s.s3RestorePreview.Store(nil)
	}

	hours := estimateRestoreHours(storageClasses, tier)
	if libraryOnly {
		hours = ""
		days = 0
	}
	writeJSON(w, http.StatusOK, S3RestorePreviewResult{
		LibraryPath: root, LibraryOnly: libraryOnly, LibraryReason: reason,
		PreviewID:      previewID,
		Count:          len(items),
		TotalBytes:     totalBytes,
		StorageClasses: storageClasses,
		Tier:           tier,
		Days:           days,
		EstimatedHours: hours,
		Warnings:       warnings,
	})
}

func (s *Server) handleApplyS3Restore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Save            bool   `json:"save_to_library"`
		PreviewID       string `json:"preview_id"`
		Confirm         bool   `json:"confirm"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
		Endpoint        string `json:"endpoint"`
		Region          string `json:"region"`
		PathStyle       *bool  `json:"path_style"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.PreviewID) == "" || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preview_id and confirm=true are required"})
		return
	}
	prev := s.s3RestorePreview.Load()
	if prev == nil || prev.ID != req.PreviewID {
		if strings.TrimSpace(req.AccessKeyID) == "" || strings.TrimSpace(req.SecretAccessKey) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required"})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "restore preview expired or not found; preview again"})
		return
	}

	if prev.LibraryOnly && !req.Save {
		writeJSON(w, 409, map[string]string{"error": "该申请仅用于取回原片，不会重新解冻"})
		return
	}
	if req.Save {
		if !localAutoRequest(r) || prev.Library == nil || len(prev.Items) != 1 {
			writeJSON(w, 400, map[string]string{"error": "请先预览取回目标"})
			return
		}
		rep, cfg, e := s.checkLibraryPreview(prev.Library)
		if e != nil {
			writeJSON(w, 409, map[string]string{"error": e.Error()})
			return
		}
		if !s.s3RestorePreview.CompareAndSwap(prev, nil) {
			writeJSON(w, 409, map[string]string{"error": "请重新预览"})
			return
		}
		var sent, ready int
		if !prev.LibraryOnly {
			item := prev.Items[0]
			restored, err := connector.RestoreS3Object(r.Context(), cfg, item.Key, item.StorageClass, prev.Tier, prev.Days)
			if err != nil {
				writeJSON(w, 200, map[string]any{"requested_count": 0, "already_restored_count": 0, "errors": []string{path.Base(item.Key) + ": " + err.Error()}})
				return
			}
			if restored {
				ready = 1
				rep.RestoreStatus = `ongoing-request="false"`
			} else {
				sent = 1
				rep.RestoreStatus = `ongoing-request="true"`
			}
			if err := s.db.UpdateReplicaRestoreStatus(rep.ID, rep.RestoreStatus); err != nil {
				writeJSON(w, 500, map[string]string{"error": "已提交解冻，记录状态失败，请勿重复提交"})
				return
			}
		}
		e = s.queueLibrary(rep, cfg)
		var errs []string
		if e != nil {
			errs = append(errs, "未能加入原片库取回任务："+e.Error())
		}
		s.hub.RecordLedgerMutation("s3_restore_requested", "ui", map[string]any{"requested_count": sent, "already_restored_count": ready, "library_queued": e == nil})
		writeJSON(w, 200, map[string]any{"requested_count": sent, "already_restored_count": ready, "library_queued": e == nil, "errors": errs})
		return
	}
	ep := strings.TrimRight(strings.TrimSpace(req.Endpoint), "/")
	if ep == "" {
		ep = prev.Endpoint
	}
	reg := strings.TrimSpace(req.Region)
	if reg == "" {
		reg = prev.Region
	}
	ps := req.PathStyle
	if ps == nil && prev.HasPathStyle {
		v := prev.PathStyle
		ps = &v
	}

	if strings.TrimSpace(req.AccessKeyID) == "" || strings.TrimSpace(req.SecretAccessKey) == "" {
		hasResolvedCreds := false
		for _, item := range prev.Items {
			if cfg, ok := s.resolveCloudPreviewConfig(item.Bucket, ep, reg, "", ps, "", ""); ok && cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
				hasResolvedCreds = true
				break
			}
		}
		if !hasResolvedCreds {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required"})
			return
		}
	}

	if !s.s3RestorePreview.CompareAndSwap(prev, nil) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "restore preview already applied; preview again"})
		return
	}

	var requestedCount, alreadyRestoredCount int
	var errs []string
	for _, item := range prev.Items {
		itemCfg, ok := s.resolveCloudPreviewConfig(item.Bucket, ep, reg, "", ps, req.AccessKeyID, req.SecretAccessKey)
		if !ok {
			errs = append(errs, fmt.Sprintf("%s: missing S3 endpoint configuration", item.Key))
			continue
		}
		already, err := connector.RestoreS3Object(r.Context(), itemCfg, item.Key, item.StorageClass, prev.Tier, prev.Days)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %s", path.Base(item.Key), err.Error()))
			continue
		}
		if already {
			alreadyRestoredCount++
			_ = s.db.UpdateReplicaRestoreStatus(item.ReplicaID, `ongoing-request="false"`)
		} else {
			requestedCount++
			_ = s.db.UpdateReplicaRestoreStatus(item.ReplicaID, `ongoing-request="true"`)
		}
	}

	s.hub.RecordLedgerMutation("s3_restore_requested", "ui", map[string]any{
		"requested_count":        requestedCount,
		"already_restored_count": alreadyRestoredCount,
		"error_count":            len(errs),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"requested_count":        requestedCount,
		"already_restored_count": alreadyRestoredCount,
		"errors":                 errs,
	})
}
