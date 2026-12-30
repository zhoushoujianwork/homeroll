package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestDesktopSessionLifetime(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	t.Setenv("ROLLMORI_GATEWAY_URL", "https://example.invalid")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SetSetting(mobileListenerSettingKey, "true"); err != nil {
		t.Fatal(err)
	}
	s := NewDesktopServer(db, nil, nil)
	defer s.Close()
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	check := func(n int32, running bool) {
		t.Helper()
		for limit := time.Now().Add(5 * time.Second); time.Now().Before(limit); {
			if s.desktopSession.count.Load() == n && readMobileControlStatus(t, s).Running == running {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected %d sessions, running=%v", n, running)
	}
	open := func() *http.Response {
		t.Helper()
		resp, err := http.Post(h.URL+"/api/mobile/desktop-session", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		return resp
	}
	check(0, false)
	if s.family.origin != "" {
		t.Fatal("desktop loaded external gateway")
	}
	if _, _, err = s.EnsureMobileListener(); err == nil {
		t.Fatal("unattended bind")
	}
	a := open()
	defer a.Body.Close()
	check(1, true)
	b := open()
	defer b.Body.Close()
	a.Body.Close()
	check(1, true)
	b.Body.Close()
	check(0, false)
	c := open()
	defer c.Body.Close()
	check(1, true)
	mobileControlRequest(t, s, "POST", "/api/mobile/listener", `{"enabled":false}`, 200, nil)
	c.Body.Close()
	check(0, false)
	d := open()
	defer d.Body.Close()
	check(1, false)
}
