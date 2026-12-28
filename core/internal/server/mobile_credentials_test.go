package server

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/mobile"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func TestMobileCredentialApproval(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	srv.SetMobileListenAddr("127.0.0.1:47892")
	store := &connector.S3SecretStore{StorePath: filepath.Join(t.TempDir(), "vault.json")}
	srv.SetS3SecretStoreForTest(store)
	const token = "fixture-phone-token"
	dev, err := db.CreateMobileDevice("phone", "", "", "", "ios", "1", token)
	if err != nil {
		t.Fatal(err)
	}
	cloud := &domain.ArchiveCloud{Endpoint: "https://cloud.example", Region: "test-region", Bucket: "photos", Prefix: "family"}
	save := func() {
		t.Helper()
		loc, err := connector.ArchiveS3Location(cloudConnection(cloud, "", ""))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceS3OSS, Cloud: cloud, CloudLocation: loc}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	const id, secret = "fixture-key-id", "fixture-key-secret"
	if _, err := store.Save(connector.S3StoredCredential{Endpoint: cloud.Endpoint, Bucket: cloud.Bucket, Region: cloud.Region, Prefix: cloud.Prefix, AccessKeyID: id, SecretAccessKey: secret}); err != nil {
		t.Fatal(err)
	}
	lan, desk := srv.MobileHandler(), srv.Handler()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	body, _ := json.Marshal(map[string]string{"mobile_pubkey": pub, "device_name": "spoofed", "purpose": "cloud_credentials"})
	check := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("want %d got %d", want, w.Code)
		}
		for _, v := range []string{id, secret, token, "secret_access_key", "access_key_id"} {
			if strings.Contains(w.Body.String(), v) {
				t.Fatal("raw credential in response")
			}
		}
	}
	request := func(path, auth string, want int) (mobile.DiscoveryRequestResult, string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/v1/mobile/"+path+"/request", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		lan.ServeHTTP(w, r)
		check(w, want)
		var result mobile.DiscoveryRequestResult
		if want != 201 {
			return result, ""
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		raw, _ := base64.RawURLEncoding.DecodeString(result.DesktopPubKey)
		peer, err := ecdh.X25519().NewPublicKey(raw)
		if err != nil {
			t.Fatal(err)
		}
		shared, err := priv.ECDH(peer)
		if err != nil {
			t.Fatal(err)
		}
		return result, mobile.ComputeSASCode(shared, result.RequestID)
	}
	const approvePath = "/api/mobile/discovery/approve"
	approve := func(res mobile.DiscoveryRequestResult, code string, want int) {
		t.Helper()
		data := map[string]any{"request_id": res.RequestID, "confirm_credentials": code != "", "sas_code": code}
		check(doJSONReq(t, lan, http.MethodPost, approvePath, data, ""), 404)
		check(doJSONReq(t, desk, http.MethodPost, approvePath, data, "https://evil.invalid"), 403)
		check(doJSONReq(t, desk, http.MethodPost, approvePath, data, ""), want)
	}
	poll := func(res mobile.DiscoveryRequestResult, want string) mobile.DiscoveryStatusResponse {
		t.Helper()
		w := doJSONReq(t, lan, "GET", "/api/v1/mobile/discovery/status?request_id="+res.RequestID, nil, "")
		check(w, 200)
		var result mobile.DiscoveryStatusResponse
		if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Status != want || (want != "approved" && result.Ciphertext != "") {
			t.Fatal("unexpected poll status")
		}
		return result
	}
	request("credentials", "invalid", 401)
	res, code := request("credentials", token, 201)
	status := doJSONReq(t, desk, "GET", "/api/mobile/status", nil, "")
	check(status, 200)
	var pending struct {
		Requests []mobile.PendingDiscoveryView `json:"pending_requests"`
	}
	if json.Unmarshal(status.Body.Bytes(), &pending) != nil || len(pending.Requests) != 1 {
		t.Fatal("missing pending request")
	}
	v := pending.Requests[0]
	if v.Purpose != "cloud_credentials" || v.CloudTarget != "photos/family" || v.SASCode != "" || v.DeviceName != "phone" {
		t.Fatal("bad credential preview")
	}
	approve(res, "", 409)
	approve(res, "wrong", 403)
	approve(res, code, 409)
	poll(res, "rejected")
	res, code = request("credentials", token, 201)
	approve(res, strings.ReplaceAll(code, "-", ""), 200)
	grant, err := mobile.DecryptDiscoveryGrant(priv, res, poll(res, "approved"))
	if err != nil {
		t.Fatal(err)
	}
	c := grant.CloudCredentials
	if c == nil || c.SecretAccessKey != secret || c.AccessKeyID != id || c.Prefix != "family" || c.Bucket != "photos" || grant.DeviceID != dev.ID || grant.FamilyID != dev.FamilyID || grant.BearerToken != "" {
		t.Fatal("incorrect encrypted grant")
	}
	if devices, err := db.ListMobileDevices(); err != nil || len(devices) != 1 {
		t.Fatal("unexpected new device")
	}
	ordinary, sas := request("discovery", token, 201)
	approve(ordinary, sas, 409)
	approve(ordinary, "", 200)
	normal, err := mobile.DecryptDiscoveryGrant(priv, ordinary, poll(ordinary, "approved"))
	if err != nil || normal.CloudCredentials != nil || normal.BearerToken == "" {
		t.Fatal("ordinary pairing changed")
	}
	changed, code := request("credentials", token, 201)
	cloud.Prefix = "changed"
	save()
	approve(changed, code, 409)
	poll(changed, "rejected")
	cloud.Prefix = "family"
	save()
	revoked, code := request("credentials", token, 201)
	if err := db.RevokeMobileDevice(dev.ID); err != nil {
		t.Fatal(err)
	}
	approve(revoked, code, 409)
	poll(res, "rejected")
	request("credentials", token, 401)
}
