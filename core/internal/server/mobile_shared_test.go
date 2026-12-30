package server

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
)

func TestMobileSharedInvitation(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	t.Setenv("ROLLMORI_GATEWAY_URL", "")
	dir := t.TempDir()
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, nil)
	defer s.Close()
	s.SetMobileListenAddr("127.0.0.1:0")
	s.SetMobileInboxDir(dir)
	store := &connector.S3SecretStore{StorePath: filepath.Join(dir, "vault.json")}
	s.SetS3SecretStoreForTest(store)
	writer, err := db.AddMember("writer", "member")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := db.AddMember("viewer", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	const keyID = "dummy-shared-id"
	const secret = "dummy-shared-secret"
	check := func(res *httptest.ResponseRecorder, code int) {
		t.Helper()
		if res.Code != code {
			t.Fatalf("want status %d got %d", code, res.Code)
		}
		for _, token := range []string{keyID, secret, "access_key_id", "secret_access_key", "cloud_credentials"} {
			if strings.Contains(res.Body.String(), token) {
				t.Fatal("unsealed credentials in HTTP response")
			}
		}
	}
	cloud := &domain.ArchiveCloud{Endpoint: "https://storage.example", Bucket: "photos", Prefix: "ours", Region: "test"}
	save := func(secretValue string) {
		t.Helper()
		loc, err := connector.ArchiveS3Location(cloudConnection(cloud, "", ""))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceS3OSS, Cloud: cloud, CloudLocation: loc}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Save(connector.S3StoredCredential{Endpoint: cloud.Endpoint, Bucket: cloud.Bucket, Prefix: cloud.Prefix, Region: cloud.Region, PathStyle: cloud.PathStyle, AccessKeyID: keyID, SecretAccessKey: secretValue}); err != nil {
			t.Fatal(err)
		}
	}
	const route = "/api/mobile/pairing/start"
	start := func(member string, share bool, code int) mobile.StartPairingResult {
		t.Helper()
		fields := map[string]any{}
		if member != "" {
			fields["member_id"] = member
		}
		if share {
			fields["share_cloud"] = true
		}
		body, _ := json.Marshal(fields)
		req := httptest.NewRequest("POST", route, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:40100"
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		check(res, code)
		var qr mobile.StartPairingResult
		if code == 200 && (json.Unmarshal(res.Body.Bytes(), &qr) != nil || qr.ShareCloud != share || qr.MemberID != member) {
			t.Fatal("invitation did not match desktop selection")
		}
		return qr
	}
	start(writer.ID, true, 422)
	save(secret)
	start(viewer.ID, true, 422)
	start("", true, 400)
	req := httptest.NewRequest("POST", route, strings.NewReader(fmt.Sprintf(`{"member_id":%q,"share_cloud":true}`, writer.ID)))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.168.1.2:40100"
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	check(res, 403)
	res = httptest.NewRecorder()
	s.MobileHandler().ServeHTTP(res, req)
	check(res, 404)
	if readMobileControlStatus(t, s).Running {
		t.Fatal("rejected invitation opened mobile port")
	}

	redeem := func(qr mobile.StartPairingResult, mode string, code int, shared bool) {
		t.Helper()
		payload, err := mobile.ParsePairingURI(qr.URI)
		if err != nil {
			t.Fatal(err)
		}
		priv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		pub := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
		nonce, err := base64.RawURLEncoding.DecodeString(payload.Nonce)
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, nonce)
		fmt.Fprintf(mac, "rollmori-shared-cloud-v1\n%s\n%s", payload.SessionID, pub)
		proof := hex.EncodeToString(mac.Sum(nil))
		switch mode {
		case "missing":
			proof = ""
		case "mismatch":
			proof = strings.Repeat("0", 64)
		case "uppercase":
			proof = strings.ToUpper(proof)
		}
		fields := map[string]any{"session_id": payload.SessionID, "mobile_pubkey": pub, "device_name": "iPhone", "member_id": writer.ID, "family_access_v1": true, "shared_cloud_v1": mode != "unsupported", "shared_cloud_proof": proof, "share_cloud": true}
		raw, _ := json.Marshal(fields)
		complete := func(want int) *httptest.ResponseRecorder {
			t.Helper()
			r := httptest.NewRequest("POST", "/api/v1/mobile/pairing/complete", bytes.NewReader(raw))
			w := httptest.NewRecorder()
			s.MobileHandler().ServeHTTP(w, r)
			check(w, want)
			return w
		}
		w := complete(code)
		if code != 200 {
			return
		}
		complete(410)
		var encrypted mobile.EncryptedPairingResponse
		if err := json.Unmarshal(w.Body.Bytes(), &encrypted); err != nil {
			t.Fatal(err)
		}
		grant, err := mobile.DecryptPairingGrant(priv, payload, encrypted)
		if err != nil {
			t.Fatal(err)
		}
		if grant.MemberID != qr.MemberID || grant.FamilyAccess != nil || grant.SharedCloudV1 != shared || (grant.CloudCredentials != nil) != shared {
			t.Fatalf("wrong grant for %s", mode)
		}
		if shared {
			c := grant.CloudCredentials
			if c.Endpoint != cloud.Endpoint || c.Bucket != cloud.Bucket || c.Prefix != cloud.Prefix || c.Region != cloud.Region || c.AccessKeyID != keyID || c.SecretAccessKey != secret {
				t.Fatal("credential mismatch")
			}
		}
		marked, ok, err := db.GetSetting(sharedInboxPrefix + grant.DeviceID)
		if err != nil || ok != shared || strings.Contains(marked, keyID) || strings.Contains(marked, secret) {
			t.Fatal("incorrect shared inbox registry")
		}
		w = httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/mobile/status?pairing_session_id="+payload.SessionID, nil))
		check(w, 200)
		var outcome struct {
			Name   string `json:"paired_device_name"`
			Shared *bool  `json:"paired_shared_cloud"`
		}
		if json.Unmarshal(w.Body.Bytes(), &outcome) != nil || outcome.Name != grant.DeviceName || outcome.Shared == nil || *outcome.Shared != shared {
			t.Fatalf("status did not match encrypted grant for %s", mode)
		}
		w = httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/mobile/status", nil))
		check(w, 200)
		if strings.Contains(w.Body.String(), "paired_shared_cloud") {
			t.Fatal("general status exposed a pairing result")
		}
	}
	redeem(start(writer.ID, true, 200), "valid", 200, true)
	redeem(start(writer.ID, false, 200), "regular", 200, false)
	redeem(start("", false, 200), "generic", 200, false)
	for _, mode := range []string{"missing", "mismatch", "uppercase", "unsupported"} {
		redeem(start(writer.ID, true, 200), mode, 200, false)
	}
	old := start(writer.ID, true, 200)
	start(writer.ID, false, 200)
	redeem(old, "superseded", 410, false)
	old = start(writer.ID, true, 200)
	save(secret + "changed")
	redeem(old, "rotated", 200, false)
	save(secret)
	old = start(writer.ID, true, 200)
	cloud.Prefix = "other"
	save(secret)
	redeem(old, "changed-destination", 200, false)
	cloud.Endpoint = "http://127.0.0.1:9800"
	cloud.PathStyle = true
	save(secret)
	start(writer.ID, true, 422)
}
