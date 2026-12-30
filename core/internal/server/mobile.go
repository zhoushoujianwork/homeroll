package server

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
	"github.com/zhoushoujianwork/rollmori/core/internal/places"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/storagepath"
)

const (
	defaultMobileAddr           = "0.0.0.0:47892"
	defaultMobilePortNum        = 47892
	maxMobileIngestBytes        = int64(4) << 30 // 4 GiB safety cap per single media file
	mobileStoragePipelineStaged = "staged_inbox_then_archive"
)

var mobileAutoStartRetryDelays = []time.Duration{
	500 * time.Millisecond,
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
	8 * time.Second,
}

func defaultMobileListenAddr() string {
	if env := strings.TrimSpace(os.Getenv("HOMEROLL_MOBILE_ADDR")); env != "" {
		return env
	}
	return defaultMobileAddr
}

func defaultMobileInboxDir() string {
	if env := strings.TrimSpace(os.Getenv("HOMEROLL_MOBILE_INBOX")); env != "" {
		return env
	}
	return storagepath.PicturesDir(" Mobile Inbox")
}

// SetMobileListenAddr overrides the isolated LAN listener address (primarily for tests, e.g. "127.0.0.1:0").
func (s *Server) SetMobileListenAddr(addr string) {
	s.mobileMu.Lock()
	defer s.mobileMu.Unlock()
	s.mobileListenAddr = strings.TrimSpace(addr)
}

// SetMobileInboxDir overrides the mobile ingest inbox directory (primarily for tests).
func (s *Server) SetMobileInboxDir(dir string) {
	s.mobileMu.Lock()
	defer s.mobileMu.Unlock()
	s.mobileInboxDir = strings.TrimSpace(dir)
}

// Close cleanly shuts down background listeners (including the isolated LAN mobile listener).
func (s *Server) Close() error {
	s.closeDesktopSession()
	s.family.close()
	s.mobilePreviews.close()
	s.photoReviewTask.close()
	s.photoIndexTask.close()
	s.autoArchive.close()
	s.largeBackup.close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := s.StopMobileListener(ctx)
	s.mobileRetryWG.Wait()
	return err
}

// StopMobileListener shuts down the isolated LAN mobile HTTP server and Bonjour advertisement if running.
func (s *Server) StopMobileListener(ctx context.Context) error {
	s.mobileControlMu.Lock()
	defer s.mobileControlMu.Unlock()
	return s.stopMobileListener(ctx)
}

func (s *Server) cancelMobileRetryLocked() {
	if s.mobileRetryCancel != nil {
		s.mobileRetryCancel()
		s.mobileRetryCancel = nil
	}
}

func (s *Server) cancelMobileRetry() {
	s.mobileMu.Lock()
	s.cancelMobileRetryLocked()
	s.mobileMu.Unlock()
}

// stopMobileListener is called with mobileControlMu held. Active uploads have
// a short grace period and their sockets are closed if they have not finished.
func (s *Server) stopMobileListener(ctx context.Context) error {
	s.mobilePairing.DiscardPendingSessions()
	s.mobileMu.Lock()
	s.cancelMobileRetryLocked()
	s.mobileLastError = ""
	srv, ln, adv := s.mobileServer, s.mobileListener, s.mobileBonjour
	s.mobileServer = nil
	s.mobileStreams = nil
	s.mobileBonjour = nil
	s.mobileListener = nil
	s.mobileRunning = false
	s.mobilePort = 0
	s.mobileMu.Unlock()
	if adv != nil {
		_ = adv.Close()
	}
	if srv == nil {
		return nil
	}
	// If shutdown beats the Serve goroutine to the socket, net/http has not
	// registered the listener yet. Close it in that case as well.
	defer ln.Close()
	if err := srv.Shutdown(ctx); err != nil {
		return srv.Close()
	}
	return nil
}

func (s *Server) scheduleMobileAutoStartRetry(allowUnconfigured bool) {
	delays := append([]time.Duration(nil), mobileAutoStartRetryDelays...)
	if len(delays) == 0 {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.mobileMu.Lock()
	s.cancelMobileRetryLocked()
	s.mobileRetryGen++
	gen := s.mobileRetryGen
	s.mobileRetryCancel = cancel
	s.mobileRetryWG.Add(1)
	s.mobileMu.Unlock()

	go func() {
		defer func() {
			s.mobileMu.Lock()
			if s.mobileRetryGen == gen {
				s.mobileRetryCancel = nil
			}
			s.mobileMu.Unlock()
			cancel()
			s.mobileRetryWG.Done()
		}()

		for _, delay := range delays {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}

			shouldStop := func() bool {
				s.mobileControlMu.Lock()
				defer s.mobileControlMu.Unlock()

				if ctx.Err() != nil {
					return true
				}

				running, _, _, addr, _, prevErr := s.mobileStatusSnapshotWithError()
				if !mobileListenerAvailable(addr) {
					return true
				}
				enabled, configured, err := s.mobileListenerSetting()
				if err != nil {
					return false
				}
				if configured && !enabled {
					return true
				}
				if !allowUnconfigured && !configured {
					cnt, countErr := s.db.CountActiveMobileDevices()
					if countErr != nil || cnt <= 0 {
						return true
					}
				}
				if running {
					s.mobileMu.Lock()
					s.mobileLastError = ""
					s.mobileMu.Unlock()
					return true
				}

				host, port, err := s.EnsureMobileListener()
				if err == nil {
					fmt.Fprintf(os.Stderr, "homeroll-core mobile LAN recovered on http://%s:%d\n", host, port)
					s.publishMobileListenerChanged("core")
					return true
				}
				if err.Error() != prevErr {
					s.publishMobileListenerChanged("core")
				}
				return false
			}()
			if shouldStop {
				return
			}
		}
	}()
}

// StartMobileListenerIfAllowed starts the isolated mobile LAN listener unless
// disabled by configuration or an explicit persisted user setting. Transient
// bind failures schedule a bounded background retry loop.
func (s *Server) StartMobileListenerIfAllowed() (host string, port int, started bool, err error) {
	s.mobileControlMu.Lock()
	defer s.mobileControlMu.Unlock()

	s.mobileMu.Lock()
	addr := s.mobileListenAddr
	if addr == "" {
		addr = defaultMobileAddr
	}
	s.mobileMu.Unlock()

	if !mobileListenerAvailable(addr) {
		return "", 0, false, nil
	}
	enabled, configured, err := s.mobileListenerSetting()
	if err != nil {
		return "", 0, false, err
	}
	if configured && !enabled {
		return "", 0, false, nil
	}
	host, port, err = s.EnsureMobileListener()
	if err != nil {
		s.scheduleMobileAutoStartRetry(true)
		return "", 0, false, err
	}
	return host, port, true, nil
}

func (s *Server) maybeAutoStartMobileListener() {
	s.mobileControlMu.Lock()
	defer s.mobileControlMu.Unlock()

	s.mobileMu.Lock()
	addr := s.mobileListenAddr
	s.mobileMu.Unlock()
	if !mobileListenerAvailable(addr) {
		return
	}
	enabled, configured, err := s.mobileListenerSetting()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to read mobile LAN setting: %v\n", err)
		return
	}
	if configured && !enabled {
		return
	}
	if !configured {
		cnt, err := s.db.CountActiveMobileDevices()
		if err != nil || cnt <= 0 {
			return
		}
	}
	if _, _, err := s.EnsureMobileListener(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to auto-start mobile LAN listener on %s: %v\n", addr, err)
		s.scheduleMobileAutoStartRetry(false)
	}
}

// EnsureMobileListener idempotently starts the dedicated isolated LAN HTTP listener
// serving ONLY /api/v1/mobile/* endpoints (never loopback desktop admin routes).
func (s *Server) EnsureMobileListener() (host string, port int, err error) {
	s.mobileMu.Lock()
	defer s.mobileMu.Unlock()

	if s.desktopSession.required && s.desktopSession.count.Load() == 0 {
		return "", 0, fmt.Errorf("desktop app is offline")
	}
	if s.mobileRunning && s.mobileListener != nil {
		s.mobileLastError = ""
		s.cancelMobileRetryLocked()
		return s.resolveMobileAdvertisedHostLocked(), s.mobilePort, nil
	}

	addr := s.mobileListenAddr
	if addr == "" {
		addr = defaultMobileAddr
	}
	if !mobileListenerAvailable(addr) {
		return "", 0, fmt.Errorf("mobile LAN listener is disabled")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		err = fmt.Errorf("listen mobile LAN %s: %w", addr, err)
		s.mobileLastError = err.Error()
		return "", 0, err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		err = fmt.Errorf("unexpected mobile listener addr: %v", ln.Addr())
		s.mobileLastError = err.Error()
		return "", 0, err
	}

	httpSrv := &http.Server{
		Handler:           s.MobileHandler(),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	s.mobileListener = ln
	s.mobileServer = httpSrv
	s.mobileStreams = make(map[string]int)
	s.mobilePort = tcpAddr.Port
	s.mobileRunning = true
	s.mobileLastError = ""
	s.cancelMobileRetryLocked()

	famID, famName, _ := s.db.DefaultFamilyInfo()
	if adv, advErr := mobile.StartBonjourAdvertiser(mobile.BonjourConfig{
		Port:        tcpAddr.Port,
		FamilyID:    famID,
		FamilyName:  famName,
		DesktopName: desktopDisplayName(),
	}); advErr == nil {
		s.mobileBonjour = adv
	}

	go func() {
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "mobile LAN listener stopped: %v\n", serveErr)
			s.mobileMu.Lock()
			var staleAdv *mobile.BonjourAdvertiser
			current := s.mobileServer == httpSrv
			if current {
				s.mobileRunning = false
				s.mobileListener = nil
				s.mobileServer = nil
				s.mobileStreams = nil
				staleAdv = s.mobileBonjour
				s.mobileBonjour = nil
				s.mobilePort = 0
				s.mobileLastError = serveErr.Error()
			}
			s.mobileMu.Unlock()
			if staleAdv != nil {
				_ = staleAdv.Close()
			}
			if current {
				s.publishMobileListenerChanged("core")
			}
		}
	}()

	return s.resolveMobileAdvertisedHostLocked(), s.mobilePort, nil
}

func (s *Server) resolveMobileAdvertisedHostLocked() string {
	if envHost := strings.TrimSpace(os.Getenv("HOMEROLL_MOBILE_HOST")); envHost != "" {
		return envHost
	}
	if h, _, err := net.SplitHostPort(s.mobileListenAddr); err == nil {
		h = strings.TrimSpace(h)
		if h != "" && h != "0.0.0.0" && h != "::" {
			return h
		}
	}
	return mobile.DetectLANIP()
}

func (s *Server) mobileStatusSnapshot() (running bool, host string, port int, listenAddr string, inboxDir string) {
	running, host, port, listenAddr, inboxDir, _ = s.mobileStatusSnapshotWithError()
	return running, host, port, listenAddr, inboxDir
}

func (s *Server) mobileStatusSnapshotWithError() (running bool, host string, port int, listenAddr string, inboxDir string, lastErr string) {
	s.mobileMu.Lock()
	defer s.mobileMu.Unlock()

	running = s.mobileRunning
	host = s.resolveMobileAdvertisedHostLocked()
	listenAddr = s.mobileListenAddr
	if listenAddr == "" {
		listenAddr = defaultMobileAddr
	}
	inboxDir = s.mobileInboxDir
	if inboxDir == "" {
		inboxDir = defaultMobileInboxDir()
	}
	lastErr = s.mobileLastError
	if running && s.mobilePort > 0 {
		port = s.mobilePort
		if s.mobileListener != nil {
			listenAddr = s.mobileListener.Addr().String()
		}
	} else {
		port = defaultMobilePortNum
		if _, pStr, err := net.SplitHostPort(listenAddr); err == nil {
			if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
				port = p
			}
		}
	}
	return running, host, port, listenAddr, inboxDir, lastErr
}

// MobileManifestResponse is returned by GET /api/v1/mobile/manifest.
type MobileManifestResponse struct {
	DeletionMarks       ledger.MobileDeletionMarks `json:"deletion_marks"`
	ProtocolVersion     int                        `json:"protocol_version"`
	FamilyID            string                     `json:"family_id"`
	FamilyName          string                     `json:"family_name"`
	DesktopName         string                     `json:"desktop_name"`
	DeviceID            string                     `json:"device_id"`
	DeviceName          string                     `json:"device_name"`
	AssetCount          int                        `json:"asset_count"`
	DeviceUploadedCount int                        `json:"device_uploaded_count"`
	SHA256Hashes        []string                   `json:"sha256_hashes"`
	LocalSHA256Hashes   *[]string                  `json:"local_sha256_hashes,omitempty"`
	CloudMD5Sizes       []string                   `json:"cloud_md5_sizes,omitempty"`
	GeneratedAt         string                     `json:"generated_at"`
	SyncConfig          *mobile.MobileSyncConfig   `json:"sync_config,omitempty"`
}

// A member's new uploads always use server-issued IDs, even for clients
// without cloud support. Leave old source IDs and replica paths untouched.
// Unassigned devices keep their reserved, collision-safe directory name.
func mobileDeviceSubdir(dev ledger.MobileDevice, location string) string {
	if dev.MemberID != "" {
		return familyInboxPath("", dev)
	}
	if base := filepath.Base(location); filepath.IsLocal(base) && base != "." {
		return base
	}
	return sanitizePathComponent(dev.Name, "Mobile")
}

func (s *Server) buildMobileSyncConfig(dev *ledger.MobileDevice) *mobile.MobileSyncConfig {
	cfg, err := s.db.GetArchiveConfig()
	return s.mobileSyncConfigFor(dev, cfg, err)
}

func (s *Server) mobileSyncConfigFor(dev *ledger.MobileDevice, cfg domain.ArchiveConfig, err error) *mobile.MobileSyncConfig {
	_, _, _, _, inboxDir := s.mobileStatusSnapshot()
	autoSt := s.autoArchiveStatus()
	deviceID := ""
	deviceSubdir := ""
	if dev != nil {
		deviceID = dev.ID
		location, _ := s.db.MobileDeviceSourceLocation(dev.ID)
		deviceSubdir = mobileDeviceSubdir(*dev, location)
	}
	inboxStats, statsErr := planner.ComputeMobileInboxStats(s.db, inboxDir, deviceID)

	if err != nil {
		return &mobile.MobileSyncConfig{
			ArchiveMode:          string(domain.SourceLocal),
			ScreenshotMode:       "compress",
			BurstMode:            "best_only",
			InboxDir:             inboxDir,
			StoragePipeline:      mobileStoragePipelineStaged,
			InboxDeviceSubdir:    deviceSubdir,
			AutoArchiveEnabled:   autoSt.Enabled,
			AutoArchiveState:     autoSt.State,
			InboxStagingCount:    inboxStats.StagingCount,
			InboxStagingBytes:    inboxStats.StagingBytes,
			InboxReleasableCount: inboxStats.ReleasableCount,
			InboxReleasableBytes: inboxStats.ReleasableBytes,
		}
	}

	mode := string(cfg.TargetKind)
	if mode == "" {
		mode = string(domain.SourceLocal)
	}
	cloudLabel := strings.TrimSpace(cfg.CloudLocation)
	if cloudLabel == "" && cfg.Cloud != nil && strings.TrimSpace(cfg.Cloud.Bucket) != "" {
		cloudLabel = strings.TrimSpace(cfg.Cloud.Bucket)
		if prefix := strings.Trim(strings.TrimSpace(cfg.Cloud.Prefix), "/"); prefix != "" {
			cloudLabel += "/" + prefix
		}
	}

	targetLabel := strings.TrimSpace(cfg.TargetLocation)
	switch cfg.TargetKind {
	case domain.SourceS3OSS:
		targetLabel = cloudLabel
	case domain.ArchiveBoth:
		switch {
		case targetLabel != "" && cloudLabel != "":
			targetLabel = targetLabel + " + " + cloudLabel
		case targetLabel == "":
			targetLabel = cloudLabel
		}
	default:
		if targetLabel == "" {
			targetLabel = strings.TrimSpace(cfg.VolumeName)
		}
	}

	out := &mobile.MobileSyncConfig{
		ArchiveMode:          mode,
		ArchiveConfigured:    cfg.Configured,
		ArchiveTargetLabel:   targetLabel,
		ScreenshotMode:       cfg.ScreenshotMode,
		BurstMode:            cfg.BurstMode,
		InboxDir:             inboxDir,
		StoragePipeline:      mobileStoragePipelineStaged,
		InboxDeviceSubdir:    deviceSubdir,
		AutoArchiveEnabled:   autoSt.Enabled,
		AutoArchiveState:     autoSt.State,
		InboxStagingCount:    inboxStats.StagingCount,
		InboxStagingBytes:    inboxStats.StagingBytes,
		InboxReleasableCount: inboxStats.ReleasableCount,
		InboxReleasableBytes: inboxStats.ReleasableBytes,
	}
	if statsErr == nil && dev != nil && !dev.Revoked && deviceID != "" {
		out.ArchiveCoverage, _ = s.db.DeviceArchiveCoverage(cfg, deviceID, inboxDir)
	}
	if cfg.Cloud != nil {
		out.CloudEndpoint = strings.TrimSpace(cfg.Cloud.Endpoint)
		out.CloudRegion = strings.TrimSpace(cfg.Cloud.Region)
		out.CloudBucket = strings.TrimSpace(cfg.Cloud.Bucket)
		out.CloudPrefix = strings.TrimSpace(cfg.Cloud.Prefix)
		out.CloudConfigured = out.CloudBucket != "" || cloudLabel != ""
	}
	return out
}

func desktopDisplayName() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "RollMori Desktop"
	}
	host = strings.TrimSuffix(strings.TrimSpace(host), ".local")
	if host == "" {
		return "RollMori Desktop"
	}
	return host
}

// mobileRoutes registers loopback-only desktop management endpoints on s.mux.
func (s *Server) mobileRoutes() {
	s.mux.HandleFunc("GET /api/mobile/family-inbox", s.handleFamilyInbox)
	s.mux.HandleFunc("POST /api/mobile/family-inbox", s.handleFamilyInbox)
	s.mux.HandleFunc("GET /api/mobile/status", s.handleMobileStatus)
	s.mux.HandleFunc("POST /api/mobile/listener", s.handleMobileListenerSetting)
	s.mux.HandleFunc("POST /api/mobile/pairing/start", s.handleMobilePairingStart)
	s.mux.HandleFunc("POST /api/mobile/inbox/release/preview", s.handleMobileInboxReleasePreview)
	s.mux.HandleFunc("POST /api/mobile/inbox/release/apply", s.handleMobileInboxReleaseApply)

	s.mux.HandleFunc("POST /api/mobile/discovery/approve", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RequestID          string `json:"request_id"`
			ConfirmCredentials bool   `json:"confirm_credentials"`
			SAS                string `json:"sas_code"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || strings.TrimSpace(req.RequestID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id is required"})
			return
		}
		reqID := strings.TrimSpace(req.RequestID)
		if req.ConfirmCredentials {
			err := s.mobilePairing.ApproveCredentials(reqID, req.SAS, s.resolveMobileCredentials)
			if err != nil {
				code := http.StatusConflict
				if errors.Is(err, mobile.ErrCredentialSAS) {
					code = http.StatusForbidden
				}
				if errors.Is(err, mobile.ErrDiscoveryExpired) || errors.Is(err, mobile.ErrDiscoveryNotFound) {
					code = http.StatusGone
				}
				writeJSON(w, code, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "request_id": reqID})
			return
		}
		var pairedDev ledger.MobileDevice
		grant, err := s.mobilePairing.ApproveDiscovery(reqID, func(view mobile.PendingDiscoveryView, host string, port int) (mobile.PairingGrant, error) {
			rawToken, err := mobile.GenerateBearerToken()
			if err != nil {
				return mobile.PairingGrant{}, err
			}
			dev, err := s.db.CreateMobileDevice(
				view.DeviceName,
				view.DeviceModel,
				view.DeviceModelID,
				view.OSVersion,
				view.Platform,
				view.AppVersion,
				rawToken,
			)
			if err != nil {
				return mobile.PairingGrant{}, err
			}
			_, _, _, _, inboxDir := s.mobileStatusSnapshot()
			deviceRoot := filepath.Join(inboxDir, sanitizePathComponent(dev.Name, "Mobile"))
			if _, srcErr := s.db.UpsertMobileDeviceSource(dev, deviceRoot, 65); srcErr != nil {
				return mobile.PairingGrant{}, srcErr
			}
			pairedDev = dev
			famID, famName, err := s.db.DefaultFamilyInfo()
			if err != nil {
				return mobile.PairingGrant{}, err
			}
			return mobile.PairingGrant{
				DeviceID:        dev.ID,
				DeviceName:      dev.Name,
				BearerToken:     rawToken,
				FamilyID:        famID,
				FamilyName:      famName,
				DesktopName:     desktopDisplayName(),
				Host:            host,
				Port:            port,
				ProtocolVersion: mobile.ProtocolVersion,
				PairedAt:        dev.CreatedAt,
				SyncConfig:      s.buildMobileSyncConfig(&dev),
			}, nil
		})
		if err != nil {
			switch {
			case errors.Is(err, mobile.ErrDiscoveryNotFound), errors.Is(err, mobile.ErrDiscoveryExpired):
				writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
			case errors.Is(err, mobile.ErrDiscoveryNotPending), errors.Is(err, mobile.ErrDiscoveryPurpose):
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			default:
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			}
			return
		}
		s.hub.RecordLedgerMutation("mobile_device_paired", "ui", map[string]any{
			"device_id":    pairedDev.ID,
			"device_name":  pairedDev.Name,
			"device_model": pairedDev.DeviceModel,
			"platform":     pairedDev.Platform,
			"via":          "lan_discovery",
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"device_id":  grant.DeviceID,
			"request_id": reqID,
		})
	})

	s.mux.HandleFunc("POST /api/mobile/discovery/reject", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RequestID string `json:"request_id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || strings.TrimSpace(req.RequestID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id is required"})
			return
		}
		if err := s.mobilePairing.RejectDiscovery(strings.TrimSpace(req.RequestID)); err != nil {
			writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	s.mux.HandleFunc("POST /api/mobile/devices/revoke", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DeviceID string `json:"device_id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || strings.TrimSpace(req.DeviceID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id is required"})
			return
		}
		devID := strings.TrimSpace(req.DeviceID)
		if err := s.db.RevokeMobileDevice(devID); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("mobile_device_revoked", "ui", map[string]any{
			"device_id": devID,
		})
		if !s.revokeFamily(r.Context(), devID) {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "本机已解绑，云端撤权尚未确认，请检查原网关连接，服务将重试。"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"device_id": devID,
		})
	})

	s.mux.HandleFunc("POST /api/mobile/devices/remove", func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip == nil || !ip.IsLoopback() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "mobile device management requires a local connection"})
			return
		}
		var req struct {
			DeviceID     string `json:"device_id"`
			ClearRevoked bool   `json:"clear_revoked"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		if req.ClearRevoked {
			removed, err := s.db.DeleteAllRevokedMobileDevices()
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			s.hub.RecordLedgerMutation("mobile_device_removed", "ui", map[string]any{
				"cleared_all": true,
				"removed":     removed,
			})
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"removed": removed,
			})
			return
		}
		devID := strings.TrimSpace(req.DeviceID)
		if devID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id is required"})
			return
		}
		if err := s.db.DeleteRevokedMobileDevice(devID); err != nil {
			switch {
			case errors.Is(err, ledger.ErrMobileDeviceNotFound):
				writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			case errors.Is(err, ledger.ErrMobileDeviceActive):
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			default:
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			}
			return
		}
		s.hub.RecordLedgerMutation("mobile_device_removed", "ui", map[string]any{
			"device_id": devID,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"device_id": devID,
			"removed":   1,
		})
	})
}

// MobileHandler returns the isolated HTTP handler mounted ONLY on the LAN mobile listener.
// Desktop loopback management routes are intentionally absent from this ServeMux.
func (s *Server) MobileHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/mobile/ping", s.handleMobilePing)
	mux.HandleFunc("POST /api/v1/mobile/pairing/complete", s.handleMobilePairingComplete)
	mux.HandleFunc("POST /api/v1/mobile/discovery/request", s.handleMobileDiscoveryRequest)
	mux.HandleFunc("POST /api/v1/mobile/credentials/request", s.handleMobileCredentialRequest)
	mux.HandleFunc("GET /api/v1/mobile/discovery/status", s.handleMobileDiscoveryStatus)
	mux.HandleFunc("GET /api/v1/mobile/manifest", s.handleMobileManifest)
	mux.HandleFunc("POST /api/v1/mobile/ingest", s.handleMobileIngest)
	mux.HandleFunc("POST /api/v1/mobile/origins", s.handleMobileOrigins)
	mux.HandleFunc("GET /api/v1/mobile/photos", s.handleMobilePhotos)
	mux.HandleFunc("GET /api/v1/mobile/similar", s.handleMobileSimilar)
	mux.HandleFunc("POST /api/v1/mobile/photos/{asset_id}/triage", s.handleMobilePhotoTriage)
	mux.HandleFunc("GET /api/v1/mobile/events", s.handleMobileEvents)
	mux.HandleFunc("GET /api/v1/mobile/thumb/{asset_id}", s.handleMobileThumb)
	mux.HandleFunc("GET /api/v1/mobile/photo/{asset_id}", s.handleMobilePhoto)
	mux.HandleFunc("GET /api/v1/mobile/video/{asset_id}", s.handleMobileVideo)
	return mux
}

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 7 || !strings.EqualFold(auth[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(auth[7:])
}

func (s *Server) authenticateMobileRequest(r *http.Request) (ledger.MobileDevice, bool) {
	token := extractBearerToken(r)
	if token == "" {
		return ledger.MobileDevice{}, false
	}
	dev, ok, err := s.db.AuthenticateMobileToken(token)
	if err != nil || !ok {
		return ledger.MobileDevice{}, false
	}
	return dev, true
}

func (s *Server) authorizeMobileWrite(w http.ResponseWriter, r *http.Request) (ledger.MobileDevice, bool) {
	dev, ok := s.authenticateMobileRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return ledger.MobileDevice{}, false
	}
	if !s.db.MobileDeviceCanWrite(dev) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "read-only family member"})
		return ledger.MobileDevice{}, false
	}
	return dev, true
}

func (s *Server) handleMobilePing(w http.ResponseWriter, r *http.Request) {
	authed := false
	deviceName := ""
	if dev, ok := s.authenticateMobileRequest(r); ok {
		authed = true
		deviceName = dev.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service":          "homeroll-mobile-ingest",
		"protocol_version": mobile.ProtocolVersion,
		"status":           "ok",
		"authenticated":    authed,
		"device_name":      deviceName,
	})
}

func (s *Server) syncMobileDeviceHeaders(dev ledger.MobileDevice, r *http.Request) ledger.MobileDevice {
	rawName := strings.TrimSpace(r.Header.Get("X-HomeRoll-Device-Name"))
	if rawName != "" {
		if unescaped, err := url.QueryUnescape(rawName); err == nil {
			rawName = strings.TrimSpace(unescaped)
		}
		runes := []rune(rawName)
		if len(runes) > 64 {
			rawName = string(runes[:64])
		}
	}
	model := strings.TrimSpace(r.Header.Get("X-HomeRoll-Device-Model"))
	modelID := strings.TrimSpace(r.Header.Get("X-HomeRoll-Device-Model-ID"))
	osVersion := strings.TrimSpace(r.Header.Get("X-HomeRoll-OS-Version"))
	appVersion := strings.TrimSpace(r.Header.Get("X-HomeRoll-App-Version"))
	if rawName == "" && model == "" && modelID == "" && osVersion == "" && appVersion == "" {
		return dev
	}
	if updated, err := s.db.UpdateMobileDeviceInfo(dev.ID, rawName, model, modelID, osVersion, appVersion); err == nil {
		return updated
	}
	return dev
}

func (s *Server) handleMobilePairingComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID        string `json:"session_id"`
		MobilePubKey     string `json:"mobile_pubkey"`
		FamilyAccessV1   bool   `json:"family_access_v1"`
		SharedCloudV1    bool   `json:"shared_cloud_v1"`
		SharedCloudProof string `json:"shared_cloud_proof"`
		PreviousProof    string `json:"previous_proof"`
		DeviceName       string `json:"device_name"`
		DeviceModel      string `json:"device_model"`
		DeviceModelID    string `json:"device_model_id"`
		OSVersion        string `json:"os_version"`
		Platform         string `json:"platform"`
		AppVersion       string `json:"app_version"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.MobilePubKey) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session_id and mobile_pubkey are required"})
		return
	}

	var pairedDev ledger.MobileDevice
	var sharedCloud bool
	sessionID := strings.TrimSpace(req.SessionID)
	encResp, err := s.mobilePairing.CompleteInvitation(sessionID, req.MobilePubKey, req.SharedCloudProof, func(host string, port int, memberID string, digest *[sha256.Size]byte) (mobile.PairingGrant, error) {
		rawToken, err := mobile.GenerateBearerToken()
		if err != nil {
			return mobile.PairingGrant{}, err
		}
		_, _, _, _, inboxDir := s.mobileStatusSnapshot()
		deviceRoot := filepath.Join(inboxDir, sanitizePathComponent(req.DeviceName, "Mobile"))
		dev, renewed, err := s.db.RenewMobileDevice(ledger.MobileDevice{
			MemberID: memberID, Name: req.DeviceName, DeviceModel: req.DeviceModel,
			DeviceModelID: req.DeviceModelID, OSVersion: req.OSVersion, AppVersion: req.AppVersion,
		}, sessionID, req.MobilePubKey, req.PreviousProof, rawToken, deviceRoot)
		if err != nil {
			return mobile.PairingGrant{}, err
		}
		if !renewed {
			dev, err = s.db.CreateMemberMobileDevice(memberID, req.DeviceName, req.DeviceModel,
				req.DeviceModelID, req.OSVersion, req.Platform, req.AppVersion, rawToken)
			if err != nil {
				return mobile.PairingGrant{}, err
			}
			deviceRoot = filepath.Join(inboxDir, mobileDeviceSubdir(dev, ""))
			if _, err := s.db.UpsertMobileDeviceSource(dev, deviceRoot, 65); err != nil {
				return mobile.PairingGrant{}, err
			}
		}
		pairedDev = dev
		famID, famName, err := s.db.DefaultFamilyInfo()
		if err != nil {
			return mobile.PairingGrant{}, err
		}
		var credentials *mobile.CloudCredentials
		if digest != nil && req.SharedCloudV1 && memberID != "" && dev.MemberID == memberID && famID == dev.FamilyID {
			credentials = s.redeemSharedInvitation(dev, digest)
		}
		sharedCloud = credentials != nil
		var access *mobile.FamilyAccess
		if credentials == nil {
			access = s.grantFamily(r.Context(), dev, req.FamilyAccessV1)
		}
		return mobile.PairingGrant{
			MemberID:         dev.MemberID,
			FamilyAccess:     access,
			SharedCloudV1:    sharedCloud,
			CloudCredentials: credentials,
			DeviceID:         dev.ID,
			DeviceName:       dev.Name,
			BearerToken:      rawToken,
			FamilyID:         famID,
			FamilyName:       famName,
			DesktopName:      desktopDisplayName(),
			Host:             host,
			Port:             port,
			ProtocolVersion:  mobile.ProtocolVersion,
			PairedAt:         dev.CreatedAt,
			SyncConfig:       s.buildMobileSyncConfig(&dev),
		}, nil
	})
	if err != nil {
		switch {
		case errors.Is(err, mobile.ErrSessionNotFound), errors.Is(err, mobile.ErrSessionExpired):
			writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
		case errors.Is(err, mobile.ErrInvalidPubKey):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}

	s.recordMobilePairingResult(sessionID, pairedDev.Name, sharedCloud)
	s.hub.RecordLedgerMutation("mobile_device_paired", "mobile", map[string]any{
		"session_id":   sessionID,
		"device_id":    pairedDev.ID,
		"device_name":  pairedDev.Name,
		"device_model": pairedDev.DeviceModel,
		"platform":     pairedDev.Platform,
		"app_version":  pairedDev.AppVersion,
	})
	writeJSON(w, http.StatusOK, encResp)
}

func (s *Server) handleMobileDiscoveryRequest(w http.ResponseWriter, r *http.Request) {
	var req mobile.DiscoveryPairingRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	s.startMobileDiscovery(w, req)
}

func (s *Server) startMobileDiscovery(w http.ResponseWriter, req mobile.DiscoveryPairingRequest) {
	_, host, port, _, _ := s.mobileStatusSnapshot()
	_, famName, _ := s.db.DefaultFamilyInfo()
	res, err := s.mobilePairing.RequestDiscoveryPairing(req, host, port, desktopDisplayName(), famName)
	if err != nil {
		switch {
		case errors.Is(err, mobile.ErrInvalidPubKey):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.Is(err, mobile.ErrTooManyPendingDiscovery):
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}
	s.hub.RecordLedgerMutation("mobile_discovery_requested", "mobile", map[string]any{
		"request_id":   res.RequestID,
		"device_name":  req.DeviceName,
		"device_model": req.DeviceModel,
	})
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleMobileDiscoveryStatus(w http.ResponseWriter, r *http.Request) {
	reqID := strings.TrimSpace(r.URL.Query().Get("request_id"))
	if reqID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id is required"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	result := s.mobilePairing.PollDiscoveryStatus(reqID)
	if result.Status == "approved" && result.Credentials.DeviceID != "" {
		if _, ok := s.currentMobileCloud(result.Credentials); !ok {
			result = mobile.DiscoveryStatusResponse{RequestID: reqID, Status: "rejected"}
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleMobileManifest(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authenticateMobileRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return
	}
	dev = s.syncMobileDeviceHeaders(dev, r)
	famID, famName, err := s.db.DefaultFamilyInfo()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	marks, err := s.db.MobileDeletionSnapshot(r.Context(), dev.FamilyID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read deletion marks"})
		return
	}
	shas, err := s.db.ListActiveAssetSHA256s()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var cloud []string
	var local *[]string
	cfg, cfgErr := s.db.GetArchiveConfig()
	if cfgErr == nil {
		hashes, err := s.db.MobileLocalCoverage(cfg)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if hashes != nil {
			local = &hashes
		}
		if hints, err := s.db.MobileCloudFingerprints(r.Context(), cfg); err == nil {
			cloud = hints
		}
	}
	writeJSON(w, http.StatusOK, MobileManifestResponse{
		DeletionMarks:       marks,
		LocalSHA256Hashes:   local,
		CloudMD5Sizes:       cloud,
		ProtocolVersion:     mobile.ProtocolVersion,
		FamilyID:            famID,
		FamilyName:          famName,
		DesktopName:         desktopDisplayName(),
		DeviceID:            dev.ID,
		DeviceName:          dev.Name,
		AssetCount:          len(shas),
		DeviceUploadedCount: dev.UploadedCount,
		SHA256Hashes:        shas,
		GeneratedAt:         time.Now().UTC().Format(time.RFC3339),
		SyncConfig:          s.mobileSyncConfigFor(&dev, cfg, cfgErr),
	})
}

type mobilePhotoEntry struct {
	Origins []ledger.MobileOrigin `json:"origins"`

	ID              string   `json:"id"`
	OriginalName    string   `json:"original_name"`
	MediaType       string   `json:"media_type"`
	Category        string   `json:"category"`
	CaptureTime     string   `json:"capture_time,omitempty"`
	Width           int      `json:"width"`
	Height          int      `json:"height"`
	SizeBytes       int64    `json:"size_bytes"`
	PairGroup       string   `json:"pair_group,omitempty"`
	PairRole        string   `json:"pair_role,omitempty"`
	SourceName      string   `json:"source_name,omitempty"`
	OriginDir       string   `json:"origin_dir,omitempty"`
	CameraModel     string   `json:"camera_model,omitempty"`
	PlaceName       string   `json:"place_name,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Favorite        bool     `json:"favorite"`
	Discarded       bool     `json:"discarded"`
	HammingDistance *int     `json:"hamming_distance,omitempty"`
	Relation        string   `json:"relation,omitempty"`
	HandledBy       string   `json:"handled_by,omitempty"`
	HandledAction   string   `json:"handled_action,omitempty"`
	HandledAt       string   `json:"handled_at,omitempty"`
	ThumbURL        string   `json:"thumb_url"`
	FileURL         string   `json:"file_url"`
	VideoURL        string   `json:"video_url,omitempty"`
}

func hasTag(tags []string, target string) bool {
	for _, t := range tags {
		if strings.EqualFold(strings.TrimSpace(t), target) {
			return true
		}
	}
	return false
}

func (s *Server) handleMobilePhotos(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authenticateMobileRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return
	}
	_ = s.syncMobileDeviceHeaders(dev, r)

	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 60
	} else if limit > 200 {
		limit = 200
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	choices, err := s.db.MobileOrigins(dev.FamilyID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot load device origins"})
		return
	}
	memberID, deviceID := strings.TrimSpace(q.Get("member_id")), strings.TrimSpace(q.Get("device_id"))
	if memberID == "me" {
		memberID = dev.MemberID
		if memberID == "" {
			_, memberID, err = s.db.EnsureDefaultFamily()
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot resolve paired member"})
				return
			}
		}
	}
	bySource := make(map[string]ledger.MobileOrigin, len(choices))
	var sourceIDs []string
	if memberID != "" || deviceID != "" {
		sourceIDs = []string{}
	}
	for _, origin := range choices {
		bySource[origin.SourceID] = origin
		if sourceIDs != nil && (memberID == "" || memberID == origin.MemberID) && (deviceID == "" || deviceID == origin.DeviceID) {
			sourceIDs = append(sourceIDs, origin.SourceID)
		}
	}
	opts := ledger.AssetQuery{
		FamilyID:        dev.FamilyID,
		MobileSourceIDs: sourceIDs,
		CollapseLive:    true,
		Query:           strings.TrimSpace(q.Get("q")),
		Limit:           limit,
		Offset:          offset,
		IncludeMetadata: true,
		Facets:          map[string]string{},
	}
	if mt := strings.TrimSpace(q.Get("media_type")); mt != "" {
		opts.MediaType = mt
	}
	switch strings.ToLower(strings.TrimSpace(q.Get("filter"))) {
	case "favorite":
		opts.Tag = mobileFavoriteTag
	case "discard", "clutter":
		opts.OnlyClutter = true
	default:
		opts.ExcludeClutter = true
	}

	total, err := s.db.CountAssets(opts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	assets, err := s.db.SearchAssets(opts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	assetIDs := make([]string, 0, len(assets))
	for _, a := range assets {
		assetIDs = append(assetIDs, a.ID)
	}
	sourceNames, _ := s.db.GetSourceNamesForAssets(assetIDs)

	items := make([]mobilePhotoEntry, 0, len(assets))
	for _, a := range assets {
		captureStr := ""
		if a.CaptureTime != nil {
			captureStr = a.CaptureTime.UTC().Format(time.RFC3339)
		}
		cam := ""
		place := ""
		handledBy := ""
		handledAction := ""
		handledAt := ""
		favMeta := false
		if a.Metadata != nil {
			cam = strings.TrimSpace(a.Metadata.Camera)
			place = strings.TrimSpace(a.Metadata.Place)
			handledBy = strings.TrimSpace(a.Metadata.HandledBy)
			handledAction = strings.TrimSpace(a.Metadata.HandledAction)
			handledAt = strings.TrimSpace(a.Metadata.HandledAt)
			if a.Metadata.Favorite != nil && *a.Metadata.Favorite {
				favMeta = true
			}
		}
		escapedID := url.PathEscape(a.ID)
		videoURL := ""
		if a.MediaType == domain.MediaVideo {
			videoURL = "/api/v1/mobile/video/" + escapedID
		} else if a.LiveVideoID != "" {
			if rep, err := s.db.ResolveLocalReplicaForAsset(a.LiveVideoID); err == nil {
				if info, err := os.Stat(rep.URI); err == nil && info.Mode().IsRegular() {
					videoURL = "/api/v1/mobile/video/" + url.PathEscape(a.LiveVideoID)
				}
			}
		}
		sourceName := a.SourceName
		if sourceName == "" {
			sourceName = sourceNames[a.ID]
		}
		origins := []ledger.MobileOrigin{}
		seen := make(map[string]bool)
		for _, source := range a.Origins {
			if origin, ok := bySource[source.SourceID]; ok && !seen[origin.DeviceID] {
				origins = append(origins, origin)
				seen[origin.DeviceID] = true
			}
		}
		items = append(items, mobilePhotoEntry{
			Origins:       origins,
			ID:            a.ID,
			OriginalName:  a.OriginalName,
			MediaType:     string(a.MediaType),
			Category:      string(a.Category),
			CaptureTime:   captureStr,
			Width:         a.Width,
			Height:        a.Height,
			SizeBytes:     a.SizeBytes,
			PairGroup:     a.PairGroup,
			PairRole:      a.PairRole,
			SourceName:    sourceName,
			OriginDir:     a.OriginDir,
			CameraModel:   cam,
			PlaceName:     place,
			Tags:          a.Tags,
			Favorite:      favMeta || isFavoriteTagged(a.Tags),
			Discarded:     isDiscardedTagged(a.Tags) || a.Category == domain.CategoryNonPhoto || a.Category == domain.CategoryScreenshot,
			HandledBy:     handledBy,
			HandledAction: handledAction,
			HandledAt:     handledAt,
			ThumbURL:      "/api/v1/mobile/thumb/" + escapedID,
			FileURL:       "/api/v1/mobile/photo/" + escapedID,
			VideoURL:      videoURL,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":   total,
		"limit":   limit,
		"offset":  offset,
		"photos":  items,
		"origins": choices,
	})
}

type mobileSimilarClusterEntry struct {
	ClusterID        string             `json:"cluster_id"`
	CanonicalAssetID string             `json:"canonical_asset_id"`
	MaxDistance      int                `json:"max_distance"`
	ReclaimableBytes int64              `json:"reclaimable_bytes"`
	MemberCount      int                `json:"member_count"`
	Members          []mobilePhotoEntry `json:"members"`
}

func (s *Server) handleMobileSimilar(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authenticateMobileRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return
	}
	_ = s.syncMobileDeviceHeaders(dev, r)

	q := r.URL.Query()
	maxDist := 8
	if raw := strings.TrimSpace(q.Get("max_distance")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 16 {
			maxDist = n
		}
	}
	limit := 40
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = n
		}
	}

	clusters, err := s.db.ListSimilarClusters(maxDist)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	total := len(clusters)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := clusters[offset:end]

	assetIDSet := make(map[string]struct{})
	assetIDs := make([]string, 0)
	for _, c := range page {
		for _, m := range c.Members {
			if _, seen := assetIDSet[m.AssetID]; !seen {
				assetIDSet[m.AssetID] = struct{}{}
				assetIDs = append(assetIDs, m.AssetID)
			}
		}
	}
	sourceNames, _ := s.db.GetSourceNamesForAssets(assetIDs)
	provMap, _ := s.db.GetProvenanceForAssets(assetIDs)
	tagsMap, _ := s.db.GetTagsForAssets(assetIDs)
	triageMetaMap, _ := s.db.GetAssetTriageMeta(assetIDs)

	out := make([]mobileSimilarClusterEntry, 0, len(page))
	for _, c := range page {
		members := make([]mobilePhotoEntry, 0, len(c.Members))
		for _, m := range c.Members {
			captureStr := ""
			if m.CaptureTime != nil {
				captureStr = m.CaptureTime.UTC().Format(time.RFC3339)
			}
			dist := m.Distance
			tags := tagsMap[m.AssetID]
			tMeta := triageMetaMap[m.AssetID]
			cat := tMeta.Category
			if cat == "" {
				cat = domain.CategoryFamily
			}
			originDir := ""
			if origins := provMap[m.AssetID]; len(origins) > 0 {
				originDir = origins[0].OriginDir
			}
			escapedID := url.PathEscape(m.AssetID)
			members = append(members, mobilePhotoEntry{
				ID:              m.AssetID,
				OriginalName:    m.Replica.OriginalName,
				MediaType:       string(domain.MediaPhoto),
				Category:        string(cat),
				CaptureTime:     captureStr,
				Width:           m.Replica.Width,
				Height:          m.Replica.Height,
				SizeBytes:       m.Replica.SizeBytes,
				SourceName:      sourceNames[m.AssetID],
				OriginDir:       originDir,
				Tags:            tags,
				Favorite:        isFavoriteTagged(tags),
				Discarded:       isDiscardedTagged(tags) || cat == domain.CategoryNonPhoto || cat == domain.CategoryScreenshot,
				HandledBy:       tMeta.HandledBy,
				HandledAction:   tMeta.HandledAction,
				HandledAt:       tMeta.HandledAt,
				HammingDistance: &dist,
				Relation:        m.Relation,
				ThumbURL:        "/api/v1/mobile/thumb/" + escapedID,
				FileURL:         "/api/v1/mobile/photo/" + escapedID,
			})
		}
		out = append(out, mobileSimilarClusterEntry{
			ClusterID:        c.ClusterID,
			CanonicalAssetID: c.CanonicalAssetID,
			MaxDistance:      c.MaxDistance,
			ReclaimableBytes: c.ReclaimableSize,
			MemberCount:      len(members),
			Members:          members,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"total":        total,
		"limit":        limit,
		"offset":       offset,
		"max_distance": maxDist,
		"clusters":     out,
	})
}

const (
	mobileFavoriteTag = "收藏"
	mobileDiscardTag  = "待清理"
)

func isFavoriteTagged(tags []string) bool {
	return hasTag(tags, mobileFavoriteTag) || hasTag(tags, "favorite")
}

func isDiscardedTagged(tags []string) bool {
	return hasTag(tags, mobileDiscardTag) || hasTag(tags, "discard")
}

func (s *Server) handleMobilePhotoTriage(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authorizeMobileWrite(w, r)
	if !ok {
		return
	}
	_ = s.syncMobileDeviceHeaders(dev, r)

	assetID := strings.TrimSpace(r.PathValue("asset_id"))
	if assetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "asset_id is required"})
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	var addTags, removeTags []string
	var nextCategory domain.AssetCategory
	var actionLabel string
	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "favorite":
		addTags = []string{mobileFavoriteTag}
		removeTags = []string{mobileDiscardTag, "discard", "favorite"}
		nextCategory = domain.CategoryFamily
		actionLabel = "收藏"
	case "unfavorite":
		removeTags = []string{mobileFavoriteTag, "favorite"}
		actionLabel = "取消收藏"
	case "discard":
		addTags = []string{mobileDiscardTag}
		removeTags = []string{mobileFavoriteTag, "favorite", "discard"}
		nextCategory = domain.CategoryNonPhoto
		actionLabel = "标为杂图"
	case "restore":
		removeTags = []string{mobileDiscardTag, "discard"}
		nextCategory = domain.CategoryFamily
		actionLabel = "移回照片"
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action must be favorite, unfavorite, discard, or restore"})
		return
	}

	tags, err := s.db.SetAssetTags(assetID, addTags, removeTags, "mobile", 1.0)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if nextCategory != "" {
		if err := s.db.SetAssetCategory(assetID, nextCategory); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("asset_categorized", "mobile", map[string]any{
			"asset_id": assetID,
			"category": string(nextCategory),
		})
	}

	handledBy := formatMobileDeviceLabel(dev)
	_ = s.db.RecordAssetHandledBy(assetID, handledBy, actionLabel)
	handledAt := time.Now().UTC().Format(time.RFC3339)

	s.hub.RecordLedgerMutation("asset_tagged", "mobile", map[string]any{
		"asset_id":   assetID,
		"tags":       tags,
		"handled_by": handledBy,
	})
	s.hub.RecordLedgerMutation("mobile_photo_triaged", "mobile", map[string]any{
		"device_id":      dev.ID,
		"device_name":    dev.Name,
		"handled_by":     handledBy,
		"handled_action": actionLabel,
		"asset_id":       assetID,
		"action":         action,
		"category":       string(nextCategory),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"asset_id":       assetID,
		"favorite":       isFavoriteTagged(tags),
		"discarded":      isDiscardedTagged(tags) || nextCategory == domain.CategoryNonPhoto,
		"category":       string(nextCategory),
		"handled_by":     handledBy,
		"handled_action": actionLabel,
		"handled_at":     handledAt,
		"tags":           tags,
	})
}

func formatMobileDeviceLabel(dev ledger.MobileDevice) string {
	name := strings.TrimSpace(dev.Name)
	model := strings.TrimSpace(dev.DeviceModel)
	if name == "" && model == "" {
		return "手机端"
	}
	if model != "" && !strings.Contains(strings.ToLower(name), strings.ToLower(model)) {
		if name == "" {
			return model
		}
		return fmt.Sprintf("%s (%s)", name, model)
	}
	return name
}

const familyLibraryChanged = "family_library_changed"

// Send a refresh hint, never the private desktop ingest event.
func (s *Server) notifyFamilyLibraryChanged() {
	s.hub.Broadcast(hruntime.Event{Type: familyLibraryChanged, Actor: "core"})
}

func isMobileSyncEventType(evType string) bool {
	switch evType {
	case "asset_tagged",
		"asset_categorized",
		"mobile_photo_triaged",
		"cleanup_executed",
		"cleanup_restored",
		"cleanup_scope_changed",
		"mobile_ingested",
		"scan_completed",
		"archive_config_updated":
		return true
	default:
		return false
	}
}

// handleMobileEvents streams bearer-authenticated SSE ledger mutation events over the
// isolated LAN listener so iOS/Android clients stay live-synchronized with Desktop actions.
func (s *Server) handleMobileEvents(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authenticateMobileRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return
	}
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

	listener, _ := r.Context().Value(http.ServerContextKey).(*http.Server)
	s.trackMobileStream(listener, dev.ID, 1)
	defer s.trackMobileStream(listener, dev.ID, -1)

	_, _ = fmt.Fprintf(w, "event: ready\ndata: {\"ok\":true}\n\n")
	flusher.Flush()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.Type == "mobile_device_revoked" {
				revokedID, _ := ev.Payload["device_id"].(string)
				if revokedID != "" && revokedID == dev.ID {
					raw, _ := json.Marshal(ev)
					_, _ = fmt.Fprintf(w, "event: mobile_device_revoked\ndata: %s\n\n", raw)
					flusher.Flush()
					return
				}
				continue
			}
			if ev.Type == "job_completed" {
				// Even a cancelled or failed archive may have committed some copies.
				// Never forward the private desktop job. Each phone re-reads its own manifest.
				job, ok := ev.Payload["job"].(hruntime.ScanJob)
				if ok && job.Kind == "archive_align" {
					switch job.Status {
					case hruntime.JobCompleted, hruntime.JobFailed, hruntime.JobCancelled:
						if _, err := io.WriteString(w, "event: archive_coverage_changed\ndata: {}\n\n"); err != nil {
							return
						}
						flusher.Flush()
					}
				}
				continue
			}
			if ev.Type == "mobile_inbox_released" {
				target, _ := ev.Payload["device_id"].(string)
				if target == "" || target == dev.ID {
					if _, err := io.WriteString(w, "event: archive_coverage_changed\ndata: {}\n\n"); err != nil {
						return
					}
					flusher.Flush()
				}
				continue
			}
			if ev.Type == "cleanup_restored" {
				// The phone refreshes its manifest. Desktop paths and log IDs stay local.
				if _, err := io.WriteString(w, "event: cleanup_restored\ndata: {}\n\n"); err != nil {
					return
				}
				flusher.Flush()
				continue
			}
			if ev.Type == familyLibraryChanged {
				// Keep this frame payload-free even if another producer adds metadata.
				_, _ = fmt.Fprintf(w, "event: %s\ndata: {}\n\n", familyLibraryChanged)
				flusher.Flush()
				continue
			}
			if !isMobileSyncEventType(ev.Type) {
				continue
			}
			raw, _ := json.Marshal(ev)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, raw)
			flusher.Flush()
		}
	}
}

func (s *Server) handleMobileThumb(w http.ResponseWriter, r *http.Request) {
	s.serveMobilePreview(w, r, true)
}

func (s *Server) handleMobilePhoto(w http.ResponseWriter, r *http.Request) {
	s.serveMobilePreview(w, r, false)
}

// Unlike desktop's on-demand S3 preview, scrolling a phone gallery must
// never initiate cloud reads, even if the desktop has opted into them.
func (s *Server) serveMobilePreview(w http.ResponseWriter, r *http.Request, thumb bool) {
	if _, ok := s.authenticateMobileRequest(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return
	}
	id := strings.TrimSpace(r.PathValue("asset_id"))
	candidates, err := s.db.MobilePreviewCandidates(id)
	if err != nil || len(candidates) == 0 {
		http.NotFound(w, r)
		return
	}
	serveLocal := func(rep domain.Replica) bool {
		path, ct, err := media.ResolveDisplayMediaContext(r.Context(), rep.URI, rep.SHA256)
		if err != nil {
			return false
		}
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return false
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		if thumb {
			if data, err := media.ReviewThumbnailContext(r.Context(), path); err == nil && len(data) > 0 {
				w.Header().Set("Content-Type", "image/jpeg")
				_, _ = w.Write(data)
				return true
			}
		}
		w.Header().Set("Content-Type", ct)
		http.ServeFile(w, r, path)
		return true
	}
	for _, rep := range candidates {
		if r.Context().Err() != nil {
			return
		}
		if !strings.Contains(rep.URI, "://") && serveLocal(rep) {
			return
		}
	}
	for _, rep := range candidates {
		if path, ct, ok := media.FindCachedCloudPreview(rep.SHA256); ok {
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.Header().Set("Content-Type", ct)
			w.Header().Set("X-HomeRoll-Preview-Source", "local-cache")
			http.ServeFile(w, r, path)
			return
		}
	}
	if rep, ok, err := s.db.FindBestLocalOrCachedReplicaForAsset(id); err == nil && ok && rep.AssetID != id && serveLocal(rep) {
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleMobileVideo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateMobileRequest(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or revoked bearer token"})
		return
	}
	assetID := strings.TrimSpace(r.PathValue("asset_id"))
	rep, err := s.db.ResolveLocalReplicaForAsset(assetID)
	if err != nil || rep.URI == "" {
		http.NotFound(w, r)
		return
	}
	if _, statErr := os.Stat(rep.URI); statErr != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media.VideoContentType(rep.URI))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, rep.URI)
}

// Reserve before reading the body so concurrent uploads cannot all claim
// the same free space. mobileSpace defaults to connector.VolumeSpaceForPath.
func (s *Server) reserveMobileSpace(dir string, size int64) bool {
	s.mobileIngestMu.Lock()
	defer s.mobileIngestMu.Unlock()
	_, free, total := s.mobileSpace(dir)
	if total > 0 && free-min(defaultReserve, total/10)-s.mobileReservedBytes < size {
		return false
	}
	s.mobileReservedBytes += size
	return true
}

func (s *Server) handleMobileIngest(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authorizeMobileWrite(w, r)
	if !ok {
		return
	}
	dev = s.syncMobileDeviceHeaders(dev, r)
	s.ingestFromDevice(w, r, dev)
}

func (s *Server) ingestFromDevice(w http.ResponseWriter, r *http.Request, dev ledger.MobileDevice) {
	rawFilename := r.Header.Get("X-HomeRoll-Filename")
	if unescaped, err := url.PathUnescape(rawFilename); err == nil {
		rawFilename = unescaped
	}
	sanitizedName := sanitizeMobileFilename(rawFilename)

	expectedSHA := strings.ToLower(strings.TrimSpace(r.Header.Get("X-HomeRoll-SHA256")))
	if !isValidSHA256Hex(expectedSHA) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "X-HomeRoll-SHA256 must be a 64-character lowercase hex digest"})
		return
	}

	var headerCaptureTime time.Time
	rawCaptureTime := strings.TrimSpace(r.Header.Get("X-HomeRoll-Capture-Time"))
	if rawCaptureTime != "" {
		if t, err := time.Parse(time.RFC3339Nano, rawCaptureTime); err == nil {
			headerCaptureTime = t
		} else if t, err := time.Parse(time.RFC3339, rawCaptureTime); err == nil {
			headerCaptureTime = t
		}
	}

	headerPairGroup := strings.TrimSpace(r.Header.Get("X-HomeRoll-Pair-Group"))
	headerPairRole := strings.TrimSpace(r.Header.Get("X-HomeRoll-Pair-Role"))

	rawOriginDir := strings.TrimSpace(r.Header.Get("X-HomeRoll-Origin-Dir"))
	if rawOriginDir == "" {
		rawOriginDir = strings.TrimSpace(r.Header.Get("X-HomeRoll-Origin-Album"))
	}
	if rawOriginDir != "" {
		if unescaped, err := url.PathUnescape(rawOriginDir); err == nil {
			rawOriginDir = unescaped
		} else if unescaped, err := url.QueryUnescape(rawOriginDir); err == nil {
			rawOriginDir = unescaped
		}
	}
	originDir := ledger.NormalizeOriginDir(rawOriginDir)

	_, _, _, _, inboxDir := s.mobileStatusSnapshot()
	tmpDir := filepath.Join(inboxDir, ".tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("prepare mobile tmp dir: %v", err)})
		return
	}

	size := r.ContentLength
	if size > maxMobileIngestBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file exceeds 4 GiB safety limit"})
		return
	}
	if size <= 0 {
		size = maxMobileIngestBytes
	}
	if !s.reserveMobileSpace(tmpDir, size) {
		writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": "桌面暂存盘空间不足，已暂停局域网备份。"})
		return
	}
	defer func() {
		s.mobileIngestMu.Lock()
		s.mobileReservedBytes -= size
		s.mobileIngestMu.Unlock()
	}()

	safeExt := sanitizeFileExtension(filepath.Ext(sanitizedName))
	tmpFile, err := os.CreateTemp(tmpDir, "ingest-*"+safeExt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("create temp file: %v", err)})
		return
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	etag := md5.New() // single-part OSS metadata comparison only
	limited := io.LimitReader(r.Body, maxMobileIngestBytes+1)
	written, copyErr := io.Copy(tmpFile, io.TeeReader(limited, io.MultiWriter(hasher, etag)))
	closeErr := tmpFile.Close()
	if copyErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("read upload body: %v", copyErr)})
		return
	}
	if closeErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("flush temp file: %v", closeErr)})
		return
	}
	if written > maxMobileIngestBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file exceeds 4 GiB safety limit"})
		return
	}
	if written == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty upload body"})
		return
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if actualSHA != expectedSHA {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":    "sha256 mismatch",
			"expected": expectedSHA,
			"actual":   actualSHA,
		})
		return
	}

	// Serialize duplicate lookup through registration. Concurrent retries
	// must see the first copy before choosing another destination path.
	s.mobileIngestMu.Lock()
	defer s.mobileIngestMu.Unlock()
	// A mark may have arrived while the client was scanning or streaming.
	// Hold the scope lock from this check through replica registration.
	s.archiveScope.RLock()
	defer s.archiveScope.RUnlock()
	if blocked, err := s.db.MobileLocalMarked(r.Context(), dev.FamilyID, actualSHA); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read deletion marks"})
		return
	} else if blocked {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "deletion_marked"})
		return
	}
	if existingAssetID, found, err := s.db.FindMobileDuplicate(actualSHA); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	} else if found {
		deviceRoot := filepath.Join(inboxDir, mobileDeviceSubdir(dev, ""))
		src, srcErr := s.db.UpsertMobileDeviceSource(dev, deviceRoot, 65)
		var changed bool
		if srcErr == nil {
			changed, srcErr = s.db.RecordAssetOriginChange(existingAssetID, src.ID, originDir, sanitizedName)
		}
		if srcErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot record duplicate origin"})
			return
		}
		if changed {
			s.notifyFamilyLibraryChanged()
		}
		resp := map[string]any{
			"status":      "duplicate_skipped",
			"sha256":      actualSHA,
			"size_bytes":  written,
			"asset_id":    existingAssetID,
			"stored_name": "",
			"pair_group":  headerPairGroup,
		}
		if originDir != "" {
			resp["origin_dir"] = originDir
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// Extract embedded EXIF/QuickTime metadata from temp file (which preserves file extension).
	metaVal, taken, dateSource, _ := media.ReadPhotoMetadata(tmpPath)
	meta := &metaVal
	dateReliable := !taken.IsZero()
	if !dateReliable && !headerCaptureTime.IsZero() {
		taken = headerCaptureTime
		if strings.EqualFold(dev.Platform, "ios") || strings.EqualFold(dev.Platform, "ipados") || strings.EqualFold(dev.Platform, "macos") {
			dateSource = domain.DateSourcePhotoKit
		} else {
			dateSource = domain.DateSourceMTime
		}
		dateReliable = true
		if !strings.HasSuffix(rawCaptureTime, "Z") && !strings.HasSuffix(rawCaptureTime, "z") {
			meta.LocalTime = taken.Format("2006-01-02T15:04:05")
			meta.Offset = taken.Format("-07:00")
		}
	}
	if !dateReliable {
		taken, dateSource, dateReliable = media.ExtractCaptureDate(sanitizedName, time.Now().UTC())
	}
	localizeMobileMetadata(meta, taken, dateSource == domain.DateSourcePhotoKit || (dateSource == domain.DateSourceQuickTime && meta.Offset == "" && meta.LocalTime == ""))

	folderTime := taken
	if folderTime.IsZero() {
		folderTime = time.Now().UTC()
	}
	yearMonth := folderTime.UTC().Format("2006-01")
	deviceRoot := filepath.Join(inboxDir, mobileDeviceSubdir(dev, ""))
	src, err := s.db.UpsertMobileDeviceSource(dev, deviceRoot, 65)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("upsert mobile source: %v", err)})
		return
	}
	destDir := filepath.Join(inboxDir, mobileDeviceSubdir(dev, src.Location), yearMonth)

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("create inbox dir: %v", err)})
		return
	}
	destPath := pickCollisionSafePath(destDir, sanitizedName, actualSHA)
	if err := moveFileAtomic(tmpPath, destPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("store ingested file: %v", err)})
		return
	}
	cleanupTmp = false

	mediaType, known := media.ClassifyMedia(destPath)
	if !known {
		mediaType = domain.MediaPhoto
	}
	var fp media.ImageFingerprint
	if mediaType == domain.MediaPhoto {
		if computed, fpErr := media.ComputeImageFingerprint(destPath); fpErr == nil {
			fp = computed
		}
	}
	fp.Width, fp.Height = meta.DisplaySize(fp.Width, fp.Height)

	pairGroup, pairRole := headerPairGroup, headerPairRole
	if pairGroup == "" {
		pairGroup, pairRole = media.PairSignature(destPath)
	}
	category := media.DetectCategory(filepath.Base(destPath))
	score := media.ComputeQualityScoreWithDims(domain.SourceLocal, mediaType, written, dateReliable, fp.Width, fp.Height)

	assetID, replicaID, _, err := s.db.UpsertMobileAssetReplica(src, ledger.IngestItem{
		Metadata:       meta,
		URI:            destPath,
		OriginDir:      originDir,
		OriginalName:   filepath.Base(destPath),
		SizeBytes:      written,
		SHA256:         actualSHA,
		MD5:            hex.EncodeToString(etag.Sum(nil)),
		PerceptualHash: fp.PerceptualHash,
		Width:          fp.Width,
		Height:         fp.Height,
		MediaType:      mediaType,
		CaptureTime:    taken,
		DateSource:     dateSource,
		DateReliable:   dateReliable,
		PairGroup:      pairGroup,
		PairRole:       pairRole,
		BurstID:        media.ExtractBurstID(filepath.Base(destPath)),
		Category:       category,
		QualityScore:   score,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("register ingested asset: %v", err)})
		return
	}
	_ = s.db.MarkSourceScanned(src.ID)
	_ = s.db.TouchMobileDeviceUpload(dev.ID, 1)

	storedName := filepath.Base(destPath)
	s.hub.RecordLedgerMutation("mobile_ingest_completed", "mobile", map[string]any{
		"device_id":   dev.ID,
		"device_name": dev.Name,
		"asset_id":    assetID,
		"replica_id":  replicaID,
		"sha256":      actualSHA,
		"stored_name": storedName,
		"size_bytes":  written,
		"pair_group":  pairGroup,
	})
	s.notifyFamilyLibraryChanged()
	s.wakeAutoArchive()

	resp := map[string]any{
		"status":      "ingested",
		"sha256":      actualSHA,
		"size_bytes":  written,
		"asset_id":    assetID,
		"replica_id":  replicaID,
		"stored_name": storedName,
		"stored_path": destPath,
		"pair_group":  pairGroup,
	}
	if originDir != "" {
		resp["origin_dir"] = originDir
	}
	writeJSON(w, http.StatusCreated, resp)
}

func localizeMobileMetadata(m *domain.PhotoMetadata, taken time.Time, inferZone bool) {
	if m == nil {
		return
	}
	var zone *time.Location
	if m.Latitude != nil && m.Longitude != nil {
		m.Place, zone = places.Nearest(*m.Latitude, *m.Longitude)
	}
	if taken.IsZero() || !inferZone || m.LocalTime != "" {
		return
	}
	m.TimeBasis = "place"
	if zone == nil {
		zone = time.Local
		m.TimeBasis = "system"
	}
	local := taken.In(zone)
	m.LocalTime = local.Format("2006-01-02T15:04:05")
	m.Offset = local.Format("-07:00")
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func sanitizeMobileFilename(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	base := filepath.Base(strings.TrimSpace(raw))
	return sanitizePathComponent(base, "photo.bin")
}

func sanitizePathComponent(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." || raw == ".." {
		return fallback
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.Trim(b.String(), ". ")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return fallback
	}
	if len(cleaned) > 180 {
		ext := filepath.Ext(cleaned)
		if len(ext) > 16 {
			ext = ""
		}
		stem := strings.TrimSuffix(cleaned, ext)
		maxStem := 180 - len(ext)
		if maxStem < 1 {
			maxStem = 1
		}
		// Truncate on rune boundaries.
		runes := []rune(stem)
		if len(runes) > maxStem {
			runes = runes[:maxStem]
		}
		cleaned = string(runes) + ext
	}
	return cleaned
}

func sanitizeFileExtension(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || len(ext) > 12 || ext[0] != '.' {
		return ".tmp"
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return ".tmp"
		}
	}
	return ext
}

func pickCollisionSafePath(dir, filename, sha256Hex string) string {
	candidate := filepath.Join(dir, filename)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	shortSHA := sha256Hex
	if len(shortSHA) > 8 {
		shortSHA = shortSHA[:8]
	}
	candidate = filepath.Join(dir, fmt.Sprintf("%s_%s%s", stem, shortSHA, ext))
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	for i := 2; i < 10000; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s_%s_%d%s", stem, shortSHA, i, ext))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, time.Now().UnixNano(), ext))
}

func moveFileAtomic(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Fallback if src and dst ever span filesystems.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return os.Remove(src)
}
