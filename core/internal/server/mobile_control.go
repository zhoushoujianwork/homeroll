package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

const (
	mobileListenerSettingKey = "mobile_lan_enabled"
	maxMobilePairingResults  = 128
)

type mobilePairingResult struct {
	sharedCloud bool
	deviceName  string
	completedAt time.Time
}

func mobileListenerAvailable(addr string) bool {
	if strings.TrimSpace(os.Getenv("HOMEROLL_MOBILE_DISABLE_LAN")) == "1" {
		return false
	}
	addr = strings.TrimSpace(addr)
	return !strings.EqualFold(addr, "off") && !strings.EqualFold(addr, "disabled")
}

func (s *Server) mobileListenerSetting() (enabled, configured bool, err error) {
	raw, configured, err := s.db.GetSetting(mobileListenerSettingKey)
	return raw == "true", configured, err
}

// A reconnect can briefly overlap the previous stream. Count each device once,
// and ignore late disconnects belonging to a stopped listener.
func (s *Server) trackMobileStream(listener *http.Server, id string, delta int) {
	s.mobileMu.Lock()
	if listener == nil || listener != s.mobileServer {
		s.mobileMu.Unlock()
		return
	}
	before := len(s.mobileStreams)
	s.mobileStreams[id] += delta
	if s.mobileStreams[id] <= 0 {
		delete(s.mobileStreams, id)
	}
	changed := len(s.mobileStreams) != before
	s.mobileMu.Unlock()
	if changed {
		s.hub.Broadcast(hruntime.Event{Type: "mobile_presence_changed", Actor: "core"})
	}
}

func (s *Server) handleMobileStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.mobileControlMu.Lock()
	defer s.mobileControlMu.Unlock()

	enabled, configured, err := s.mobileListenerSetting()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	devices, err := s.db.ListMobileDevices()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	running, host, port, listenAddr, inboxDir, lastErr := s.mobileStatusSnapshotWithError()
	available := mobileListenerAvailable(listenAddr)
	totalIngested := 0
	activeDevices := false
	onlineCount := 0
	s.mobileMu.Lock()
	for _, d := range devices {
		totalIngested += d.UploadedCount
		if d.RevokedAt == "" {
			activeDevices = true
			if running && s.mobileStreams[d.ID] > 0 {
				onlineCount++
			}
		}
	}
	s.mobileMu.Unlock()
	if !configured {
		enabled = running || activeDevices
	}
	syncCfg := s.buildMobileSyncConfig(nil)
	response := map[string]any{
		"enabled":                available && enabled,
		"available":              available,
		"running":                running,
		"host":                   host,
		"port":                   port,
		"listen_addr":            listenAddr,
		"inbox_dir":              inboxDir,
		"protocol_version":       mobile.ProtocolVersion,
		"total_ingested":         totalIngested,
		"online_count":           onlineCount,
		"devices":                devices,
		"pending_requests":       s.mobilePairing.ListPendingDiscovery(),
		"storage_pipeline":       mobileStoragePipelineStaged,
		"archive_configured":     syncCfg.ArchiveConfigured,
		"archive_target_label":   syncCfg.ArchiveTargetLabel,
		"auto_archive_enabled":   syncCfg.AutoArchiveEnabled,
		"auto_archive_state":     syncCfg.AutoArchiveState,
		"inbox_staging_count":    syncCfg.InboxStagingCount,
		"inbox_staging_bytes":    syncCfg.InboxStagingBytes,
		"inbox_releasable_count": syncCfg.InboxReleasableCount,
		"inbox_releasable_bytes": syncCfg.InboxReleasableBytes,
	}
	if !running && lastErr != "" {
		response["last_error"] = lastErr
	}
	if sessionID := r.URL.Query().Get("pairing_session_id"); sessionID != "" {
		if result, ok := s.mobilePairingOutcome(sessionID); ok {
			response["paired_device_name"] = result.deviceName
			response["paired_shared_cloud"] = result.sharedCloud
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleMobileListenerSetting(w http.ResponseWriter, r *http.Request) {
	// The LAN server does not expose this route. Also reject remote callers if
	// the desktop server's listen address was explicitly set to a nonlocal one.
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !net.ParseIP(host).IsLoopback() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "mobile listener settings require a local connection"})
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil || req.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enabled must be a boolean"})
		return
	}

	s.mobileControlMu.Lock()
	defer s.mobileControlMu.Unlock()
	running, _, _, addr, _ := s.mobileStatusSnapshot()
	if *req.Enabled {
		if !mobileListenerAvailable(addr) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "mobile LAN listener is disabled by configuration"})
			return
		}
		s.cancelMobileRetry()
		if _, _, err := s.EnsureMobileListener(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	if err := s.db.SetSetting(mobileListenerSettingKey, strconv.FormatBool(*req.Enabled)); err != nil {
		if *req.Enabled && !running {
			_ = s.shutdownMobileListener()
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !*req.Enabled {
		if err := s.shutdownMobileListener(); err != nil {
			s.publishMobileListenerChanged("ui")
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	s.publishMobileListenerChanged("ui")
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": *req.Enabled})
}

func (s *Server) shutdownMobileListener() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.stopMobileListener(ctx)
}

func (s *Server) publishMobileListenerChanged(actor string) {
	s.hub.Broadcast(hruntime.Event{Type: "mobile_listener_changed", Actor: actor})
}

func (s *Server) handleMobilePairingStart(w http.ResponseWriter, r *http.Request) {
	s.mobileControlMu.Lock()
	defer s.mobileControlMu.Unlock()
	enabled, configured, err := s.mobileListenerSetting()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if configured && !enabled {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "enable mobile LAN reception before pairing"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	var fields map[string]json.RawMessage
	if err != nil || (len(bytes.TrimSpace(body)) > 0 && (json.Unmarshal(body, &fields) != nil || fields == nil)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	var memberID string
	var digest *[sha256.Size]byte
	raw, specified := fields["member_id"]
	share, sharing := fields["share_cloud"]
	if sharing {
		if !localAutoRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "sharing requires a desktop request"})
			return
		}
		if string(share) != "true" || !specified {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid shared invitation"})
			return
		}
		delete(fields, "share_cloud")
	}
	if specified && json.Unmarshal(raw, &memberID) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid member_id"})
		return
	}
	if len(fields) != 0 {
		memberID = strings.TrimSpace(memberID)
		if !specified || memberID == "" || len(fields) != 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid member_id"})
			return
		}
		exists, err := s.db.MobilePairingMemberExists(memberID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !exists {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown family member"})
			return
		}
	}
	if sharing {
		family, _, err := s.db.DefaultFamilyInfo()
		if err == nil {
			_, _, digest = s.sharedInvitationCredentials(ledger.MobileDevice{FamilyID: family, MemberID: memberID})
		}
		if digest == nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "请检查成员写入权限、HTTPS 云归档目标及已保存凭证。"})
			return
		}
	}
	running, _, _, _, _ := s.mobileStatusSnapshot()
	host, port, err := s.EnsureMobileListener()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !running {
		s.publishMobileListenerChanged("ui")
	}
	res, err := s.mobilePairing.StartInvitation(host, port, memberID, digest)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

// The desktop can recover from a dropped SSE event by querying the exact QR
// session. Keep only recent successes in memory, without retaining credentials.
func (s *Server) recordMobilePairingResult(sessionID, deviceName string, sharedCloud bool) {
	s.mobileMu.Lock()
	defer s.mobileMu.Unlock()
	now := time.Now()
	if s.mobilePairResults == nil {
		s.mobilePairResults = make(map[string]mobilePairingResult)
	}
	var oldestID string
	var oldestAt time.Time
	for id, result := range s.mobilePairResults {
		if now.Sub(result.completedAt) >= mobile.DefaultPairingTTL {
			delete(s.mobilePairResults, id)
			continue
		}
		if oldestID == "" || result.completedAt.Before(oldestAt) {
			oldestID, oldestAt = id, result.completedAt
		}
	}
	if len(s.mobilePairResults) >= maxMobilePairingResults {
		delete(s.mobilePairResults, oldestID)
	}
	s.mobilePairResults[sessionID] = mobilePairingResult{deviceName: deviceName, sharedCloud: sharedCloud, completedAt: now}
}

func (s *Server) mobilePairingOutcome(sessionID string) (mobilePairingResult, bool) {
	s.mobileMu.Lock()
	defer s.mobileMu.Unlock()
	result, ok := s.mobilePairResults[sessionID]
	return result, ok && time.Since(result.completedAt) < mobile.DefaultPairingTTL
}

func (s *Server) handleMobileInboxReleasePreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localAutoRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "mobile inbox release requires a trusted local request"})
		return
	}
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
	}
	_, _, _, _, inboxDir := s.mobileStatusSnapshot()
	plan, err := planner.BuildMobileInboxReleasePlan(s.db, inboxDir, strings.TrimSpace(req.DeviceID))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) handleMobileInboxReleaseApply(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localAutoRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "mobile inbox release requires a trusted local request"})
		return
	}
	var req struct {
		Confirm  bool   `json:"confirm"`
		DeviceID string `json:"device_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "confirm=true is required to release mobile inbox staging files"})
		return
	}
	_, _, _, _, inboxDir := s.mobileStatusSnapshot()
	deviceID := strings.TrimSpace(req.DeviceID)
	plan, err := planner.BuildMobileInboxReleasePlan(s.db, inboxDir, deviceID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	items := make([]planner.CleanupActionItem, 0, plan.TrashableCount)
	for _, grp := range plan.Groups {
		for _, cand := range grp.Redundant {
			if cand.Action != "move_to_trash" {
				continue
			}
			items = append(items, planner.CleanupActionItem{
				ClusterKind:     cand.ClusterKind,
				ClusterID:       cand.ClusterID,
				ReplicaID:       cand.ReplicaID,
				KeepArchivePath: cand.KeepArchivePath,
				Reason:          cand.Reason,
			})
		}
	}
	if len(items) == 0 {
		writeJSON(w, http.StatusOK, planner.CleanupResult{Logs: []ledger.CleanupLog{}})
		return
	}

	res, err := planner.ExecuteTrashCleanup(s.db, items, true)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "another cleanup is already running") {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	if res.TrashedCount > 0 {
		payload := res.EventPayload(s.db)
		if deviceID != "" {
			payload["device_id"] = deviceID
		}
		s.hub.RecordLedgerMutation("mobile_inbox_released", "ui", payload)
	}
	writeJSON(w, http.StatusOK, res)
}
