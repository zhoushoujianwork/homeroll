package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/googlephotos"
)

const googlePhotosWriteNotEnabledMsg = "google photos write permission not enabled; authorize backup destination first"

type googleArchivePreviewState struct {
	ID         string
	AlbumTitle string
	Plan       domain.SyncPlan
}

// SetGoogleSecretStoreForTest overrides the Google secret store for hermetic server tests.
func (s *Server) SetGoogleSecretStoreForTest(store *connector.GoogleSecretStore) {
	s.googleOAuthMu.Lock()
	defer s.googleOAuthMu.Unlock()
	if store == nil {
		s.googleSecretStore = &connector.GoogleSecretStore{}
	} else {
		s.googleSecretStore = store
	}
}

// SetGoogleEndpointsForTest overrides Google OAuth/Picker/Photos API endpoints for hermetic server tests.
func (s *Server) SetGoogleEndpointsForTest(oauth connector.GoogleOAuthEndpoints, pickerBaseURL, photosBaseURL string, client *http.Client) {
	s.googleOAuthMu.Lock()
	defer s.googleOAuthMu.Unlock()
	s.googleOAuthEndpoints = oauth
	s.googlePickerBaseURL = strings.TrimSpace(pickerBaseURL)
	s.googlePhotosBaseURL = strings.TrimSpace(photosBaseURL)
	s.googleHTTPClient = client
}

func (s *Server) googleStore() *connector.GoogleSecretStore {
	s.googleOAuthMu.Lock()
	store := s.googleSecretStore
	s.googleOAuthMu.Unlock()
	if store == nil {
		return &connector.GoogleSecretStore{}
	}
	return store
}

func (s *Server) googleConfigSnapshot() (connector.GoogleOAuthEndpoints, string, string, *http.Client) {
	s.googleOAuthMu.Lock()
	defer s.googleOAuthMu.Unlock()
	return s.googleOAuthEndpoints, s.googlePickerBaseURL, s.googlePhotosBaseURL, s.googleHTTPClient
}

func (s *Server) setGoogleLastError(msg string) {
	s.googleOAuthMu.Lock()
	s.googleLastError = strings.TrimSpace(msg)
	s.googleOAuthMu.Unlock()
}

func (s *Server) getGoogleLastError() string {
	s.googleOAuthMu.Lock()
	defer s.googleOAuthMu.Unlock()
	return s.googleLastError
}

func (s *Server) buildGoogleStatus() connector.GooglePhotosStatus {
	return connector.BuildGooglePhotosStatus(s.db, s.googleStore(), s.getGoogleLastError())
}

func (s *Server) googlePhotosRoutes() {
	s.mux.HandleFunc("GET /api/google-photos/status", s.handleGooglePhotosStatus)
	s.mux.HandleFunc("POST /api/google-photos/config", s.handleGooglePhotosConfig)
	s.mux.HandleFunc("POST /api/google-photos/oauth/start", s.handleGoogleOAuthStart)
	s.mux.HandleFunc("GET /api/google-photos/oauth/status", s.handleGoogleOAuthStatus)
	s.mux.HandleFunc("POST /api/google-photos/oauth/cancel", s.handleGoogleOAuthCancel)
	s.mux.HandleFunc("POST /api/google-photos/oauth/disconnect", s.handleGoogleOAuthDisconnect)
	s.mux.HandleFunc("POST /api/google-photos/picker/sessions", s.handleGooglePickerCreate)
	s.mux.HandleFunc("GET /api/google-photos/picker/sessions/{id}", s.handleGooglePickerGet)
	s.mux.HandleFunc("POST /api/jobs/google-photos/picker-import", s.handleGooglePickerImportJob)
	s.mux.HandleFunc("POST /api/google-photos/archive/preview", s.handleGoogleArchivePreview)
	s.mux.HandleFunc("POST /api/jobs/google-photos/archive", s.handleGoogleArchiveJob)
}

func (s *Server) handleGooglePhotosStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildGoogleStatus())
}

func (s *Server) handleGooglePhotosConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	clientID := strings.TrimSpace(req.ClientID)
	clientSecret := strings.TrimSpace(req.ClientSecret)
	if clientID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "client_id is required"})
		return
	}

	store := s.googleStore()
	existing, ok, _ := store.Load()
	updated := connector.GoogleCredentials{
		ClientID:     clientID,
		ClientSecret: clientSecret,
	}
	// Preserve active tokens when updating client_secret for the same client_id; reset tokens if client_id changed.
	if ok && existing.ClientID == clientID {
		updated.AccessToken = existing.AccessToken
		updated.RefreshToken = existing.RefreshToken
		updated.Expiry = existing.Expiry
		updated.Scopes = existing.Scopes
		updated.AccountEmail = existing.AccountEmail
		updated.AccountName = existing.AccountName
		if updated.ClientSecret == "" {
			updated.ClientSecret = existing.ClientSecret
		}
	}
	if err := store.Save(updated); err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.setGoogleLastError("")
	writeJSON(w, http.StatusOK, s.buildGoogleStatus())
}

func (s *Server) handleGoogleOAuthStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OpenBrowser bool `json:"open_browser"`
		AllowWrite  bool `json:"allow_write"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	ep, _, _, _ := s.googleConfigSnapshot()
	sess, err := connector.StartGoogleOAuthFlow(s.googleStore(), ep, req.AllowWrite)
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	s.googleOAuthMu.Lock()
	if s.googleOAuthSessions == nil {
		s.googleOAuthSessions = make(map[string]*connector.GoogleOAuthSession)
	}
	// Close stale pending sessions before registering the new one.
	for id, old := range s.googleOAuthSessions {
		old.Close()
		delete(s.googleOAuthSessions, id)
	}
	s.googleOAuthSessions[sess.ID] = sess
	s.googleLastError = ""
	s.googleOAuthMu.Unlock()

	if req.OpenBrowser {
		_ = openExternalFileFn(r.Context(), sess.AuthURL)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":   sess.ID,
		"auth_url":     sess.AuthURL,
		"redirect_uri": sess.RedirectURI,
		"allow_write":  sess.AllowWrite,
	})
}

func (s *Server) handleGoogleOAuthStatus(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	var (
		state  = "pending"
		errMsg string
	)
	s.googleOAuthMu.Lock()
	sess := s.googleOAuthSessions[sessionID]
	s.googleOAuthMu.Unlock()

	if sess != nil {
		state, errMsg = sess.Status()
		if state == "error" && errMsg != "" {
			s.setGoogleLastError(errMsg)
		} else if state == "connected" {
			s.setGoogleLastError("")
		}
	} else {
		st := s.buildGoogleStatus()
		if st.Connected {
			state = "connected"
		} else if sessionID != "" {
			state = "error"
			errMsg = "oauth session not found"
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"state":  state,
		"error":  errMsg,
		"status": s.buildGoogleStatus(),
	})
}

func (s *Server) handleGoogleOAuthCancel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.SessionID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session_id is required"})
		return
	}
	s.googleOAuthMu.Lock()
	sess := s.googleOAuthSessions[req.SessionID]
	delete(s.googleOAuthSessions, req.SessionID)
	s.googleOAuthMu.Unlock()
	cancelled := false
	if sess != nil {
		sess.Close()
		// If the browser finished while the sheet was closing, the client
		// must refresh account status instead of showing a cancelled login.
		state, _ := sess.Status()
		cancelled = state != "connected"
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": cancelled})
}

func (s *Server) handleGoogleOAuthDisconnect(w http.ResponseWriter, r *http.Request) {
	s.googleOAuthMu.Lock()
	for id, sess := range s.googleOAuthSessions {
		sess.Close()
		delete(s.googleOAuthSessions, id)
	}
	s.googleLastError = ""
	s.googleOAuthMu.Unlock()

	s.googleArchivePreview.Store(nil)
	if _, err := s.googleStore().ClearTokens(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.buildGoogleStatus())
}

func pickerPollingMillis(config *googlephotos.PollingConfig) (int64, int64) {
	if config == nil {
		return 0, 0
	}
	interval, _ := time.ParseDuration(config.PollInterval)
	timeout, _ := time.ParseDuration(config.TimeoutIn)
	return max(0, interval.Milliseconds()), max(0, timeout.Milliseconds())
}

func (s *Server) handleGooglePickerCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OpenBrowser bool `json:"open_browser"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	ep, pickerBase, _, client := s.googleConfigSnapshot()
	creds, err := connector.EnsureValidGoogleToken(r.Context(), s.googleStore(), ep)
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	sess, err := googlephotos.Picker{Client: client, BaseURL: pickerBase, AccessToken: creds.AccessToken}.Create(r.Context())
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	s.setGoogleLastError("")
	if req.OpenBrowser && sess.PickerURI != "" {
		_ = openExternalFileFn(r.Context(), sess.PickerURI)
	}
	interval, timeout := pickerPollingMillis(sess.PollingConfig)
	writeJSON(w, http.StatusOK, map[string]any{
		"poll_interval_ms": interval,
		"timeout_in_ms":    timeout,
		"id":               sess.ID,
		"picker_uri":       sess.PickerURI,
		"media_items_set":  sess.MediaItemsSet,
		"expire_time":      sess.ExpireTime,
	})
}

func (s *Server) handleGooglePickerGet(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.PathValue("id"))
	if sessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session id is required"})
		return
	}
	ep, pickerBase, _, client := s.googleConfigSnapshot()
	creds, err := connector.EnsureValidGoogleToken(r.Context(), s.googleStore(), ep)
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	picker := googlephotos.Picker{Client: client, BaseURL: pickerBase, AccessToken: creds.AccessToken}
	sess, err := picker.Session(r.Context(), sessionID)
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	type sampleItem struct {
		ID         string `json:"id"`
		Filename   string `json:"filename"`
		MimeType   string `json:"mime_type"`
		Type       string `json:"type"`
		CreateTime string `json:"create_time,omitempty"`
		Width      int    `json:"width,omitempty"`
		Height     int    `json:"height,omitempty"`
	}

	itemsCount := 0
	photoCount := 0
	videoCount := 0
	samples := []sampleItem{}

	if sess.MediaItemsSet {
		items, listErr := picker.Items(r.Context(), sessionID)
		if listErr != nil {
			s.setGoogleLastError(listErr.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": listErr.Error()})
			return
		}
		itemsCount = len(items)
		for _, it := range items {
			if strings.EqualFold(it.Type, "VIDEO") || strings.HasPrefix(strings.ToLower(it.MediaFile.MimeType), "video/") {
				videoCount++
			} else {
				photoCount++
			}
			if len(samples) < 50 {
				var width, height int
				if it.MediaFile.MediaFileMetadata != nil {
					width = it.MediaFile.MediaFileMetadata.Width
					height = it.MediaFile.MediaFileMetadata.Height
				}
				samples = append(samples, sampleItem{
					ID:         it.ID,
					Filename:   it.MediaFile.Filename,
					MimeType:   it.MediaFile.MimeType,
					Type:       it.Type,
					CreateTime: it.CreateTime,
					Width:      width,
					Height:     height,
				})
			}
		}
	}

	s.setGoogleLastError("")
	interval, timeout := pickerPollingMillis(sess.PollingConfig)
	writeJSON(w, http.StatusOK, map[string]any{
		"poll_interval_ms": interval,
		"timeout_in_ms":    timeout,
		"id":               sess.ID,
		"picker_uri":       sess.PickerURI,
		"media_items_set":  sess.MediaItemsSet,
		"expire_time":      sess.ExpireTime,
		"items_count":      itemsCount,
		"photo_count":      photoCount,
		"video_count":      videoCount,
		"sample_items":     samples,
	})
}

func (s *Server) handleGooglePickerImportJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID   string `json:"session_id"`
		DownloadDir string `json:"download_dir"`
		SourceName  string `json:"source_name"`
		Confirm     bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.SessionID) == "" || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session_id and confirm=true are required"})
		return
	}
	ep, pickerBase, _, client := s.googleConfigSnapshot()
	creds, err := connector.EnsureValidGoogleToken(r.Context(), s.googleStore(), ep)
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	downloadDir := strings.TrimSpace(req.DownloadDir)
	if downloadDir == "" {
		downloadDir = connector.DefaultGooglePhotosDownloadDir()
	}
	sourceName := strings.TrimSpace(req.SourceName)
	if sourceName == "" {
		sourceName = "Google Photos (在线导入)"
	}

	job, ctx, already := s.hub.StartJob("google_photos_import", sourceName, req.SessionID)
	if already {
		writeJSON(w, http.StatusAccepted, job)
		return
	}

	go func() {
		selection := googlephotos.Selection{Picker: googlephotos.Picker{Client: client, BaseURL: pickerBase, AccessToken: creds.AccessToken},
			SessionID: req.SessionID, DownloadDir: downloadDir, Name: sourceName}
		res, importErr := selection.Import(ctx, scancatalog.Borrow(s.db), req.Confirm,
			func(p googlephotos.ImportProgress) {
				s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
					j.TotalItems = p.TotalItems
					j.ProcessedItems = p.ProcessedItems
					j.MediaIndexed = p.Downloaded
					j.NewAssets = p.NewAssets
					j.DuplicateHits = p.DuplicateHits
					j.BytesHashed = p.BytesHashed
					j.CurrentFile = p.CurrentFile
				})
			},
		)
		finalStatus := hruntime.JobCompleted
		errMsg := ""
		if errors.Is(importErr, context.Canceled) {
			finalStatus = hruntime.JobCancelled
		} else if importErr != nil {
			finalStatus = hruntime.JobFailed
			errMsg = importErr.Error()
			s.setGoogleLastError(errMsg)
		} else if len(res.Errors) > 0 {
			finalStatus = hruntime.JobFailed
			errMsg = fmt.Sprintf("Google Photos 已导入 %d/%d 项，%d 项失败：%s", res.Downloaded, res.TotalItems, len(res.Errors), res.Errors[0])
			s.setGoogleLastError(errMsg)
		}
		s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
			j.TotalItems = res.TotalItems
			j.ProcessedItems = res.Downloaded + len(res.Errors)
			j.MediaIndexed = res.Downloaded
			j.NewAssets = res.NewAssets
			j.DuplicateHits = res.DuplicateHits
			j.BytesHashed = res.BytesHashed
		})
		if res.Downloaded > 0 || finalStatus == hruntime.JobCompleted {
			s.hub.RecordLedgerMutation("scan_completed", "ui", map[string]any{
				"job_id":         job.ID,
				"source_id":      res.SourceID,
				"source_name":    sourceName,
				"media_indexed":  res.Downloaded,
				"new_assets":     res.NewAssets,
				"duplicate_hits": res.DuplicateHits,
			})
			s.wakeAutoArchive()
		}
	}()

	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) requireGoogleWritePermission() (connector.GoogleCredentials, int, string) {
	creds, ok, err := s.googleStore().Load()
	if err != nil {
		return connector.GoogleCredentials{}, http.StatusInternalServerError, err.Error()
	}
	if !ok || !creds.IsConnected() || !creds.HasWriteScope() {
		return connector.GoogleCredentials{}, http.StatusForbidden, googlePhotosWriteNotEnabledMsg
	}
	return creds, http.StatusOK, ""
}

func (s *Server) handleGoogleArchivePreview(w http.ResponseWriter, r *http.Request) {
	if _, status, msg := s.requireGoogleWritePermission(); status != http.StatusOK {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}

	var req struct {
		AlbumTitle     string `json:"album_title"`
		ScreenshotMode string `json:"screenshot_mode"`
		BurstMode      string `json:"burst_mode"`
		Limit          int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	albumTitle := strings.TrimSpace(req.AlbumTitle)
	if albumTitle == "" {
		albumTitle = "RollMori Family"
	}
	limit := req.Limit
	if limit < 0 {
		limit = 0
	}

	plan, err := connector.BuildGooglePhotosArchivePreview(s.db, albumTitle, req.ScreenshotMode, req.BurstMode, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	previewID := ""
	if plan.CopyCount > 0 {
		previewID = plan.ID
		s.googleArchivePreview.Store(&googleArchivePreviewState{
			ID:         previewID,
			AlbumTitle: albumTitle,
			Plan:       plan,
		})
	} else {
		s.googleArchivePreview.Store(nil)
	}

	// Bound sample items returned in JSON response while keeping the full plan persisted in DB.
	summaryPlan := plan
	if len(plan.Items) > 200 {
		sample := make([]domain.SyncPlanItem, 0, 200)
		for _, it := range plan.Items {
			if it.Action == domain.ActionArchiveCopy {
				sample = append(sample, it)
				if len(sample) == 200 {
					break
				}
			}
		}
		if len(sample) == 0 {
			sample = plan.Items[:200]
		}
		summaryPlan.Items = sample
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"preview_id":  previewID,
		"album_title": albumTitle,
		"plan":        summaryPlan,
	})
}

func (s *Server) handleGoogleArchiveJob(w http.ResponseWriter, r *http.Request) {
	if _, status, msg := s.requireGoogleWritePermission(); status != http.StatusOK {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}

	var req struct {
		PreviewID string `json:"preview_id"`
		Confirm   bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.PreviewID) == "" || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preview_id and confirm=true are required"})
		return
	}

	prev := s.googleArchivePreview.Load()
	if prev == nil || prev.ID != req.PreviewID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "google photos archive preview expired or not found; preview again"})
		return
	}

	ep, _, photosBase, client := s.googleConfigSnapshot()
	creds, err := connector.EnsureValidGoogleToken(r.Context(), s.googleStore(), ep)
	if err != nil {
		s.setGoogleLastError(err.Error())
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	if !creds.HasWriteScope() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": googlePhotosWriteNotEnabledMsg})
		return
	}

	if !s.googleArchivePreview.CompareAndSwap(prev, nil) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "google photos archive preview already used; preview again"})
		return
	}

	label := "Google Photos 全量备份 · " + prev.AlbumTitle
	job, ctx, already := s.hub.StartJobWithProgress("google_photos_archive", label, prev.Plan.TargetLocation, func(j *hruntime.ScanJob) {
		j.PlanID = prev.Plan.ID
		j.TotalItems = len(prev.Plan.Items)
	})
	if already {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a Google Photos archive job is already running"})
		return
	}

	go func() {
		if !s.acquireBackgroundSlot(ctx, s.ioSem, job.ID, "排队中，等待其他归档或清理任务完成…") {
			s.hub.FinishJob(job.ID, hruntime.JobCancelled, "", nil)
			return
		}
		defer func() { <-s.ioSem }()

		res, syncErr := connector.SyncPlanToGooglePhotosWithProgress(ctx, s.db, connector.GooglePhotosSyncConfig{
			PlanID:      prev.Plan.ID,
			AccessToken: creds.AccessToken,
			AlbumTitle:  prev.AlbumTitle,
			BaseURL:     photosBase,
			Confirm:     true,
			HTTPClient:  client,
		}, func(processed int, filename string, r connector.GooglePhotosSyncResult) {
			s.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) {
				j.TotalItems = len(prev.Plan.Items)
				j.ProcessedItems = processed
				j.CopiedCount = r.UploadedCount
				j.SkippedArchived = r.SkippedAlreadyInGP
				j.CurrentFile = filename
			})
		})

		finalStatus := hruntime.JobCompleted
		errMsg := ""
		if errors.Is(syncErr, context.Canceled) {
			finalStatus = hruntime.JobCancelled
		} else if syncErr != nil {
			finalStatus = hruntime.JobFailed
			errMsg = syncErr.Error()
			s.setGoogleLastError(errMsg)
		} else if len(res.Errors) > 0 && res.UploadedCount == 0 {
			finalStatus = hruntime.JobFailed
			errMsg = strings.Join(res.Errors, "; ")
			s.setGoogleLastError(errMsg)
		}

		s.hub.FinishJob(job.ID, finalStatus, errMsg, func(j *hruntime.ScanJob) {
			j.PlanID = prev.Plan.ID
			j.TotalItems = len(prev.Plan.Items)
			j.CopiedCount = res.UploadedCount
			j.SkippedArchived = res.SkippedAlreadyInGP
			if finalStatus == hruntime.JobCompleted {
				j.ProcessedItems = len(prev.Plan.Items)
			}
		})
		if finalStatus == hruntime.JobCompleted {
			s.hub.RecordLedgerMutation("plan_applied", "ui", map[string]any{
				"job_id":         job.ID,
				"plan_id":        res.PlanID,
				"album_id":       res.AlbumID,
				"uploaded_count": res.UploadedCount,
				"status":         res.Status,
			})
		}
	}()

	writeJSON(w, http.StatusAccepted, job)
}
