package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
)

func TestFamilyArchiveRoundTrip(t *testing.T) {
	t.Run("cloud", func(t *testing.T) { familyArchiveRoundTrip(t, false, "gateway") })
	t.Run("dual", func(t *testing.T) { familyArchiveRoundTrip(t, true, "gateway") })
}
func TestLANArchiveRoundTrip(t *testing.T) {
	t.Run("cloud", func(t *testing.T) { familyArchiveRoundTrip(t, false, "lan") })
	t.Run("dual", func(t *testing.T) { familyArchiveRoundTrip(t, true, "lan") })
}
func TestSharedCloudArchiveRoundTrip(t *testing.T) {
	t.Run("cloud", func(t *testing.T) { familyArchiveRoundTrip(t, false, "shared") })
	t.Run("dual", func(t *testing.T) { familyArchiveRoundTrip(t, true, "shared") })
}
func familyArchiveRoundTrip(t *testing.T, dual bool, transport string) {
	local := transport != "gateway"
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	t.Setenv("ROLLMORI_GATEWAY_URL", "")
	dir := t.TempDir()
	var mu sync.Mutex
	objects := map[string][]byte{}
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if prefix := r.URL.Query().Get("prefix"); prefix != "" {
			fmt.Fprint(w, "<ListBucketResult>")
			for key, b := range objects {
				if strings.HasPrefix(key, prefix) {
					fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", key, len(b))
				}
			}
			fmt.Fprint(w, "</ListBucketResult>")
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/photos/")
		if r.Method == "PUT" {
			objects[key], _ = io.ReadAll(r.Body)
			return
		}
		data, ok := objects[key]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		if r.Method == "GET" {
			w.Write(data)
		}
	}))
	defer store.Close()
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fam, _, err := db.EnsureDefaultFamily()
	if err != nil {
		t.Fatal(err)
	}
	cloud := &domain.ArchiveCloud{Endpoint: store.URL, Bucket: "photos", Region: "test", Prefix: "ours", PathStyle: true}
	cfg := cloudConnection(cloud, "test-key", "test-secret")
	loc, err := connector.ArchiveS3Location(cfg)
	if err != nil {
		t.Fatal(err)
	}
	settings := domain.ArchiveConfig{TargetKind: domain.SourceS3OSS, Cloud: cloud, CloudLocation: loc}
	if dual {
		settings.TargetKind = domain.ArchiveBoth
		settings.TargetLocation = t.TempDir()
	}
	if _, err := db.SaveArchiveConfig(settings); err != nil {
		t.Fatal(err)
	}
	admin := strings.Repeat("a", 48)
	gw, err := connector.NewFamilyGateway(cfg, fam, admin, filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	tls := httptest.NewTLSServer(gw)
	defer tls.Close()
	s := New(db, nil)
	defer s.Close()
	s.SetMobileListenAddr("127.0.0.1:0")
	s.SetMobileInboxDir(filepath.Join(dir, "inbox"))
	if local {
		s.desktopSession.required = true
		s.desktopSession.count.Store(1)
	} else {
		s.family.origin = tls.URL
		s.family.client = tls.Client()
		s.family.admin = admin
	}
	vault := &connector.S3SecretStore{StorePath: filepath.Join(dir, "fake.json")}
	s.SetS3SecretStoreForTest(vault)
	if _, err := vault.Save(connector.S3StoredCredential{Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket, Prefix: cfg.Prefix, PathStyle: true, AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}); err != nil {
		t.Fatal(err)
	}
	invite := func(name, role string) mobile.PairingGrant {
		m, err := db.AddMember(name, role)
		if err != nil {
			t.Fatal(err)
		}
		var qr mobile.StartPairingResult
		mobileControlRequest(t, s, "POST", "/api/mobile/pairing/start", fmt.Sprintf(`{"member_id":%q}`, m.ID), 200, &qr)
		lan := s.MobileHandler()
		wrapper := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var fields map[string]any
			json.NewDecoder(r.Body).Decode(&fields)
			fields["family_access_v1"] = true
			b, _ := json.Marshal(fields)
			r.Body = io.NopCloser(bytes.NewReader(b))
			lan.ServeHTTP(w, r)
		})
		g := completeMobileInvite(t, wrapper, qr, "")
		if local {
			if g.MemberID != m.ID || g.FamilyAccess != nil || g.CloudCredentials != nil {
				t.Fatal("LAN must not distribute cloud grants")
			}
		} else if g.MemberID != m.ID || g.FamilyAccess == nil || g.FamilyAccess.CanUpload != (role == "member") || g.CloudCredentials != nil || g.FamilyAccess.Token == g.BearerToken {
			t.Fatal("bad device scope")
		}
		req := httptest.NewRequest("POST", "/api/v1/mobile/credentials/request", nil)
		req.Header.Set("Authorization", "Bearer "+g.BearerToken)
		res := httptest.NewRecorder()
		lan.ServeHTTP(res, req)
		if res.Code != 403 {
			t.Fatal("family accepted long-lived credentials")
		}
		return g
	}
	a, b, v := invite("A", "member"), invite("B", "member"), invite("visitor", "viewer")
	photo := makeTestJPEG(t, 81)
	digest := sha256Hex(photo)
	put := func(g mobile.PairingGrant, want int) {
		if local {
			req := httptest.NewRequest("POST", "/api/v1/mobile/ingest", bytes.NewReader(photo))
			req.Header.Set("Authorization", "Bearer "+g.BearerToken)
			req.Header.Set("X-HomeRoll-Filename", "test.jpg")
			req.Header.Set("X-HomeRoll-SHA256", digest)
			w := httptest.NewRecorder()
			s.MobileHandler().ServeHTTP(w, req)
			if w.Code != want && !(w.Code == 201 && want == 200) {
				t.Fatalf("LAN upload got %d want %d %s", w.Code, want, w.Body.String())
			}
			return
		}
		key := "ours/mobile-inbox/" + g.MemberID + "/" + g.DeviceID + "/2026/12/" + digest + "_test.jpg"
		req := httptest.NewRequest("PUT", "/v1/object?key="+url.QueryEscape(key), bytes.NewReader(photo))
		req.Header.Set("Authorization", "Bearer "+g.FamilyAccess.Token)
		req.Header.Set("X-Content-SHA256", digest)
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("upload got %d want %d", w.Code, want)
		}
	}
	put(a, 200)
	if transport != "shared" {
		put(b, 200)
	}
	put(v, 403)
	control := func(body string, code int) map[string]any {
		req := httptest.NewRequest("POST", "/api/mobile/family-inbox", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:41001"
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("control: %d %s", w.Code, w.Body.String())
		}
		var data map[string]any
		json.Unmarshal(w.Body.Bytes(), &data)
		return data
	}
	const check = `{"action":"check","confirm":true}`
	if transport == "shared" {
		s.family.inbox.wake = make(chan struct{}, 1)
		control(check, 409)
		// B uploads via OSS, A uses LAN. Neither an unshared writer's remote
		// folder nor a reader's folder belongs to this approval.
		for _, g := range []mobile.PairingGrant{a, b, v} {
			key := "ours/mobile-inbox/" + g.MemberID + "/" + g.DeviceID + "/2026/12/" + digest + "_test.jpg"
			mu.Lock()
			objects[key] = photo
			mu.Unlock()
		}
		old := control(`{"action":"preview"}`, 200)
		if old["count"] != float64(1) || old["shared_devices"] != float64(0) {
			t.Fatal(old)
		}
		viewer, _ := db.GetMobileDeviceByID(v.DeviceID)
		if s.recordSharedCloud(viewer, cfg) == nil {
			t.Fatal("viewer shared")
		}
		writer, _ := db.GetMobileDeviceByID(b.DeviceID)
		if err := s.recordSharedCloud(writer, cfg); err != nil {
			t.Fatal(err)
		}
		raw, _, _ := db.GetSetting(sharedInboxPrefix + writer.ID)
		if strings.Contains(raw, cfg.AccessKeyID) || strings.Contains(raw, cfg.SecretAccessKey) {
			t.Fatal("credential metadata persisted")
		}
		control(fmt.Sprintf(`{"action":"enable","confirm":true,"preview_id":%q}`, old["preview_id"]), 409)
	}
	result := control(`{"action":"preview"}`, 200)
	wantCount := 2
	wantAssets := 0
	if local {
		wantCount = 1
		wantAssets = 1
		if transport == "shared" {
			wantCount = 2
			if result["shared_devices"] != float64(1) {
				t.Fatal(result)
			}
		}
	}
	if result["count"] != float64(wantCount) || result["devices"] != float64(2) {
		t.Fatal(result)
	}
	control(`{"action":"enable","confirm":true,"preview_id":"stale"}`, 409)
	if assets, _ := db.ListAssets(10); len(assets) != wantAssets {
		t.Fatal("preview imported media")
	}
	enable := fmt.Sprintf(`{"action":"enable","confirm":true,"preview_id":%q}`, result["preview_id"])
	control(enable, 200)
	control(enable, 409)
	ctx := context.Background()
	p, err := s.inboxPolicy()
	if err != nil {
		t.Fatal(err)
	}
	dest, err := s.inboxDestination(p)
	if err != nil {
		t.Fatal(err)
	}
	if transport == "shared" {
		// Exercise the actual worker. Enabled and manual requests both go through
		// the same approved scope. An already queued request can't run twice.
		control(check, 409)
		worker, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.runFamilyInbox(worker) }()
		defer func() { stop(); <-done }()
		waitCheck := func(previous string) string {
			t.Helper()
			for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); {
				var status struct {
					Running, Failed bool
					Last            string `json:"last_success_at"`
				}
				mobileControlRequest(t, s, "GET", "/api/mobile/family-inbox", "", 200, &status)
				if status.Failed {
					t.Fatal("approved check failed")
				}
				if !status.Running && status.Last != "" && status.Last != previous {
					if _, err := time.Parse(time.RFC3339Nano, status.Last); err != nil {
						t.Fatal(err)
					}
					return status.Last
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("family archive worker did not complete")
			return ""
		}
		first := waitCheck("")
		control(`{"action":"check"}`, 409)
		s.ioSem <- struct{}{}
		control(check, 409)
		<-s.ioSem
		if control(check, 202)["queued"] != true {
			t.Fatal("not queued")
		}
		waitCheck(first)
	} else {
		if err = s.importFamilyInbox(ctx, p, dest); err != nil {
			t.Fatal(err)
		}
		if err = s.archiveFamilyInbox(ctx, p, dest); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.importFamilyInbox(ctx, p, dest); err != nil {
		t.Fatal(err)
	}
	if dual {
		stats, err := db.GetArchiveConfig()
		if err != nil || stats.BothArchivedCount != 1 {
			t.Fatalf("dual archive: %d %v", stats.BothArchivedCount, err)
		}
	}
	origins, err := db.MobileOrigins(fam)
	if err != nil || len(origins) != 2 {
		t.Fatalf("origins: %v %v", origins, err)
	}
	assets, _ := db.ListAssets(10)
	if len(assets) != 1 {
		t.Fatal("expected one asset")
	}
	mu.Lock()
	archived := 0
	var index struct {
		Origins map[string][]ledger.MobileOrigin `json:"origins"`
	}
	for key, body := range objects {
		if strings.HasSuffix(key, "/desktop.json") {
			json.Unmarshal(body, &index)
		}
		if strings.HasPrefix(key, "ours/homeroll-archive/") && bytes.Equal(body, photo) {
			archived++
		}
	}
	mu.Unlock()
	if len(index.Origins[digest]) != 2 {
		t.Fatalf("cloud provenance missing: %+v", index)
	}
	if archived != 1 {
		t.Fatalf("expected one verified archive, got %d", archived)
	}
	if transport == "shared" {
		invite("C", "member")
		control(check, 409)
	}
	control(`{"action":"disable","confirm":true}`, 200)
	if transport == "shared" {
		control(check, 409)
		var status map[string]any
		mobileControlRequest(t, s, "GET", "/api/mobile/family-inbox", "", 200, &status)
		if status["enabled"] != false || status["running"] != false || status["last_success_at"] != nil {
			t.Fatal(status)
		}
	}
	if local {
		mobileControlRequest(t, s, "POST", "/api/mobile/devices/revoke", fmt.Sprintf(`{"device_id":%q}`, a.DeviceID), 200, nil)
		put(a, 401)
		return
	}
	old := s.family.client
	s.family.client = nil
	mobileControlRequest(t, s, "POST", "/api/mobile/devices/revoke", fmt.Sprintf(`{"device_id":%q}`, a.DeviceID), 502, nil)
	s.family.client = old
	s.reconcileFamily(ctx)
	put(a, 401)
	put(b, 200)
}
