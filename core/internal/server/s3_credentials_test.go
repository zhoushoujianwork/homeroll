package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func doJSONReq(t *testing.T, h http.Handler, method, path string, body any, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestS3CredentialsEndpointsAndBundleFlow(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed local archive config to verify import-bundle preserves target_kind=local.
	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:     domain.SourceLocal,
		TargetLocation: filepath.Join(tmp, "LocalArchive"),
	}); err != nil {
		t.Fatal(err)
	}

	aliyunCfgPath := filepath.Join(tmp, "aliyun-config.json")
	if err := os.WriteFile(aliyunCfgPath, []byte(`{
		"current": "family-admin",
		"profiles": [
			{"name": "family-admin", "mode": "AK", "access_key_id": "LTAI5tCliAdmin8888", "access_key_secret": "CliAdminSecretNeverLeak", "region_id": "cn-hangzhou"}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := New(db, hruntime.NewHub())
	srv.SetS3SecretStoreForTest(&connector.S3SecretStore{StorePath: filepath.Join(tmp, "s3-vault.json")})
	srv.SetAliyunProvisionEndpointsForTest("", "", aliyunCfgPath, nil)
	h := srv.Handler()

	// 1. Untrusted Origin rejected on /api/s3/credentials/* and /api/s3/aliyun/provision
	for _, p := range []string{"/api/s3/credentials/save", "/api/s3/credentials/clear", "/api/s3/credentials/export-bundle", "/api/s3/credentials/import-bundle", "/api/s3/aliyun/provision"} {
		rec := doJSONReq(t, h, http.MethodPost, p, map[string]any{}, "https://evil.example")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for untrusted origin on %s, got %d", p, rec.Code)
		}
	}

	// 2. Initial status reports unsaved + discovered Aliyun CLI profile (redacted)
	statusRec := doJSONReq(t, h, http.MethodGet, "/api/s3/credentials/status", nil, "")
	if statusRec.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", statusRec.Code, statusRec.Body.String())
	}
	if strings.Contains(statusRec.Body.String(), "CliAdminSecretNeverLeak") {
		t.Fatalf("status leaked Aliyun CLI secret: %s", statusRec.Body.String())
	}
	var st s3CredentialStatusResponse
	if err := json.Unmarshal(statusRec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Saved || len(st.AliyunCLIProfiles) != 1 || st.AliyunCLIProfiles[0].Name != "family-admin" {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// 3. Save credentials
	saveRec := doJSONReq(t, h, http.MethodPost, "/api/s3/credentials/save", map[string]any{
		"endpoint":          "https://oss-cn-hangzhou.aliyuncs.com",
		"region":            "oss-cn-hangzhou",
		"bucket":            "family-vault-bucket",
		"prefix":            "backup",
		"access_key_id":     "LTAI5tSavedKey1234WXYZ",
		"secret_access_key": "SavedSecretNeverExpose999",
		"permission_mode":   "backup_full",
		"device_label":      "dad-macbook",
	}, "http://localhost:1420")
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	if strings.Contains(saveRec.Body.String(), "SavedSecretNeverExpose999") || strings.Contains(saveRec.Body.String(), "LTAI5tSavedKey1234WXYZ") {
		t.Fatalf("save response leaked raw secret or AK: %s", saveRec.Body.String())
	}
	if err := json.Unmarshal(saveRec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Saved || st.AccessKeyHint != "LTAI5t...WXYZ" || st.Bucket != "family-vault-bucket" {
		t.Fatalf("unexpected saved status: %+v", st)
	}

	// 4. Export encrypted credential bundle to file
	bundleFile := filepath.Join(tmp, "exported.homeroll-cred")
	exportRec := doJSONReq(t, h, http.MethodPost, "/api/s3/credentials/export-bundle", map[string]any{
		"passphrase":   "MyFamilySecret#2026",
		"file_path":    bundleFile,
		"device_label": "mom-windows",
	}, "http://localhost:1420")
	if exportRec.Code != http.StatusOK {
		t.Fatalf("export-bundle failed: %d %s", exportRec.Code, exportRec.Body.String())
	}
	var exportResp struct {
		BundleJSON  string `json:"bundle_json"`
		FilePath    string `json:"file_path"`
		Bucket      string `json:"bucket"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.Unmarshal(exportRec.Body.Bytes(), &exportResp); err != nil {
		t.Fatal(err)
	}
	if exportResp.FilePath != bundleFile || exportResp.Bucket != "family-vault-bucket" || exportResp.DeviceLabel != "mom-windows" {
		t.Fatalf("unexpected export response: %+v", exportResp)
	}
	if strings.Contains(exportResp.BundleJSON, "SavedSecretNeverExpose999") {
		t.Fatalf("exported bundle JSON leaked plaintext secret")
	}

	// 5. Clear vault and verify empty
	clearRec := doJSONReq(t, h, http.MethodPost, "/api/s3/credentials/clear", map[string]any{}, "http://localhost:1420")
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear failed: %d", clearRec.Code)
	}
	var cleared s3CredentialStatusResponse
	_ = json.Unmarshal(clearRec.Body.Bytes(), &cleared)
	if cleared.Saved {
		t.Fatalf("expected Saved=false after clear")
	}

	// 6. Import bundle with wrong passphrase -> 400
	badImport := doJSONReq(t, h, http.MethodPost, "/api/s3/credentials/import-bundle", map[string]any{
		"passphrase": "WrongPassphrase99",
		"file_path":  bundleFile,
	}, "http://localhost:1420")
	if badImport.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on wrong passphrase import, got %d", badImport.Code)
	}

	// 7. Import bundle with apply_cloud_config=true -> restores vault + updates archive_configs.cloud while keeping target_kind=local!
	okImport := doJSONReq(t, h, http.MethodPost, "/api/s3/credentials/import-bundle", map[string]any{
		"passphrase":         "MyFamilySecret#2026",
		"file_path":          bundleFile,
		"apply_cloud_config": true,
	}, "http://localhost:1420")
	if okImport.Code != http.StatusOK {
		t.Fatalf("import-bundle failed: %d %s", okImport.Code, okImport.Body.String())
	}
	var imported s3CredentialStatusResponse
	_ = json.Unmarshal(okImport.Body.Bytes(), &imported)
	if !imported.Saved || !imported.MatchesConfig || imported.DeviceLabel != "mom-windows" {
		t.Fatalf("expected Saved=true & MatchesConfig=true after import-bundle, got %+v", imported)
	}
	archCfg, err := db.GetArchiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	if archCfg.TargetKind != domain.SourceLocal || archCfg.Cloud == nil || archCfg.Cloud.Bucket != "family-vault-bucket" {
		t.Fatalf("expected TargetKind=local preserved & cloud updated, got kind=%q cloud=%+v", archCfg.TargetKind, archCfg.Cloud)
	}
}

func TestVaultAutoResolutionAcrossS3Handlers(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed a real local photo so archive preview & S3 upload have 1 item.
	photoDir := filepath.Join(tmp, "photos")
	if err := os.MkdirAll(photoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	photoPath := filepath.Join(photoDir, "IMG_20260101_120000.jpg")
	if err := os.WriteFile(photoPath, []byte("fake-jpeg-payload-for-vault-test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "Local", domain.SourceLocal, photoPath[:len(photoPath)-len("IMG_20260101_120000.jpg")]); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var authHeaders []string
	var lifecyclePutCount atomic.Int32
	var objectPutCount atomic.Int32

	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		if !strings.Contains(r.Header.Get("Authorization"), "LTAI5tVaultAutoAK99") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<Error><Code>AccessDenied</Code></Error>"))
			return
		}
		if r.URL.Query().Has("lifecycle") {
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(`<LifecycleConfiguration></LifecycleConfiguration>`))
				return
			}
			if r.Method == http.MethodPut {
				lifecyclePutCount.Add(1)
				w.WriteHeader(http.StatusOK)
				return
			}
		}
		if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>`))
			return
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPut {
			objectPutCount.Add(1)
			w.Header().Set("ETag", `"d41d8cd98f00b204e9800998ecf8427e"`)
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer mockS3.Close()

	cloud := &domain.ArchiveCloud{
		Endpoint:  mockS3.URL,
		Region:    "us-east-1",
		Bucket:    "vault-test-bucket",
		Prefix:    "fam",
		PathStyle: true,
	}
	cloudLoc, err := connector.ArchiveS3Location(cloudConnection(cloud, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	savedCfg, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:    domain.SourceS3OSS,
		Cloud:         cloud,
		CloudLocation: cloudLoc,
	})
	if err != nil {
		t.Fatal(err)
	}

	vault := &connector.S3SecretStore{StorePath: filepath.Join(tmp, "vault.json")}
	srv := New(db, hruntime.NewHub())
	srv.SetS3SecretStoreForTest(vault)
	srv.SetS3PreviewHTTPClientForTest(mockS3.Client())
	h := srv.Handler()

	// 1. Before vault has credentials, startArchive with empty AK/SK MUST return 400 "S3 credentials are required".
	prevRec := doJSONReq(t, h, http.MethodPost, "/api/archive/preview", map[string]any{"config": savedCfg}, "")
	if prevRec.Code != http.StatusOK {
		t.Fatalf("archive preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prev archivePreview
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prev)

	noKeyStart := doJSONReq(t, h, http.MethodPost, "/api/jobs/archive", map[string]any{
		"preview_id": prev.ID,
		"confirm":    true,
	}, "")
	if noKeyStart.Code != http.StatusBadRequest || !strings.Contains(noKeyStart.Body.String(), "S3 credentials are required") {
		t.Fatalf("expected 400 S3 credentials are required without vault, got %d %s", noKeyStart.Code, noKeyStart.Body.String())
	}

	// 2. Save matching credentials into OS vault
	if _, err := vault.Save(connector.S3StoredCredential{
		Endpoint:        mockS3.URL,
		Region:          "us-east-1",
		Bucket:          "vault-test-bucket",
		Prefix:          "fam",
		PathStyle:       true,
		AccessKeyID:     "LTAI5tVaultAutoAK99",
		SecretAccessKey: "VaultAutoSecretKey123456",
		PermissionMode:  "backup_full",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. startArchive with empty AK/SK now resolves vault credentials and succeeds!
	withVaultStart := doJSONReq(t, h, http.MethodPost, "/api/jobs/archive", map[string]any{
		"preview_id": prev.ID,
		"confirm":    true,
	}, "")
	if withVaultStart.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted with vault auto-resolution, got %d %s", withVaultStart.Code, withVaultStart.Body.String())
	}
	// Wait briefly for background archive job to finish uploading 1 object.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && objectPutCount.Load() == 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if objectPutCount.Load() == 0 {
		t.Fatalf("expected archive job to upload photo using vault credentials")
	}

	// 4. previewS3Align without AK/SK resolves vault credentials!
	alignRec := doJSONReq(t, h, http.MethodPost, "/api/s3/align/preview", map[string]any{
		"endpoint":   mockS3.URL,
		"region":     "us-east-1",
		"bucket":     "vault-test-bucket",
		"prefix":     "fam",
		"path_style": true,
	}, "")
	if alignRec.Code != http.StatusOK {
		t.Fatalf("expected /api/s3/align/preview to auto-resolve vault creds, got %d %s", alignRec.Code, alignRec.Body.String())
	}

	// 5. Lifecycle inspect -> preview -> apply all auto-resolve vault credentials without passing AK/SK!
	inspRec := doJSONReq(t, h, http.MethodPost, "/api/s3/lifecycle/inspect", map[string]any{}, "")
	if inspRec.Code != http.StatusOK {
		t.Fatalf("lifecycle inspect failed: %d %s", inspRec.Code, inspRec.Body.String())
	}
	var insp S3LifecycleInspectResult
	_ = json.Unmarshal(inspRec.Body.Bytes(), &insp)
	if !insp.RemoteInspected {
		t.Fatalf("expected lifecycle inspect to query remote with vault creds, got %+v", insp)
	}

	lcfPrevRec := doJSONReq(t, h, http.MethodPost, "/api/s3/lifecycle/preview", map[string]any{
		"rules":                 []domain.CloudTierRule{{AfterDays: 365, StorageClass: "Archive"}},
		"require_local_preview": false,
	}, "")
	if lcfPrevRec.Code != http.StatusOK {
		t.Fatalf("lifecycle preview failed: %d %s", lcfPrevRec.Code, lcfPrevRec.Body.String())
	}
	var lcfPrev S3LifecyclePreviewResult
	_ = json.Unmarshal(lcfPrevRec.Body.Bytes(), &lcfPrev)

	lcfApplyRec := doJSONReq(t, h, http.MethodPost, "/api/s3/lifecycle/apply", map[string]any{
		"preview_id": lcfPrev.PreviewID,
		"confirm":    true,
	}, "")
	if lcfApplyRec.Code != http.StatusOK || lifecyclePutCount.Load() != 1 {
		t.Fatalf("lifecycle apply failed: code=%d puts=%d body=%s", lcfApplyRec.Code, lifecyclePutCount.Load(), lcfApplyRec.Body.String())
	}

	// 6. Cloud sync with use_archive_cloud=true and empty AK/SK resolves vault credentials!
	syncRec := doJSONReq(t, h, http.MethodPost, "/api/sync/cloud", map[string]any{
		"endpoint":          mockS3.URL,
		"region":            "us-east-1",
		"bucket":            "vault-test-bucket",
		"prefix":            "fam",
		"path_style":        true,
		"action":            "push",
		"use_archive_cloud": true,
	}, "")
	if syncRec.Code != http.StatusOK {
		t.Fatalf("cloud sync failed with vault auto-resolution: %d %s", syncRec.Code, syncRec.Body.String())
	}
}

func TestAliyunProvisionHTTPEndpoint(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	aliyunCfg := filepath.Join(tmp, "aliyun-config.json")
	if err := os.WriteFile(aliyunCfg, []byte(`{
		"current": "root",
		"profiles": [
			{"name": "root", "mode": "AK", "access_key_id": "LTAI5tHttpRoot0001", "access_key_secret": "HttpRootSecret", "region_id": "cn-hangzhou"}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	mockAliyun := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		action := r.FormValue("Action")
		w.Header().Set("Content-Type", "application/json")
		switch action {
		case "GetCallerIdentity":
			_, _ = w.Write([]byte(`{"AccountId":"123","Arn":"acs:ram::123:root","IdentityType":"Account"}`))
		case "GetUser":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"Code":"EntityNotExist.User","Message":"not found"}`))
		case "GetPolicy":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"Code":"EntityNotExist.Policy","Message":"not found"}`))
		case "CreateUser", "CreatePolicy", "AttachPolicyToUser":
			_, _ = w.Write([]byte(`{"RequestId":"ok"}`))
		case "CreateAccessKey":
			_, _ = w.Write([]byte(`{"AccessKey":{"AccessKeyId":"LTAI5tHttpMinted1234","AccessKeySecret":"HttpMintedSecretDoNotLeak"}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(fmt.Sprintf(`{"Code":"Unknown","Message":%q}`, action)))
		}
	}))
	defer mockAliyun.Close()

	srv := New(db, hruntime.NewHub())
	srv.SetS3SecretStoreForTest(&connector.S3SecretStore{StorePath: filepath.Join(tmp, "vault.json")})
	srv.SetAliyunProvisionEndpointsForTest(mockAliyun.URL, mockAliyun.URL, aliyunCfg, mockAliyun.Client())
	h := srv.Handler()

	for _, tc := range []struct {
		opts        map[string]any
		wantRestore bool
		suffix      string
	}{
		{map[string]any{}, false, "-ReadOnly"},
		{map[string]any{"mode": "readonly", "allow_restore": true}, false, "-ReadOnly"},
		{map[string]any{"mode": "backup_full"}, true, "-BackupRestore"},
		{map[string]any{"mode": "backup_full", "allow_restore": false}, false, "-BackupNoRestore"},
		{map[string]any{"mode": "backup_full", "allow_restore": true}, true, "-BackupRestore"},
	} {
		tc.opts["bucket"] = "http-family-bucket"
		rec := doJSONReq(t, h, http.MethodPost, "/api/s3/aliyun/provision", tc.opts, "http://localhost:1420")
		var result connector.AliyunProvisionResult
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Applied || result.AllowRestore != tc.wantRestore || strings.Contains(result.PolicyDocumentJSON, "oss:RestoreObject") != tc.wantRestore || !strings.HasSuffix(result.PolicyName, tc.suffix) {
			t.Fatalf("preview %v: %s", tc.opts, rec.Body.String())
		}
	}
	// Dry-Run preview
	prevRec := doJSONReq(t, h, http.MethodPost, "/api/s3/aliyun/provision", map[string]any{
		"bucket":  "http-family-bucket",
		"mode":    "readonly",
		"confirm": false,
	}, "http://localhost:1420")
	if prevRec.Code != http.StatusOK {
		t.Fatalf("provision preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prevRes connector.AliyunProvisionResult
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prevRes)
	if prevRes.Applied || !prevRes.CanAutoProvision || prevRes.RAMUserName != "homeroll-oss-http-family-bucket" {
		t.Fatalf("unexpected provision preview: %+v", prevRes)
	}

	// Confirmed apply
	applyRec := doJSONReq(t, h, http.MethodPost, "/api/s3/aliyun/provision", map[string]any{
		"bucket":  "http-family-bucket",
		"mode":    "readonly",
		"confirm": true,
	}, "http://localhost:1420")
	if applyRec.Code != http.StatusOK {
		t.Fatalf("provision apply failed: %d %s", applyRec.Code, applyRec.Body.String())
	}
	if strings.Contains(applyRec.Body.String(), "HttpMintedSecretDoNotLeak") || strings.Contains(applyRec.Body.String(), "LTAI5tHttpMinted1234") {
		t.Fatalf("provision apply leaked raw credentials: %s", applyRec.Body.String())
	}
	var applyRes connector.AliyunProvisionResult
	_ = json.Unmarshal(applyRec.Body.Bytes(), &applyRes)
	if !applyRes.Applied || !applyRes.SavedToVault || applyRes.AccessKeyHint != "LTAI5t...1234" {
		t.Fatalf("unexpected provision apply result: %+v", applyRes)
	}
}
