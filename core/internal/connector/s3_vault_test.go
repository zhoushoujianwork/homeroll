package connector

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestMaskAccessKeyID(t *testing.T) {
	if got := MaskAccessKeyID("LTAI5tABCDEFGH9xYz"); got != "LTAI5t...9xYz" {
		t.Fatalf("unexpected mask: %q", got)
	}
	if got := MaskAccessKeyID("short"); got != "****" {
		t.Fatalf("expected **** for short key, got %q", got)
	}
	if got := MaskAccessKeyID(""); got != "" {
		t.Fatalf("expected empty mask for empty key, got %q", got)
	}
}

func TestS3SecretStoreLifecycleAndIsolation(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "vault", "s3_oss.json")
	store := &S3SecretStore{StorePath: storePath}

	// Empty state
	if st := store.Status(nil); st.Saved || st.MatchesConfig || st.Backend != S3BackendFile0600 {
		t.Fatalf("unexpected empty status: %+v", st)
	}

	cred := S3StoredCredential{
		Endpoint:        "https://oss-cn-hangzhou.aliyuncs.com/",
		Region:          "oss-cn-hangzhou",
		Bucket:          "family-photos",
		Prefix:          "vault/",
		PathStyle:       false,
		AccessKeyID:     "LTAI5tDemoKey12349xYz",
		SecretAccessKey: "SuperSecretValueNeverExpose987654",
		PermissionMode:  "readonly",
		RAMUserName:     "homeroll-oss-family-photos-mac",
		DeviceLabel:     "dad-mac",
	}
	backend, err := store.Save(cred)
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if backend != S3BackendFile0600 {
		t.Fatalf("expected file-0600 backend for explicit StorePath, got %q", backend)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(storePath)
		if err != nil {
			t.Fatalf("stat vault file: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 file permissions, got %o", perm)
		}
	}

	loaded, ok, loadBackend, err := store.Load()
	if err != nil || !ok || loadBackend != S3BackendFile0600 {
		t.Fatalf("Load failed: ok=%v backend=%q err=%v", ok, loadBackend, err)
	}
	if loaded.AccessKeyID != cred.AccessKeyID || loaded.SecretAccessKey != cred.SecretAccessKey {
		t.Fatalf("loaded credentials mismatch: %+v", loaded)
	}
	if loaded.Endpoint != "https://oss-cn-hangzhou.aliyuncs.com" || loaded.Prefix != "vault" {
		t.Fatalf("expected trimmed endpoint/prefix, got endpoint=%q prefix=%q", loaded.Endpoint, loaded.Prefix)
	}

	// Status matching & redaction
	matchingCloud := &domain.ArchiveCloud{
		Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
		Region:   "oss-cn-hangzhou",
		Bucket:   "family-photos",
		Prefix:   "vault",
	}
	st := store.Status(matchingCloud)
	if !st.Saved || !st.MatchesConfig || st.AccessKeyHint != "LTAI5t...9xYz" || st.PermissionMode != "readonly" {
		t.Fatalf("unexpected status: %+v", st)
	}
	stJSON, _ := json.Marshal(st)
	if strings.Contains(string(stJSON), cred.SecretAccessKey) || strings.Contains(string(stJSON), cred.AccessKeyID) {
		t.Fatalf("status JSON leaked raw secret/AK: %s", string(stJSON))
	}

	// Different bucket must NOT match config or resolve credentials!
	otherBucket := &domain.ArchiveCloud{
		Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
		Region:   "oss-cn-hangzhou",
		Bucket:   "other-bucket",
		Prefix:   "vault",
	}
	if stOther := store.Status(otherBucket); !stOther.Saved || stOther.MatchesConfig {
		t.Fatalf("expected MatchesConfig=false for different bucket, got %+v", stOther)
	}

	// ResolveForDestination: exact match succeeds
	ak, sk, ok := store.ResolveForDestination(CloudSyncConfig{
		Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
		Region:   "oss-cn-shanghai", // region is not part of ArchiveS3Location identity
		Bucket:   "family-photos",
		Prefix:   "vault/",
	})
	if !ok || ak != cred.AccessKeyID || sk != cred.SecretAccessKey {
		t.Fatalf("expected exact destination resolution to succeed, got ok=%v ak=%q", ok, ak)
	}

	// ResolveForDestination: different bucket / endpoint / prefix / path_style MUST fail
	mismatches := []CloudSyncConfig{
		{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "other-bucket", Prefix: "vault"},
		{Endpoint: "https://oss-cn-beijing.aliyuncs.com", Bucket: "family-photos", Prefix: "vault"},
		{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "family-photos", Prefix: "other"},
		{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "family-photos", Prefix: "vault", PathStyle: true},
	}
	for i, m := range mismatches {
		if ak, sk, ok := store.ResolveForDestination(m); ok || ak != "" || sk != "" {
			t.Fatalf("mismatch[%d] must NOT resolve credentials: %+v", i, m)
		}
	}

	// SetS3SecretPathForTest global override isolation
	restore := SetS3SecretPathForTest(storePath)
	defer restore()
	defaultStore := &S3SecretStore{}
	if _, _, ok := defaultStore.ResolveForDestination(CloudSyncConfig{
		Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
		Bucket:   "family-photos",
		Prefix:   "vault",
	}); !ok {
		t.Fatalf("expected global test override path to resolve stored credentials")
	}

	// Clear removes stored credential
	if err := store.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if stAfter := store.Status(matchingCloud); stAfter.Saved || stAfter.MatchesConfig {
		t.Fatalf("expected cleared status, got %+v", stAfter)
	}
}

func TestS3CredentialBundleEncryptDecrypt(t *testing.T) {
	cred := S3StoredCredential{
		Endpoint:        "https://oss-cn-shanghai.aliyuncs.com",
		Region:          "oss-cn-shanghai",
		Bucket:          "my-family-archive",
		Prefix:          "photos",
		AccessKeyID:     "unit-test-key-id",
		SecretAccessKey: "unit-test-secret",
		PermissionMode:  "backup_full",
		RAMUserName:     "homeroll-oss-my-family-archive-win",
		DeviceLabel:     "mom-windows",
	}

	// Short passphrase rejected
	if _, err := EncryptS3CredentialBundle(cred, "short7"); err == nil {
		t.Fatalf("expected error for passphrase < 8 chars")
	}

	raw, err := EncryptS3CredentialBundle(cred, "FamilyVault!2026")
	if err != nil {
		t.Fatalf("EncryptS3CredentialBundle failed: %v", err)
	}
	if strings.Contains(string(raw), cred.AccessKeyID) || strings.Contains(string(raw), cred.SecretAccessKey) {
		t.Fatalf("encrypted bundle must NOT contain plaintext AK or SK: %s", string(raw))
	}

	var env S3CredentialBundleEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.Format != S3CredentialBundleFormat || env.KDF != S3CredentialBundleKDF || env.Iterations != S3CredentialBundleIterations {
		t.Fatalf("unexpected envelope metadata: %+v", env)
	}
	if env.Bucket != cred.Bucket || env.DeviceLabel != "mom-windows" || env.PermissionMode != "backup_full" {
		t.Fatalf("unexpected envelope routing fields: %+v", env)
	}

	// Round-trip decrypt
	got, err := DecryptS3CredentialBundle(raw, "FamilyVault!2026")
	if err != nil {
		t.Fatalf("DecryptS3CredentialBundle failed: %v", err)
	}
	if got.AccessKeyID != cred.AccessKeyID || got.SecretAccessKey != cred.SecretAccessKey ||
		got.Bucket != cred.Bucket || got.Endpoint != cred.Endpoint || got.DeviceLabel != cred.DeviceLabel {
		t.Fatalf("decrypted credential mismatch: got=%+v want=%+v", got, cred)
	}

	// Wrong passphrase fails cleanly
	if _, err := DecryptS3CredentialBundle(raw, "WrongPassphrase!99"); err == nil {
		t.Fatalf("expected error on wrong passphrase")
	}

	// Tampered ciphertext fails GCM authentication
	ct, err := base64.StdEncoding.DecodeString(env.CiphertextB64)
	if err != nil {
		t.Fatal(err)
	}
	ct[0] ^= 0xff
	env.CiphertextB64 = base64.StdEncoding.EncodeToString(ct)
	tampered, _ := json.Marshal(env)
	if _, err := DecryptS3CredentialBundle(tampered, "FamilyVault!2026"); err == nil {
		t.Fatalf("expected error on tampered ciphertext")
	}

	// Tampered iterations below bound rejected
	var envBadIter S3CredentialBundleEnvelope
	_ = json.Unmarshal(raw, &envBadIter)
	envBadIter.Iterations = 1000
	badIterRaw, _ := json.Marshal(envBadIter)
	if _, err := DecryptS3CredentialBundle(badIterRaw, "FamilyVault!2026"); err == nil {
		t.Fatalf("expected error on weak iteration count")
	}
}
