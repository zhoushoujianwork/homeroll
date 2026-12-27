package server

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/mobile"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

type mobileControlStatus struct {
	Available bool                  `json:"available"`
	Enabled   bool                  `json:"enabled"`
	Running   bool                  `json:"running"`
	Host      string                `json:"host"`
	Port      int                   `json:"port"`
	Devices   []ledger.MobileDevice `json:"devices"`
}

func mobileControlRequest(t *testing.T, srv *Server, method, route, body string, code int, out any) {
	t.Helper()
	req := httptest.NewRequest(method, route, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:41000"
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != code {
		t.Fatalf("%s %s status=%d, want %d: %s", method, route, res.Code, code, res.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(res.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s decode: %v", method, route, err)
		}
	}
}

func readMobileControlStatus(t *testing.T, srv *Server) mobileControlStatus {
	t.Helper()
	var status mobileControlStatus
	mobileControlRequest(t, srv, http.MethodGet, "/api/mobile/status", "", http.StatusOK, &status)
	return status
}

func TestMobileListenerControlPersistsAndKeepsDeviceGrants(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	events, unsubscribe := hub.Subscribe()
	defer unsubscribe()
	hasListenerEvent := func() bool {
		for {
			select {
			case event := <-events:
				if event.Type == "mobile_listener_changed" {
					return true
				}
			default:
				return false
			}
		}
	}
	srv := New(db, hub)
	defer srv.Close()
	if status := readMobileControlStatus(t, srv); !status.Available || status.Enabled || status.Running {
		t.Fatalf("unexpected new ledger state: %+v", status)
	}

	var enabled struct{ Enabled bool }
	mobileControlRequest(t, srv, http.MethodPost, "/api/mobile/listener", `{"enabled":true}`, http.StatusOK, &enabled)
	if !enabled.Enabled || !hasListenerEvent() {
		t.Fatal("expected an explicit enable and listener event")
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := New(db, hub)
	defer restarted.Close()
	status := readMobileControlStatus(t, restarted)
	if !status.Enabled || !status.Running || len(status.Devices) != 0 {
		t.Fatalf("explicit enable must auto-start without devices: %+v", status)
	}

	dev, err := db.CreateMobileDevice("Paired Phone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.1.0", "paired-token")
	if err != nil {
		t.Fatal(err)
	}
	var code mobile.StartPairingResult
	mobileControlRequest(t, restarted, http.MethodPost, "/api/mobile/pairing/start", "", http.StatusOK, &code)
	lanURL := fmt.Sprintf("http://%s:%d", status.Host, status.Port)
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Post(lanURL+"/api/mobile/listener", "application/json", strings.NewReader(`{"enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("LAN exposed mobile listener admin endpoint: %d", resp.StatusCode)
	}

	mobileControlRequest(t, restarted, http.MethodPost, "/api/mobile/listener", `{"enabled":false}`, http.StatusOK, &enabled)
	if enabled.Enabled || !hasListenerEvent() {
		t.Fatal("expected an explicit disable and listener event")
	}
	status = readMobileControlStatus(t, restarted)
	if status.Enabled || status.Running || len(status.Devices) != 1 || status.Devices[0].ID != dev.ID {
		t.Fatalf("disable should close LAN and keep the device: %+v", status)
	}
	resp, err = client.Get(lanURL + "/api/v1/mobile/ping")
	if err == nil {
		resp.Body.Close()
		t.Fatal("old LAN address is still accepting requests")
	}
	mobileControlRequest(t, restarted, http.MethodPost, "/api/mobile/pairing/start", "", http.StatusConflict, nil)

	// Re-enabling on the same Core must not revive a previously shown code.
	mobileControlRequest(t, restarted, http.MethodPost, "/api/mobile/listener", `{"enabled":true}`, http.StatusOK, nil)
	status = readMobileControlStatus(t, restarted)
	lanURL = fmt.Sprintf("http://%s:%d", status.Host, status.Port)
	resp, err = client.Post(lanURL+"/api/v1/mobile/pairing/complete", "application/json",
		strings.NewReader(fmt.Sprintf(`{"session_id":%q,"mobile_pubkey":"unused"}`, code.SessionID)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("abandoned code still active after re-enable: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, lanURL+"/api/v1/mobile/ping", nil)
	req.Header.Set("Authorization", "Bearer paired-token")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ping struct{ Authenticated bool }
	err = json.NewDecoder(resp.Body).Decode(&ping)
	resp.Body.Close()
	if err != nil || !ping.Authenticated {
		t.Fatalf("previous device grant stopped working after re-enable: %+v %v", ping, err)
	}

	mobileControlRequest(t, restarted, http.MethodPost, "/api/mobile/listener", `{"enabled":false}`, http.StatusOK, nil)
	if err := restarted.Close(); err != nil {
		t.Fatal(err)
	}
	disabled := New(db, hub)
	defer disabled.Close()
	status = readMobileControlStatus(t, disabled)
	if status.Enabled || status.Running || len(status.Devices) != 1 {
		t.Fatalf("explicit disable was lost after restart: %+v", status)
	}
}

func TestMobileListenerControlRejectsRemoteCallerAndHonorsEnvironment(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "disabled")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, nil)
	defer srv.Close()
	if status := readMobileControlStatus(t, srv); status.Available || status.Enabled || status.Running {
		t.Fatalf("environment override was ignored: %+v", status)
	}
	mobileControlRequest(t, srv, http.MethodPost, "/api/mobile/listener", `{"enabled":true}`, http.StatusForbidden, nil)
	mobileControlRequest(t, srv, http.MethodPost, "/api/mobile/listener", `{}`, http.StatusBadRequest, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/mobile/listener", strings.NewReader(`{"enabled":false}`))
	req.RemoteAddr = "192.0.2.10:49701"
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("remote admin request accepted: %d", res.Code)
	}
}

func TestMobileListenerControlDoesNotPersistFailedStart(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	t.Setenv("HOMEROLL_MOBILE_ADDR", blocker.Addr().String())
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, nil)
	defer srv.Close()
	mobileControlRequest(t, srv, http.MethodPost, "/api/mobile/listener", `{"enabled":true}`, http.StatusInternalServerError, nil)
	if status := readMobileControlStatus(t, srv); !status.Available || status.Running || status.Enabled {
		t.Fatalf("failed start changed desired state: %+v", status)
	}
}
