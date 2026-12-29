package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestSignAliyunRPCRequestDeterministic(t *testing.T) {
	params := map[string]string{
		"Format":           "JSON",
		"Version":          "2015-05-01",
		"AccessKeyId":      "testid",
		"SignatureMethod":  "HMAC-SHA1",
		"Timestamp":        "2026-12-28T12:00:00Z",
		"SignatureVersion": "1.0",
		"SignatureNonce":   "nonce-123",
		"Action":           "CreateUser",
		"DisplayName":      "HomeRoll OSS ~ Test*1",
	}
	canon, sig := SignAliyunRPCRequest("POST", params, "testsecret")
	if !strings.Contains(canon, "DisplayName=HomeRoll%20OSS%20~%20Test%2A1") {
		t.Fatalf("unexpected canonical percent encoding: %s", canon)
	}
	if sig == "" {
		t.Fatalf("expected non-empty HMAC-SHA1 signature")
	}
	// Calling again produces identical signature.
	_, sig2 := SignAliyunRPCRequest("POST", params, "testsecret")
	if sig != sig2 {
		t.Fatalf("expected deterministic signature, got %q vs %q", sig, sig2)
	}
}

func TestBuildAliyunOSSPolicyDocumentAndNames(t *testing.T) {
	roDoc, err := BuildAliyunOSSPolicyDocument("family-photos-2026", "readonly", false)
	if err != nil {
		t.Fatalf("readonly policy: %v", err)
	}
	var parsed aliyunPolicyDoc
	if err := json.Unmarshal([]byte(roDoc), &parsed); err != nil {
		t.Fatalf("parse readonly policy: %v", err)
	}
	if len(parsed.Statement) != 2 || parsed.Statement[0].Effect != "Allow" || parsed.Statement[1].Effect != "Deny" {
		t.Fatalf("expected Allow + Deny statements: %s", roDoc)
	}
	if strings.Contains(roDoc, "oss:PutObject") || strings.Contains(roDoc, "oss:GetObject\"") {
		t.Fatalf("readonly policy must not allow PutObject or GetObject: %s", roDoc)
	}
	for _, mustDeny := range []string{"oss:DeleteObject", "oss:DeleteMultipleObjects", "oss:DeleteBucket"} {
		if !strings.Contains(roDoc, mustDeny) {
			t.Fatalf("readonly policy missing explicit deny %s", mustDeny)
		}
	}

	fullDocNoRestore, err := BuildAliyunOSSPolicyDocument("family-photos-2026", "backup_full", false)
	if err != nil {
		t.Fatalf("backup_full policy: %v", err)
	}
	if !strings.Contains(fullDocNoRestore, "oss:PutObject") || strings.Contains(fullDocNoRestore, "oss:RestoreObject") {
		t.Fatalf("unexpected backup_full (allowRestore=false) policy: %s", fullDocNoRestore)
	}
	if !strings.Contains(fullDocNoRestore, "oss:DeleteObject") {
		t.Fatalf("backup_full policy must explicitly deny DeleteObject")
	}

	fullDocRestore, err := BuildAliyunOSSPolicyDocument("family-photos-2026", "backup_full", true)
	if err != nil {
		t.Fatalf("backup_full+restore policy: %v", err)
	}
	if !strings.Contains(fullDocRestore, "oss:RestoreObject") {
		t.Fatalf("expected oss:RestoreObject when allowRestore=true: %s", fullDocRestore)
	}

	u1, p1 := BuildAliyunRAMNames("family-photos", "readonly", "Mom MacBook", false)
	if u1 != "homeroll-oss-family-photos-mom-macbook" || p1 != "HomeRollOSS-family-photos-ReadOnly" {
		t.Fatalf("unexpected names: user=%q policy=%q", u1, p1)
	}
	longBucket := "very-long-family-photo-archive-bucket-name-for-testing-length-limits"
	u2, p2 := BuildAliyunRAMNames(longBucket, "backup_full", "grandparents-windows-laptop-2026", true)
	if len(u2) > 64 || len(p2) > 64 || !strings.HasSuffix(p2, "-BackupRestore") {
		t.Fatalf("names exceeded 64 chars or lost suffix: user=%q (%d) policy=%q (%d)", u2, len(u2), p2, len(p2))
	}
}

func TestDiscoverAliyunCLIProfiles(t *testing.T) {
	tmp := t.TempDir()
	// Missing file returns empty slice without error
	empty, err := DiscoverAliyunCLIProfiles(filepath.Join(tmp, "missing.json"))
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty list for missing config, got len=%d err=%v", len(empty), err)
	}

	cfgPath := filepath.Join(tmp, "config.json")
	raw := `{
		"current": "admin-prod",
		"profiles": [
			{"name": "default", "mode": "AK", "access_key_id": "LTAI5tDefaultKey0001", "access_key_secret": "SecretOneNeverLeak", "region_id": "cn-hangzhou"},
			{"name": "admin-prod", "mode": "AK", "access_key_id": "LTAI5tAdminProd9999", "access_key_secret": "SecretTwoNeverLeak", "region_id": "cn-shanghai"},
			{"name": "sts-only", "mode": "StsToken", "access_key_id": "STS.ignored", "access_key_secret": "Ignored"}
		]
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	profiles, err := DiscoverAliyunCLIProfiles(cfgPath)
	if err != nil {
		t.Fatalf("DiscoverAliyunCLIProfiles: %v", err)
	}
	if len(profiles) != 2 {
		t.Fatalf("expected 2 AK profiles, got %d: %+v", len(profiles), profiles)
	}
	b, _ := json.Marshal(profiles)
	if strings.Contains(string(b), "SecretOne") || strings.Contains(string(b), "SecretTwo") {
		t.Fatalf("profile summary leaked secret: %s", string(b))
	}
	ak, sk, region, name, err := LoadAliyunCLIProfileCredentials(cfgPath, "")
	if err != nil || name != "admin-prod" || ak != "LTAI5tAdminProd9999" || sk != "SecretTwoNeverLeak" || region != "cn-shanghai" {
		t.Fatalf("unexpected current profile load: ak=%q region=%q name=%q err=%v", ak, region, name, err)
	}
}

type mockAliyunServer struct {
	mu                 sync.Mutex
	identityType       string
	arn                string
	callerPolicies     []string
	listPoliciesDenied bool
	users              map[string]bool
	policies           map[string]string
	policyVersions     map[string][]struct {
		VersionID        string `json:"VersionId"`
		IsDefaultVersion bool   `json:"IsDefaultVersion"`
		CreateDate       string `json:"CreateDate"`
	}
	attached         map[string][]string
	deletedVersions  []string
	mintedAK         string
	mintedSK         string
	actions          []string
	expectedAdminSec string
}

func newMockAliyunServer(t *testing.T, m *mockAliyunServer) *httptest.Server {
	t.Helper()
	if m.users == nil {
		m.users = map[string]bool{}
	}
	if m.policies == nil {
		m.policies = map[string]string{}
	}
	if m.policyVersions == nil {
		m.policyVersions = map[string][]struct {
			VersionID        string `json:"VersionId"`
			IsDefaultVersion bool   `json:"IsDefaultVersion"`
			CreateDate       string `json:"CreateDate"`
		}{}
	}
	if m.attached == nil {
		m.attached = map[string][]string{}
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		// Verify Aliyun RPC v1 HMAC-SHA1 signature on every request!
		params := make(map[string]string, len(r.Form))
		for k, vals := range r.Form {
			if len(vals) > 0 {
				params[k] = vals[0]
			}
		}
		gotSig := params["Signature"]
		_, wantSig := SignAliyunRPCRequest(r.Method, params, m.expectedAdminSec)
		if gotSig == "" || gotSig != wantSig {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"Code": "SignatureDoesNotMatch", "Message": "invalid signature"})
			return
		}

		action := r.FormValue("Action")
		m.mu.Lock()
		defer m.mu.Unlock()
		m.actions = append(m.actions, action)

		w.Header().Set("Content-Type", "application/json")
		switch action {
		case "GetCallerIdentity":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccountId":    "123456789012",
				"Arn":          m.arn,
				"IdentityType": m.identityType,
				"PrincipalId":  "123456789012",
			})
		case "ListPoliciesForUser":
			if m.listPoliciesDenied {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"Code": "NoPermission", "Message": "You are not authorized"})
				return
			}
			pols := make([]map[string]string, 0, len(m.callerPolicies))
			for _, p := range m.attached[r.FormValue("UserName")] {
				pols = append(pols, map[string]string{"PolicyName": p, "PolicyType": "Custom"})
			}
			for _, p := range m.callerPolicies {
				pols = append(pols, map[string]string{"PolicyName": p, "PolicyType": "System"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Policies": map[string]any{"Policy": pols}})
		case "GetUser":
			u := r.FormValue("UserName")
			if !m.users[u] {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"Code": "EntityNotExist.User", "Message": "user not found"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"User": map[string]string{"UserName": u}})
		case "CreateUser":
			u := r.FormValue("UserName")
			m.users[u] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"User": map[string]string{"UserName": u}})
		case "GetPolicy":
			p := r.FormValue("PolicyName")
			if _, ok := m.policies[p]; !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"Code": "EntityNotExist.Policy", "Message": "policy not found"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Policy": map[string]string{"PolicyName": p}})
		case "CreatePolicy":
			p := r.FormValue("PolicyName")
			m.policies[p] = r.FormValue("PolicyDocument")
			_ = json.NewEncoder(w).Encode(map[string]any{"Policy": map[string]string{"PolicyName": p}})
		case "ListPolicyVersions":
			p := r.FormValue("PolicyName")
			_ = json.NewEncoder(w).Encode(map[string]any{"PolicyVersions": map[string]any{"PolicyVersion": m.policyVersions[p]}})
		case "DeletePolicyVersion":
			vid := r.FormValue("VersionId")
			m.deletedVersions = append(m.deletedVersions, vid)
			_ = json.NewEncoder(w).Encode(map[string]any{"RequestId": "req-del"})
		case "CreatePolicyVersion":
			p := r.FormValue("PolicyName")
			m.policies[p] = r.FormValue("PolicyDocument")
			_ = json.NewEncoder(w).Encode(map[string]any{"PolicyVersion": map[string]any{"VersionId": "v6", "IsDefaultVersion": true}})
		case "AttachPolicyToUser":
			u := r.FormValue("UserName")
			p := r.FormValue("PolicyName")
			for _, existing := range m.attached[u] {
				if existing == p {
					w.WriteHeader(http.StatusConflict)
					_ = json.NewEncoder(w).Encode(map[string]string{"Code": "EntityAlreadyExists.User.Policy", "Message": "already attached"})
					return
				}
			}
			m.attached[u] = append(m.attached[u], p)
			_ = json.NewEncoder(w).Encode(map[string]any{"RequestId": "req-attach"})
		case "CreateAccessKey":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccessKey": map[string]string{
					"AccessKeyId":     m.mintedAK,
					"AccessKeySecret": m.mintedSK,
					"Status":          "Active",
				},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"Code": "InvalidAction", "Message": action})
		}
	}))
}

func TestPreviewAliyunOSSProvisionPermissionModes(t *testing.T) {
	tmp := t.TempDir()
	missingCfg := filepath.Join(tmp, "no-aliyun-config.json")

	// 1. No credentials -> CanAutoProvision=false + valid policy + manual CLI commands (no error!)
	noCredRes, err := PreviewAliyunOSSProvision(context.Background(), AliyunProvisionRequest{
		Bucket:           "fam-bucket",
		Endpoint:         "https://oss-cn-hangzhou.aliyuncs.com",
		AliyunConfigPath: missingCfg,
	})
	if err != nil {
		t.Fatalf("expected non-error preview without creds, got %v", err)
	}
	if noCredRes.CanAutoProvision || len(noCredRes.ManualCLICommands) == 0 || !strings.Contains(noCredRes.PolicyDocumentJSON, "oss:DeleteObject") {
		t.Fatalf("unexpected no-cred preview: %+v", noCredRes)
	}

	// 2. Root account -> CanAutoProvision=true
	rootMock := &mockAliyunServer{
		identityType:     "Account",
		arn:              "acs:ram::123456789012:root",
		expectedAdminSec: "root-secret",
	}
	rootSrv := newMockAliyunServer(t, rootMock)
	defer rootSrv.Close()

	rootRes, err := PreviewAliyunOSSProvision(context.Background(), AliyunProvisionRequest{
		Bucket:               "fam-bucket",
		Region:               "oss-cn-hangzhou",
		AdminAccessKeyID:     "LTAI5tRootAdmin1234",
		AdminSecretAccessKey: "root-secret",
		RAMBaseURL:           rootSrv.URL,
		STSBaseURL:           rootSrv.URL,
		HTTPClient:           rootSrv.Client(),
	})
	if err != nil || !rootRes.CanAutoProvision || rootRes.CallerIdentityARN != "acs:ram::123456789012:root" {
		t.Fatalf("root preview failed: res=%+v err=%v", rootRes, err)
	}

	// 3. RAM user with AliyunRAMFullAccess -> CanAutoProvision=true
	ramAdminMock := &mockAliyunServer{
		identityType:     "RAMUser",
		arn:              "acs:ram::123456789012:user/ops-admin",
		callerPolicies:   []string{"AliyunRAMFullAccess"},
		expectedAdminSec: "admin-secret",
	}
	ramAdminSrv := newMockAliyunServer(t, ramAdminMock)
	defer ramAdminSrv.Close()

	ramAdminRes, err := PreviewAliyunOSSProvision(context.Background(), AliyunProvisionRequest{
		Bucket:               "fam-bucket",
		AdminAccessKeyID:     "LTAI5tRamAdmin1234",
		AdminSecretAccessKey: "admin-secret",
		RAMBaseURL:           ramAdminSrv.URL,
		STSBaseURL:           ramAdminSrv.URL,
		HTTPClient:           ramAdminSrv.Client(),
	})
	if err != nil || !ramAdminRes.CanAutoProvision {
		t.Fatalf("expected RAM admin preview CanAutoProvision=true, got %+v err=%v", ramAdminRes, err)
	}

	// 4. RAM user with ReadOnlyAccess -> CanAutoProvision=false + ManualCLICommands
	ramReadOnlyMock := &mockAliyunServer{
		identityType:     "RAMUser",
		arn:              "acs:ram::123456789012:user/viewer",
		callerPolicies:   []string{"ReadOnlyAccess"},
		expectedAdminSec: "viewer-secret",
	}
	ramReadOnlySrv := newMockAliyunServer(t, ramReadOnlyMock)
	defer ramReadOnlySrv.Close()

	roRes, err := PreviewAliyunOSSProvision(context.Background(), AliyunProvisionRequest{
		Bucket:               "fam-bucket",
		AdminAccessKeyID:     "LTAI5tViewer123456",
		AdminSecretAccessKey: "viewer-secret",
		RAMBaseURL:           ramReadOnlySrv.URL,
		STSBaseURL:           ramReadOnlySrv.URL,
		HTTPClient:           ramReadOnlySrv.Client(),
	})
	if err != nil || roRes.CanAutoProvision || roRes.PermissionReason == "" || len(roRes.ManualCLICommands) == 0 {
		t.Fatalf("expected ReadOnly RAM user CanAutoProvision=false with manual commands, got %+v err=%v", roRes, err)
	}

	// 5. RAM user whose ListPoliciesForUser gets NoPermission -> CanAutoProvision=false + ManualCLICommands
	ramDeniedMock := &mockAliyunServer{
		identityType:       "RAMUser",
		arn:                "acs:ram::123456789012:user/restricted",
		listPoliciesDenied: true,
		expectedAdminSec:   "restricted-secret",
	}
	ramDeniedSrv := newMockAliyunServer(t, ramDeniedMock)
	defer ramDeniedSrv.Close()

	deniedRes, err := PreviewAliyunOSSProvision(context.Background(), AliyunProvisionRequest{
		Bucket:               "fam-bucket",
		AdminAccessKeyID:     "LTAI5tRestricted12",
		AdminSecretAccessKey: "restricted-secret",
		RAMBaseURL:           ramDeniedSrv.URL,
		STSBaseURL:           ramDeniedSrv.URL,
		HTTPClient:           ramDeniedSrv.Client(),
	})
	if err != nil || deniedRes.CanAutoProvision || len(deniedRes.ManualCLICommands) == 0 {
		t.Fatalf("expected NoPermission RAM user CanAutoProvision=false with manual commands, got %+v err=%v", deniedRes, err)
	}
}

func TestApplyAliyunOSSProvisionAndPolicyRotation(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Pre-configure local archive target so we verify Apply preserves TargetKind="local"!
	localTarget := filepath.Join(tmp, "LocalArchive")
	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:     domain.SourceLocal,
		TargetLocation: localTarget,
	}); err != nil {
		t.Fatal(err)
	}

	vault := &S3SecretStore{StorePath: filepath.Join(tmp, "vault.json")}
	bundlePath := filepath.Join(tmp, "family-device.homeroll-cred")
	saveLocal := true

	mock := &mockAliyunServer{
		identityType:     "Account",
		arn:              "acs:ram::123456789012:root",
		expectedAdminSec: "admin-root-secret",
		mintedAK:         "LTAI5tMintedSubKey9xYz",
		mintedSK:         "MintedSubSecretShouldNeverAppearInJSON123",
	}
	srv := newMockAliyunServer(t, mock)
	defer srv.Close()

	res, err := ApplyAliyunOSSProvision(context.Background(), db, vault, AliyunProvisionRequest{
		Bucket:               "family-memories",
		Endpoint:             "https://oss-cn-shanghai.aliyuncs.com",
		Region:               "oss-cn-shanghai",
		Prefix:               "archive",
		Mode:                 "backup_full",
		DeviceLabel:          "mom-win",
		AdminAccessKeyID:     "LTAI5tRootAdmin0001",
		AdminSecretAccessKey: "admin-root-secret",
		SaveToLocalVault:     &saveLocal,
		ExportBundlePath:     bundlePath,
		BundlePassphrase:     "SharedFamilyPass!26",
		Confirm:              true,
		RAMBaseURL:           srv.URL,
		STSBaseURL:           srv.URL,
		HTTPClient:           srv.Client(),
	})
	if err != nil {
		t.Fatalf("ApplyAliyunOSSProvision failed: %v", err)
	}
	if !res.Applied || !res.SavedToVault || res.VaultBackend != S3BackendFile0600 || res.ExportedBundlePath != bundlePath {
		t.Fatalf("unexpected apply result: %+v", res)
	}
	if res.AccessKeyHint != "LTAI5t...9xYz" {
		t.Fatalf("unexpected AccessKeyHint: %q", res.AccessKeyHint)
	}

	// Raw secret and full AK MUST NEVER appear in serialized result JSON!
	resJSON, _ := json.Marshal(res)
	if strings.Contains(string(resJSON), mock.mintedSK) || strings.Contains(string(resJSON), mock.mintedAK) {
		t.Fatalf("provision result leaked raw secret or full AK: %s", string(resJSON))
	}

	// Verify created policy explicitly denies DeleteObject!
	createdDoc := mock.policies[res.PolicyName]
	if !res.AllowRestore || !strings.Contains(createdDoc, "oss:RestoreObject") {
		t.Fatal("full backup missing restore permission")
	}
	if !strings.Contains(createdDoc, "oss:DeleteObject") || !strings.Contains(createdDoc, `"Effect": "Deny"`) {
		t.Fatalf("created policy missing explicit Deny DeleteObject: %s", createdDoc)
	}

	// Verify vault saved minted keys
	ak, sk, ok := vault.ResolveForDestination(CloudSyncConfig{
		Endpoint: "https://oss-cn-shanghai.aliyuncs.com",
		Bucket:   "family-memories",
		Prefix:   "archive",
	})
	if !ok || ak != mock.mintedAK || sk != mock.mintedSK {
		t.Fatalf("vault did not store minted credentials: ok=%v ak=%q", ok, ak)
	}

	// Verify archive_configs.cloud was updated WITHOUT changing TargetKind from local!
	archCfg, err := db.GetArchiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	if archCfg.TargetKind != domain.SourceLocal {
		t.Fatalf("expected TargetKind to remain local, got %q", archCfg.TargetKind)
	}
	if archCfg.Cloud == nil || archCfg.Cloud.Bucket != "family-memories" || archCfg.Cloud.Prefix != "archive" {
		t.Fatalf("expected archive_configs.cloud updated, got %+v", archCfg.Cloud)
	}

	// Verify exported bundle decrypts to the minted credentials
	rawBundle, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := DecryptS3CredentialBundle(rawBundle, "SharedFamilyPass!26")
	if err != nil {
		t.Fatalf("decrypt exported bundle: %v", err)
	}
	if decrypted.AccessKeyID != mock.mintedAK || decrypted.SecretAccessKey != mock.mintedSK {
		t.Fatalf("decrypted bundle mismatch: %+v", decrypted)
	}

	// Second apply on existing user + existing policy with 5 versions rotates oldest non-default version!
	mock.policyVersions[res.PolicyName] = []struct {
		VersionID        string `json:"VersionId"`
		IsDefaultVersion bool   `json:"IsDefaultVersion"`
		CreateDate       string `json:"CreateDate"`
	}{
		{VersionID: "v1", IsDefaultVersion: false, CreateDate: "2026-01-01T00:00:00Z"},
		{VersionID: "v2", IsDefaultVersion: false, CreateDate: "2026-02-01T00:00:00Z"},
		{VersionID: "v3", IsDefaultVersion: false, CreateDate: "2026-03-01T00:00:00Z"},
		{VersionID: "v4", IsDefaultVersion: false, CreateDate: "2026-04-01T00:00:00Z"},
		{VersionID: "v5", IsDefaultVersion: true, CreateDate: "2026-05-01T00:00:00Z"},
	}
	res2, err := ApplyAliyunOSSProvision(context.Background(), db, vault, AliyunProvisionRequest{
		Bucket:               "family-memories",
		Endpoint:             "https://oss-cn-shanghai.aliyuncs.com",
		Region:               "oss-cn-shanghai",
		Prefix:               "archive",
		Mode:                 "backup_full",
		DeviceLabel:          "mom-win",
		AdminAccessKeyID:     "LTAI5tRootAdmin0001",
		AdminSecretAccessKey: "admin-root-secret",
		Confirm:              true,
		RAMBaseURL:           srv.URL,
		STSBaseURL:           srv.URL,
		HTTPClient:           srv.Client(),
	})
	if err != nil {
		t.Fatalf("second ApplyAliyunOSSProvision failed: %v", err)
	}
	if !res2.UserExisted || !res2.PolicyExisted {
		t.Fatalf("expected UserExisted & PolicyExisted=true on second run, got %+v", res2)
	}
	if len(mock.deletedVersions) != 1 || mock.deletedVersions[0] != "v1" {
		t.Fatalf("expected oldest non-default version v1 deleted, got %v", mock.deletedVersions)
	}
}

func TestAliyunExistingPolicyConflict(t *testing.T) {
	const user = "homeroll-oss-family"
	mock := &mockAliyunServer{
		identityType: "Account", arn: "acs:ram::123456789012:root", expectedAdminSec: "secret",
		users:    map[string]bool{user: true},
		attached: map[string][]string{user: {"HomeRollOSS-family-BackupNoDelete"}},
	}
	srv := newMockAliyunServer(t, mock)
	defer srv.Close()
	req := AliyunProvisionRequest{
		Bucket: "family", Region: "oss-cn-shanghai", Mode: "backup_full",
		AdminAccessKeyID: "admin", AdminSecretAccessKey: "secret",
		RAMBaseURL: srv.URL, STSBaseURL: srv.URL, HTTPClient: srv.Client(),
	}
	if _, err := PreviewAliyunOSSProvision(context.Background(), req); err == nil || !strings.Contains(err.Error(), "设备标识") {
		t.Fatalf("preview conflict: %v", err)
	}
	req.Confirm = true
	if _, err := ApplyAliyunOSSProvision(context.Background(), nil, nil, req); err == nil || !strings.Contains(err.Error(), "设备标识") {
		t.Fatalf("apply conflict: %v", err)
	}
	for _, op := range mock.actions {
		if op != "GetUser" && op != "GetCallerIdentity" && op != "ListPoliciesForUser" {
			t.Fatalf("unexpected operation: %s", op)
		}
	}
}
