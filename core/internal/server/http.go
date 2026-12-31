package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ai"
	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
	"github.com/zhoushoujianwork/rollmori/core/internal/photoreview"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
	"github.com/zhoushoujianwork/rollmori/core/internal/version"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/applephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/builtin"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/googlephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/s3oss"
)

var openExternalFileFn = defaultOpenExternalFile

// SetOpenExternalFileForTest overrides the OS default media launcher for hermetic tests and returns a restore callback.
func SetOpenExternalFileForTest(fn func(ctx context.Context, targetPath string) error) func() {
	prev := openExternalFileFn
	if fn == nil {
		openExternalFileFn = defaultOpenExternalFile
	} else {
		openExternalFileFn = fn
	}
	return func() {
		openExternalFileFn = prev
	}
}

func defaultOpenExternalFile(ctx context.Context, targetPath string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.CommandContext(ctx, "open", targetPath).Run()
	case "windows":
		return exec.CommandContext(ctx, "cmd", "/c", "start", "", targetPath).Run()
	case "linux":
		return exec.CommandContext(ctx, "xdg-open", targetPath).Run()
	default:
		return fmt.Errorf("opening external files is not supported on %s", runtime.GOOS)
	}
}

type Server struct {
	family               familyService
	photoBeta            bool
	photoReviewTask      photoTaskSlot
	photoIndexTask       photoTaskSlot
	autoArchive          archiveScheduler
	library              libraryWorker
	archivePreview       atomic.Pointer[archivePreview]
	archiveScope         sync.RWMutex
	mobilePreviews       mobilePreviewJob
	s3AlignPreview       atomic.Pointer[s3AlignPreviewState]
	s3LifecyclePreview   atomic.Pointer[s3LifecyclePreviewState]
	s3RestorePreview     atomic.Pointer[s3RestorePreviewState]
	googleArchivePreview atomic.Pointer[googleArchivePreviewState]
	db                   *ledger.DB
	hub                  *hruntime.Hub
	updater              *updater.Manager
	mux                  *http.ServeMux
	harnessEnvOverride   *ai.HarnessEnv
	ollamaHostOverride   string
	appleVideoMu         sync.RWMutex
	appleVideoPaths      map[string]string
	ioSem                chan struct{}
	aiSem                chan struct{}
	cloudPreviewMu       sync.Mutex
	cloudPreview         cloudPreviewState
	cloudPreviewSem      chan struct{}
	s3PreviewHTTPClient  *http.Client

	s3SecretMu       sync.Mutex
	s3SecretStore    *connector.S3SecretStore
	aliyunRAMBaseURL string
	aliyunSTSBaseURL string
	aliyunConfigPath string
	aliyunHTTPClient *http.Client

	googleOAuthMu        sync.Mutex
	googleSecretStore    *connector.GoogleSecretStore
	googleOAuthSessions  map[string]*connector.GoogleOAuthSession
	googleOAuthEndpoints connector.GoogleOAuthEndpoints
	googlePickerBaseURL  string
	googlePhotosBaseURL  string
	googleHTTPClient     *http.Client
	googleLastError      string

	mobilePairing     *mobile.PairingManager
	mobileBonjour     *mobile.BonjourAdvertiser
	desktopSession    desktopSession
	mobileControlMu   sync.Mutex
	mobilePairResults map[string]mobilePairingResult
	mobileMu          sync.Mutex
	mobileIngestMu    sync.Mutex
	mobileListenAddr  string
	mobileInboxDir    string
	mobileListener    net.Listener
	mobileServer      *http.Server
	mobileStreams     map[string]int // active SSE streams per device, guarded by mobileMu
	mobilePort        int
	mobileRunning     bool
	mobileLastError   string
	mobileRetryCancel context.CancelFunc
	mobileRetryGen    uint64
	mobileRetryWG     sync.WaitGroup

	mobileReservedBytes int64 // guarded by mobileIngestMu
	mobileSpace         func(string) (bool, int64, int64)
}

// SetHarnessEnv overrides the AI Harness detection/install environment (primarily for hermetic tests).
func (s *Server) SetHarnessEnv(env ai.HarnessEnv) {
	cp := env
	s.harnessEnvOverride = &cp
}

// SetOllamaHost overrides the Ollama probe host URL (primarily for hermetic tests).
func (s *Server) SetOllamaHost(host string) {
	s.ollamaHostOverride = strings.TrimSpace(host)
}

func (s *Server) harnessEnv() ai.HarnessEnv {
	if s.harnessEnvOverride != nil {
		return *s.harnessEnvOverride
	}
	return ai.DefaultHarnessEnv()
}

func New(db *ledger.DB, hub *hruntime.Hub) *Server {
	return NewWithUpdater(db, hub, nil)
}

// NewWithUpdater constructs an HTTP server sharing an existing updater.Manager (e.g. with MCP Router).
func NewWithUpdater(db *ledger.DB, hub *hruntime.Hub, upd *updater.Manager) *Server {
	return newServer(db, hub, upd, false)
}

// NewDesktopServer keeps LAN reception tied to the native app, even when
// the shared Core remains alive for indexing or other local jobs.
func NewDesktopServer(db *ledger.DB, hub *hruntime.Hub, upd *updater.Manager) *Server {
	return newServer(db, hub, upd, true)
}

func newServer(db *ledger.DB, hub *hruntime.Hub, upd *updater.Manager, desktop bool) *Server {
	if hub == nil {
		hub = hruntime.NewHub()
	}
	if upd == nil {
		upd = updater.NewManager(db, updater.Options{})
	}
	syncToHub := func(st updater.State) {
		hub.SetAppMetadata(st.InstalledVersion, st.InstalledBuild, st.Channel, st.BundleID)
		hub.SetUpdaterState(st)
	}
	upd.SetOnChange(syncToHub)
	initState := upd.State()
	hub.SetAppMetadata(initState.InstalledVersion, initState.InstalledBuild, initState.Channel, initState.BundleID)
	hub.SetUpdaterState(initState)

	s := &Server{
		photoBeta:           version.PhotoBetaEnabled(initState.Channel),
		db:                  db,
		hub:                 hub,
		updater:             upd,
		mux:                 http.NewServeMux(),
		appleVideoPaths:     make(map[string]string),
		ioSem:               make(chan struct{}, 1),
		aiSem:               make(chan struct{}, 1),
		cloudPreview:        cloudPreviewState{budgetBytes: defaultCloudPreviewBudgetBytes},
		cloudPreviewSem:     make(chan struct{}, 3),
		s3SecretStore:       &connector.S3SecretStore{},
		googleSecretStore:   &connector.GoogleSecretStore{},
		googleOAuthSessions: make(map[string]*connector.GoogleOAuthSession),
		mobilePairing:       mobile.NewPairingManager(),
		mobileListenAddr:    defaultMobileListenAddr(),
		mobileInboxDir:      defaultMobileInboxDir(),
		mobileSpace:         connector.VolumeSpaceForPath,
	}
	s.routes()
	if desktop {
		s.desktopSession.required = true
		s.family.inbox.wake = make(chan struct{}, 1)
		s.mux.HandleFunc("POST /api/mobile/desktop-session", s.handleDesktopSession)
	} else {
		s.maybeAutoStartMobileListener()
		s.startFamilyService()
	}
	s.restoreAutoArchive()
	return s
}

func (s *Server) acquireBackgroundSlot(ctx context.Context, sem chan struct{}, jobID, waitMsg string) bool {
	select {
	case sem <- struct{}{}:
		return true
	default:
	}
	s.hub.UpdateJob(jobID, func(j *hruntime.ScanJob) {
		j.Queued = true
		j.CurrentFile = waitMsg
	})
	select {
	case sem <- struct{}{}:
		s.hub.UpdateJob(jobID, func(j *hruntime.ScanJob) {
			j.Queued = false
		})
		return true
	case <-ctx.Done():
		return false
	}
}

func waitBackgroundCooldown(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Updater returns the shared updater.Manager attached to this server.
func (s *Server) Updater() *updater.Manager {
	return s.updater
}

func allowedOrigin(origin string) bool {
	return origin == "" || origin == "http://localhost:1420" ||
		origin == "http://127.0.0.1:1420" || origin == "tauri://localhost" ||
		origin == "http://tauri.localhost"
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if r.Method == http.MethodPost && !allowedOrigin(origin) &&
			(strings.HasPrefix(r.URL.Path, "/api/archive/") ||
				strings.HasPrefix(r.URL.Path, "/api/mobile/") ||
				strings.HasPrefix(r.URL.Path, "/api/s3/") ||
				strings.HasPrefix(r.URL.Path, "/api/jobs/s3/") ||
				strings.HasPrefix(r.URL.Path, "/api/google-photos/") ||
				strings.HasPrefix(r.URL.Path, "/api/jobs/google-photos/") ||
				r.URL.Path == "/api/jobs/scan/s3" ||
				r.URL.Path == "/api/jobs/archive" ||
				r.URL.Path == "/api/sync/cloud") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "untrusted request origin"})
			return
		}
		if allowedOrigin(origin) {
			if origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range")
			w.Header().Set("Access-Control-Expose-Headers", "Content-Range, Accept-Ranges, Content-Length, X-HomeRoll-Preview-Source, X-HomeRoll-Preview-Blocked")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) enrichedArchiveConfig() (domain.ArchiveConfig, error) {
	cfg, err := s.db.GetArchiveConfig()
	if err != nil {
		return cfg, err
	}
	if cfg.TargetLocation != "" {
		cfg.VolumeOnline, cfg.FreeBytes, cfg.TotalBytes = connector.VolumeSpaceForPath(cfg.TargetLocation)
	}
	return cfg, nil
}

// A malformed or repeated selector must never expand a single scan to all drives.
func readRescanID(w http.ResponseWriter, r *http.Request) (string, bool) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	fail := func() (string, bool) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "重扫请求无效，请检查 source_id"})
		return "", false
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fail()
	}
	var id string
	if dec.More() {
		if key, err := dec.Token(); err != nil || key != "source_id" {
			return fail()
		}
		v, err := dec.Token()
		var ok bool
		id, ok = v.(string)
		if err != nil || !ok || strings.TrimSpace(id) != id {
			return fail()
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') || dec.Decode(new(any)) != io.EOF {
		return fail()
	}
	return id, true
}

func (s *Server) routes() {
	s.archiveRoutes()
	s.s3AlignRoutes()
	s.s3PreviewLifecycleRoutes()
	s.s3CredentialRoutes()
	s.googlePhotosRoutes()
	s.photoTaskRoutes()
	s.photoReviewRoutes()
	s.discoveryRoutes()
	s.mobileRoutes()
	s.mobilePreviewRoutes()
	s.mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"service":     "homeroll-core",
			"version":     version.Version,
			"build":       version.BuildNumber(),
			"mcp_enabled": true,
			"ui_state":    s.hub.State(),
		})
	})

	// In-app updater control plane (single-source state shared with MCP and SSE)
	s.mux.HandleFunc("GET /api/updater/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.updater.State())
	})

	s.mux.HandleFunc("POST /api/updater/config", func(w http.ResponseWriter, r *http.Request) {
		var req updater.ConfigPatch
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		st, err := s.updater.Configure(req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/updater/check", func(w http.ResponseWriter, r *http.Request) {
		var req updater.CheckOptions
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		st := s.updater.Check(r.Context(), req)
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/updater/download", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Wait bool `json:"wait"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		if req.Wait {
			st, err := s.updater.Download(r.Context())
			if err != nil && st.Phase != updater.PhaseError {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, st)
			return
		}
		st, err := s.updater.StartDownload()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/updater/defer", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Version string `json:"version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		st := s.updater.Defer(req.Version)
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/updater/install-on-quit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		st, err := s.updater.SetInstallOnQuit(req.Enabled)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/updater/reset-error", func(w http.ResponseWriter, r *http.Request) {
		st := s.updater.ResetError()
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("GET /api/storage/volumes", func(w http.ResponseWriter, r *http.Request) {
		cfg, _ := s.db.GetArchiveConfig()
		vols := connector.DetectStorageVolumes(cfg.TargetLocation)
		writeJSON(w, http.StatusOK, map[string]any{
			"count":   len(vols),
			"volumes": vols,
		})
	})

	s.mux.HandleFunc("GET /api/archive/config", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := s.enrichedArchiveConfig()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, cfg)
	})

	s.mux.HandleFunc("GET /api/archive/records", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		targetLocation := strings.TrimSpace(q.Get("target_location"))
		limit := 100
		if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		records, err := s.db.ListArchivedRecords(targetLocation, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		totalCount, err := s.db.CountArchivedAssets()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":                 len(records),
			"archived_assets_count": totalCount,
			"records":               records,
		})
	})

	s.mux.HandleFunc("POST /api/archive/config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Cloud             *domain.ArchiveCloud `json:"cloud"`
			TargetKind        *domain.SourceKind   `json:"target_kind"`
			TargetLocation    *string              `json:"target_location"`
			VolumeName        *string              `json:"volume_name"`
			ScreenshotMode    *string              `json:"screenshot_mode"`
			ScreenshotQuality *int                 `json:"screenshot_quality"`
			ScreenshotMaxEdge *int                 `json:"screenshot_max_edge"`
			BurstMode         *string              `json:"burst_mode"`
			KeepOneSource     *bool                `json:"keep_one_source"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		cur, err := s.db.GetArchiveConfig()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if req.TargetKind != nil && *req.TargetKind != "" {
			cur.TargetKind = *req.TargetKind
		}
		if req.TargetLocation != nil {
			cur.TargetLocation = *req.TargetLocation
		}
		if req.VolumeName != nil {
			cur.VolumeName = *req.VolumeName
		}
		if req.ScreenshotMode != nil && *req.ScreenshotMode != "" {
			cur.ScreenshotMode = *req.ScreenshotMode
		}
		if req.ScreenshotQuality != nil {
			cur.ScreenshotQuality = *req.ScreenshotQuality
		}
		if req.ScreenshotMaxEdge != nil {
			cur.ScreenshotMaxEdge = *req.ScreenshotMaxEdge
		}
		if req.BurstMode != nil && *req.BurstMode != "" {
			cur.BurstMode = *req.BurstMode
		}
		if req.KeepOneSource != nil {
			cur.KeepOneSource = *req.KeepOneSource
		}
		if req.Cloud != nil {
			cur.Cloud = req.Cloud
		}
		if err := validateDestinations(&cur); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		saved, err := s.db.SaveArchiveConfig(cur)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if previous := s.archivePreview.Load(); previous != nil && !sameArchiveSettings(previous.settings, saved) {
			s.archivePreview.CompareAndSwap(previous, nil)
		}
		s.archiveSettingsSaved(saved)
		if saved.TargetLocation != "" {
			saved.VolumeOnline, saved.FreeBytes, saved.TotalBytes = connector.VolumeSpaceForPath(saved.TargetLocation)
		}
		s.hub.RecordLedgerMutation("archive_config_updated", "ui", map[string]any{
			"target_location": saved.TargetLocation,
			"volume_name":     saved.VolumeName,
			"screenshot_mode": saved.ScreenshotMode,
			"burst_mode":      saved.BurstMode,
			"keep_one_source": saved.KeepOneSource,
		})
		writeJSON(w, http.StatusOK, saved)
	})

	s.mux.HandleFunc("POST /api/jobs/apply-plan", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PlanID  string `json:"plan_id"`
			Confirm bool   `json:"confirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.PlanID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "plan_id and confirm=true are required"})
			return
		}
		if !req.Confirm {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "explicit confirm=true is required to apply plan"})
			return
		}
		plan, err := s.db.GetPlanByID(req.PlanID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("plan not found: %v", err)})
			return
		}
		label := "归档对齐 · " + filepath.Base(plan.TargetLocation)
		job, ctx, already := s.hub.StartJob("archive_align", label, plan.TargetLocation)
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}
		s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
			j.PlanID = plan.ID
			j.TotalItems = len(plan.Items)
		})
		job.PlanID = plan.ID
		job.TotalItems = len(plan.Items)

		go func() {
			if !s.acquireBackgroundSlot(ctx, s.ioSem, job.ID, "排队中，等待其他归档或清理任务完成...") {
				s.hub.FinishJob(job.ID, hruntime.JobCancelled, "", nil)
				return
			}
			defer func() { <-s.ioSem }()

			res, applyErr := planner.ApplyLocalPlanWithProgress(ctx, s.db, plan.ID, true, func(p planner.ApplyProgress) {
				s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
					j.TotalItems = p.TotalItems
					j.ProcessedItems = p.ProcessedItems
					j.CopiedCount = p.CopiedCount
					j.CompressedCount = p.CompressedCount
					j.SkippedExisting = p.SkippedExisting
					j.SkippedArchived = p.SkippedArchived
					j.SkippedNonLocal = p.SkippedNonLocal
					j.BytesWritten = p.BytesWritten
					j.BytesSaved = p.BytesSaved
					j.CurrentFile = p.CurrentFile
				})
			})
			finalStatus := hruntime.JobCompleted
			errMsg := ""
			if errors.Is(applyErr, context.Canceled) {
				finalStatus = hruntime.JobCancelled
			} else if applyErr != nil {
				finalStatus = hruntime.JobFailed
				errMsg = applyErr.Error()
			}
			s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
				j.PlanID = plan.ID
				j.TotalItems = len(plan.Items)
				j.CopiedCount = res.CopiedCount
				j.CompressedCount = res.CompressedCount
				j.SkippedExisting = res.SkippedExisting
				j.SkippedArchived = res.SkippedArchived
				j.SkippedNonLocal = res.SkippedNonLocal
				j.BytesWritten = res.BytesWritten
				j.BytesSaved = res.BytesSaved
				if finalStatus == hruntime.JobCompleted {
					j.ProcessedItems = len(plan.Items)
				}
			})
			if finalStatus == hruntime.JobCompleted {
				s.hub.RecordLedgerMutation("plan_applied", "ui", map[string]any{
					"job_id":           job.ID,
					"plan_id":          res.PlanID,
					"copied_count":     res.CopiedCount,
					"compressed_count": res.CompressedCount,
					"skipped_archived": res.SkippedArchived,
					"bytes_saved":      res.BytesSaved,
					"status":           res.Status,
				})
			}
		}()

		writeJSON(w, http.StatusAccepted, job)
	})

	s.mux.HandleFunc("GET /api/discover/local", func(w http.ResponseWriter, r *http.Request) {
		candidates, err := builtin.Discover(r.Context(), scancatalog.Borrow(s.db), nil)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":      len(candidates),
			"candidates": candidates,
		})
	})

	s.mux.HandleFunc("GET /api/sources/health", s.sourceHealthHandler())

	s.mux.HandleFunc("POST /api/sources/rescan", func(w http.ResponseWriter, r *http.Request) {
		sourceID, ok := readRescanID(w, r)
		if !ok {
			return
		}
		report, err := builtin.RescanLocalSources(r.Context(), scancatalog.Borrow(s.db), sourceID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if len(report.Errors) > 0 {
			writeJSON(w, http.StatusOK, report)
			return
		}
		s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
			"sources_rescanned": report.SourcesRescanned,
			"new_assets":        report.NewAssets,
			"skipped_unchanged": report.SkippedUnchanged,
		})
		s.wakeAutoArchive()
		writeJSON(w, http.StatusOK, report)
	})

	s.mux.HandleFunc("POST /api/sources/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceID string `json:"source_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SourceID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source_id is required"})
			return
		}
		remRep, remOrphans, err := s.db.DeleteSource(req.SourceID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("source_removed", "ui", map[string]any{
			"source_id":             req.SourceID,
			"removed_replicas":      remRep,
			"removed_orphan_assets": remOrphans,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                    true,
			"source_id":             req.SourceID,
			"removed_replicas":      remRep,
			"removed_orphan_assets": remOrphans,
		})
	})

	// Non-blocking background scan jobs with real-time SSE progress & cancellation
	s.mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": s.hub.ListJobs()})
	})

	s.mux.HandleFunc("POST /api/jobs/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JobID string `json:"job_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JobID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "job_id is required"})
			return
		}
		if s.cancelAutoJob(w, r, req.JobID) {
			return
		}
		job, err := s.hub.CancelJob(req.JobID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, job)
	})

	s.mux.HandleFunc("POST /api/jobs/scan/local", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string            `json:"source_name"`
			Kind       domain.SourceKind `json:"kind"`
			Path       string            `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		absPath, err := filepath.Abs(req.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		name := strings.TrimSpace(req.SourceName)
		if name == "" {
			name = filepath.Base(absPath)
		}
		kind := req.Kind
		if kind == "" {
			kind = domain.SourceLocal
		}
		job, ctx, already := s.hub.StartJob(string(kind), name, absPath)
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}

		go func() {
			stats, scanErr := builtin.ScanDirectory(ctx, scancatalog.Borrow(s.db), name, kind, absPath, func(p source.Progress) {
				s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
					j.ScannedFiles = p.ScannedFiles
					j.MediaIndexed = p.MediaIndexed
					j.NewAssets = p.NewAssets
					j.DuplicateHits = p.DuplicateHits
					j.SkippedUnchanged = p.SkippedUnchanged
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
				j.SkippedUnchanged = stats.SkippedUnchanged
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
				s.wakeAutoArchive()
			}
		}()

		writeJSON(w, http.StatusAccepted, job)
	})

	s.mux.HandleFunc("POST /api/jobs/scan/takeout", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string `json:"source_name"`
			Path       string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		absPath, err := filepath.Abs(req.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		name := strings.TrimSpace(req.SourceName)
		if name == "" {
			name = "Google Takeout"
		}
		job, ctx, already := s.hub.StartJob(string(domain.SourceGooglePhotos), name, absPath)
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}
		go func() {
			stats, scanErr := googlephotos.Takeout{Name: name, Path: absPath}.Scan(ctx, scancatalog.Borrow(s.db), nil)
			status := hruntime.JobCompleted
			errMsg := ""
			if errors.Is(scanErr, context.Canceled) {
				status = hruntime.JobCancelled
			} else if scanErr != nil {
				status = hruntime.JobFailed
				errMsg = scanErr.Error()
			}
			s.hub.FinishJob(job.ID, status, errMsg, func(j *hruntime.ScanJob) {
				j.ScannedFiles = stats.ScannedFiles
				j.MediaIndexed = stats.MediaIndexed
				j.NewAssets = stats.NewAssets
				j.DuplicateHits = stats.DuplicateHits
				j.BytesHashed = stats.TotalBytesHashed
			})
			if scanErr == nil {
				s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
					"job_id":        job.ID,
					"source_id":     stats.SourceID,
					"source_name":   stats.SourceName,
					"media_indexed": stats.MediaIndexed,
				})
				s.wakeAutoArchive()
			}
		}()
		writeJSON(w, http.StatusAccepted, job)
	})

	s.mux.HandleFunc("POST /api/jobs/rescan", func(w http.ResponseWriter, r *http.Request) {
		sourceID, ok := readRescanID(w, r)
		if !ok {
			return
		}
		loc := sourceID
		label := "全部本地目录增量重扫"
		if loc == "" {
			loc = "all-local"
		} else if src, err := s.db.GetSourceByID(loc); err == nil {
			label = "增量重扫 · " + src.Name
		}
		job, ctx, already := s.hub.StartJob("rescan", label, loc)
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}
		go func() {
			report, scanErr := builtin.RescanLocalSources(ctx, scancatalog.Borrow(s.db), sourceID)
			status := hruntime.JobCompleted
			errMsg := ""
			if errors.Is(scanErr, context.Canceled) {
				status = hruntime.JobCancelled
			} else if scanErr != nil {
				status = hruntime.JobFailed
				errMsg = scanErr.Error()
			} else if len(report.Errors) > 0 {
				status = hruntime.JobFailed
				errMsg = fmt.Sprintf("%d 个来源未完成重扫，请检查连接和读取权限后重试。%s", len(report.Errors), report.Errors[0])
			}
			s.hub.FinishJob(job.ID, status, errMsg, func(j *hruntime.ScanJob) {
				j.MediaIndexed = report.MediaIndexed
				j.NewAssets = report.NewAssets
				j.DuplicateHits = report.DuplicateHits
				j.SkippedUnchanged = report.SkippedUnchanged
			})
			if status == hruntime.JobCompleted {
				s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
					"job_id":            job.ID,
					"sources_rescanned": report.SourcesRescanned,
					"new_assets":        report.NewAssets,
					"skipped_unchanged": report.SkippedUnchanged,
				})
				s.wakeAutoArchive()
			}
		}()
		writeJSON(w, http.StatusAccepted, job)
	})

	s.mux.HandleFunc("GET /api/connectors", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"connectors": source.BuiltinSpecs()})
	})

	s.mux.HandleFunc("GET /api/members", func(w http.ResponseWriter, r *http.Request) {
		members, err := s.db.ListMembers()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"members": members})
	})

	s.mux.HandleFunc("POST /api/members", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name string `json:"name"`
			Role string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
			return
		}
		m, err := s.db.AddMember(req.Name, req.Role)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("member_added", "ui", map[string]any{"member_id": m.ID, "name": m.Name})
		writeJSON(w, http.StatusOK, m)
	})

	s.mux.HandleFunc("POST /api/sync/snapshot", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode       string `json:"mode"`
			FilePath   string `json:"file_path"`
			DeviceName string `json:"device_name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.FilePath == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode and file_path are required"})
			return
		}
		if req.Mode == "export" {
			snap, err := s.db.ExportSnapshotToFile(req.DeviceName, req.FilePath)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"mode":        "export",
				"file_path":   req.FilePath,
				"device_name": snap.DeviceName,
				"assets":      len(snap.Assets),
				"replicas":    len(snap.Replicas),
			})
			return
		}
		if req.Mode == "import" {
			res, err := s.db.ImportSnapshotFromFile(req.FilePath)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			s.hub.RecordLedgerMutation("snapshot_merged", "ui", map[string]any{
				"source_device": res.SourceDevice,
				"new_assets":    res.NewFamilyAssets,
			})
			writeJSON(w, http.StatusOK, res)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be export or import"})
	})

	s.mux.HandleFunc("POST /api/sync/cloud", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			connector.CloudSyncConfig
			Action          string `json:"action"`
			UseArchiveCloud bool   `json:"use_archive_cloud"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		if req.UseArchiveCloud {
			cfg, err := s.db.GetArchiveConfig()
			if err != nil || cfg.Cloud == nil || req.Endpoint != cfg.Cloud.Endpoint || req.Region != cfg.Cloud.Region ||
				req.Bucket != cfg.Cloud.Bucket || req.Prefix != cfg.Cloud.Prefix || req.PathStyle != cfg.Cloud.PathStyle {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "cloud destination changed; reload archive settings"})
				return
			}
			ak := strings.TrimSpace(req.AccessKeyID)
			sk := strings.TrimSpace(req.SecretAccessKey)
			dest := cloudConnection(cfg.Cloud, ak, sk)
			if ak == "" || sk == "" {
				if vak, vsk, ok := s.s3Store().ResolveForDestination(dest); ok {
					dest.AccessKeyID = vak
					dest.SecretAccessKey = vsk
				}
			}
			if dest.AccessKeyID == "" || dest.SecretAccessKey == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 credentials are required"})
				return
			}
			dest.DeviceName = req.DeviceName
			req.CloudSyncConfig = dest
		} else if strings.TrimSpace(req.AccessKeyID) == "" && strings.TrimSpace(req.SecretAccessKey) == "" {
			if vak, vsk, ok := s.s3Store().ResolveForDestination(req.CloudSyncConfig); ok {
				req.AccessKeyID = vak
				req.SecretAccessKey = vsk
			}
		}
		res, err := connector.SyncWithS3Cloud(r.Context(), s.db, req.Action, req.CloudSyncConfig)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("snapshot_merged", "ui", map[string]any{
			"bucket":         res.Bucket,
			"pulled_devices": res.PulledDevices,
		})
		writeJSON(w, http.StatusOK, res)
	})

	s.mux.HandleFunc("GET /api/summary", func(w http.ResponseWriter, r *http.Request) {
		sum, err := s.db.Summary()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if sum.Library.Path != "" {
			if online, free, total := connector.VolumeSpaceForPath(sum.Library.Path); online {
				sum.Library.AvailableBytes = free
				sum.Library.TotalBytes = total
			}
		}
		writeJSON(w, http.StatusOK, sum)
	})

	s.photoRoutes()

	s.mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		exclRaw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("exclude_clutter")))
		excludeClutter := exclRaw == "1" || exclRaw == "true"
		tags, totalTagged, untaggedLocal, err := s.db.ListTagSummaries(excludeClutter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"total_tagged_assets":   totalTagged,
			"untagged_local_assets": untaggedLocal,
			"vision_available":      connector.CheckVisionTaggerAvailable(""),
			"tags":                  tags,
		})
	})

	s.mux.HandleFunc("POST /api/assets/tags", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetID string   `json:"asset_id"`
			Add     []string `json:"add"`
			Remove  []string `json:"remove"`
			Source  string   `json:"source"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.AssetID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "asset_id is required"})
			return
		}
		source := strings.TrimSpace(req.Source)
		if source == "" {
			source = "user"
		}
		tags, err := s.db.SetAssetTags(req.AssetID, req.Add, req.Remove, source, 1.0)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if source == "user" {
			desktopActor := "桌面端 · " + desktopDisplayName()
			actionLabel := ""
			if hasTag(req.Add, mobileFavoriteTag) {
				actionLabel = "收藏"
			} else if hasTag(req.Remove, mobileFavoriteTag) {
				actionLabel = "取消收藏"
			} else if hasTag(req.Add, mobileDiscardTag) {
				actionLabel = "标为杂图"
			} else if hasTag(req.Remove, mobileDiscardTag) {
				actionLabel = "移回照片"
			}
			if actionLabel != "" {
				_ = s.db.RecordAssetHandledBy(req.AssetID, desktopActor, actionLabel)
			}
		}
		s.hub.RecordLedgerMutation("asset_tagged", "ui", map[string]any{
			"asset_id": req.AssetID,
			"tags":     tags,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"asset_id": req.AssetID,
			"tags":     tags,
		})
	})

	s.mux.HandleFunc("POST /api/assets/batch-tags", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetIDs []string `json:"asset_ids"`
			Add      []string `json:"add"`
			Remove   []string `json:"remove"`
			Source   string   `json:"source"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		hasID := false
		for _, id := range req.AssetIDs {
			if strings.TrimSpace(id) != "" {
				hasID = true
				break
			}
		}
		if !hasID {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "asset_ids is required"})
			return
		}
		updated, err := s.db.BatchUpdateAssetTags(req.AssetIDs, req.Add, req.Remove, req.Source)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("assets_batch_tagged", "ui", map[string]any{
			"updated": updated,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"updated": updated,
		})
	})

	s.mux.HandleFunc("POST /api/jobs/tag-index", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode      string `json:"mode"`
			Limit     int    `json:"limit"`
			Reprocess bool   `json:"reprocess"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		if mode == "" {
			mode = "smart"
		}
		limit := req.Limit
		if limit <= 0 {
			limit = 300
		}

		job, ctx, already := s.hub.StartJob("tag_index", "智能内容标签索引", "all-assets")
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}

		go func() {
			if !s.acquireBackgroundSlot(ctx, s.aiSem, job.ID, "排队中，等待其他 AI 识别任务完成...") {
				s.hub.FinishJob(job.ID, hruntime.JobCancelled, "", nil)
				return
			}
			defer func() { <-s.aiSem }()

			scanned, ruleTagged, jobErr := s.db.IndexRuleTags()
			totalItems := 0
			processed := 0
			taggedCount := ruleTagged

			s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
				j.ScannedFiles = scanned
				j.TaggedCount = taggedCount
			})

			if jobErr == nil && ctx.Err() == nil && mode != "rules" {
				helperBin := connector.ResolveVisionTaggerHelper("")
				if connector.CheckVisionTaggerAvailable(helperBin) {
					items, listErr := s.db.ListLocalPhotosForVision(limit, req.Reprocess)
					if listErr != nil {
						jobErr = listErr
					} else if len(items) > 0 {
						totalItems = len(items)
						s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
							j.TotalItems = totalItems
							j.ProcessedItems = 0
							j.TaggedCount = taggedCount
						})

						const chunkSize = 8
						for start := 0; start < len(items); start += chunkSize {
							if ctx.Err() != nil {
								jobErr = ctx.Err()
								break
							}
							end := start + chunkSize
							if end > len(items) {
								end = len(items)
							}
							chunk := items[start:end]

							results, batchErr := connector.RunVisionTaggerBatch(ctx, helperBin, chunk)
							if batchErr != nil {
								jobErr = batchErr
								break
							}

							// Only persist results for items in this batch, using the same
							// screenshot and people rules as the interactive preview.
							inputs := make(map[string]ledger.VisionInputItem, len(chunk))
							for _, it := range chunk {
								inputs[it.AssetID] = it
							}
							chunkTagged := 0
							writeErr := s.db.WithBatchTx(func() error {
								for _, res := range results {
									it, ok := inputs[res.AssetID]
									if !ok || res.Error != "" {
										continue
									}
									res.Tags = photoreview.Assess(it, res).Tags
									wrote := false
									if len(res.Tags) > 0 {
										if err := s.db.AddVisionTags(res.AssetID, res.Tags, 0.85); err != nil {
											return err
										}
										wrote = true
									}
									if strings.TrimSpace(res.OCRSnippet) != "" {
										if err := s.db.SetAssetOCRSnippet(res.AssetID, res.OCRSnippet); err != nil {
											return err
										}
										wrote = true
									}
									if wrote {
										chunkTagged++
									}
									if err := s.db.MarkVisionIndexed(res.AssetID); err != nil {
										return err
									}
								}
								return nil
							})
							if writeErr != nil {
								jobErr = writeErr
								break
							}

							processed += len(chunk)
							taggedCount += chunkTagged
							lastFile := filepath.Base(chunk[len(chunk)-1].Path)
							s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
								j.TotalItems = totalItems
								j.ProcessedItems = processed
								j.TaggedCount = taggedCount
								j.CurrentFile = lastFile
							})

							if end < len(items) && !waitBackgroundCooldown(ctx, 250*time.Millisecond) {
								jobErr = ctx.Err()
								break
							}
						}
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
				j.ScannedFiles = scanned
				j.TotalItems = totalItems
				j.ProcessedItems = processed
				j.TaggedCount = taggedCount
			})
			if finalStatus == hruntime.JobCompleted {
				s.hub.RecordLedgerMutation("tags_indexed", "core", map[string]any{
					"job_id":          job.ID,
					"mode":            mode,
					"scanned_files":   scanned,
					"total_items":     totalItems,
					"processed_items": processed,
					"tagged_count":    taggedCount,
				})
			}
		}()

		writeJSON(w, http.StatusAccepted, job)
	})

	s.mux.HandleFunc("POST /api/assets/category", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetID  string               `json:"asset_id"`
			Category domain.AssetCategory `json:"category"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AssetID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "asset_id and category are required"})
			return
		}
		if err := s.db.SetAssetCategory(req.AssetID, req.Category); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		catAction := "移回照片"
		if req.Category == domain.CategoryNonPhoto || req.Category == domain.CategoryScreenshot {
			catAction = "标为杂图"
		}
		_ = s.db.RecordAssetHandledBy(req.AssetID, "桌面端 · "+desktopDisplayName(), catAction)
		s.hub.RecordLedgerMutation("asset_categorized", "ui", map[string]any{
			"asset_id": req.AssetID,
			"category": req.Category,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	s.mux.HandleFunc("POST /api/assets/batch-category", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetIDs []string `json:"asset_ids"`
			Category string   `json:"category"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		hasID := false
		for _, id := range req.AssetIDs {
			if strings.TrimSpace(id) != "" {
				hasID = true
				break
			}
		}
		if !hasID {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "asset_ids is required"})
			return
		}
		cat := domain.AssetCategory(strings.TrimSpace(req.Category))
		switch cat {
		case domain.CategoryFamily, domain.CategoryNonPhoto, domain.CategoryScreenshot, domain.CategoryUnclassified:
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid category"})
			return
		}
		updated, err := s.db.BatchSetAssetCategory(req.AssetIDs, cat)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("assets_batch_categorized", "ui", map[string]any{
			"updated":  updated,
			"category": string(cat),
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"updated":  updated,
			"category": string(cat),
		})
	})

	s.mux.HandleFunc("GET /api/media/file", func(w http.ResponseWriter, r *http.Request) {
		replicaID := r.URL.Query().Get("replica_id")
		if replicaID == "" {
			http.NotFound(w, r)
			return
		}
		rep, err := s.db.GetReplicaByID(replicaID)
		if err != nil || rep.URI == "" {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(rep.URI, "s3://") {
			s.serveS3MediaPreview(w, r, rep)
			return
		}
		if strings.Contains(rep.URI, "://") {
			http.NotFound(w, r)
			return
		}
		servePath, contentType, err := media.ResolveDisplayMedia(rep.URI, rep.SHA256)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeFile(w, r, servePath)
	})

	s.mux.HandleFunc("POST /api/media/video/apple-session", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ReplicaID string `json:"replica_id"`
			LocalPath string `json:"local_path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		replicaID := strings.TrimSpace(req.ReplicaID)
		localPath := strings.TrimSpace(req.LocalPath)
		if replicaID == "" || localPath == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "replica_id and local_path are required"})
			return
		}
		rep, err := s.db.GetReplicaByID(replicaID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "replica not found"})
			return
		}
		if !strings.HasPrefix(rep.URI, "apple-photos://") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "replica is not an Apple Photos asset"})
			return
		}
		cleanPath := filepath.Clean(localPath)
		st, statErr := os.Stat(cleanPath)
		if statErr != nil || st.IsDir() || !st.Mode().IsRegular() || st.Size() <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "local_path must be an existing non-empty regular file"})
			return
		}

		s.appleVideoMu.Lock()
		s.appleVideoPaths[replicaID] = cleanPath
		s.appleVideoMu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"replica_id": replicaID,
			"stream_url": "/api/media/video?replica_id=" + url.QueryEscape(replicaID),
		})
	})

	s.mux.HandleFunc("GET /api/media/video", func(w http.ResponseWriter, r *http.Request) {
		replicaID := strings.TrimSpace(r.URL.Query().Get("replica_id"))
		if replicaID == "" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "replica_id is required"})
			return
		}
		rep, err := s.db.GetReplicaByID(replicaID)
		if err != nil || rep.URI == "" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "replica not found"})
			return
		}

		var videoPath string
		if strings.HasPrefix(rep.URI, "apple-photos://") {
			s.appleVideoMu.RLock()
			videoPath = s.appleVideoPaths[replicaID]
			s.appleVideoMu.RUnlock()
			if videoPath == "" {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "apple video session not initialized"})
				return
			}
		} else if strings.Contains(rep.URI, "://") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "non-local media cannot be streamed"})
			return
		} else {
			videoPath = rep.URI
		}

		f, openErr := os.Open(videoPath)
		if openErr != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "video file not found"})
			return
		}
		defer f.Close()

		st, statErr := f.Stat()
		if statErr != nil || st.IsDir() {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "video file not found"})
			return
		}

		w.Header().Set("Content-Type", media.VideoContentType(videoPath))
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeContent(w, r, filepath.Base(videoPath), st.ModTime(), f)
	})

	s.mux.HandleFunc("POST /api/media/open-external", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ReplicaID string `json:"replica_id"`
			LocalPath string `json:"local_path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		replicaID := strings.TrimSpace(req.ReplicaID)
		if replicaID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "replica_id is required"})
			return
		}
		rep, err := s.db.GetReplicaByID(replicaID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "replica not found"})
			return
		}

		var targetPath string
		if rep.URI != "" && !strings.Contains(rep.URI, "://") {
			targetPath = filepath.Clean(rep.URI)
		} else if strings.HasPrefix(rep.URI, "apple-photos://") {
			s.appleVideoMu.RLock()
			targetPath = s.appleVideoPaths[replicaID]
			s.appleVideoMu.RUnlock()
			if targetPath == "" && strings.TrimSpace(req.LocalPath) != "" {
				candidate := filepath.Clean(strings.TrimSpace(req.LocalPath))
				if st, sErr := os.Stat(candidate); sErr == nil && !st.IsDir() && st.Mode().IsRegular() {
					targetPath = candidate
				}
			}
			if targetPath == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot open non-local media directly"})
				return
			}
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot open non-local media directly"})
			return
		}

		st, statErr := os.Stat(targetPath)
		if statErr != nil || st.IsDir() {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "media file not found on disk"})
			return
		}

		if err := openExternalFileFn(r.Context(), targetPath); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"path": targetPath,
		})
	})

	s.mux.HandleFunc("GET /api/duplicates", func(w http.ResponseWriter, r *http.Request) {
		clusters, err := s.db.ListDuplicateClusters()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"clusters": clusters})
	})

	s.mux.HandleFunc("GET /api/duplicates/overview", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sourceID := strings.TrimSpace(q.Get("source_id"))
		category := strings.TrimSpace(q.Get("category"))
		requestedLimit, err := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
		if err != nil {
			requestedLimit = 0
		}
		limit := ledger.DedupeInsightLimit(requestedLimit)
		offset := 0
		if q.Has("offset") {
			n, err := strconv.ParseUint(strings.TrimSpace(q.Get("offset")), 10, strconv.IntSize-1)
			if err != nil || len(q["offset"]) != 1 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "offset must be a non-negative integer"})
				return
			}
			offset = int(n)
		}
		bd, err := s.db.DedupeBreakdown(sourceID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		items, err := s.db.ListDedupeInsightsPage(category, sourceID, limit, offset)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if items == nil {
			items = []domain.DedupeInsightItem{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"source_id": sourceID,
			"breakdown": bd,
			"insights":  items,
			"category":  category,
			"limit":     limit,
			"offset":    offset,
		})
	})

	s.mux.HandleFunc("POST /api/similar/preference", s.similarPreference)

	s.mux.HandleFunc("GET /api/similar", func(w http.ResponseWriter, r *http.Request) {
		maxDist := 8
		if q := r.URL.Query().Get("max_distance"); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n > 0 {
				maxDist = n
			}
		}
		clusters, err := s.db.SimilarReview(r.Context(), maxDist)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"max_distance": maxDist, "clusters": clusters})
	})

	s.mux.HandleFunc("GET /api/bursts", func(w http.ResponseWriter, r *http.Request) {
		windowSec := 8
		if q := r.URL.Query().Get("window"); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n > 0 {
				windowSec = n
			}
		}
		maxDist := 14
		if q := r.URL.Query().Get("max_distance"); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n > 0 {
				maxDist = n
			}
		}
		stacks, err := s.db.ListBurstStacks(windowSec, maxDist)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":        len(stacks),
			"window":       windowSec,
			"max_distance": maxDist,
			"stacks":       stacks,
		})
	})

	s.mux.HandleFunc("POST /api/scan/s3", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OnlyMissing     bool   `json:"only_missing"`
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
		stats, err := s3oss.Bucket{
			OnlyMissing:     req.OnlyMissing,
			SourceName:      req.SourceName,
			Endpoint:        req.Endpoint,
			Region:          req.Region,
			Bucket:          req.Bucket,
			Prefix:          req.Prefix,
			AccessKeyID:     req.AccessKeyID,
			SecretAccessKey: req.SecretAccessKey,
			PathStyle:       req.PathStyle,
			MaxKeys:         req.MaxKeys,
		}.Scan(r.Context(), scancatalog.Borrow(s.db), nil)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
			"source_id":     stats.SourceID,
			"source_name":   stats.SourceName,
			"media_indexed": stats.MediaIndexed,
		})
		writeJSON(w, http.StatusOK, stats)
	})

	s.mux.HandleFunc("POST /api/scan/takeout", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string `json:"source_name"`
			Path       string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		stats, err := googlephotos.Takeout{Name: req.SourceName, Path: req.Path}.Scan(r.Context(), scancatalog.Borrow(s.db), nil)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
			"source_id":     stats.SourceID,
			"source_name":   stats.SourceName,
			"media_indexed": stats.MediaIndexed,
		})
		s.wakeAutoArchive()
		writeJSON(w, http.StatusOK, stats)
	})

	s.mux.HandleFunc("GET /api/apple-photos/status", func(w http.ResponseWriter, r *http.Request) {
		st, err := applephotos.Library{}.CheckStatus(r.Context())
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"platform": "macos", "authorizationStatus": "helper_not_built", "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/scan/apple-photos", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string `json:"source_name"`
			Limit      int    `json:"limit"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		stats, err := applephotos.Library{Name: req.SourceName, Limit: req.Limit}.Scan(r.Context(), scancatalog.Borrow(s.db), nil)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
			"source_id":     stats.SourceID,
			"source_name":   stats.SourceName,
			"media_indexed": stats.MediaIndexed,
		})
		writeJSON(w, http.StatusOK, stats)
	})

	s.mux.HandleFunc("POST /api/scan/apple-photos/ingest", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string               `json:"source_name"`
			Records    []applephotos.Record `json:"records"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		stats, err := applephotos.Records{Name: req.SourceName, Items: req.Records}.Scan(r.Context(), scancatalog.Borrow(s.db), nil)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
			"source_id":     stats.SourceID,
			"source_name":   stats.SourceName,
			"media_indexed": stats.MediaIndexed,
		})
		writeJSON(w, http.StatusOK, stats)
	})

	s.mux.HandleFunc("POST /api/plans/sync-google-photos", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PlanID      string `json:"plan_id"`
			AccessToken string `json:"access_token"`
			AlbumTitle  string `json:"album_title"`
			Confirm     bool   `json:"confirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		res, err := connector.SyncPlanToGooglePhotos(r.Context(), s.db, connector.GooglePhotosSyncConfig{
			PlanID:      req.PlanID,
			AccessToken: req.AccessToken,
			AlbumTitle:  req.AlbumTitle,
			Confirm:     req.Confirm,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("plan_applied", "ui", map[string]any{
			"plan_id":        res.PlanID,
			"uploaded_count": res.UploadedCount,
			"status":         res.Status,
		})
		writeJSON(w, http.StatusOK, res)
	})

	s.mux.HandleFunc("POST /api/scan/local", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string            `json:"source_name"`
			Kind       domain.SourceKind `json:"kind"`
			Path       string            `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		if req.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		if req.SourceName == "" {
			req.SourceName = req.Path
		}
		stats, err := builtin.ScanDirectory(r.Context(), scancatalog.Borrow(s.db), req.SourceName, req.Kind, req.Path, nil)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
			"source_id":      stats.SourceID,
			"source_name":    stats.SourceName,
			"media_indexed":  stats.MediaIndexed,
			"duplicate_hits": stats.DuplicateHits,
		})
		s.wakeAutoArchive()
		writeJSON(w, http.StatusOK, stats)
	})

	s.mux.HandleFunc("POST /api/plans/preview", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetKind        domain.SourceKind `json:"target_kind"`
			TargetLocation    string            `json:"target_location"`
			Persist           bool              `json:"persist"`
			ScreenshotMode    string            `json:"screenshot_mode"`
			ScreenshotQuality int               `json:"screenshot_quality"`
			ScreenshotMaxEdge int               `json:"screenshot_max_edge"`
			BurstMode         string            `json:"burst_mode"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.TargetKind == "" {
			req.TargetKind = domain.SourceLocal
		}
		if req.TargetLocation == "" {
			req.TargetLocation = "/Volumes/FamilyArchive"
		}
		plan, err := planner.BuildArchivePlanWithOptions(s.db, req.TargetKind, req.TargetLocation, req.Persist, planner.PlanOptions{
			ScreenshotMode:    req.ScreenshotMode,
			ScreenshotQuality: req.ScreenshotQuality,
			ScreenshotMaxEdge: req.ScreenshotMaxEdge,
			BurstMode:         req.BurstMode,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordPlan(plan.ID, "ui")
		writeJSON(w, http.StatusOK, plan)
	})

	s.mux.HandleFunc("POST /api/plans/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PlanID  string `json:"plan_id"`
			Confirm bool   `json:"confirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlanID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "plan_id and confirm=true are required"})
			return
		}
		res, err := planner.ApplyLocalPlan(s.db, req.PlanID, req.Confirm)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("plan_applied", "ui", map[string]any{
			"plan_id":          res.PlanID,
			"copied_count":     res.CopiedCount,
			"skipped_archived": res.SkippedArchived,
			"status":           res.Status,
		})
		writeJSON(w, http.StatusOK, res)
	})

	// Safe reversible Trash cleanup + 1-click Undo endpoints
	s.mux.HandleFunc("POST /api/cleanup/preview", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetID        string            `json:"asset_id"`
			AssetIDs       []string          `json:"asset_ids"`
			Scope          string            `json:"scope"`
			MaxDistance    int               `json:"max_distance"`
			Window         int               `json:"window"`
			KeepOverrides  map[string]string `json:"keep_overrides"`
			TargetLocation string            `json:"target_location"`
			KeepOneSource  *bool             `json:"keep_one_source"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		plan, err := planner.BuildCleanupPlanWithOptions(s.db, planner.CleanupPreviewOptions{
			AssetID:        req.AssetID,
			AssetIDs:       req.AssetIDs,
			Scope:          req.Scope,
			MaxDistance:    req.MaxDistance,
			Window:         req.Window,
			KeepOverrides:  req.KeepOverrides,
			TargetLocation: req.TargetLocation,
			KeepOneSource:  req.KeepOneSource,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, plan)
	})

	s.mux.HandleFunc("POST /api/cleanup/execute", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Items   []planner.CleanupActionItem `json:"items"`
			Confirm bool                        `json:"confirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		res, err := planner.ExecuteTrashCleanup(s.db, req.Items, req.Confirm)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("cleanup_executed", "ui", res.EventPayload(s.db))
		writeJSON(w, http.StatusOK, res)
	})

	s.mux.HandleFunc("POST /api/jobs/cleanup", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Items   []planner.CleanupActionItem `json:"items"`
			Confirm bool                        `json:"confirm"`
			Label   string                      `json:"label"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		if !req.Confirm {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "explicit confirm=true is required to execute cleanup"})
			return
		}
		if len(req.Items) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "items list is empty"})
			return
		}
		label := strings.TrimSpace(req.Label)
		if label == "" {
			label = "移入废纸篓清理"
		}
		job, ctx, already := s.hub.StartJob("cleanup_trash", label, "cleanup-trash")
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}
		itemsCopy := append([]planner.CleanupActionItem(nil), req.Items...)
		s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
			j.TotalItems = len(itemsCopy)
		})
		job.TotalItems = len(itemsCopy)

		go func() {
			if !s.acquireBackgroundSlot(ctx, s.ioSem, job.ID, "排队中，等待归档或清理任务完成...") {
				s.hub.FinishJob(job.ID, hruntime.JobCancelled, "", nil)
				return
			}
			defer func() { <-s.ioSem }()

			lastProcessed := 0
			res, execErr := planner.ExecuteTrashCleanupWithProgress(ctx, s.db, itemsCopy, true, 30*time.Millisecond, func(p planner.CleanupProgress) {
				lastProcessed = p.ProcessedItems
				s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
					j.TotalItems = p.TotalItems
					j.ProcessedItems = p.ProcessedItems
					j.TrashedCount = p.TrashedCount
					j.SkippedCount = p.SkippedCount
					j.ReclaimedBytes = p.ReclaimedBytes
					j.CurrentFile = p.CurrentFile
				})
			})
			finalStatus := hruntime.JobCompleted
			errMsg := ""
			if errors.Is(execErr, context.Canceled) || ctx.Err() != nil {
				finalStatus = hruntime.JobCancelled
			} else if execErr != nil {
				finalStatus = hruntime.JobFailed
				errMsg = execErr.Error()
			}
			// Resolve the delta before job_completed can trigger new library reads.
			var payload map[string]any
			if res.TrashedCount > 0 {
				payload = res.EventPayload(s.db)
				payload["job_id"] = job.ID
			}
			s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
				j.TotalItems = len(itemsCopy)
				if finalStatus == hruntime.JobCompleted {
					j.ProcessedItems = len(itemsCopy)
				} else {
					j.ProcessedItems = lastProcessed
				}
				j.TrashedCount = res.TrashedCount
				j.SkippedCount = res.SkippedCount
				j.ReclaimedBytes = res.ReclaimedByte
			})
			if payload != nil {
				s.hub.RecordLedgerMutation("cleanup_executed", "ui", payload)
			}
		}()

		writeJSON(w, http.StatusAccepted, job)
	})

	s.deletionRoutes()
	s.tierRoutes()
	s.tierRunRoutes()
	s.mux.HandleFunc("GET /api/cleanup/logs", func(w http.ResponseWriter, r *http.Request) {
		logs, err := s.db.ListCleanupLogs(60)
		if err == nil {
			err = s.cleanupMetadata(logs)
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
	})

	s.mux.HandleFunc("POST /api/cleanup/restore", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LogID string `json:"log_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.LogID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "log_id is required"})
			return
		}
		if !s.archiveScope.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "归档任务进行中，请稍后再试"})
			return
		}
		defer s.archiveScope.Unlock()
		if !s.canChangeMark(w, req.LogID) {
			return
		}
		entry, err := planner.RestoreTrashedItem(s.db, req.LogID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("cleanup_restored", "ui", map[string]any{
			"log_id":       entry.ID,
			"original_uri": entry.OriginalURI,
		})
		writeJSON(w, http.StatusOK, entry)
	})

	// Mode B Extension: Built-in BYOK AI Providers, Persistent Config, Model Discovery & Photo Advisor
	s.ollamaRoutes()
	s.mux.HandleFunc("GET /api/ai/providers", func(w http.ResponseWriter, r *http.Request) {
		presets := ai.ListProviderPresets(r.Context(), s.ollamaHostOverride)
		writeJSON(w, http.StatusOK, map[string]any{
			"providers": presets,
		})
	})

	s.mux.HandleFunc("POST /api/ai/providers/open-console", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProviderID string `json:"provider_id"`
			URL        string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		openedURL, err := ai.OpenProviderConsole(r.Context(), req.ProviderID, req.URL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"provider_id": strings.TrimSpace(req.ProviderID),
			"url":         openedURL,
		})
	})

	s.mux.HandleFunc("GET /api/ai/config", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := s.db.GetAIConfig()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, cfg)
	})

	s.mux.HandleFunc("POST /api/ai/config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProviderID     *string `json:"provider_id"`
			BaseURL        *string `json:"base_url"`
			APIKey         *string `json:"api_key"`
			Model          *string `json:"model"`
			SendThumbnails *bool   `json:"send_thumbnails"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		cur, err := s.db.GetAIConfig()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if req.ProviderID != nil {
			cur.ProviderID = *req.ProviderID
		}
		if req.BaseURL != nil {
			cur.BaseURL = *req.BaseURL
		}
		if req.APIKey != nil {
			cur.APIKey = *req.APIKey
		}
		if req.Model != nil {
			cur.Model = *req.Model
		}
		if req.SendThumbnails != nil {
			cur.SendThumbnails = *req.SendThumbnails
		}
		saved, err := s.db.SaveAIConfig(cur)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		// Never broadcast api_key over SSE!
		s.hub.RecordLedgerMutation("ai_config_updated", "ui", map[string]any{
			"provider_id": saved.ProviderID,
			"model":       saved.Model,
			"configured":  saved.Configured,
			"has_api_key": saved.HasAPIKey,
		})
		writeJSON(w, http.StatusOK, saved)
	})

	s.mux.HandleFunc("POST /api/ai/models", func(w http.ResponseWriter, r *http.Request) {
		var req ai.BYOKConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		models, err := ai.FetchAvailableModels(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":  len(models),
			"models": models,
		})
	})

	s.mux.HandleFunc("POST /api/ai/test", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProviderID     string `json:"provider_id"`
			BaseURL        string `json:"base_url"`
			APIKey         string `json:"api_key"`
			Model          string `json:"model"`
			SendThumbnails *bool  `json:"send_thumbnails"`
			SaveOnSuccess  bool   `json:"save_on_success"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		sendThumbs := true
		if cur, err := s.db.GetAIConfig(); err == nil {
			sendThumbs = cur.SendThumbnails
		}
		if req.SendThumbnails != nil {
			sendThumbs = *req.SendThumbnails
		}
		byok := ai.BYOKConfig{
			BaseURL:        req.BaseURL,
			APIKey:         req.APIKey,
			Model:          req.Model,
			SendThumbnails: sendThumbs,
		}
		reply, err := ai.TestBYOKConnection(r.Context(), byok)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		respPayload := map[string]any{
			"ok":    true,
			"model": req.Model,
			"reply": reply,
		}
		if req.SaveOnSuccess {
			cur, _ := s.db.GetAIConfig()
			if strings.TrimSpace(req.ProviderID) != "" {
				cur.ProviderID = strings.TrimSpace(req.ProviderID)
			} else if cur.ProviderID == "" {
				cur.ProviderID = "custom"
			}
			cur.BaseURL = req.BaseURL
			cur.APIKey = req.APIKey
			cur.Model = req.Model
			cur.SendThumbnails = sendThumbs
			cur.LastTestReply = reply
			if saved, saveErr := s.db.SaveVerifiedAIConfig(r.Context(), cur); saveErr == nil {
				respPayload["saved"] = true
				respPayload["config"] = saved
				s.hub.RecordLedgerMutation("ai_config_updated", "ui", map[string]any{
					"provider_id": saved.ProviderID,
					"model":       saved.Model,
					"configured":  saved.Configured,
					"has_api_key": saved.HasAPIKey,
				})
			}
		}
		writeJSON(w, http.StatusOK, respPayload)
	})

	s.mux.HandleFunc("POST /api/ai/advise-cleanup", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ai.BYOKConfig
			Scope       string `json:"scope"`
			MaxDistance int    `json:"max_distance"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		res, err := ai.AdviseCleanup(r.Context(), s.db, req.BYOKConfig, req.Scope, req.MaxDistance)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	s.mux.HandleFunc("POST /api/jobs/ai-advise", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ai.BYOKConfig
			Scope       string `json:"scope"`
			MaxDistance int    `json:"max_distance"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		scope := strings.TrimSpace(req.Scope)
		if scope == "" {
			scope = "all"
		}
		job, ctx, already := s.hub.StartJob("ai_advise", "AI 参谋审图", scope)
		if already {
			writeJSON(w, http.StatusAccepted, job)
			return
		}

		go func() {
			if !s.acquireBackgroundSlot(ctx, s.aiSem, job.ID, "排队中，等待智能标签识别完成后开始 AI 审图...") {
				s.hub.FinishJob(job.ID, hruntime.JobCancelled, "", nil)
				return
			}
			defer func() { <-s.aiSem }()

			// Bound both library preparation and the provider request.
			reviewCtx, stop := context.WithTimeout(ctx, 4*time.Minute)
			defer stop()
			res, advErr := ai.AdviseCleanupWithProgress(reviewCtx, s.db, req.BYOKConfig, scope, req.MaxDistance, func(phase string) {
				s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) { j.CurrentFile = phase })
			})
			finalStatus := hruntime.JobCompleted
			errMsg := ""
			switch {
			case ctx.Err() != nil:
				finalStatus = hruntime.JobCancelled
			case errors.Is(advErr, context.DeadlineExceeded) || reviewCtx.Err() != nil:
				finalStatus = hruntime.JobFailed
				errMsg = "AI 审图等待超时，请稍后重试"
			case advErr != nil:
				finalStatus = hruntime.JobFailed
				errMsg = advErr.Error()
			}
			s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
				if finalStatus == hruntime.JobCompleted {
					j.AdviceResult = &res
				}
			})
		}()

		writeJSON(w, http.StatusAccepted, job)
	})

	// AI Harness auto-discovery, 1-click plugin & MCP installer, live verifier, and Terminal launcher
	s.mux.HandleFunc("GET /api/ai/harnesses", func(w http.ResponseWriter, r *http.Request) {
		v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("verify")))
		verify := v == "1" || v == "true"
		report := ai.InspectHarnesses(r.Context(), s.harnessEnv(), verify)
		writeJSON(w, http.StatusOK, report)
	})

	s.mux.HandleFunc("POST /api/ai/harnesses/install", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			HarnessID string `json:"harness_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		harnessID := strings.TrimSpace(req.HarnessID)
		if harnessID == "" {
			harnessID = "all"
		}
		report, installed, err := ai.InstallHarness(r.Context(), s.harnessEnv(), harnessID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("harnesses_updated", "ui", map[string]any{
			"installed":       installed,
			"detected_count":  report.DetectedCount,
			"installed_count": report.InstalledCount,
			"healthy_count":   report.HealthyCount,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"installed": installed,
			"report":    report,
		})
	})

	s.mux.HandleFunc("POST /api/ai/harnesses/verify", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			HarnessID string `json:"harness_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		report := ai.InspectHarnesses(r.Context(), s.harnessEnv(), true)
		writeJSON(w, http.StatusOK, report)
	})

	s.mux.HandleFunc("POST /api/ai/harnesses/launch-terminal", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			HarnessID string `json:"harness_id"`
			Prompt    string `json:"prompt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.HarnessID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "harness_id is required"})
			return
		}
		res, err := ai.LaunchHarnessTerminal(r.Context(), s.harnessEnv(), req.HarnessID, req.Prompt)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":         false,
				"harness_id": res.HarnessID,
				"terminal":   res.Terminal,
				"command":    res.Command,
				"error":      err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	// DeskLoop AI-Native UI state & App Actions control plane
	s.mux.HandleFunc("GET /api/ui/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.hub.State())
	})

	s.mux.HandleFunc("POST /api/ui/yike-picker", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Open    *bool `json:"open"`
			Saved   *int  `json:"saved"`
			Pending *int  `json:"pending"`
			Failed  *int  `json:"failed"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF ||
			req.Open == nil || req.Saved == nil || req.Pending == nil || req.Failed == nil ||
			*req.Saved < 0 || *req.Pending < 0 || *req.Failed < 0 || (!*req.Open && *req.Pending != 0) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid picker progress"})
			return
		}
		s.hub.ReportYikePicker(hruntime.YikePickerProgress{
			Open: *req.Open, Saved: *req.Saved, Pending: *req.Pending, Failed: *req.Failed,
		})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	s.mux.HandleFunc("POST /api/ui/state", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ActiveTab         string `json:"active_tab"`
			SelectedAssetID   string `json:"selected_asset_id"`
			UpdatePopoverOpen *bool  `json:"update_popover_open"`
			AppVersion        string `json:"app_version"`
			AppBuild          int    `json:"app_build"`
			AppChannel        string `json:"app_channel"`
			BundleID          string `json:"bundle_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		st := s.hub.UpdateUIState(req.ActiveTab, req.SelectedAssetID, "ui")
		if req.AppVersion != "" || req.AppBuild > 0 || req.AppChannel != "" || req.BundleID != "" {
			st = s.hub.SetAppMetadata(req.AppVersion, req.AppBuild, req.AppChannel, req.BundleID)
		}
		if req.UpdatePopoverOpen != nil {
			st = s.hub.SetUpdatePopoverOpen(*req.UpdatePopoverOpen)
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/app-actions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string         `json:"action"`
			Actor  string         `json:"actor"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action is required"})
			return
		}
		actor := req.Actor
		if actor == "" {
			actor = "cli"
		}
		st, err := s.hub.TriggerAppAction(req.Action, actor, req.Params)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.mux.HandleFunc("POST /api/capture/result", func(w http.ResponseWriter, r *http.Request) {
		var res hruntime.CaptureResult
		if err := json.NewDecoder(r.Body).Decode(&res); err != nil || res.RequestID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id is required"})
			return
		}
		ok := s.hub.CompleteWindowCapture(res)
		writeJSON(w, http.StatusOK, map[string]any{"delivered": ok})
	})

	// Server-Sent Events stream so the Tauri/React shell reacts live to MCP tool calls.
	s.mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch, unsub := s.hub.Subscribe()
		defer unsub()

		initBytes, _ := json.Marshal(s.hub.State())
		_, _ = fmt.Fprintf(w, "event: state\ndata: %s\n\n", initBytes)
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				raw, _ := json.Marshal(ev)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, raw)
				flusher.Flush()
			}
		}
	})
}
