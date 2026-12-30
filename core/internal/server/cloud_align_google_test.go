package server_test

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func waitForJobTerminal(t *testing.T, tsURL, jobID string) hruntime.ScanJob {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(tsURL + "/api/jobs")
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Jobs []hruntime.ScanJob `json:"jobs"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		for _, j := range body.Jobs {
			if j.ID == jobID && j.Status != hruntime.JobRunning {
				return j
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s to finish", jobID)
	return hruntime.ScanJob{}
}

func TestHTTPOriginGuardS3AndGoogleRoutes(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	srv := server.New(db, hruntime.NewHub())
	srv.SetGoogleSecretStoreForTest(&connector.GoogleSecretStore{StorePath: filepath.Join(tmp, "gp.json")})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for _, ep := range []string{
		"/api/jobs/scan/s3",
		"/api/s3/align/preview",
		"/api/s3/align/apply",
		"/api/google-photos/config",
		"/api/google-photos/config/default",
		"/api/google-photos/oauth/start",
		"/api/google-photos/archive/preview",
		"/api/jobs/google-photos/archive",
		"/api/jobs/google-photos/picker-import",
	} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+ep, strings.NewReader(`{}`))
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for untrusted origin on %s, got %d", ep, resp.StatusCode)
		}
	}
}

func TestHTTPS3ScanJobAndAlignFlow(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	localDir := filepath.Join(tmp, "Local")
	_ = os.MkdirAll(localDir, 0o755)
	photoData := []byte("http-s3-align-photo-bytes")
	_ = os.WriteFile(filepath.Join(localDir, "IMG_1001.jpg"), photoData, 0o600)
	if _, err := connector.ScanLocalDirectory(db, "Local", domain.SourceLocal, localDir); err != nil {
		t.Fatal(err)
	}
	md5Sum := md5.Sum(photoData)
	md5Hex := hex.EncodeToString(md5Sum[:])

	ossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>photos/IMG_1001.jpg</Key>
    <LastModified>2025-05-01T12:00:00Z</LastModified>
    <ETag>"%s"</ETag>
    <Size>%d</Size>
    <StorageClass>Archive</StorageClass>
  </Contents>
</ListBucketResult>`, md5Hex, len(photoData))
	}))
	defer ossSrv.Close()

	srv := server.New(db, hruntime.NewHub())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. POST /api/jobs/scan/s3 -> 202 Accepted
	scanBody, _ := json.Marshal(map[string]any{
		"source_name": "Test OSS",
		"endpoint":    ossSrv.URL,
		"bucket":      "test-bucket",
		"path_style":  true,
	})
	resp, err := http.Post(ts.URL+"/api/jobs/scan/s3", "application/json", bytes.NewReader(scanBody))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/jobs/scan/s3 status = %d", resp.StatusCode)
	}
	var scanJob hruntime.ScanJob
	_ = json.NewDecoder(resp.Body).Decode(&scanJob)
	resp.Body.Close()
	doneScan := waitForJobTerminal(t, ts.URL, scanJob.ID)
	if doneScan.Status != hruntime.JobCompleted || doneScan.MediaIndexed != 1 {
		t.Fatalf("unexpected S3 scan job result: %+v", doneScan)
	}

	// 2. POST /api/s3/align/preview
	prevBody, _ := json.Marshal(map[string]any{
		"endpoint":   ossSrv.URL,
		"bucket":     "test-bucket",
		"path_style": true,
	})
	resp, err = http.Post(ts.URL+"/api/s3/align/preview", "application/json", bytes.NewReader(prevBody))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/s3/align/preview status = %d", resp.StatusCode)
	}
	var prevReport connector.S3AlignReport
	_ = json.NewDecoder(resp.Body).Decode(&prevReport)
	resp.Body.Close()
	if prevReport.PreviewID == "" || prevReport.MatchedExactMD5 != 1 || prevReport.ColdArchiveObjects != 1 {
		t.Fatalf("unexpected preview report: %+v", prevReport)
	}

	// 3. POST /api/s3/align/apply
	applyBody, _ := json.Marshal(map[string]any{
		"preview_id": prevReport.PreviewID,
		"confirm":    true,
	})
	resp, err = http.Post(ts.URL+"/api/s3/align/apply", "application/json", bytes.NewReader(applyBody))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/s3/align/apply status = %d", resp.StatusCode)
	}
	var applyReport connector.S3AlignReport
	_ = json.NewDecoder(resp.Body).Decode(&applyReport)
	resp.Body.Close()
	if !applyReport.Applied || applyReport.ArchivedRecordsAdded != 1 {
		t.Fatalf("unexpected apply report: %+v", applyReport)
	}
}

func TestHTTPGooglePhotosReadOnlyThenUpgradeAndArchive(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed one local photo to archive once write permission is granted.
	localDir := filepath.Join(tmp, "Mac")
	_ = os.MkdirAll(localDir, 0o755)
	_ = os.WriteFile(filepath.Join(localDir, "IMG_20260301_0001.jpg"), []byte("google-http-archive-photo"), 0o600)
	if _, err := connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, localDir); err != nil {
		t.Fatal(err)
	}

	var tokenMode string // "ro" or "rw"
	var mockGoogle *httptest.Server
	mockGoogle = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			scope := strings.Join(connector.GooglePhotosReadOnlyScopes, " ")
			if tokenMode == "rw" {
				scope = strings.Join(connector.GooglePhotosWriteScopes, " ")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "tok-" + tokenMode,
				"refresh_token": "ref-tok",
				"expires_in":    3600,
				"scope":         scope,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email": "bob@example.com",
				"name":  "Bob Family",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            "pick_1",
				"pickerUri":     "https://photospicker.google.com/pick_1",
				"mediaItemsSet": false,
				"expireTime":    "2026-12-28T00:00:00Z",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/pick_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            "pick_1",
				"pickerUri":     "https://photospicker.google.com/pick_1",
				"mediaItemsSet": true,
				"expireTime":    "2026-12-28T00:00:00Z",
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/sessions/pick_1":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/mediaItems":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"mediaItems": []map[string]any{
					{
						"id":         "m1",
						"createTime": "2026-01-10T10:00:00Z",
						"type":       "PHOTO",
						"mediaFile": map[string]any{
							"baseUrl":  mockGoogle.URL + "/dl/m1",
							"mimeType": "image/jpeg",
							"filename": "PICKED_1.jpg",
							"mediaFileMetadata": map[string]any{
								"width":  1600,
								"height": 1200,
							},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/dl/m1=d":
			_, _ = w.Write([]byte("picked-photo-content"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/albums":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"albums": []map[string]any{
					{"id": "alb_backup", "title": "RollMori Family"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/uploads":
			_, _ = w.Write([]byte("upload_tok_1"))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/mediaItems:batchCreate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"newMediaItemResults": []map[string]any{
					{"mediaItem": map[string]any{"id": "gp_uploaded_1"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGoogle.Close()

	srv := server.New(db, hruntime.NewHub())
	srv.SetGoogleSecretStoreForTest(&connector.GoogleSecretStore{StorePath: filepath.Join(tmp, "gp.json")})
	srv.SetGoogleEndpointsForTest(connector.GoogleOAuthEndpoints{
		AuthURL:     mockGoogle.URL + "/auth",
		TokenURL:    mockGoogle.URL + "/token",
		UserInfoURL: mockGoogle.URL + "/userinfo",
		HTTPClient:  mockGoogle.Client(),
	}, mockGoogle.URL, mockGoogle.URL, mockGoogle.Client())

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Configure OAuth client credentials (must not echo client_secret)
	cfgResp, err := http.Post(ts.URL+"/api/google-photos/config", "application/json", strings.NewReader(`{"client_id":"1234567890-xyz.apps.googleusercontent.com","client_secret":"my-top-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	rawCfg, _ := io.ReadAll(cfgResp.Body)
	cfgResp.Body.Close()
	if cfgResp.StatusCode != http.StatusOK || strings.Contains(string(rawCfg), "my-top-secret") {
		t.Fatalf("bad config response (%d): %s", cfgResp.StatusCode, string(rawCfg))
	}

	// 2. Start default READ-ONLY OAuth (allow_write omitted -> false)
	tokenMode = "ro"
	startResp, err := http.Post(ts.URL+"/api/google-photos/oauth/start", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var startOut struct {
		SessionID   string `json:"session_id"`
		AuthURL     string `json:"auth_url"`
		RedirectURI string `json:"redirect_uri"`
	}
	_ = json.NewDecoder(startResp.Body).Decode(&startOut)
	startResp.Body.Close()

	authU, _ := url.Parse(startOut.AuthURL)
	if strings.Contains(authU.Query().Get("scope"), connector.GoogleScopePhotosAppendOnly) {
		t.Fatalf("read-only OAuth start must not request appendonly: %s", startOut.AuthURL)
	}
	cbResp, err := http.Get(startOut.RedirectURI + "?code=c1&state=" + url.QueryEscape(authU.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	cbResp.Body.Close()

	stResp, err := http.Get(ts.URL + "/api/google-photos/oauth/status?session_id=" + url.QueryEscape(startOut.SessionID))
	if err != nil {
		t.Fatal(err)
	}
	var oauthSt struct {
		State  string                       `json:"state"`
		Status connector.GooglePhotosStatus `json:"status"`
	}
	_ = json.NewDecoder(stResp.Body).Decode(&oauthSt)
	stResp.Body.Close()
	if oauthSt.State != "connected" || !oauthSt.Status.Connected || oauthSt.Status.WriteEnabled {
		t.Fatalf("expected connected read-only status (write_enabled=false), got %+v", oauthSt)
	}

	// 3. Read-only OAuth MUST reject archive preview and archive upload with 403!
	denyPrev, err := http.Post(ts.URL+"/api/google-photos/archive/preview", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	denyBody, _ := io.ReadAll(denyPrev.Body)
	denyPrev.Body.Close()
	if denyPrev.StatusCode != http.StatusForbidden || !strings.Contains(string(denyBody), "google photos write permission not enabled") {
		t.Fatalf("expected 403 on read-only archive preview, got %d: %s", denyPrev.StatusCode, string(denyBody))
	}

	denyJob, err := http.Post(ts.URL+"/api/jobs/google-photos/archive", "application/json", strings.NewReader(`{"preview_id":"x","confirm":true}`))
	if err != nil {
		t.Fatal(err)
	}
	denyJob.Body.Close()
	if denyJob.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on read-only archive job, got %d", denyJob.StatusCode)
	}

	// 4. Picker read-only import works immediately in read-only mode!
	pickCreate, err := http.Post(ts.URL+"/api/google-photos/picker/sessions", "application/json", strings.NewReader(`{}`))
	if err != nil || pickCreate.StatusCode != http.StatusOK {
		t.Fatalf("picker create failed: %v %d", err, pickCreate.StatusCode)
	}
	pickCreate.Body.Close()

	pickGet, err := http.Get(ts.URL + "/api/google-photos/picker/sessions/pick_1")
	if err != nil || pickGet.StatusCode != http.StatusOK {
		t.Fatalf("picker get failed: %v", err)
	}
	var pickGetOut struct {
		MediaItemsSet bool `json:"media_items_set"`
		ItemsCount    int  `json:"items_count"`
		PhotoCount    int  `json:"photo_count"`
	}
	_ = json.NewDecoder(pickGet.Body).Decode(&pickGetOut)
	pickGet.Body.Close()
	if !pickGetOut.MediaItemsSet || pickGetOut.ItemsCount != 1 || pickGetOut.PhotoCount != 1 {
		t.Fatalf("unexpected picker poll output: %+v", pickGetOut)
	}

	impBody, _ := json.Marshal(map[string]any{
		"session_id":   "pick_1",
		"download_dir": filepath.Join(tmp, "GPImports"),
		"confirm":      true,
	})
	impResp, err := http.Post(ts.URL+"/api/jobs/google-photos/picker-import", "application/json", bytes.NewReader(impBody))
	if err != nil || impResp.StatusCode != http.StatusAccepted {
		t.Fatalf("picker import failed: %v %d", err, impResp.StatusCode)
	}
	var impJob hruntime.ScanJob
	_ = json.NewDecoder(impResp.Body).Decode(&impJob)
	impResp.Body.Close()
	doneImp := waitForJobTerminal(t, ts.URL, impJob.ID)
	if doneImp.Status != hruntime.JobCompleted || doneImp.MediaIndexed != 1 {
		t.Fatalf("unexpected picker import job: %+v", doneImp)
	}

	// 5. Upgrade OAuth with allow_write=true -> write_enabled becomes true -> full backup preview & upload succeed!
	tokenMode = "rw"
	upResp, err := http.Post(ts.URL+"/api/google-photos/oauth/start", "application/json", strings.NewReader(`{"allow_write":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var upOut struct {
		AuthURL     string `json:"auth_url"`
		RedirectURI string `json:"redirect_uri"`
	}
	_ = json.NewDecoder(upResp.Body).Decode(&upOut)
	upResp.Body.Close()
	upAuthU, _ := url.Parse(upOut.AuthURL)
	if !strings.Contains(upAuthU.Query().Get("scope"), connector.GoogleScopePhotosAppendOnly) || upAuthU.Query().Get("include_granted_scopes") != "true" {
		t.Fatalf("expected appendonly + include_granted_scopes=true on upgrade: %s", upOut.AuthURL)
	}
	cbResp2, err := http.Get(upOut.RedirectURI + "?code=c2&state=" + url.QueryEscape(upAuthU.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	cbResp2.Body.Close()

	// Archive preview now succeeds with 200 and plans the 1 local asset NOT yet in Google Photos.
	arcPrevResp, err := http.Post(ts.URL+"/api/google-photos/archive/preview", "application/json", strings.NewReader(`{"album_title":"RollMori Family"}`))
	if err != nil {
		t.Fatal(err)
	}
	if arcPrevResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on write-enabled archive preview, got %d", arcPrevResp.StatusCode)
	}
	var arcPrevOut struct {
		PreviewID string          `json:"preview_id"`
		Plan      domain.SyncPlan `json:"plan"`
	}
	_ = json.NewDecoder(arcPrevResp.Body).Decode(&arcPrevOut)
	arcPrevResp.Body.Close()
	if arcPrevOut.PreviewID == "" || arcPrevOut.Plan.CopyCount != 1 || arcPrevOut.Plan.AlreadyArchivedCount != 1 {
		t.Fatalf("unexpected write-enabled archive preview: %+v", arcPrevOut)
	}

	arcJobBody, _ := json.Marshal(map[string]any{"preview_id": arcPrevOut.PreviewID, "confirm": true})
	arcJobResp, err := http.Post(ts.URL+"/api/jobs/google-photos/archive", "application/json", bytes.NewReader(arcJobBody))
	if err != nil || arcJobResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/jobs/google-photos/archive failed: %v %d", err, arcJobResp.StatusCode)
	}
	var arcJob hruntime.ScanJob
	_ = json.NewDecoder(arcJobResp.Body).Decode(&arcJob)
	arcJobResp.Body.Close()
	doneArc := waitForJobTerminal(t, ts.URL, arcJob.ID)
	if doneArc.Status != hruntime.JobCompleted || doneArc.CopiedCount != 1 {
		t.Fatalf("unexpected archive job: %+v", doneArc)
	}

	// 6. Disconnect clears tokens and write_enabled
	discResp, err := http.Post(ts.URL+"/api/google-photos/oauth/disconnect", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var discStatus connector.GooglePhotosStatus
	_ = json.NewDecoder(discResp.Body).Decode(&discStatus)
	discResp.Body.Close()
	if !discStatus.Configured || discStatus.Connected || discStatus.WriteEnabled {
		t.Fatalf("expected configured=true connected=false write_enabled=false after disconnect, got %+v", discStatus)
	}
}
