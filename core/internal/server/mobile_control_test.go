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
	OnlineCount int                   `json:"online_count"`
	Available   bool                  `json:"available"`
	Enabled     bool                  `json:"enabled"`
	Running     bool                  `json:"running"`
	Host        string                `json:"host"`
	Port        int                   `json:"port"`
	LastError   string                `json:"last_error"`
	Devices     []ledger.MobileDevice `json:"devices"`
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
	if status := readMobileControlStatus(t, srv); !status.Available || status.Running || status.Enabled || status.LastError == "" {
		t.Fatalf("failed start changed desired state or missed last_error: %+v", status)
	}
}

func withMobileRetryDelays(t *testing.T, delays []time.Duration) {
	t.Helper()
	prev := mobileAutoStartRetryDelays
	mobileAutoStartRetryDelays = delays
	t.Cleanup(func() {
		mobileAutoStartRetryDelays = prev
	})
}

func waitForMobileListenerChanged(t *testing.T, events <-chan hruntime.Event, timeout time.Duration) hruntime.Event {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-events:
			if ev.Type == "mobile_listener_changed" {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out after %v waiting for mobile_listener_changed event", timeout)
		}
	}
}

func assertStatusOmitsLastError(t *testing.T, srv *Server) {
	t.Helper()
	var raw map[string]any
	mobileControlRequest(t, srv, http.MethodGet, "/api/mobile/status", "", http.StatusOK, &raw)
	if val, exists := raw["last_error"]; exists {
		t.Fatalf("expected last_error to be omitted when running/clean, got %v", val)
	}
}

func TestMobileListenerAutoStartRecoversFromTransientPortConflict(t *testing.T) {
	shortDelays := []time.Duration{
		20 * time.Millisecond,
		20 * time.Millisecond,
		40 * time.Millisecond,
		40 * time.Millisecond,
		80 * time.Millisecond,
		80 * time.Millisecond,
		150 * time.Millisecond,
	}

	t.Run("paired_device_auto_start", func(t *testing.T) {
		withMobileRetryDelays(t, shortDelays)

		blocker, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		blockerClosed := false
		defer func() {
			if !blockerClosed {
				_ = blocker.Close()
			}
		}()
		t.Setenv("HOMEROLL_MOBILE_ADDR", blocker.Addr().String())

		db, err := ledger.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		if _, err := db.CreateMobileDevice("Family iPhone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.1.0", "token-1"); err != nil {
			t.Fatal(err)
		}

		hub := hruntime.NewHub()
		events, unsubscribe := hub.Subscribe()
		defer unsubscribe()

		srv := New(db, hub)
		defer srv.Close()

		status := readMobileControlStatus(t, srv)
		if !status.Available || !status.Enabled || status.Running || !strings.Contains(status.LastError, "listen mobile LAN") {
			t.Fatalf("expected blocked auto-start with last_error, got %+v", status)
		}

		if err := blocker.Close(); err != nil {
			t.Fatal(err)
		}
		blockerClosed = true

		ev := waitForMobileListenerChanged(t, events, 2*time.Second)
		if ev.Actor != "core" {
			t.Fatalf("expected recovery event actor=core, got %q", ev.Actor)
		}

		status = readMobileControlStatus(t, srv)
		if !status.Available || !status.Enabled || !status.Running || status.LastError != "" {
			t.Fatalf("expected recovered running state without last_error, got %+v", status)
		}
		assertStatusOmitsLastError(t, srv)

		client := &http.Client{Timeout: time.Second}
		resp, err := client.Get(fmt.Sprintf("http://%s:%d/api/v1/mobile/ping", status.Host, status.Port))
		if err != nil {
			t.Fatalf("recovered LAN listener unreachable: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("recovered LAN ping status=%d, want 200", resp.StatusCode)
		}
	})

	t.Run("start_if_allowed_unconfigured_db", func(t *testing.T) {
		withMobileRetryDelays(t, shortDelays)

		blocker, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		blockerClosed := false
		defer func() {
			if !blockerClosed {
				_ = blocker.Close()
			}
		}()
		t.Setenv("HOMEROLL_MOBILE_ADDR", blocker.Addr().String())

		db, err := ledger.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		hub := hruntime.NewHub()
		events, unsubscribe := hub.Subscribe()
		defer unsubscribe()

		srv := New(db, hub)
		defer srv.Close()

		host, port, started, err := srv.StartMobileListenerIfAllowed()
		if err == nil || started || host != "" || port != 0 {
			t.Fatalf("expected StartMobileListenerIfAllowed failure on blocked port, got host=%q port=%d started=%v err=%v", host, port, started, err)
		}

		status := readMobileControlStatus(t, srv)
		if !status.Available || status.Running || !strings.Contains(status.LastError, "listen mobile LAN") {
			t.Fatalf("expected blocked status with last_error, got %+v", status)
		}

		if err := blocker.Close(); err != nil {
			t.Fatal(err)
		}
		blockerClosed = true

		ev := waitForMobileListenerChanged(t, events, 2*time.Second)
		if ev.Actor != "core" {
			t.Fatalf("expected recovery event actor=core, got %q", ev.Actor)
		}

		status = readMobileControlStatus(t, srv)
		if !status.Available || !status.Enabled || !status.Running || status.LastError != "" {
			t.Fatalf("expected recovered running state without last_error, got %+v", status)
		}
		assertStatusOmitsLastError(t, srv)
	})
}

func TestStartMobileListenerIfAllowedRespectsExplicitDisable(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.CreateMobileDevice("Paired Phone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.1.0", "token-disabled"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(mobileListenerSettingKey, "false"); err != nil {
		t.Fatal(err)
	}

	srv := New(db, nil)
	defer srv.Close()

	host, port, started, err := srv.StartMobileListenerIfAllowed()
	if err != nil || started || host != "" || port != 0 {
		t.Fatalf("expected explicit disable to skip start cleanly, got host=%q port=%d started=%v err=%v", host, port, started, err)
	}

	status := readMobileControlStatus(t, srv)
	if !status.Available || status.Enabled || status.Running || status.LastError != "" {
		t.Fatalf("explicit disable should stay stopped without error: %+v", status)
	}
	assertStatusOmitsLastError(t, srv)
}

func TestMobileListenerDisableLanEnvVar(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	t.Setenv("HOMEROLL_MOBILE_DISABLE_LAN", "1")

	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.CreateMobileDevice("Paired Phone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.1.0", "token-env-disabled"); err != nil {
		t.Fatal(err)
	}

	srv := New(db, nil)
	defer srv.Close()

	status := readMobileControlStatus(t, srv)
	if status.Available || status.Enabled || status.Running || status.LastError != "" {
		t.Fatalf("HOMEROLL_MOBILE_DISABLE_LAN=1 must mark unavailable and stopped: %+v", status)
	}

	host, port, started, err := srv.StartMobileListenerIfAllowed()
	if err != nil || started || host != "" || port != 0 {
		t.Fatalf("StartMobileListenerIfAllowed must skip when HOMEROLL_MOBILE_DISABLE_LAN=1, got host=%q port=%d started=%v err=%v", host, port, started, err)
	}

	mobileControlRequest(t, srv, http.MethodPost, "/api/mobile/listener", `{"enabled":true}`, http.StatusForbidden, nil)
}

func TestMobileListenerCloseCancelsInFlightRetry(t *testing.T) {
	t.Run("long_backoff_cancelled_promptly", func(t *testing.T) {
		withMobileRetryDelays(t, []time.Duration{10 * time.Second, 20 * time.Second})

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
		if _, _, started, err := srv.StartMobileListenerIfAllowed(); err == nil || started {
			t.Fatalf("expected blocked start, got started=%v err=%v", started, err)
		}

		if status := readMobileControlStatus(t, srv); status.Running || status.LastError == "" {
			t.Fatalf("expected blocked state with last_error, got %+v", status)
		}

		start := time.Now()
		if err := srv.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Fatalf("Close took %v waiting on cancelled retry goroutine", elapsed)
		}
		if _, _, _, _, _, lastErr := srv.mobileStatusSnapshotWithError(); lastErr != "" {
			t.Fatalf("expected Close to clear mobileLastError, got %q", lastErr)
		}
	})

	t.Run("rapid_ticks_cancelled_without_race", func(t *testing.T) {
		rapid := make([]time.Duration, 40)
		for i := range rapid {
			rapid[i] = 2 * time.Millisecond
		}
		withMobileRetryDelays(t, rapid)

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
		_, _, _, _ = srv.StartMobileListenerIfAllowed()
		time.Sleep(15 * time.Millisecond)
		if err := srv.Close(); err != nil {
			t.Fatalf("Close failed during active retry ticks: %v", err)
		}
	})
}

func TestMobileEventsPresence(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := hruntime.NewHub()
	srv := New(db, hub)
	defer srv.Close()
	host, port, err := srv.EnsureMobileListener()
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"first", "second"} {
		if _, err := db.CreateMobileDevice(token, "", "", "", "ios", "", token); err != nil {
			t.Fatal(err)
		}
	}
	events, unsubscribe := hub.Subscribe()
	defer unsubscribe()
	open := func(token string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://%s:%d/api/v1/mobile/events", host, port), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != http.StatusOK {
			t.Fatal(resp.Status)
		}
		return resp
	}
	check := func(want int, changed bool) {
		t.Helper()
		if changed {
			select {
			case ev := <-events:
				if ev.Type != "mobile_presence_changed" {
					t.Fatalf("unexpected event %s", ev.Type)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("missing presence event")
			}
		}
		if got := readMobileControlStatus(t, srv).OnlineCount; got != want {
			t.Fatalf("online_count=%d want %d", got, want)
		}
		select {
		case ev := <-events:
			t.Fatalf("unexpected extra event %s", ev.Type)
		default:
		}
	}
	check(0, false)
	a := open("first")
	check(1, true)
	duplicate := open("first")
	check(1, false)
	b := open("second")
	check(2, true)
	a.Body.Close()
	b.Body.Close()
	check(1, true)
	duplicate.Body.Close()
	check(0, true)
}
