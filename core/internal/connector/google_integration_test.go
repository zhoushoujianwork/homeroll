package connector_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestGoogleOAuthLoopbackPKCEReadOnlyAndUpgradeAndRefresh(t *testing.T) {
	tmp := t.TempDir()
	store := &connector.GoogleSecretStore{StorePath: filepath.Join(tmp, "google_photos.json")}
	if err := store.Save(connector.GoogleCredentials{
		ClientID:     "test-client-id.apps.googleusercontent.com",
		ClientSecret: "test-client-secret",
	}); err != nil {
		t.Fatal(err)
	}

	var lastChallenge string
	var tokenExchangeCount atomic.Int32
	var refreshCount atomic.Int32

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				n := tokenExchangeCount.Add(1)
				verifier := r.Form.Get("code_verifier")
				sum := sha256.Sum256([]byte(verifier))
				if base64.RawURLEncoding.EncodeToString(sum[:]) != lastChallenge {
					t.Errorf("PKCE code_verifier mismatch")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				scope := strings.Join(connector.GooglePhotosReadOnlyScopes, " ")
				if n >= 2 {
					scope = strings.Join(connector.GooglePhotosWriteScopes, " ")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  fmt.Sprintf("access-tok-%d", n),
					"refresh_token": "refresh-tok-1",
					"expires_in":    3600,
					"scope":         scope,
				})
			case "refresh_token":
				refreshCount.Add(1)
				if r.Form.Get("refresh_token") != "refresh-tok-1" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "refreshed-access-tok",
					"expires_in":   3600,
				})
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email": "alice@example.com",
				"name":  "Alice Family",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer oauthSrv.Close()

	ep := connector.GoogleOAuthEndpoints{
		AuthURL:     oauthSrv.URL + "/auth",
		TokenURL:    oauthSrv.URL + "/token",
		UserInfoURL: oauthSrv.URL + "/userinfo",
		HTTPClient:  oauthSrv.Client(),
	}

	// 1. Default read-only OAuth flow (allowWrite = false)
	sessRO, err := connector.StartGoogleOAuthFlow(store, ep, false)
	if err != nil {
		t.Fatalf("StartGoogleOAuthFlow(read-only): %v", err)
	}
	defer sessRO.Close()

	authU, err := url.Parse(sessRO.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	q := authU.Query()
	lastChallenge = q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || lastChallenge == "" {
		t.Fatalf("expected PKCE S256 in auth URL: %s", sessRO.AuthURL)
	}
	if strings.Contains(q.Get("scope"), connector.GoogleScopePhotosAppendOnly) {
		t.Fatalf("read-only OAuth must NOT request appendonly scope: %s", q.Get("scope"))
	}
	if q.Get("include_granted_scopes") != "" {
		t.Fatalf("read-only OAuth should not set include_granted_scopes")
	}

	cbResp, err := http.Get(sessRO.RedirectURI + "?code=auth-code-1&state=" + url.QueryEscape(sessRO.State))
	if err != nil {
		t.Fatalf("callback request failed: %v", err)
	}
	cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK {
		t.Fatalf("callback status = %d", cbResp.StatusCode)
	}
	if st, msg := sessRO.Status(); st != "connected" || msg != "" {
		t.Fatalf("expected connected session, got %q (%q)", st, msg)
	}

	creds, ok, err := store.Load()
	if err != nil || !ok || creds.AccountEmail != "alice@example.com" || creds.HasWriteScope() {
		t.Fatalf("unexpected read-only creds: %+v ok=%v err=%v", creds, ok, err)
	}

	// 2. Upgrade to write-enabled backup destination (allowWrite = true)
	sessRW, err := connector.StartGoogleOAuthFlow(store, ep, true)
	if err != nil {
		t.Fatalf("StartGoogleOAuthFlow(write): %v", err)
	}
	defer sessRW.Close()
	authUW, _ := url.Parse(sessRW.AuthURL)
	qw := authUW.Query()
	lastChallenge = qw.Get("code_challenge")
	if !strings.Contains(qw.Get("scope"), connector.GoogleScopePhotosAppendOnly) || qw.Get("include_granted_scopes") != "true" {
		t.Fatalf("write OAuth missing appendonly or include_granted_scopes=true: %s", sessRW.AuthURL)
	}
	cbResp2, err := http.Get(sessRW.RedirectURI + "?code=auth-code-2&state=" + url.QueryEscape(sessRW.State))
	if err != nil {
		t.Fatal(err)
	}
	cbResp2.Body.Close()

	creds, ok, err = store.Load()
	if err != nil || !ok || !creds.HasWriteScope() {
		t.Fatalf("expected write scope after upgrade, got %+v", creds)
	}

	// 3. Force near-expiry and verify EnsureValidGoogleToken refreshes and persists automatically
	creds.Expiry = time.Now().UTC().Add(30 * time.Second)
	if err := store.Save(creds); err != nil {
		t.Fatal(err)
	}
	refreshed, err := connector.EnsureValidGoogleToken(context.Background(), store, ep)
	if err != nil {
		t.Fatalf("EnsureValidGoogleToken: %v", err)
	}
	if refreshed.AccessToken != "refreshed-access-tok" || refreshCount.Load() != 1 {
		t.Fatalf("expected refreshed token, got %q refreshCount=%d", refreshed.AccessToken, refreshCount.Load())
	}
	persisted, _, _ := store.Load()
	if persisted.AccessToken != "refreshed-access-tok" {
		t.Fatalf("expected refreshed token persisted, got %q", persisted.AccessToken)
	}
}

func TestGooglePickerSessionAndImportDedupe(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed an existing local photo to prove SHA-256 deduplication against Picker import.
	localDir := filepath.Join(tmp, "LocalMac")
	_ = os.MkdirAll(localDir, 0o755)
	dupBytes := []byte("shared-photo-bytes-in-local-and-google")
	newPhotoBytes := []byte("brand-new-google-photo-bytes")
	newVideoBytes := []byte("brand-new-google-video-bytes")
	if err := os.WriteFile(filepath.Join(localDir, "existing_local.jpg"), dupBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "LocalMac", domain.SourceLocal, localDir); err != nil {
		t.Fatal(err)
	}

	var deleted atomic.Bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer picker-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            "sess_123",
				"pickerUri":     "https://photospicker.google.com/pick/sess_123",
				"mediaItemsSet": false,
				"expireTime":    "2026-12-28T00:00:00Z",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/sess_123":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            "sess_123",
				"pickerUri":     "https://photospicker.google.com/pick/sess_123",
				"mediaItemsSet": true,
				"expireTime":    "2026-12-28T00:00:00Z",
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/sessions/sess_123":
			deleted.Store(true)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/mediaItems":
			if r.URL.Query().Get("pageToken") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"mediaItems": []map[string]any{
						{
							"id":         "item_1",
							"createTime": "2025-07-04T15:00:00Z",
							"type":       "PHOTO",
							"mediaFile": map[string]any{
								"baseUrl":  srv.URL + "/dl/item1",
								"mimeType": "image/jpeg",
								"filename": "IMG_SHARED.jpg",
							},
						},
						{
							"id":         "item_2",
							"createTime": "2025-07-04T15:05:00Z",
							"type":       "PHOTO",
							"mediaFile": map[string]any{
								"baseUrl":  srv.URL + "/dl/item2",
								"mimeType": "image/jpeg",
								"filename": "IMG_SHARED.jpg", // Same name, different bytes -> must NOT overwrite!
							},
						},
					},
					"nextPageToken": "page2",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"mediaItems": []map[string]any{
					{
						"id":         "item_3",
						"createTime": "2025-08-12T10:00:00Z",
						"type":       "VIDEO",
						"mediaFile": map[string]any{
							"baseUrl":  srv.URL + "/dl/item3",
							"mimeType": "video/mp4",
							"filename": "CLIP_001.mp4",
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/dl/item1=d":
			_, _ = w.Write(dupBytes)
		case r.Method == http.MethodGet && r.URL.Path == "/dl/item2=d":
			_, _ = w.Write(newPhotoBytes)
		case r.Method == http.MethodGet && r.URL.Path == "/dl/item3=dv":
			_, _ = w.Write(newVideoBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sess, err := connector.CreatePickerSession(context.Background(), srv.Client(), srv.URL, "picker-token")
	if err != nil || sess.ID != "sess_123" {
		t.Fatalf("CreatePickerSession: %+v (%v)", sess, err)
	}
	polled, err := connector.GetPickerSession(context.Background(), srv.Client(), srv.URL, "picker-token", sess.ID)
	if err != nil || !polled.MediaItemsSet {
		t.Fatalf("GetPickerSession: %+v (%v)", polled, err)
	}

	dlDir := filepath.Join(tmp, "GoogleDownloads")
	res, err := connector.ImportPickedMediaItems(context.Background(), db, srv.Client(), srv.URL, "picker-token", sess.ID, dlDir, "", nil)
	if err != nil {
		t.Fatalf("ImportPickedMediaItems: %v", err)
	}
	if res.TotalItems != 3 || res.Downloaded != 3 || res.DuplicateHits != 1 || res.NewAssets != 2 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if !deleted.Load() {
		t.Fatalf("expected DeletePickerSession to be called after import")
	}

	// Verify collision created a distinct file rather than overwriting IMG_SHARED.jpg.
	entries, err := os.ReadDir(filepath.Join(dlDir, "2025", "07"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 non-overwritten files in 2025/07, got %v (%v)", entries, err)
	}
}

func TestGooglePhotosArchiveAlbumReuseAndIdempotentPreview(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	localDir := filepath.Join(tmp, "Mac")
	_ = os.MkdirAll(localDir, 0o755)
	_ = os.WriteFile(filepath.Join(localDir, "IMG_20260101_0001.jpg"), []byte("family-one"), 0o600)
	_ = os.WriteFile(filepath.Join(localDir, "Screenshot_20260102.png"), []byte("screenshot-two"), 0o600)
	if _, err := connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, localDir); err != nil {
		t.Fatal(err)
	}

	// Full-backup preview (empty screenshot/burst mode, limit=0) includes ALL unarchived local assets!
	plan, err := connector.BuildGooglePhotosArchivePreview(db, "HomeRoll Family", "", "", 0)
	if err != nil {
		t.Fatalf("BuildGooglePhotosArchivePreview: %v", err)
	}
	if plan.CopyCount != 2 {
		t.Fatalf("expected full backup preview copy_count=2, got %+v", plan)
	}

	var createAlbumCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/albums":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"albums": []map[string]any{
					{"id": "alb_existing_homeroll", "title": "HomeRoll Family"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/albums":
			createAlbumCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "alb_new"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/uploads":
			_, _ = w.Write([]byte("up_tok"))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/mediaItems:batchCreate":
			var req struct {
				NewMediaItems []map[string]any `json:"newMediaItems"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			results := make([]map[string]any, 0, len(req.NewMediaItems))
			for i := range req.NewMediaItems {
				results = append(results, map[string]any{"mediaItem": map[string]any{"id": fmt.Sprintf("gp_id_%d", i+1)}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"newMediaItemResults": results})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	res, err := connector.SyncPlanToGooglePhotosWithProgress(context.Background(), db, connector.GooglePhotosSyncConfig{
		PlanID:      plan.ID,
		AccessToken: "valid-token",
		AlbumTitle:  "HomeRoll Family",
		BaseURL:     srv.URL,
		Confirm:     true,
		HTTPClient:  srv.Client(),
	}, nil)
	if err != nil {
		t.Fatalf("SyncPlanToGooglePhotosWithProgress: %v", err)
	}
	if res.AlbumID != "alb_existing_homeroll" || createAlbumCalls.Load() != 0 {
		t.Fatalf("expected FindOrCreateGoogleAlbum to reuse existing album without POST, got album=%q postCalls=%d", res.AlbumID, createAlbumCalls.Load())
	}
	if res.UploadedCount != 2 {
		t.Fatalf("expected 2 uploaded items, got %+v", res)
	}

	// Verify archived_records rows were written for google-photos.
	indexed, uploaded, err := db.CountGooglePhotosStats()
	if err != nil || indexed != 2 || uploaded != 2 {
		t.Fatalf("expected indexed=2 uploaded=2, got indexed=%d uploaded=%d err=%v", indexed, uploaded, err)
	}

	// Re-preview MUST skip 100% of already-backed-up assets!
	plan2, err := connector.BuildGooglePhotosArchivePreview(db, "HomeRoll Family", "", "", 0)
	if err != nil {
		t.Fatalf("second BuildGooglePhotosArchivePreview: %v", err)
	}
	if plan2.CopyCount != 0 || plan2.AlreadyArchivedCount != 2 {
		t.Fatalf("expected idempotent re-preview (copy=0, already=2), got copy=%d already=%d", plan2.CopyCount, plan2.AlreadyArchivedCount)
	}
}
