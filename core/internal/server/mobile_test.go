package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func makeTestJPEG(t *testing.T, rCol uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: rCol, G: uint8(x * 7), B: uint8(y * 9), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestMobileEndToEndPairingManifestIngestDedupeRevokeAndIsolation(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	eventsCh, unsub := hub.Subscribe()
	defer unsub()

	inboxDir := t.TempDir()
	archiveDir := t.TempDir()
	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:     domain.ArchiveBoth,
		TargetLocation: archiveDir,
		CloudLocation:  "s3://family-archive/photos",
		Cloud: &domain.ArchiveCloud{
			Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
			Region:   "oss-cn-hangzhou",
			Bucket:   "family-archive",
			Prefix:   "photos",
		},
		ScreenshotMode: "compress",
		BurstMode:      "best_only",
		KeepOneSource:  true,
	}); err != nil {
		t.Fatalf("SaveArchiveConfig: %v", err)
	}
	srv := New(db, hub)
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(inboxDir)
	defer srv.Close()

	desktopTS := httptest.NewServer(srv.Handler())
	defer desktopTS.Close()

	// 1. Initial status before pairing starts: listener not running, 0 devices.
	resp, err := http.Get(desktopTS.URL + "/api/mobile/status")
	if err != nil {
		t.Fatalf("GET /api/mobile/status: %v", err)
	}
	var initStatus struct {
		Running         bool                  `json:"running"`
		ProtocolVersion int                   `json:"protocol_version"`
		InboxDir        string                `json:"inbox_dir"`
		TotalIngested   int                   `json:"total_ingested"`
		Devices         []ledger.MobileDevice `json:"devices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&initStatus); err != nil {
		t.Fatalf("decode init status: %v", err)
	}
	resp.Body.Close()
	if initStatus.Running || initStatus.ProtocolVersion != 1 || initStatus.InboxDir != inboxDir || len(initStatus.Devices) != 0 {
		t.Fatalf("unexpected init status: %+v", initStatus)
	}

	// 2. Start pairing on loopback desktop endpoint -> auto-starts isolated LAN listener.
	resp, err = http.Post(desktopTS.URL+"/api/mobile/pairing/start", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/mobile/pairing/start: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pairing/start status=%d", resp.StatusCode)
	}
	var started mobile.StartPairingResult
	if err := json.NewDecoder(resp.Body).Decode(&started); err != nil {
		t.Fatalf("decode pairing/start: %v", err)
	}
	resp.Body.Close()

	if !strings.HasPrefix(started.URI, "homeroll-pair://v1/lan?d=") || started.Port <= 0 || started.TTLSeconds != 600 {
		t.Fatalf("unexpected pairing start response: %+v", started)
	}
	if !strings.Contains(started.QRSVG, "<svg ") {
		t.Fatalf("expected inline QR SVG")
	}

	payload, err := mobile.ParsePairingURI(started.URI)
	if err != nil {
		t.Fatalf("ParsePairingURI: %v", err)
	}
	mobileBaseURL := fmt.Sprintf("http://%s:%d", payload.Host, payload.Port)

	// 3. Isolation check: desktop admin routes MUST NOT be reachable on the LAN mobile listener!
	for _, forbiddenPath := range []string{"/health", "/api/summary", "/api/mobile/status", "/api/mobile/pairing/start"} {
		r, err := http.Get(mobileBaseURL + forbiddenPath)
		if err != nil {
			t.Fatalf("GET mobile %s: %v", forbiddenPath, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on isolated mobile listener for %s, got %d", forbiddenPath, r.StatusCode)
		}
	}

	// 4. Unauthenticated ping on isolated LAN listener.
	resp, err = http.Get(mobileBaseURL + "/api/v1/mobile/ping")
	if err != nil {
		t.Fatalf("GET /api/v1/mobile/ping: %v", err)
	}
	var pingUnauth struct {
		Service         string `json:"service"`
		ProtocolVersion int    `json:"protocol_version"`
		Status          string `json:"status"`
		Authenticated   bool   `json:"authenticated"`
		DeviceName      string `json:"device_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&pingUnauth); err != nil {
		t.Fatalf("decode ping: %v", err)
	}
	resp.Body.Close()
	if pingUnauth.Service != "homeroll-mobile-ingest" || pingUnauth.ProtocolVersion != 1 || pingUnauth.Status != "ok" || pingUnauth.Authenticated {
		t.Fatalf("unexpected unauth ping: %+v", pingUnauth)
	}

	// 5. Complete X25519 pairing from mobile client.
	mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate mobile x25519: %v", err)
	}
	completeBody, _ := json.Marshal(map[string]string{
		"session_id":    payload.SessionID,
		"mobile_pubkey": base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
		"device_name":   "小明 iPhone 16 Pro",
		"platform":      "ios",
		"app_version":   "0.1.0",
	})
	resp, err = http.Post(mobileBaseURL+"/api/v1/mobile/pairing/complete", "application/json", bytes.NewReader(completeBody))
	if err != nil {
		t.Fatalf("POST pairing/complete: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pairing/complete status=%d", resp.StatusCode)
	}
	var encResp mobile.EncryptedPairingResponse
	if err := json.NewDecoder(resp.Body).Decode(&encResp); err != nil {
		t.Fatalf("decode pairing/complete: %v", err)
	}
	resp.Body.Close()

	grant, err := mobile.DecryptPairingGrant(mobilePriv, payload, encResp)
	if err != nil {
		t.Fatalf("DecryptPairingGrant: %v", err)
	}
	if grant.BearerToken == "" || grant.DeviceID == "" || grant.DeviceName != "小明 iPhone 16 Pro" || grant.ProtocolVersion != 1 {
		t.Fatalf("unexpected grant: %+v", grant)
	}
	if grant.SyncConfig == nil || grant.SyncConfig.ArchiveMode != "both" || !grant.SyncConfig.ArchiveConfigured ||
		!grant.SyncConfig.CloudConfigured || grant.SyncConfig.CloudBucket != "family-archive" ||
		grant.SyncConfig.CloudRegion != "oss-cn-hangzhou" || grant.SyncConfig.InboxDir != inboxDir ||
		grant.SyncConfig.ScreenshotMode != "compress" || grant.SyncConfig.BurstMode != "best_only" {
		t.Fatalf("unexpected grant.SyncConfig: %+v", grant.SyncConfig)
	}

	for sessionID, expectedName := range map[string]string{payload.SessionID: grant.DeviceName, "unknown": "", "": ""} {
		r, err := http.Get(desktopTS.URL + "/api/mobile/status?pairing_session_id=" + url.QueryEscape(sessionID))
		if err != nil {
			t.Fatal(err)
		}
		var status struct {
			PairedDeviceName string `json:"paired_device_name"`
		}
		err = json.NewDecoder(r.Body).Decode(&status)
		r.Body.Close()
		if err != nil || r.StatusCode != http.StatusOK || status.PairedDeviceName != expectedName {
			t.Fatalf("pairing result mismatch for session: status=%d result=%+v error=%v", r.StatusCode, status, err)
		}
	}

	// 6. Replay of same session_id MUST fail.
	resp, err = http.Post(mobileBaseURL+"/api/v1/mobile/pairing/complete", "application/json", bytes.NewReader(completeBody))
	if err != nil {
		t.Fatalf("replay pairing/complete: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone on session replay, got %d", resp.StatusCode)
	}

	// 7. Authenticated ping succeeds.
	req, _ := http.NewRequest(http.MethodGet, mobileBaseURL+"/api/v1/mobile/ping", nil)
	req.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authed ping: %v", err)
	}
	var pingAuth struct {
		Authenticated bool   `json:"authenticated"`
		DeviceName    string `json:"device_name"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&pingAuth)
	resp.Body.Close()
	if !pingAuth.Authenticated || pingAuth.DeviceName != "小明 iPhone 16 Pro" {
		t.Fatalf("unexpected authed ping: %+v", pingAuth)
	}

	// 8. Manifest requires auth, and returns empty hash list initially.
	resp, err = http.Get(mobileBaseURL + "/api/v1/mobile/manifest")
	if err != nil {
		t.Fatalf("unauth manifest: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauth manifest, got %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, mobileBaseURL+"/api/v1/mobile/manifest", nil)
	req.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authed manifest: %v", err)
	}
	var manifest MobileManifestResponse
	_ = json.NewDecoder(resp.Body).Decode(&manifest)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || manifest.AssetCount != 0 || len(manifest.SHA256Hashes) != 0 {
		t.Fatalf("unexpected initial manifest: status=%d body=%+v", resp.StatusCode, manifest)
	}
	if manifest.SyncConfig == nil || manifest.SyncConfig.ArchiveMode != "both" || !manifest.SyncConfig.CloudConfigured ||
		manifest.SyncConfig.CloudBucket != "family-archive" || manifest.SyncConfig.InboxDir != inboxDir {
		t.Fatalf("unexpected manifest.SyncConfig: %+v", manifest.SyncConfig)
	}

	// 9. Ingest rejects SHA-256 mismatch and leaves NO temp files behind.
	photoBytes := makeTestJPEG(t, 200)
	photoSHA := sha256Hex(photoBytes)
	badReq, _ := http.NewRequest(http.MethodPost, mobileBaseURL+"/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	badReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	badReq.Header.Set("X-HomeRoll-Filename", url.PathEscape("../evil/家庭照片 01.jpg"))
	badReq.Header.Set("X-HomeRoll-SHA256", strings.Repeat("0", 64))
	resp, err = http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("bad sha ingest: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on sha mismatch, got %d", resp.StatusCode)
	}
	tmpEntries, _ := os.ReadDir(filepath.Join(inboxDir, ".tmp"))
	if len(tmpEntries) != 0 {
		t.Fatalf("expected .tmp clean after sha mismatch, found %d files", len(tmpEntries))
	}

	// 10. Valid ingest stores photo under <inbox>/<safe_device>/<YYYY-MM>/<name>, indexes ledger, and emits SSE.
	ingestReq, _ := http.NewRequest(http.MethodPost, mobileBaseURL+"/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	ingestReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	ingestReq.Header.Set("X-HomeRoll-Filename", url.PathEscape("../../家庭照片 01.jpg"))
	ingestReq.Header.Set("X-HomeRoll-SHA256", photoSHA)
	ingestReq.Header.Set("X-HomeRoll-Capture-Time", "2026-08-15T10:20:30+08:00")
	ingestReq.Header.Set("X-HomeRoll-Pair-Group", "live_0001")
	ingestReq.Header.Set("X-HomeRoll-Pair-Role", "still_image")
	resp, err = http.DefaultClient.Do(ingestReq)
	if err != nil {
		t.Fatalf("valid ingest: %v", err)
	}
	var ingestRes struct {
		Status     string `json:"status"`
		SHA256     string `json:"sha256"`
		SizeBytes  int64  `json:"size_bytes"`
		AssetID    string `json:"asset_id"`
		StoredName string `json:"stored_name"`
		StoredPath string `json:"stored_path"`
		PairGroup  string `json:"pair_group"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ingestRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || ingestRes.Status != "ingested" || ingestRes.SHA256 != photoSHA || ingestRes.StoredName != "家庭照片 01.jpg" || ingestRes.PairGroup != "live_0001" {
		t.Fatalf("unexpected ingest response: status=%d body=%+v", resp.StatusCode, ingestRes)
	}
	wantDir := filepath.Join(inboxDir, "小明 iPhone 16 Pro", "2026-08")
	if filepath.Dir(ingestRes.StoredPath) != wantDir {
		t.Fatalf("expected stored dir %s, got %s", wantDir, ingestRes.StoredPath)
	}
	if _, err := os.Stat(ingestRes.StoredPath); err != nil {
		t.Fatalf("expected ingested file on disk: %v", err)
	}

	// Verify SSE event was broadcast.
	sawIngestEvent := false
	sawPairingEvent := false
	for len(eventsCh) > 0 {
		ev := <-eventsCh
		if ev.Type == "mobile_ingest_completed" {
			sawIngestEvent = true
		}
		if ev.Type == "mobile_device_paired" && ev.Payload["session_id"] == payload.SessionID &&
			ev.Payload["device_name"] == grant.DeviceName {
			sawPairingEvent = true
		}
	}
	if !sawPairingEvent {
		t.Fatal("expected mobile_device_paired event identifying the exact successful session")
	}
	if !sawIngestEvent {
		t.Fatalf("expected mobile_ingest_completed SSE event on hub")
	}

	// 11. Duplicate upload of same SHA-256 returns 200 duplicate_skipped and cleans temp file.
	dupReq, _ := http.NewRequest(http.MethodPost, mobileBaseURL+"/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	dupReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	dupReq.Header.Set("X-HomeRoll-Filename", "IMG_DUP.JPG")
	dupReq.Header.Set("X-HomeRoll-SHA256", photoSHA)
	resp, err = http.DefaultClient.Do(dupReq)
	if err != nil {
		t.Fatalf("dup ingest: %v", err)
	}
	var dupRes struct {
		Status  string `json:"status"`
		AssetID string `json:"asset_id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&dupRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || dupRes.Status != "duplicate_skipped" || dupRes.AssetID != ingestRes.AssetID {
		t.Fatalf("unexpected dup response: status=%d body=%+v", resp.StatusCode, dupRes)
	}

	// 12. Collision-safe naming: different bytes with SAME filename -> gets _<shortsha> suffix!
	photo2Bytes := makeTestJPEG(t, 50)
	photo2SHA := sha256Hex(photo2Bytes)
	colReq, _ := http.NewRequest(http.MethodPost, mobileBaseURL+"/api/v1/mobile/ingest", bytes.NewReader(photo2Bytes))
	colReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	colReq.Header.Set("X-HomeRoll-Filename", url.PathEscape("家庭照片 01.jpg"))
	colReq.Header.Set("X-HomeRoll-SHA256", photo2SHA)
	colReq.Header.Set("X-HomeRoll-Capture-Time", "2026-08-15T10:25:00+08:00")
	resp, err = http.DefaultClient.Do(colReq)
	if err != nil {
		t.Fatalf("collision ingest: %v", err)
	}
	var colRes struct {
		Status     string `json:"status"`
		StoredName string `json:"stored_name"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&colRes)
	resp.Body.Close()
	wantColName := fmt.Sprintf("家庭照片 01_%s.jpg", photo2SHA[:8])
	if resp.StatusCode != http.StatusCreated || colRes.StoredName != wantColName {
		t.Fatalf("expected collision-safe name %q, got status=%d name=%q", wantColName, resp.StatusCode, colRes.StoredName)
	}

	// 13. Manifest now lists both SHA-256 digests and device_uploaded_count=2.
	req, _ = http.NewRequest(http.MethodGet, mobileBaseURL+"/api/v1/mobile/manifest", nil)
	req.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("manifest after ingest: %v", err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&manifest)
	resp.Body.Close()
	if manifest.AssetCount != 2 || manifest.DeviceUploadedCount != 2 || len(manifest.SHA256Hashes) != 2 {
		t.Fatalf("unexpected manifest after ingest: %+v", manifest)
	}

	// 14. Desktop status reflects running=true, total_ingested=2, 1 device.
	resp, err = http.Get(desktopTS.URL + "/api/mobile/status")
	if err != nil {
		t.Fatalf("GET /api/mobile/status after ingest: %v", err)
	}
	var activeStatus struct {
		Running       bool                  `json:"running"`
		TotalIngested int                   `json:"total_ingested"`
		Devices       []ledger.MobileDevice `json:"devices"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&activeStatus)
	resp.Body.Close()
	if !activeStatus.Running || activeStatus.TotalIngested != 2 || len(activeStatus.Devices) != 1 || activeStatus.Devices[0].UploadedCount != 2 {
		t.Fatalf("unexpected active status: %+v", activeStatus)
	}

	// 15. Revoke device on desktop loopback API -> immediately rejects bearer token on LAN listener.
	revokeBody, _ := json.Marshal(map[string]string{"device_id": grant.DeviceID})
	resp, err = http.Post(desktopTS.URL+"/api/mobile/devices/revoke", "application/json", bytes.NewReader(revokeBody))
	if err != nil {
		t.Fatalf("POST /api/mobile/devices/revoke: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke status=%d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, mobileBaseURL+"/api/v1/mobile/manifest", nil)
	req.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("manifest after revoke: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revoke, got %d", resp.StatusCode)
	}
}

func TestMobileListenerAutoStartsWhenActiveDeviceExists(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	if _, err := db.CreateMobileDevice("Existing Phone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.1.0", "hr_mob_existing_token"); err != nil {
		t.Fatalf("CreateMobileDevice: %v", err)
	}

	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	srv := New(db, hruntime.NewHub())
	defer srv.Close()

	running, host, port, _, _ := srv.mobileStatusSnapshot()
	if !running || host != "127.0.0.1" || port <= 0 {
		t.Fatalf("expected mobile listener to auto-start, running=%v host=%q port=%d", running, host, port)
	}
	resp, err := http.Get(fmt.Sprintf("http://%s:%d/api/v1/mobile/ping", host, port))
	if err != nil {
		t.Fatalf("ping auto-started mobile listener: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from auto-started mobile listener, got %d", resp.StatusCode)
	}
}

func TestMobileDiscoveryApprovalTelemetryAndPhotoEndpoints(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	srv := New(db, hruntime.NewHub())
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(t.TempDir())
	defer srv.Close()

	host, port, err := srv.EnsureMobileListener()
	if err != nil {
		t.Fatalf("EnsureMobileListener: %v", err)
	}
	mobileBase := fmt.Sprintf("http://%s:%d", host, port)
	desktopTS := httptest.NewServer(srv.Handler())
	defer desktopTS.Close()

	// 1. Mobile requests QR-free discovery pairing
	mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	reqBody, _ := json.Marshal(mobile.DiscoveryPairingRequest{
		MobilePubKey:  base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
		DeviceName:    "爸爸的 iPhone",
		DeviceModel:   "iPhone 17",
		DeviceModelID: "iPhone18,3",
		OSVersion:     "iOS 26.3",
		Platform:      "ios",
		AppVersion:    "0.1.0",
	})
	resp, err := http.Post(mobileBase+"/api/v1/mobile/discovery/request", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("discovery request: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	var reqRes mobile.DiscoveryRequestResult
	_ = json.NewDecoder(resp.Body).Decode(&reqRes)
	resp.Body.Close()

	// 2. Desktop sees pending request with 6-digit SAS code and approves it
	statusResp, err := http.Get(desktopTS.URL + "/api/mobile/status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var statusPayload struct {
		PendingRequests []mobile.PendingDiscoveryView `json:"pending_requests"`
	}
	_ = json.NewDecoder(statusResp.Body).Decode(&statusPayload)
	statusResp.Body.Close()
	if len(statusPayload.PendingRequests) != 1 || statusPayload.PendingRequests[0].DeviceModel != "iPhone 17" || len(statusPayload.PendingRequests[0].SASCode) != 7 {
		t.Fatalf("unexpected pending requests: %+v", statusPayload.PendingRequests)
	}

	approveBody, _ := json.Marshal(map[string]string{"request_id": reqRes.RequestID})
	appResp, err := http.Post(desktopTS.URL+"/api/mobile/discovery/approve", "application/json", bytes.NewReader(approveBody))
	if err != nil || appResp.StatusCode != http.StatusOK {
		t.Fatalf("approve failed: err=%v status=%v", err, appResp)
	}
	appResp.Body.Close()

	// 3. Mobile polls status and decrypts grant
	pollResp, err := http.Get(mobileBase + "/api/v1/mobile/discovery/status?request_id=" + url.QueryEscape(reqRes.RequestID))
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	var pollRes mobile.DiscoveryStatusResponse
	_ = json.NewDecoder(pollResp.Body).Decode(&pollRes)
	pollResp.Body.Close()
	grant, err := mobile.DecryptDiscoveryGrant(mobilePriv, reqRes, pollRes)
	if err != nil || grant.BearerToken == "" {
		t.Fatalf("decrypt discovery grant failed: %v", err)
	}

	// 4. Ingest a real tiny JPEG with updated device name header and verify /photos + /thumb + /photo
	pngBytes := makeTestJPEG(t, 180)
	sum := sha256.Sum256(pngBytes)
	shaHex := hex.EncodeToString(sum[:])

	ingReq, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/ingest", bytes.NewReader(pngBytes))
	ingReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	ingReq.Header.Set("X-HomeRoll-Filename", "IMG_TEST.jpg")
	ingReq.Header.Set("X-HomeRoll-SHA256", shaHex)
	ingReq.Header.Set("X-HomeRoll-Device-Name", url.QueryEscape("mikas 的手机"))
	ingReq.Header.Set("X-HomeRoll-Device-Model", "iPhone 17")
	ingResp, err := http.DefaultClient.Do(ingReq)
	if err != nil || ingResp.StatusCode != http.StatusCreated {
		t.Fatalf("ingest failed: err=%v resp=%v", err, ingResp)
	}
	ingResp.Body.Close()

	// Telemetry renames the device, but must not move its uploads into
	// another folder or break the original source binding.
	replicas, err := db.ListActiveMobileInboxReplicas(grant.SyncConfig.InboxDir, grant.DeviceID)
	if err != nil || len(replicas) != 1 || filepath.Base(filepath.Dir(filepath.Dir(replicas[0].URI))) != "爸爸的 iPhone" {
		t.Fatalf("rename changed the upload folder: replicas=%+v err=%v", replicas, err)
	}

	// Unauthorized /photos must return 401
	unauthResp, err := http.Get(mobileBase + "/api/v1/mobile/photos")
	if err != nil {
		t.Fatalf("unauth photos: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthResp.StatusCode)
	}

	// Authorized /photos must return the ingested photo with device provenance source_name
	photosReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/photos?limit=20", nil)
	photosReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	photosResp, err := http.DefaultClient.Do(photosReq)
	if err != nil || photosResp.StatusCode != http.StatusOK {
		t.Fatalf("photos failed: err=%v resp=%v", err, photosResp)
	}
	var photosBody struct {
		Total  int                `json:"total"`
		Photos []mobilePhotoEntry `json:"photos"`
	}
	_ = json.NewDecoder(photosResp.Body).Decode(&photosBody)
	photosResp.Body.Close()
	if photosBody.Total != 1 || len(photosBody.Photos) != 1 {
		t.Fatalf("expected 1 photo, got %+v", photosBody)
	}
	p := photosBody.Photos[0]
	if !strings.Contains(p.SourceName, "mikas 的手机") || !strings.Contains(p.SourceName, "iPhone 17") {
		t.Fatalf("expected provenance source_name with device name & model, got %q", p.SourceName)
	}

	// Fetch /thumb and /photo
	for _, rel := range []string{p.ThumbURL, p.FileURL} {
		mReq, _ := http.NewRequest(http.MethodGet, mobileBase+rel, nil)
		mReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
		mResp, err := http.DefaultClient.Do(mReq)
		if err != nil {
			t.Fatalf("fetch %s: %v", rel, err)
		}
		data, _ := io.ReadAll(mResp.Body)
		mResp.Body.Close()
		if mResp.StatusCode != http.StatusOK || len(data) == 0 {
			t.Fatalf("expected 200 non-empty for %s, got status=%d len=%d", rel, mResp.StatusCode, len(data))
		}
	}

	// 5. Test reversible triage (favorite -> discard -> restore) and /similar endpoint
	triageCall := func(action string) (bool, bool) {
		body, _ := json.Marshal(map[string]string{"action": action})
		tReq, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/photos/"+url.PathEscape(p.ID)+"/triage", bytes.NewReader(body))
		tReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
		tReq.Header.Set("Content-Type", "application/json")
		tResp, err := http.DefaultClient.Do(tReq)
		if err != nil || tResp.StatusCode != http.StatusOK {
			t.Fatalf("triage %s failed: err=%v resp=%v", action, err, tResp)
		}
		var out struct {
			Favorite  bool   `json:"favorite"`
			Discarded bool   `json:"discarded"`
			HandledBy string `json:"handled_by"`
		}
		_ = json.NewDecoder(tResp.Body).Decode(&out)
		tResp.Body.Close()
		if !strings.Contains(out.HandledBy, "mikas 的手机") {
			t.Fatalf("expected handled_by device label, got %q", out.HandledBy)
		}
		return out.Favorite, out.Discarded
	}

	if fav, disc := triageCall("favorite"); !fav || disc {
		t.Fatalf("expected favorite=true discarded=false, got fav=%v disc=%v", fav, disc)
	}
	if fav, disc := triageCall("discard"); fav || !disc {
		t.Fatalf("expected favorite=false discarded=true, got fav=%v disc=%v", fav, disc)
	}
	// Verify discarded item appears in Desktop's scope=discarded cleanup preview!
	prevBody, _ := json.Marshal(map[string]string{"scope": "discarded"})
	prevResp, err := http.Post(desktopTS.URL+"/api/cleanup/preview", "application/json", bytes.NewReader(prevBody))
	if err != nil || prevResp.StatusCode != http.StatusOK {
		t.Fatalf("cleanup preview discarded failed: err=%v resp=%v", err, prevResp)
	}
	var prevPlan struct {
		Scope          string `json:"scope"`
		TrashableCount int    `json:"trashable_count"`
	}
	_ = json.NewDecoder(prevResp.Body).Decode(&prevPlan)
	prevResp.Body.Close()
	if prevPlan.Scope != "discarded" || prevPlan.TrashableCount != 1 {
		t.Fatalf("expected discarded cleanup preview with 1 trashable item, got %+v", prevPlan)
	}

	if fav, disc := triageCall("restore"); fav || disc {
		t.Fatalf("expected favorite=false discarded=false, got fav=%v disc=%v", fav, disc)
	}

	simReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/similar?max_distance=8&limit=20", nil)
	simReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	simResp, err := http.DefaultClient.Do(simReq)
	if err != nil || simResp.StatusCode != http.StatusOK {
		t.Fatalf("similar endpoint failed: err=%v resp=%v", err, simResp)
	}
	simResp.Body.Close()

	// 6. Test video ingest + media_type filtering (photo vs video) + /video/{asset_id} streaming
	fakeMP4 := []byte("00000018ftypmp4200000000mp42isom_test_video_payload")
	vSum := sha256.Sum256(fakeMP4)
	vReq, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/ingest", bytes.NewReader(fakeMP4))
	vReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	vReq.Header.Set("X-HomeRoll-Filename", "CLIP_001.mp4")
	vReq.Header.Set("X-HomeRoll-SHA256", hex.EncodeToString(vSum[:]))
	vResp, err := http.DefaultClient.Do(vReq)
	if err != nil || vResp.StatusCode != http.StatusCreated {
		t.Fatalf("video ingest failed: err=%v resp=%v", err, vResp)
	}
	vResp.Body.Close()

	// Filter media_type=photo should return only the JPEG (1)
	onlyPhotoReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/photos?media_type=photo", nil)
	onlyPhotoReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	onlyPhotoResp, err := http.DefaultClient.Do(onlyPhotoReq)
	if err != nil || onlyPhotoResp.StatusCode != http.StatusOK {
		t.Fatalf("filter photo failed: err=%v resp=%v", err, onlyPhotoResp)
	}
	var onlyPhotoBody struct {
		Total  int                `json:"total"`
		Photos []mobilePhotoEntry `json:"photos"`
	}
	_ = json.NewDecoder(onlyPhotoResp.Body).Decode(&onlyPhotoBody)
	onlyPhotoResp.Body.Close()
	if onlyPhotoBody.Total != 1 || len(onlyPhotoBody.Photos) != 1 || onlyPhotoBody.Photos[0].MediaType != "photo" {
		t.Fatalf("expected 1 photo for media_type=photo, got %+v", onlyPhotoBody)
	}

	// Filter media_type=video should return only the MP4 (1) with video_url populated
	onlyVideoReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/photos?media_type=video", nil)
	onlyVideoReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	onlyVideoResp, err := http.DefaultClient.Do(onlyVideoReq)
	if err != nil || onlyVideoResp.StatusCode != http.StatusOK {
		t.Fatalf("filter video failed: err=%v resp=%v", err, onlyVideoResp)
	}
	var onlyVideoBody struct {
		Total  int                `json:"total"`
		Photos []mobilePhotoEntry `json:"photos"`
	}
	_ = json.NewDecoder(onlyVideoResp.Body).Decode(&onlyVideoBody)
	onlyVideoResp.Body.Close()
	if onlyVideoBody.Total != 1 || len(onlyVideoBody.Photos) != 1 || onlyVideoBody.Photos[0].VideoURL == "" {
		t.Fatalf("expected 1 video with video_url for media_type=video, got %+v", onlyVideoBody)
	}

	// Unauthenticated /video must return 401
	unauthVidResp, err := http.Get(mobileBase + onlyVideoBody.Photos[0].VideoURL)
	if err != nil {
		t.Fatalf("unauth video: %v", err)
	}
	unauthVidResp.Body.Close()
	if unauthVidResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth video, got %d", unauthVidResp.StatusCode)
	}

	// Authenticated /video must return 200 + video/mp4 + payload bytes
	vidReq, _ := http.NewRequest(http.MethodGet, mobileBase+onlyVideoBody.Photos[0].VideoURL, nil)
	vidReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	vidResp, err := http.DefaultClient.Do(vidReq)
	if err != nil {
		t.Fatalf("fetch video: %v", err)
	}
	vidBytes, _ := io.ReadAll(vidResp.Body)
	vidResp.Body.Close()
	if vidResp.StatusCode != http.StatusOK || !bytes.Equal(vidBytes, fakeMP4) {
		t.Fatalf("expected 200 matching mp4 bytes, got status=%d len=%d", vidResp.StatusCode, len(vidBytes))
	}

	// 7. Test /api/v1/mobile/events SSE auth (401 unauth, 200 stream + receives live Desktop tag mutation)
	unauthEvResp, err := http.Get(mobileBase + "/api/v1/mobile/events")
	if err != nil {
		t.Fatalf("unauth events: %v", err)
	}
	unauthEvResp.Body.Close()
	if unauthEvResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth events, got %d", unauthEvResp.StatusCode)
	}

	evCtx, evCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer evCancel()
	evReq, _ := http.NewRequestWithContext(evCtx, http.MethodGet, mobileBase+"/api/v1/mobile/events", nil)
	evReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	evResp, err := http.DefaultClient.Do(evReq)
	if err != nil || evResp.StatusCode != http.StatusOK {
		t.Fatalf("events stream failed: err=%v resp=%v", err, evResp)
	}
	defer evResp.Body.Close()

	// Trigger a Desktop tag mutation and ensure it streams to mobile SSE
	tagBody, _ := json.Marshal(map[string]any{"asset_id": p.ID, "add": []string{"收藏"}, "source": "user"})
	go func() {
		time.Sleep(80 * time.Millisecond)
		if resp, err := http.Post(desktopTS.URL+"/api/assets/tags", "application/json", bytes.NewReader(tagBody)); err == nil {
			resp.Body.Close()
		}
	}()
	buf := make([]byte, 4096)
	var collected string
	for !strings.Contains(collected, "event: asset_tagged") {
		n, rErr := evResp.Body.Read(buf)
		if n > 0 {
			collected += string(buf[:n])
		}
		if rErr != nil {
			break
		}
	}
	if !strings.Contains(collected, "event: ready") || !strings.Contains(collected, "event: asset_tagged") {
		t.Fatalf("expected ready + asset_tagged SSE events, got %q", collected)
	}
}

func TestMobileStagedInboxArchiveReleaseAndContinuity(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	eventsCh, unsub := hub.Subscribe()
	defer unsub()

	inboxDir := filepath.Join(tmp, "MobileInbox")
	archiveDir := filepath.Join(tmp, "UnifiedArchive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:     domain.SourceLocal,
		TargetLocation: archiveDir,
		VolumeName:     "FamilySSD",
		ScreenshotMode: "original",
		BurstMode:      "all",
		KeepOneSource:  true,
	})
	if err != nil {
		t.Fatalf("SaveArchiveConfig: %v", err)
	}

	srv := New(db, hub)
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(inboxDir)
	defer srv.Close()

	desktopTS := httptest.NewServer(srv.Handler())
	defer desktopTS.Close()

	// 1. Pair mobile device via QR flow -> verify v1.2 sync_config & immediate source registration.
	startResp, err := http.Post(desktopTS.URL+"/api/mobile/pairing/start", "application/json", nil)
	if err != nil || startResp.StatusCode != http.StatusOK {
		t.Fatalf("pairing/start: err=%v resp=%v", err, startResp)
	}
	var started mobile.StartPairingResult
	_ = json.NewDecoder(startResp.Body).Decode(&started)
	startResp.Body.Close()

	payload, err := mobile.ParsePairingURI(started.URI)
	if err != nil {
		t.Fatal(err)
	}
	mobileBase := fmt.Sprintf("http://%s:%d", payload.Host, payload.Port)

	mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	completeBody, _ := json.Marshal(map[string]string{
		"session_id":    payload.SessionID,
		"mobile_pubkey": base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
		"device_name":   "小红的 iPhone",
		"device_model":  "iPhone 17 Pro",
		"platform":      "ios",
		"app_version":   "0.2.0",
	})
	compResp, err := http.Post(mobileBase+"/api/v1/mobile/pairing/complete", "application/json", bytes.NewReader(completeBody))
	if err != nil || compResp.StatusCode != http.StatusOK {
		t.Fatalf("pairing/complete: err=%v resp=%v", err, compResp)
	}
	var encResp mobile.EncryptedPairingResponse
	_ = json.NewDecoder(compResp.Body).Decode(&encResp)
	compResp.Body.Close()

	grant, err := mobile.DecryptPairingGrant(mobilePriv, payload, encResp)
	if err != nil {
		t.Fatal(err)
	}
	if grant.SyncConfig == nil ||
		grant.SyncConfig.StoragePipeline != "staged_inbox_then_archive" ||
		grant.SyncConfig.InboxDeviceSubdir != "小红的 iPhone" ||
		grant.SyncConfig.AutoArchiveState != "off" {
		t.Fatalf("unexpected v1.2 grant.SyncConfig: %+v", grant.SyncConfig)
	}
	sources, err := db.ListSources()
	if err != nil || len(sources) != 1 || !strings.Contains(sources[0].ConfigJSON, grant.DeviceID) {
		t.Fatalf("expected mobile device source registered at pairing time, got %+v err=%v", sources, err)
	}

	// 2. Isolation check: inbox release endpoints MUST NOT be exposed on :47892.
	for _, p := range []string{"/api/mobile/inbox/release/preview", "/api/mobile/inbox/release/apply"} {
		r, err := http.Post(mobileBase+p, "application/json", strings.NewReader(`{"confirm":true}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on isolated LAN listener for %s, got %d", p, r.StatusCode)
		}
	}

	// Untrusted origin & remote caller rejected on desktop loopback API.
	for _, p := range []string{"/api/mobile/inbox/release/preview", "/api/mobile/inbox/release/apply"} {
		req := httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{"confirm":true}`))
		req.RemoteAddr = "192.0.2.25:45678"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for remote caller on %s, got %d", p, rec.Code)
		}
	}

	// 3. Ingest a JPEG photo and an MP4 video from mobile.
	ingestMedia := func(filename string, data []byte) (assetID, storedPath, sha string) {
		sha = sha256Hex(data)
		req, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/ingest", bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+grant.BearerToken)
		req.Header.Set("X-HomeRoll-Filename", url.PathEscape(filename))
		req.Header.Set("X-HomeRoll-SHA256", sha)
		req.Header.Set("X-HomeRoll-Capture-Time", "2026-12-20T12:00:00+08:00")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("ingest %s failed: err=%v resp=%v", filename, err, resp)
		}
		var out struct {
			AssetID    string `json:"asset_id"`
			StoredPath string `json:"stored_path"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return out.AssetID, out.StoredPath, sha
	}

	photoBytes := makeTestJPEG(t, 120)
	photoAssetID, photoInboxPath, photoSHA := ingestMedia("IMG_1001.jpg", photoBytes)
	videoBytes := []byte("00000018ftypmp4200000000mp42isom_staged_video_payload")
	videoAssetID, videoInboxPath, videoSHA := ingestMedia("VID_1002.mp4", videoBytes)

	// 4. Archive both files into unified local archive directory.
	plans, err := planner.BuildArchiveTargets(db, cfg)
	if err != nil || len(plans) != 1 {
		t.Fatalf("BuildArchiveTargets: err=%v plans=%+v", err, plans)
	}
	applyArchiveRes, err := planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
	if err != nil || applyArchiveRes.CopiedCount != 2 {
		t.Fatalf("ApplyLocalTarget: err=%v res=%+v", err, applyArchiveRes)
	}

	// Ingest a 3rd unarchived photo so we verify unarchived files are NOT released.
	unarchivedBytes := makeTestJPEG(t, 45)
	_, unarchivedInboxPath, unarchivedSHA := ingestMedia("IMG_1003_unarchived.jpg", unarchivedBytes)

	// 5. Verify GET /api/mobile/status reports v1.2 pipeline & inbox stats.
	stResp, err := http.Get(desktopTS.URL + "/api/mobile/status")
	if err != nil || stResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/mobile/status: err=%v resp=%v", err, stResp)
	}
	var stBody struct {
		StoragePipeline      string `json:"storage_pipeline"`
		ArchiveConfigured    bool   `json:"archive_configured"`
		ArchiveTargetLabel   string `json:"archive_target_label"`
		AutoArchiveEnabled   bool   `json:"auto_archive_enabled"`
		AutoArchiveState     string `json:"auto_archive_state"`
		InboxStagingCount    int    `json:"inbox_staging_count"`
		InboxStagingBytes    int64  `json:"inbox_staging_bytes"`
		InboxReleasableCount int    `json:"inbox_releasable_count"`
		InboxReleasableBytes int64  `json:"inbox_releasable_bytes"`
	}
	_ = json.NewDecoder(stResp.Body).Decode(&stBody)
	stResp.Body.Close()
	if stBody.StoragePipeline != "staged_inbox_then_archive" ||
		!stBody.ArchiveConfigured ||
		stBody.ArchiveTargetLabel != archiveDir ||
		stBody.AutoArchiveEnabled ||
		stBody.AutoArchiveState != "off" ||
		stBody.InboxStagingCount != 3 ||
		stBody.InboxReleasableCount != 2 ||
		stBody.InboxStagingBytes <= 0 ||
		stBody.InboxReleasableBytes != int64(len(photoBytes)+len(videoBytes)) {
		t.Fatalf("unexpected /api/mobile/status v1.2 fields: %+v", stBody)
	}

	// 6. Preview release (empty body allowed gracefully).
	prevResp, err := http.Post(desktopTS.URL+"/api/mobile/inbox/release/preview", "application/json", nil)
	if err != nil || prevResp.StatusCode != http.StatusOK {
		t.Fatalf("release/preview: err=%v resp=%v", err, prevResp)
	}
	var prevPlan planner.CleanupPlan
	_ = json.NewDecoder(prevResp.Body).Decode(&prevPlan)
	prevResp.Body.Close()
	if prevPlan.Scope != "mobile_inbox" || prevPlan.TrashableCount != 2 || prevPlan.SkippedOfflineCount != 1 {
		t.Fatalf("unexpected release preview plan: %+v", prevPlan)
	}

	// 7. Apply without confirm=true MUST fail with 400.
	badApplyResp, err := http.Post(desktopTS.URL+"/api/mobile/inbox/release/apply", "application/json", strings.NewReader(`{"confirm":false}`))
	if err != nil {
		t.Fatal(err)
	}
	badApplyResp.Body.Close()
	if badApplyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 without confirm=true, got %d", badApplyResp.StatusCode)
	}

	// Drain prior events before apply.
	for len(eventsCh) > 0 {
		<-eventsCh
	}

	// 8. Apply with confirm=true -> moves archived staging copies to Trash, preserves archive copies & unarchived photo.
	applyResp, err := http.Post(desktopTS.URL+"/api/mobile/inbox/release/apply", "application/json", strings.NewReader(`{"confirm":true}`))
	if err != nil || applyResp.StatusCode != http.StatusOK {
		t.Fatalf("release/apply: err=%v resp=%v", err, applyResp)
	}
	var releaseRes planner.CleanupResult
	_ = json.NewDecoder(applyResp.Body).Decode(&releaseRes)
	applyResp.Body.Close()
	if releaseRes.TrashedCount != 2 || len(releaseRes.Logs) != 2 {
		t.Fatalf("expected 2 trashed staging files, got %+v", releaseRes)
	}
	if _, err := os.Stat(photoInboxPath); !os.IsNotExist(err) {
		t.Fatalf("expected photo staging copy moved to trash")
	}
	if _, err := os.Stat(videoInboxPath); !os.IsNotExist(err) {
		t.Fatalf("expected video staging copy moved to trash")
	}
	if _, err := os.Stat(unarchivedInboxPath); err != nil {
		t.Fatalf("unarchived staging copy must remain in inbox: %v", err)
	}
	sawReleaseEvent := false
	for len(eventsCh) > 0 {
		ev := <-eventsCh
		if ev.Type == "mobile_inbox_released" {
			sawReleaseEvent = true
		}
	}
	if !sawReleaseEvent {
		t.Fatalf("expected mobile_inbox_released SSE event")
	}

	// Second apply with 0 releasable items returns 200 OK with empty result cleanly.
	noopResp, err := http.Post(desktopTS.URL+"/api/mobile/inbox/release/apply", "application/json", strings.NewReader(`{"confirm":true}`))
	if err != nil || noopResp.StatusCode != http.StatusOK {
		t.Fatalf("noop release/apply: err=%v resp=%v", err, noopResp)
	}
	var noopRes planner.CleanupResult
	_ = json.NewDecoder(noopResp.Body).Decode(&noopRes)
	noopResp.Body.Close()
	if noopRes.TrashedCount != 0 {
		t.Fatalf("expected 0 trashed on noop apply, got %+v", noopRes)
	}

	// 9. Post-release continuity:
	// 9a. /api/v1/mobile/manifest STILL includes all 3 SHA-256 digests (zero phone re-upload!).
	manReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/manifest", nil)
	manReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	manResp, err := http.DefaultClient.Do(manReq)
	if err != nil || manResp.StatusCode != http.StatusOK {
		t.Fatalf("manifest post-release: err=%v resp=%v", err, manResp)
	}
	var manifest MobileManifestResponse
	_ = json.NewDecoder(manResp.Body).Decode(&manifest)
	manResp.Body.Close()
	shaSet := make(map[string]bool, len(manifest.SHA256Hashes))
	for _, h := range manifest.SHA256Hashes {
		shaSet[h] = true
	}
	for _, want := range []string{photoSHA, videoSHA, unarchivedSHA} {
		if !shaSet[want] {
			t.Fatalf("expected released/archived hash %s still in manifest, got %v", want, manifest.SHA256Hashes)
		}
	}
	if manifest.SyncConfig == nil || manifest.SyncConfig.InboxStagingCount != 1 || manifest.SyncConfig.InboxReleasableCount != 0 ||
		manifest.SyncConfig.ArchiveCoverage == nil || manifest.SyncConfig.ArchiveCoverage.Missing.Count != 1 {
		t.Fatalf("unexpected post-release manifest sync_config: %+v", manifest.SyncConfig)
	}

	// 9b. Re-ingesting the released photo bytes returns 200 duplicate_skipped!
	reupReq, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	reupReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	reupReq.Header.Set("X-HomeRoll-Filename", "IMG_1001.jpg")
	reupReq.Header.Set("X-HomeRoll-SHA256", photoSHA)
	reupResp, err := http.DefaultClient.Do(reupReq)
	if err != nil || reupResp.StatusCode != http.StatusOK {
		t.Fatalf("re-upload after release: err=%v resp=%v", err, reupResp)
	}
	var reupBody struct {
		Status  string `json:"status"`
		AssetID string `json:"asset_id"`
	}
	_ = json.NewDecoder(reupResp.Body).Decode(&reupBody)
	reupResp.Body.Close()
	if reupBody.Status != "duplicate_skipped" || reupBody.AssetID != photoAssetID {
		t.Fatalf("expected duplicate_skipped for released archived asset, got %+v", reupBody)
	}

	// 9c. Thumb, full photo, and video endpoints STILL serve transparently from unified archive!
	for _, rel := range []string{
		"/api/v1/mobile/thumb/" + url.PathEscape(photoAssetID),
		"/api/v1/mobile/photo/" + url.PathEscape(photoAssetID),
		"/api/v1/mobile/video/" + url.PathEscape(videoAssetID),
	} {
		mReq, _ := http.NewRequest(http.MethodGet, mobileBase+rel, nil)
		mReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
		mResp, err := http.DefaultClient.Do(mReq)
		if err != nil {
			t.Fatalf("fetch %s post-release: %v", rel, err)
		}
		data, _ := io.ReadAll(mResp.Body)
		mResp.Body.Close()
		if mResp.StatusCode != http.StatusOK || len(data) == 0 {
			t.Fatalf("expected 200 non-empty post-release for %s, got status=%d len=%d", rel, mResp.StatusCode, len(data))
		}
		if strings.Contains(rel, "/video/") && !bytes.Equal(data, videoBytes) {
			t.Fatalf("video bytes mismatch post-release: got %d bytes", len(data))
		}
	}

	// 10. Undo restores released staging file back to original inbox path.
	restore, err := planner.PreviewRestore(t.Context(), db, releaseRes.Logs[0].ID)
	if err != nil || restore.Blocked != "" {
		t.Fatal(restore.Blocked, err)
	}
	if _, err := planner.ApplyRestore(t.Context(), db, restore, true); err != nil {
		t.Fatalf("RestoreTrashedItem: %v", err)
	}
	if _, err := os.Stat(releaseRes.Logs[0].OriginalURI); err != nil {
		t.Fatalf("expected restored staging file at %s: %v", releaseRes.Logs[0].OriginalURI, err)
	}
}

func TestMobileIngestWakesIdleAutoArchive(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	inboxDir := filepath.Join(tmp, "MobileInbox")
	archiveDir := filepath.Join(tmp, "UnifiedArchive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatal(err)
	}

	srv := New(db, hruntime.NewHub())
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(inboxDir)
	defer srv.Close()

	// Configure very long idle interval (1 hour) so only wakeAutoArchive() can trigger prompt archiving!
	srv.autoArchive.first = time.Millisecond
	srv.autoArchive.wait = 10 * time.Millisecond
	srv.autoArchive.idle = time.Hour
	srv.autoArchive.retry = 50 * time.Millisecond
	srv.autoArchive.space = func(string) (bool, int64, int64) {
		return true, 100_000_000_000, 100_000_000_000
	}

	host, port, err := srv.EnsureMobileListener()
	if err != nil {
		t.Fatal(err)
	}
	mobileBase := fmt.Sprintf("http://%s:%d", host, port)

	callDesktop := func(method, path string, body any, want int, out any) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, reader)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "tauri://localhost")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. Pair device via LAN discovery approval -> registers device source BEFORE auto-archive is enabled.
	mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	discReqBody, _ := json.Marshal(mobile.DiscoveryPairingRequest{
		MobilePubKey: base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
		DeviceName:   "WakePhone",
		DeviceModel:  "iPhone 17",
		Platform:     "ios",
		AppVersion:   "0.2.0",
	})
	discResp, err := http.Post(mobileBase+"/api/v1/mobile/discovery/request", "application/json", bytes.NewReader(discReqBody))
	if err != nil || discResp.StatusCode != http.StatusCreated {
		t.Fatalf("discovery/request: err=%v resp=%v", err, discResp)
	}
	var discRes mobile.DiscoveryRequestResult
	_ = json.NewDecoder(discResp.Body).Decode(&discRes)
	discResp.Body.Close()

	callDesktop(http.MethodPost, "/api/mobile/discovery/approve", map[string]string{"request_id": discRes.RequestID}, http.StatusOK, nil)

	pollResp, err := http.Get(mobileBase + "/api/v1/mobile/discovery/status?request_id=" + url.QueryEscape(discRes.RequestID))
	if err != nil {
		t.Fatal(err)
	}
	var pollRes mobile.DiscoveryStatusResponse
	_ = json.NewDecoder(pollResp.Body).Decode(&pollRes)
	pollResp.Body.Close()
	grant, err := mobile.DecryptDiscoveryGrant(mobilePriv, discRes, pollRes)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Save local archive config, preview, and enable auto-archive.
	var cfg domain.ArchiveConfig
	callDesktop(http.MethodPost, "/api/archive/config", map[string]any{
		"target_kind":     "local",
		"target_location": archiveDir,
		"burst_mode":      "all",
		"screenshot_mode": "original",
	}, http.StatusOK, &cfg)

	var preview archivePreview
	callDesktop(http.MethodPost, "/api/archive/preview", map[string]any{"config": cfg}, http.StatusOK, &preview)
	callDesktop(http.MethodPost, "/api/archive/auto", map[string]any{
		"preview_id": preview.AutoID,
		"enabled":    true,
		"confirm":    true,
	}, http.StatusOK, nil)

	// Wait until auto-archive settles into idle (now sleeping on the 1-hour timer).
	deadline := time.Now().Add(3 * time.Second)
	for {
		st := srv.autoArchiveStatus()
		if st.Enabled && st.State == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto-archive never entered idle: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Subscribe before ingest so we can read the paired manifest as soon as the
	// archive finishes, without waiting for a subsequent scan or config change.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	streamReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, mobileBase+"/api/v1/mobile/events", nil)
	streamReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	stream, err := http.DefaultClient.Do(streamReq)
	if err != nil || stream.StatusCode != http.StatusOK {
		t.Fatalf("open paired events: err=%v resp=%v", err, stream)
	}
	defer stream.Body.Close()
	frames, _ := startTestSSEReader(stream.Body)
	if f := <-frames; f.Event != "ready" {
		t.Fatalf("expected ready, got %q", f.Event)
	}
	waitPrivateEvent := func(expected string) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case f, ok := <-frames:
				if ok && (f.Event == "mobile_ingested" || f.Event == "scan_completed") {
					continue
				}
				if !ok || f.Event != expected || f.Data != "{}" {
					t.Fatalf("expected empty %q notification, got event %q (%d data bytes)", expected, f.Event, len(f.Data))
				}
				return
			case <-timeout:
				t.Fatalf("missing %q notification", expected)
			}
		}
	}

	// 3. Ingest a mobile photo -> must wake auto-archive immediately instead of waiting 1 hour!
	photoBytes := makeTestJPEG(t, 210)
	photoSHA := sha256Hex(photoBytes)
	ingReq, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	ingReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	ingReq.Header.Set("X-HomeRoll-Filename", "IMG_WAKE.jpg")
	ingReq.Header.Set("X-HomeRoll-SHA256", photoSHA)
	ingResp, err := http.DefaultClient.Do(ingReq)
	if err != nil || ingResp.StatusCode != http.StatusCreated {
		t.Fatalf("ingest wake photo: err=%v resp=%v", err, ingResp)
	}
	ingResp.Body.Close()

	// Ingest invalidates the gallery. A successful archive refreshes both views.
	waitPrivateEvent(familyLibraryChanged)
	waitPrivateEvent("archive_coverage_changed")
	waitPrivateEvent(familyLibraryChanged)
	// The invalidation must follow the database commit.
	coverage, err := db.DeviceArchiveCoverage(cfg, grant.DeviceID, inboxDir)
	if err != nil || coverage.LocalOnly.Count != 1 || coverage.LocalOnly.Bytes != int64(len(photoBytes)) {
		t.Fatalf("stale coverage at notification: %v, err=%v", coverage, err)
	}

	// Verify auto-archive wakes and archives the photo within 3 seconds (much less than 1 hour idle).
	deadline = time.Now().Add(3 * time.Second)
	for {
		curCfg, err := db.GetArchiveConfig()
		st := srv.autoArchiveStatus()
		if err == nil && curCfg.LocalArchivedCount == 1 && st.State == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto-archive did not wake promptly on mobile ingest: count=%d status=%+v", curCfg.LocalArchivedCount, st)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Verify manifest now reports auto_archive_enabled=true, state=idle, 1 staged, 1 releasable.
	manReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/manifest", nil)
	manReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	manResp, err := http.DefaultClient.Do(manReq)
	if err != nil || manResp.StatusCode != http.StatusOK {
		t.Fatalf("manifest after auto-archive: err=%v resp=%v", err, manResp)
	}
	var manifest MobileManifestResponse
	_ = json.NewDecoder(manResp.Body).Decode(&manifest)
	manResp.Body.Close()
	if manifest.SyncConfig == nil ||
		!manifest.SyncConfig.AutoArchiveEnabled ||
		manifest.SyncConfig.AutoArchiveState != "idle" ||
		manifest.SyncConfig.InboxStagingCount != 1 ||
		manifest.SyncConfig.InboxReleasableCount != 1 ||
		manifest.SyncConfig.ArchiveCoverage == nil || manifest.SyncConfig.ArchiveCoverage.LocalOnly.Count != 1 {
		t.Fatalf("unexpected sync_config after auto-archive wake: %+v", manifest.SyncConfig)
	}

	// Use an ordered marker to detect spurious events without a sleep.
	unrelated, _, _ := srv.hub.StartJob("scan_local", "private", inboxDir)
	srv.hub.FinishJob(unrelated.ID, hruntime.JobCompleted, "", nil)
	job, _, _ := srv.hub.StartJob("archive_align", "private", archiveDir)
	srv.hub.UpdateJob(job.ID, func(j *hruntime.ScanJob) { j.CurrentFile = "private.jpg" })
	srv.hub.Broadcast(hruntime.Event{Type: "archive_config_updated"})
	if f := <-frames; f.Event != "archive_config_updated" {
		t.Fatalf("non-archive completion or progress escaped to mobile: %q", f.Event)
	}
	srv.hub.FinishJob(job.ID, hruntime.JobFailed, "private error "+archiveDir, func(j *hruntime.ScanJob) {
		j.CopiedCount = 1
		j.ArchiveRepairSourceID = "private-source"
	})
	waitPrivateEvent("archive_coverage_changed")
	job, _, _ = srv.hub.StartJob("archive_align", "private", archiveDir)
	srv.hub.FinishJob(job.ID, hruntime.JobCancelled, "private error "+archiveDir, nil)
	waitPrivateEvent("archive_coverage_changed")
}

type testSSEFrame struct {
	Event string
	Data  string
}

func startTestSSEReader(r io.Reader) (<-chan testSSEFrame, <-chan error) {
	frames := make(chan testSSEFrame, 16)
	doneErr := make(chan error, 1)
	go func() {
		defer close(frames)
		scanner := bufio.NewScanner(r)
		var cur testSSEFrame
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if cur.Event != "" || cur.Data != "" {
					frames <- cur
					cur = testSSEFrame{}
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if v, ok := strings.CutPrefix(line, "event:"); ok {
				cur.Event = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "data:"); ok {
				dataLine := strings.TrimSpace(v)
				if cur.Data == "" {
					cur.Data = dataLine
				} else {
					cur.Data += "\n" + dataLine
				}
			}
		}
		if cur.Event != "" || cur.Data != "" {
			frames <- cur
		}
		doneErr <- scanner.Err()
	}()
	return frames, doneErr
}

func TestMobileEventsRevokeNotifiesAndClosesTargetDeviceOnly(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	srv := New(db, hub)
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(t.TempDir())
	defer srv.Close()

	desktopTS := httptest.NewServer(srv.Handler())
	defer desktopTS.Close()

	pairDevice := func(deviceName string) (mobile.PairingGrant, string) {
		t.Helper()
		startResp, err := http.Post(desktopTS.URL+"/api/mobile/pairing/start", "application/json", nil)
		if err != nil || startResp.StatusCode != http.StatusOK {
			t.Fatalf("pairing/start for %s: err=%v resp=%v", deviceName, err, startResp)
		}
		var started mobile.StartPairingResult
		if err := json.NewDecoder(startResp.Body).Decode(&started); err != nil {
			startResp.Body.Close()
			t.Fatalf("decode pairing/start: %v", err)
		}
		startResp.Body.Close()

		payload, err := mobile.ParsePairingURI(started.URI)
		if err != nil {
			t.Fatalf("ParsePairingURI: %v", err)
		}
		mobileBase := fmt.Sprintf("http://%s:%d", payload.Host, payload.Port)

		mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate x25519: %v", err)
		}
		completeBody, _ := json.Marshal(map[string]string{
			"session_id":    payload.SessionID,
			"mobile_pubkey": base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
			"device_name":   deviceName,
			"platform":      "ios",
			"app_version":   "0.2.0",
		})
		compResp, err := http.Post(mobileBase+"/api/v1/mobile/pairing/complete", "application/json", bytes.NewReader(completeBody))
		if err != nil || compResp.StatusCode != http.StatusOK {
			t.Fatalf("pairing/complete for %s: err=%v resp=%v", deviceName, err, compResp)
		}
		var encResp mobile.EncryptedPairingResponse
		if err := json.NewDecoder(compResp.Body).Decode(&encResp); err != nil {
			compResp.Body.Close()
			t.Fatalf("decode pairing/complete: %v", err)
		}
		compResp.Body.Close()

		grant, err := mobile.DecryptPairingGrant(mobilePriv, payload, encResp)
		if err != nil {
			t.Fatalf("DecryptPairingGrant for %s: %v", deviceName, err)
		}
		return grant, mobileBase
	}

	grantA, mobileBase := pairDevice("iPhone")
	grantB, _ := pairDevice("iPhone")
	for _, pair := range []struct {
		grant  mobile.PairingGrant
		folder string
	}{{grantA, "iPhone"}, {grantB, "iPhone (2)"}} {
		location, err := db.MobileDeviceSourceLocation(pair.grant.DeviceID)
		if err != nil || filepath.Base(location) != pair.folder || pair.grant.SyncConfig == nil || pair.grant.SyncConfig.InboxDeviceSubdir != pair.folder {
			t.Fatalf("same-name pairing lost its own inbox %q: location=%q err=%v", pair.folder, location, err)
		}
	}

	// Open SSE streams for both Device A and Device B.
	ctxA, cancelA := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelA()
	reqA, _ := http.NewRequestWithContext(ctxA, http.MethodGet, mobileBase+"/api/v1/mobile/events", nil)
	reqA.Header.Set("Authorization", "Bearer "+grantA.BearerToken)
	respA, err := http.DefaultClient.Do(reqA)
	if err != nil || respA.StatusCode != http.StatusOK {
		t.Fatalf("open SSE for Device A: err=%v resp=%v", err, respA)
	}
	defer respA.Body.Close()
	framesA, doneA := startTestSSEReader(respA.Body)

	ctxB, cancelB := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelB()
	reqB, _ := http.NewRequestWithContext(ctxB, http.MethodGet, mobileBase+"/api/v1/mobile/events", nil)
	reqB.Header.Set("Authorization", "Bearer "+grantB.BearerToken)
	respB, err := http.DefaultClient.Do(reqB)
	if err != nil || respB.StatusCode != http.StatusOK {
		t.Fatalf("open SSE for Device B: err=%v resp=%v", err, respB)
	}
	defer respB.Body.Close()
	framesB, doneB := startTestSSEReader(respB.Body)

	waitReady := func(label string, ch <-chan testSSEFrame) {
		t.Helper()
		select {
		case frame, ok := <-ch:
			if !ok || frame.Event != "ready" {
				t.Fatalf("%s expected ready SSE frame, got ok=%v frame=%+v", label, ok, frame)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s timed out waiting for event: ready", label)
		}
	}
	waitReady("Device A", framesA)
	waitReady("Device B", framesB)

	// Device-specific releases invalidate only that device. A subsequent
	// restore is an ordered barrier and must never forward desktop paths.
	hub.RecordLedgerMutation("mobile_inbox_released", "ui", map[string]any{"device_id": grantA.DeviceID, "logs": "private"})
	hub.RecordLedgerMutation("cleanup_restored", "ui", map[string]any{"original_uri": "/private/photos", "log_id": "private"})
	hub.RecordLedgerMutation("mobile_inbox_released", "ui", map[string]any{"logs": "private"})
	checkSignal := func(ch <-chan testSSEFrame, want string) {
		t.Helper()
		select {
		case frame := <-ch:
			if frame.Event != want || frame.Data != "{}" {
				t.Fatalf("expected %s without payload, got %+v", want, frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("missing %s", want)
		}
	}
	checkSignal(framesA, "archive_coverage_changed")
	for _, frames := range []<-chan testSSEFrame{framesA, framesB} {
		checkSignal(frames, "cleanup_restored")
		checkSignal(frames, "archive_coverage_changed")
	}

	// Revoke Device A via desktop loopback endpoint.
	revokeBody, _ := json.Marshal(map[string]string{"device_id": grantA.DeviceID})
	revokeResp, err := http.Post(desktopTS.URL+"/api/mobile/devices/revoke", "application/json", bytes.NewReader(revokeBody))
	if err != nil || revokeResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/mobile/devices/revoke: err=%v resp=%v", err, revokeResp)
	}
	revokeResp.Body.Close()

	// Device A must promptly receive event: mobile_device_revoked with its device_id and then reach EOF.
	select {
	case frame, ok := <-framesA:
		if !ok {
			t.Fatalf("Device A SSE stream closed before emitting mobile_device_revoked")
		}
		if frame.Event != "mobile_device_revoked" {
			t.Fatalf("Device A expected mobile_device_revoked, got %+v", frame)
		}
		var ev hruntime.Event
		if err := json.Unmarshal([]byte(frame.Data), &ev); err != nil {
			t.Fatalf("unmarshal Device A revoke payload %q: %v", frame.Data, err)
		}
		if gotID, _ := ev.Payload["device_id"].(string); gotID != grantA.DeviceID {
			t.Fatalf("Device A revoke payload device_id=%q want %q", gotID, grantA.DeviceID)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Device A timed out waiting for mobile_device_revoked")
	}

	// Verify Device A's SSE stream closes cleanly (EOF) without waiting for client context cancellation.
	select {
	case extra, ok := <-framesA:
		if ok {
			t.Fatalf("Device A expected stream EOF after revocation, got extra frame: %+v", extra)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Device A SSE stream did not close after mobile_device_revoked")
	}
	if err := <-doneA; err != nil {
		t.Fatalf("Device A SSE stream ended with error instead of clean EOF: %v", err)
	}

	// Subsequent SSE connect for Device A must return 401 Unauthorized.
	retryReqA, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/events", nil)
	retryReqA.Header.Set("Authorization", "Bearer "+grantA.BearerToken)
	retryRespA, err := http.DefaultClient.Do(retryReqA)
	if err != nil {
		t.Fatalf("Device A retry SSE: %v", err)
	}
	retryRespA.Body.Close()
	if retryRespA.StatusCode != http.StatusUnauthorized {
		t.Fatalf("Device A expected 401 on subsequent /api/v1/mobile/events, got %d", retryRespA.StatusCode)
	}

	// Broadcast a normal ledger event; Device B must NOT receive mobile_device_revoked and MUST receive asset_tagged.
	hub.RecordLedgerMutation("asset_tagged", "ui", map[string]any{
		"asset_id": "asset-after-revoke",
		"tags":     []string{"收藏"},
	})
	deadline := time.After(3 * time.Second)
	sawTaggedOnB := false
	for !sawTaggedOnB {
		select {
		case frame, ok := <-framesB:
			if !ok {
				t.Fatalf("Device B SSE stream unexpectedly closed")
			}
			if frame.Event == "mobile_device_revoked" {
				t.Fatalf("Device B must NOT receive Device A's mobile_device_revoked event: %+v", frame)
			}
			if frame.Event == "asset_tagged" {
				sawTaggedOnB = true
			}
		case <-deadline:
			t.Fatalf("Device B timed out waiting for normal asset_tagged event")
		}
	}

	// Device B remains authenticated on /api/v1/mobile/ping.
	pingReqB, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/ping", nil)
	pingReqB.Header.Set("Authorization", "Bearer "+grantB.BearerToken)
	pingRespB, err := http.DefaultClient.Do(pingReqB)
	if err != nil || pingRespB.StatusCode != http.StatusOK {
		t.Fatalf("Device B ping: err=%v resp=%v", err, pingRespB)
	}
	var pingBody struct {
		Authenticated bool   `json:"authenticated"`
		DeviceName    string `json:"device_name"`
	}
	_ = json.NewDecoder(pingRespB.Body).Decode(&pingBody)
	pingRespB.Body.Close()
	if !pingBody.Authenticated || pingBody.DeviceName != "iPhone" {
		t.Fatalf("Device B expected authenticated ping, got %+v", pingBody)
	}

	// Shut down Device B's SSE stream cleanly before server teardown.
	cancelB()
	respB.Body.Close()
	for range framesB {
	}
	<-doneB
}

func TestMobileDeviceRemoveHistoryAndIsolation(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	eventsCh, unsub := hub.Subscribe()
	defer unsub()

	inboxDir := t.TempDir()
	srv := New(db, hub)
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(inboxDir)
	defer srv.Close()

	desktopTS := httptest.NewServer(srv.Handler())
	defer desktopTS.Close()

	pairDevice := func(name string) mobile.PairingGrant {
		t.Helper()
		resp, err := http.Post(desktopTS.URL+"/api/mobile/pairing/start", "application/json", nil)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("pairing/start: err=%v resp=%v", err, resp)
		}
		var started mobile.StartPairingResult
		_ = json.NewDecoder(resp.Body).Decode(&started)
		resp.Body.Close()

		payload, err := mobile.ParsePairingURI(started.URI)
		if err != nil {
			t.Fatalf("ParsePairingURI: %v", err)
		}
		mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("gen key: %v", err)
		}
		completeBody, _ := json.Marshal(map[string]string{
			"session_id":    payload.SessionID,
			"mobile_pubkey": base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
			"device_name":   name,
			"device_model":  "iPhone 17",
			"platform":      "ios",
			"app_version":   "0.2.0",
		})
		mobileBase := fmt.Sprintf("http://%s:%d", payload.Host, payload.Port)
		cResp, err := http.Post(mobileBase+"/api/v1/mobile/pairing/complete", "application/json", bytes.NewReader(completeBody))
		if err != nil || cResp.StatusCode != http.StatusOK {
			t.Fatalf("pairing/complete: err=%v resp=%v", err, cResp)
		}
		var encResp mobile.EncryptedPairingResponse
		_ = json.NewDecoder(cResp.Body).Decode(&encResp)
		cResp.Body.Close()

		grant, err := mobile.DecryptPairingGrant(mobilePriv, payload, encResp)
		if err != nil {
			t.Fatalf("DecryptPairingGrant: %v", err)
		}
		return grant
	}

	grant1 := pairDevice("Device One")
	grant2 := pairDevice("Device Two")
	grant3 := pairDevice("Device Three")
	mobileBase := fmt.Sprintf("http://%s:%d", grant1.Host, grant1.Port)

	// Ingest a photo from Device One so we can verify assets/replicas/sources stay intact after history removal.
	photoBytes := makeTestJPEG(t, 155)
	photoSHA := sha256Hex(photoBytes)
	ingReq, _ := http.NewRequest(http.MethodPost, mobileBase+"/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	ingReq.Header.Set("Authorization", "Bearer "+grant1.BearerToken)
	ingReq.Header.Set("X-HomeRoll-Filename", "IMG_HISTORY.jpg")
	ingReq.Header.Set("X-HomeRoll-SHA256", photoSHA)
	ingResp, err := http.DefaultClient.Do(ingReq)
	if err != nil || ingResp.StatusCode != http.StatusCreated {
		t.Fatalf("ingest failed: err=%v resp=%v", err, ingResp)
	}
	var ingOut struct {
		AssetID    string `json:"asset_id"`
		StoredPath string `json:"stored_path"`
	}
	_ = json.NewDecoder(ingResp.Body).Decode(&ingOut)
	ingResp.Body.Close()
	if ingOut.AssetID == "" {
		t.Fatalf("expected non-empty asset_id from ingest")
	}

	// Drain prior events before testing remove events.
	for len(eventsCh) > 0 {
		<-eventsCh
	}

	// a) Removing an active device returns HTTP 409 and keeps the device intact.
	removeActiveBody, _ := json.Marshal(map[string]string{"device_id": grant1.DeviceID})
	resp, err := http.Post(desktopTS.URL+"/api/mobile/devices/remove", "application/json", bytes.NewReader(removeActiveBody))
	if err != nil {
		t.Fatalf("POST remove active: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 removing active device, got %d", resp.StatusCode)
	}
	if _, err := db.GetMobileDeviceByID(grant1.DeviceID); err != nil {
		t.Fatalf("active device should still exist after 409: %v", err)
	}

	// b) Removing a non-existent device returns HTTP 404.
	removeMissingBody, _ := json.Marshal(map[string]string{"device_id": "mob_does_not_exist"})
	resp, err = http.Post(desktopTS.URL+"/api/mobile/devices/remove", "application/json", bytes.NewReader(removeMissingBody))
	if err != nil {
		t.Fatalf("POST remove nonexistent: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 removing nonexistent device, got %d", resp.StatusCode)
	}

	// Remote non-loopback caller must be rejected with HTTP 403.
	remoteReq := httptest.NewRequest(http.MethodPost, "/api/mobile/devices/remove", bytes.NewReader(removeMissingBody))
	remoteReq.RemoteAddr = "192.0.2.55:44321"
	remoteRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback caller, got %d", remoteRec.Code)
	}

	// c) Revoke Device One, then remove its history record -> 200, removed from /api/mobile/status,
	// emits mobile_device_removed event, and preserves the ingested asset & file in the ledger.
	revoke1Body, _ := json.Marshal(map[string]string{"device_id": grant1.DeviceID})
	resp, err = http.Post(desktopTS.URL+"/api/mobile/devices/revoke", "application/json", bytes.NewReader(revoke1Body))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke device 1 failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	resp, err = http.Post(desktopTS.URL+"/api/mobile/devices/remove", "application/json", bytes.NewReader(removeActiveBody))
	if err != nil {
		t.Fatalf("remove revoked device 1: %v", err)
	}
	var removeOneOut struct {
		OK       bool   `json:"ok"`
		DeviceID string `json:"device_id"`
		Removed  int64  `json:"removed"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&removeOneOut)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !removeOneOut.OK || removeOneOut.DeviceID != grant1.DeviceID || removeOneOut.Removed != 1 {
		t.Fatalf("unexpected remove response: status=%d body=%+v", resp.StatusCode, removeOneOut)
	}

	// Check mobile_device_removed event was emitted.
	sawRemovedOne := false
	for len(eventsCh) > 0 {
		ev := <-eventsCh
		if ev.Type == "mobile_device_removed" && ev.Payload["device_id"] == grant1.DeviceID {
			sawRemovedOne = true
		}
	}
	if !sawRemovedOne {
		t.Fatalf("expected mobile_device_removed event with device_id=%s", grant1.DeviceID)
	}

	// Verify Device One is gone from GET /api/mobile/status.
	statusResp, err := http.Get(desktopTS.URL + "/api/mobile/status")
	if err != nil {
		t.Fatalf("GET /api/mobile/status: %v", err)
	}
	var statusAfterOne struct {
		Devices []ledger.MobileDevice `json:"devices"`
	}
	_ = json.NewDecoder(statusResp.Body).Decode(&statusAfterOne)
	statusResp.Body.Close()
	for _, d := range statusAfterOne.Devices {
		if d.ID == grant1.DeviceID {
			t.Fatalf("expected removed device %s to be absent from /api/mobile/status", grant1.DeviceID)
		}
	}
	if len(statusAfterOne.Devices) != 2 {
		t.Fatalf("expected 2 remaining devices, got %d", len(statusAfterOne.Devices))
	}

	// Verify ingested asset, replica, source, and file on disk are all preserved.
	foundAssetID, found, err := db.FindAssetBySHA256(photoSHA)
	if err != nil || !found || foundAssetID != ingOut.AssetID {
		t.Fatalf("expected ingested asset preserved after device history removal: id=%q found=%v err=%v", foundAssetID, found, err)
	}
	if rep, err := db.ResolveLocalReplicaForAsset(ingOut.AssetID); err != nil || rep.URI != ingOut.StoredPath {
		t.Fatalf("expected local replica preserved: rep=%+v err=%v", rep, err)
	}
	if _, err := os.Stat(ingOut.StoredPath); err != nil {
		t.Fatalf("expected ingested file preserved on disk: %v", err)
	}

	// d) Revoke Device Two (keep Device Three active) + create a second revoked record,
	// then call clear_revoked=true -> deletes all revoked rows while keeping active Device Three intact.
	revokedExtra, err := db.CreateMobileDevice("Extra Old Phone", "iPhone 13", "iPhone14,5", "iOS 17.0", "ios", "0.1.0", "token-extra-old")
	if err != nil {
		t.Fatalf("CreateMobileDevice extra: %v", err)
	}
	if err := db.RevokeMobileDevice(revokedExtra.ID); err != nil {
		t.Fatalf("RevokeMobileDevice extra: %v", err)
	}
	revoke2Body, _ := json.Marshal(map[string]string{"device_id": grant2.DeviceID})
	resp, err = http.Post(desktopTS.URL+"/api/mobile/devices/revoke", "application/json", bytes.NewReader(revoke2Body))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke device 2 failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	for len(eventsCh) > 0 {
		<-eventsCh
	}

	clearBody, _ := json.Marshal(map[string]bool{"clear_revoked": true})
	resp, err = http.Post(desktopTS.URL+"/api/mobile/devices/remove", "application/json", bytes.NewReader(clearBody))
	if err != nil {
		t.Fatalf("POST clear_revoked: %v", err)
	}
	var clearOut struct {
		OK      bool  `json:"ok"`
		Removed int64 `json:"removed"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&clearOut)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !clearOut.OK || clearOut.Removed != 2 {
		t.Fatalf("unexpected clear_revoked response: status=%d body=%+v", resp.StatusCode, clearOut)
	}

	sawClearedEvent := false
	for len(eventsCh) > 0 {
		ev := <-eventsCh
		if ev.Type == "mobile_device_removed" && ev.Payload["cleared_all"] == true && ev.Payload["removed"] == int64(2) {
			sawClearedEvent = true
		}
	}
	if !sawClearedEvent {
		t.Fatalf("expected mobile_device_removed event with cleared_all=true and removed=2")
	}

	statusResp, err = http.Get(desktopTS.URL + "/api/mobile/status")
	if err != nil {
		t.Fatalf("GET /api/mobile/status after clear: %v", err)
	}
	var statusAfterClear struct {
		Devices []ledger.MobileDevice `json:"devices"`
	}
	_ = json.NewDecoder(statusResp.Body).Decode(&statusAfterClear)
	statusResp.Body.Close()
	if len(statusAfterClear.Devices) != 1 || statusAfterClear.Devices[0].ID != grant3.DeviceID || statusAfterClear.Devices[0].Revoked {
		t.Fatalf("expected only active Device Three remaining, got %+v", statusAfterClear.Devices)
	}

	// e) LAN listener (MobileHandler) does NOT expose /api/mobile/devices/remove (returns 404).
	lanResp, err := http.Post(mobileBase+"/api/mobile/devices/remove", "application/json", bytes.NewReader(clearBody))
	if err != nil {
		t.Fatalf("POST LAN /api/mobile/devices/remove: %v", err)
	}
	lanResp.Body.Close()
	if lanResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on isolated LAN mobile listener for /api/mobile/devices/remove, got %d", lanResp.StatusCode)
	}
}

func TestMobileAutoConfigSyncOnConnectAndSSE(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	inboxDir := t.TempDir()
	archiveDir := t.TempDir()
	srv := New(db, hub)
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(inboxDir)
	defer srv.Close()

	desktopTS := httptest.NewServer(srv.Handler())
	defer desktopTS.Close()

	// 1. Pair a mobile device over LAN.
	startResp, err := http.Post(desktopTS.URL+"/api/mobile/pairing/start", "application/json", nil)
	if err != nil || startResp.StatusCode != http.StatusOK {
		t.Fatalf("pairing/start: err=%v resp=%v", err, startResp)
	}
	var started mobile.StartPairingResult
	_ = json.NewDecoder(startResp.Body).Decode(&started)
	startResp.Body.Close()

	payload, err := mobile.ParsePairingURI(started.URI)
	if err != nil {
		t.Fatalf("ParsePairingURI: %v", err)
	}
	mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	completeBody, _ := json.Marshal(map[string]string{
		"session_id":    payload.SessionID,
		"mobile_pubkey": base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes()),
		"device_name":   "Config Sync iPhone",
		"device_model":  "iPhone 17",
		"platform":      "ios",
		"app_version":   "0.1.0",
	})
	mobileBase := fmt.Sprintf("http://%s:%d", payload.Host, payload.Port)
	cResp, err := http.Post(mobileBase+"/api/v1/mobile/pairing/complete", "application/json", bytes.NewReader(completeBody))
	if err != nil || cResp.StatusCode != http.StatusOK {
		t.Fatalf("pairing/complete: err=%v resp=%v", err, cResp)
	}
	var encResp mobile.EncryptedPairingResponse
	_ = json.NewDecoder(cResp.Body).Decode(&encResp)
	cResp.Body.Close()

	grant, err := mobile.DecryptPairingGrant(mobilePriv, payload, encResp)
	if err != nil {
		t.Fatalf("DecryptPairingGrant: %v", err)
	}

	// 2. Open mobile LAN SSE stream and wait for ready.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, mobileBase+"/api/v1/mobile/events", nil)
	sseReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("open mobile SSE: err=%v resp=%v", err, sseResp)
	}
	defer sseResp.Body.Close()

	type sseFrame struct {
		Event string
		Data  string
	}
	frames := make(chan sseFrame, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(frames)
		scanner := bufio.NewScanner(sseResp.Body)
		var evName, evData string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event:") {
				evName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				evData = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			} else if line == "" && evName != "" {
				frames <- sseFrame{Event: evName, Data: evData}
				evName, evData = "", ""
			}
		}
	}()

	select {
	case f := <-frames:
		if f.Event != "ready" {
			t.Fatalf("expected ready SSE frame, got %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SSE ready frame")
	}

	// 3. Update Desktop archive/screenshot/burst configuration via Desktop loopback endpoint.
	cfgBody, _ := json.Marshal(map[string]any{
		"target_kind":     "local",
		"target_location": archiveDir,
		"volume_name":     "FamilyArchive",
		"screenshot_mode": "skip",
		"burst_mode":      "all",
		"keep_one_source": true,
	})
	cfgResp, err := http.Post(desktopTS.URL+"/api/archive/config", "application/json", bytes.NewReader(cfgBody))
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/archive/config: err=%v resp=%v", err, cfgResp)
	}
	cfgResp.Body.Close()

	// 4. Mobile SSE stream MUST receive archive_config_updated promptly without leaking secrets.
	select {
	case f := <-frames:
		if f.Event != "archive_config_updated" {
			t.Fatalf("expected archive_config_updated SSE event, got %+v", f)
		}
		if strings.Contains(f.Data, "secret_access_key") {
			t.Fatalf("SSE event must never contain cloud secret: %s", f.Data)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for archive_config_updated SSE event")
	}

	// 5. Mobile pulls GET /api/v1/mobile/manifest (same call triggered on Bonjour discovery & SSE) and sees latest config.
	manReq, _ := http.NewRequest(http.MethodGet, mobileBase+"/api/v1/mobile/manifest", nil)
	manReq.Header.Set("Authorization", "Bearer "+grant.BearerToken)
	manResp, err := http.DefaultClient.Do(manReq)
	if err != nil || manResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/mobile/manifest: err=%v resp=%v", err, manResp)
	}
	var manifest MobileManifestResponse
	if err := json.NewDecoder(manResp.Body).Decode(&manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	manResp.Body.Close()
	if manifest.SyncConfig == nil {
		t.Fatalf("expected non-nil sync_config in manifest")
	}
	if manifest.SyncConfig.ScreenshotMode != "skip" || manifest.SyncConfig.BurstMode != "all" || !manifest.SyncConfig.ArchiveConfigured {
		t.Fatalf("expected updated sync_config (screenshot=skip, burst=all, configured=true), got %+v", manifest.SyncConfig)
	}

	cancel()
	sseResp.Body.Close()
	for range frames {
	}
	<-done
}

func TestMobilePreviewLocalFallbacks(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	const token = "test-preview"
	if _, err := db.CreateMobileDevice("Phone", "iPhone", "", "", "ios", "1", token); err != nil {
		t.Fatal(err)
	}
	h := srv.MobileHandler()
	dir := t.TempDir()
	t.Cleanup(media.SetCloudThumbCacheDirForTest(t.TempDir()))
	local, err := db.UpsertSource("Local", domain.SourceLocal, dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	cloud, err := db.UpsertSource("Cloud", domain.SourceS3OSS, "s3://test/", 50)
	if err != nil {
		t.Fatal(err)
	}
	data := makeTestJPEG(t, 110)
	path := filepath.Join(dir, "pair.jpg")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	add := func(source, uri, sha, pair string, quality int) string {
		t.Helper()
		id, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: source, URI: uri, OriginalName: filepath.Base(uri), SizeBytes: int64(len(data)), SHA256: sha, MediaType: domain.MediaPhoto, PairGroup: pair, QualityScore: quality})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	check := func(id, auth string, status int) {
		t.Helper()
		for _, route := range []string{"thumb", "photo"} {
			req := httptest.NewRequest("GET", "/api/v1/mobile/"+route+"/"+id, nil)
			req.Header.Set("Authorization", "Bearer "+auth)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != status {
				t.Fatalf("%s %s got %d want %d", route, id, w.Code, status)
			}
			if status == 200 {
				if _, err := jpeg.Decode(w.Body); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	sha := sha256Hex(makeTestJPEG(t, 55))
	id := add(cloud.ID, "s3://test/cloud.jpg", sha, "", 50)
	check(id, token, 404)
	if _, err := media.SaveCachedCloudPreview(sha, data, ".jpg"); err != nil {
		t.Fatal(err)
	}
	check(id, "wrong", 401)
	check(id, token, 200)
	add(local.ID, path, sha256Hex(data), "pair", 10)
	raw := add(cloud.ID, "s3://test/cloud.raw", sha256Hex([]byte("raw")), "pair", 50)
	check(raw, token, 200)
	stale := add(local.ID, filepath.Join(dir, "missing.jpg"), sha256Hex(data), "pair", 100)
	check(stale, token, 200)

	// An offline primary disk and a missing newer archive must not hide an older local archive.
	archived := add(local.ID, filepath.Join(dir, "offline.jpg"), sha256Hex([]byte("archived")), "", 100)
	check(archived, token, 404)
	for i, dest := range []string{path, filepath.Join(dir, "newer", "missing.jpg")} {
		if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
			AssetID: archived, TargetKind: domain.SourceLocal, TargetLocation: filepath.Dir(dest),
			DestAbsPath: dest, ArchivedAt: time.Unix(int64(i+1), 0),
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(archived, token, 200)
}

func TestMobileMemberInvitations(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(t.TempDir())
	defer srv.Close()
	const route = "/api/mobile/pairing/start"
	for _, body := range []string{`{"member_id":"unknown"}`, `{"member_id":" "}`, `{"member_id":null}`, `{"member":1}`, `null`, `{}{}`} {
		mobileControlRequest(t, srv, "POST", route, body, 400, nil)
	}
	if readMobileControlStatus(t, srv).Running {
		t.Fatal("invalid invitation started listener")
	}

	start := func(role string) mobile.StartPairingResult {
		t.Helper()
		m, err := db.AddMember("同名", role)
		if err != nil {
			t.Fatal(err)
		}
		var qr mobile.StartPairingResult
		mobileControlRequest(t, srv, "POST", route, fmt.Sprintf(`{"member_id":%q}`, m.ID), 200, &qr)
		if qr.MemberID != m.ID || qr.QRSVG == "" || qr.TTLSeconds != 600 {
			t.Fatal("wrong invitation metadata")
		}
		return qr
	}
	writer := start("member")
	viewer := start("viewer")
	lan := srv.MobileHandler()
	// Reverse order, identical names and a spoofed completion member_id.
	v := completeMobileInvite(t, lan, viewer, "")
	w := completeMobileInvite(t, lan, writer, "")
	want := map[string]string{w.DeviceID: writer.MemberID, v.DeviceID: viewer.MemberID}
	for _, g := range []mobile.PairingGrant{w, v} {
		if g.SyncConfig == nil || g.SyncConfig.InboxDeviceSubdir != filepath.Join(want[g.DeviceID], g.DeviceID) {
			t.Fatalf("incorrect member inbox for LAN invitation: %+v", g.SyncConfig)
		}
	}
	status := readMobileControlStatus(t, srv)
	if len(status.Devices) != len(want) {
		t.Fatal("missing devices")
	}
	for _, d := range status.Devices {
		if d.MemberID == "" || want[d.ID] != d.MemberID {
			t.Errorf("incorrect status member: %+v", d)
		}
	}
	for _, path := range []string{"ingest", "photos/test/triage", "credentials/request", "manifest"} {
		method, expected := "POST", 403
		if path == "manifest" {
			method, expected = "GET", 200
		}
		req := httptest.NewRequest(method, "/api/v1/mobile/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+v.BearerToken)
		res := httptest.NewRecorder()
		lan.ServeHTTP(res, req)
		if res.Code != expected {
			t.Fatalf("viewer %s: %d", path, res.Code)
		}
	}
	photo := makeTestJPEG(t, 123)
	req := httptest.NewRequest("POST", "/api/v1/mobile/ingest", bytes.NewReader(photo))
	req.Header.Set("Authorization", "Bearer "+w.BearerToken)
	req.Header.Set("X-HomeRoll-Device-Name", "Renamed")
	req.Header.Set("X-HomeRoll-SHA256", sha256Hex(photo))
	req.Header.Set("X-HomeRoll-Filename", "upload.jpg")
	res := httptest.NewRecorder()
	lan.ServeHTTP(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("member ingest: %d %s", res.Code, res.Body.String())
	}
	var stored struct {
		Path string `json:"stored_path"`
	}
	root := filepath.Join(w.SyncConfig.InboxDir, writer.MemberID, w.DeviceID)
	if err := json.Unmarshal(res.Body.Bytes(), &stored); err != nil || filepath.Dir(filepath.Dir(stored.Path)) != root {
		t.Fatalf("renamed device used wrong directory: %q, %v", stored.Path, err)
	}
	sources, err := db.ListSources()
	if err != nil || len(sources) != 2 {
		t.Fatalf("sources %+v: %v", sources, err)
	}
	for _, src := range sources {
		var cfg map[string]string
		if err := json.Unmarshal([]byte(src.ConfigJSON), &cfg); err != nil {
			t.Fatal(err)
		}
		if want[cfg["mobile_device_id"]] != src.MemberID || src.Location != filepath.Join(w.SyncConfig.InboxDir, src.MemberID, cfg["mobile_device_id"]) {
			t.Fatalf("incorrect attribution: %+v", src)
		}
	}
	assets, err := db.ListAssets(10)
	if err != nil || len(assets) != 1 || assets[0].OwnerMemberID != writer.MemberID {
		t.Fatalf("asset attribution: %+v %v", assets, err)
	}
}

func completeMobileInvite(t *testing.T, lan http.Handler, qr mobile.StartPairingResult, previous string) mobile.PairingGrant {
	t.Helper()
	payload, err := mobile.ParsePairingURI(qr.URI)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	fields := map[string]string{
		"session_id": payload.SessionID, "mobile_pubkey": pub,
		"device_name": "iPhone", "member_id": "mem_owner",
	}
	if previous != "" {
		keyHash := sha256.Sum256([]byte(previous))
		mac := hmac.New(sha256.New, keyHash[:])
		fmt.Fprintf(mac, "homeroll-reinvite-v1\n%s\n%s", payload.SessionID, pub)
		fields["previous_proof"] = hex.EncodeToString(mac.Sum(nil))
	}
	body, _ := json.Marshal(fields)
	res := httptest.NewRecorder()
	lan.ServeHTTP(res, httptest.NewRequest("POST", "/api/v1/mobile/pairing/complete", bytes.NewReader(body)))
	if res.Code != 200 {
		t.Fatalf("complete: %s", res.Body.String())
	}
	var sealed mobile.EncryptedPairingResponse
	if err := json.Unmarshal(res.Body.Bytes(), &sealed); err != nil {
		t.Fatal(err)
	}
	grant, err := mobile.DecryptPairingGrant(key, payload, sealed)
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

func TestMobileReinvitation(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	srv.SetMobileListenAddr("127.0.0.1:0")
	srv.SetMobileInboxDir(t.TempDir())
	defer srv.Close()
	_, owner, err := db.EnsureDefaultFamily()
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := db.AddMember("访客", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	join := func(member, token string) mobile.PairingGrant {
		t.Helper()
		body := "{}"
		if member != "" {
			body = fmt.Sprintf(`{"member_id":%q}`, member)
		}
		var qr mobile.StartPairingResult
		mobileControlRequest(t, srv, "POST", "/api/mobile/pairing/start", body, 200, &qr)
		return completeMobileInvite(t, srv.MobileHandler(), qr, token)
	}

	legacy := join("", "")
	if err := db.TouchMobileDeviceUpload(legacy.DeviceID, 7); err != nil {
		t.Fatal(err)
	}
	before, err := db.ListSources()
	if err != nil || len(before) != 1 {
		t.Fatalf("sources before renewal: %v %v", before, err)
	}
	legacyFile := filepath.Join(before[0].Location, "old.jpg")
	if err := os.MkdirAll(before[0].Location, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyFile, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	upgraded := join(owner, legacy.BearerToken)
	renewed := join(owner, upgraded.BearerToken)
	if upgraded.DeviceID != legacy.DeviceID || renewed.DeviceID != legacy.DeviceID {
		t.Fatal("renewal duplicated device")
	}
	for _, old := range []mobile.PairingGrant{legacy, upgraded} {
		if _, ok, err := db.AuthenticateMobileToken(old.BearerToken); err != nil || ok {
			t.Fatalf("old grant accepted: %v %v", ok, err)
		}
	}
	dev, ok, err := db.AuthenticateMobileToken(renewed.BearerToken)
	if err != nil || !ok || dev.MemberID != owner || dev.UploadedCount != 7 || dev.CreatedAt != legacy.PairedAt {
		t.Fatalf("renewed device: %+v %v", dev, err)
	}
	after, err := db.ListSources()
	if err != nil || len(after) != 1 || after[0].ID != before[0].ID || after[0].Location != before[0].Location {
		t.Fatalf("duplicated or moved source: %v %v", after, err)
	}

	if renewed.SyncConfig == nil || renewed.SyncConfig.InboxDeviceSubdir != filepath.Join(owner, legacy.DeviceID) {
		t.Fatal("renewed member uploads must use the member/device directory")
	}
	if data, err := os.ReadFile(legacyFile); err != nil || string(data) != "original" {
		t.Fatalf("legacy file lost: %v", err)
	}

	guest := join(viewer.ID, renewed.BearerToken)
	sameGuest := join("", guest.BearerToken)
	d, ok, err := db.AuthenticateMobileToken(sameGuest.BearerToken)
	if err != nil || !ok || d.ID == renewed.DeviceID || d.ID != guest.DeviceID || d.MemberID != viewer.ID || db.MobileDeviceCanWrite(d) {
		t.Fatalf("cross-member merge or privilege change: %+v %v", d, err)
	}
	if other := join(owner, "wrong-token"); other.DeviceID == renewed.DeviceID {
		t.Fatal("unrelated same-name phone adopted existing device")
	}
	if err := db.RevokeMobileDevice(renewed.DeviceID); err != nil {
		t.Fatal(err)
	}
	if next := join(owner, renewed.BearerToken); next.DeviceID == renewed.DeviceID {
		t.Fatal("revoked grant was revived")
	}
	all, err := db.ListMobileDevices()
	if err != nil || len(all) != 4 {
		t.Fatalf("unexpected device history: %+v %v", all, err)
	}
}
