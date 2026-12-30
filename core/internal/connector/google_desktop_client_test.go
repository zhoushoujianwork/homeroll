package connector

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const installedClient = `{"installed":{"client_id":"desktop.apps.googleusercontent.com","client_secret":"desktop-private","token_uri":"https://example.invalid/"}}`

func desktopTestStore(t *testing.T) *GoogleSecretStore {
	t.Helper()
	t.Setenv(desktopClientEnv, "")
	t.Setenv("HOMEROLL_VERIFY_HIDDEN", "")
	original := bundledGoogleDesktopClient
	bundledGoogleDesktopClient = installedClient
	t.Cleanup(func() { bundledGoogleDesktopClient = original })
	return &GoogleSecretStore{StorePath: filepath.Join(t.TempDir(), "account.json")}
}

func assertClientStatus(t *testing.T, store *GoogleSecretStore, source string, available, connected bool) {
	t.Helper()
	status := BuildGooglePhotosStatus(nil, store, "")
	if status.ClientSource != source || status.AppClientAvailable != available || status.Connected != connected || status.Configured != (source != "none") {
		t.Fatalf("source=%q available=%t configured=%t connected=%t", status.ClientSource, status.AppClientAvailable, status.Configured, status.Connected)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"desktop-private", "desktop.apps.googleusercontent.com", "fake-access", "fake-refresh", "sensitive-path"} {
		if strings.Contains(string(raw), value) {
			t.Fatal("status exposed confidential data")
		}
	}
}

func TestGoogleDesktopOAuthAndRefresh(t *testing.T) {
	store := desktopTestStore(t)
	assertClientStatus(t, store, "app", true, false)
	if _, err := os.Stat(store.StorePath); !os.IsNotExist(err) {
		t.Fatal("checking status wrote credentials")
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/userinfo" {
			fmt.Fprint(w, `{"email":"test@example.org"}`)
			return
		}
		if r.FormValue("client_id") != "desktop.apps.googleusercontent.com" || r.FormValue("client_secret") != "desktop-private" {
			t.Error("missing installed credentials")
		}
		switch r.FormValue("grant_type") {
		case "authorization_code":
			fmt.Fprint(w, `{"access_token":"fake-access","refresh_token":"fake-refresh","expires_in":30}`)
		case "refresh_token":
			if r.FormValue("refresh_token") != "fake-refresh" {
				t.Error("missing refresh token")
			}
			fmt.Fprint(w, `{"access_token":"fake-access-2","expires_in":3600}`)
		default:
			t.Error("unexpected grant")
		}
	}))
	defer mock.Close()
	ep := GoogleOAuthEndpoints{TokenURL: mock.URL + "/token", UserInfoURL: mock.URL + "/userinfo"}
	session, err := StartGoogleOAuthFlow(store, ep, false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	u, err := url.Parse(session.AuthURL)
	if err != nil || u.Query().Get("client_id") != "desktop.apps.googleusercontent.com" || strings.Contains(session.AuthURL, "desktop-private") {
		t.Fatal("invalid authorization URL")
	}
	w := httptest.NewRecorder()
	session.handleCallback(w, httptest.NewRequest("GET", session.RedirectURI+"?state="+session.State+"&code=approved", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("callback status %d", w.Code)
	}
	reopened := &GoogleSecretStore{StorePath: store.StorePath}
	assertClientStatus(t, reopened, "app", true, true)
	fresh, err := EnsureValidGoogleToken(t.Context(), reopened, ep)
	if err != nil || fresh.AccessToken != "fake-access-2" || !fresh.UsesAppClient() {
		t.Fatal("app client refresh failed")
	}
	raw, err := os.ReadFile(store.StorePath)
	if err != nil || strings.Contains(string(raw), "desktop") || !strings.Contains(string(raw), "fake-access-2") {
		t.Fatal("invalid app token record")
	}
	if err := reopened.UseAppClient(); err == nil {
		t.Fatal("switched while connected")
	}
	if _, err := reopened.ClearTokens(); err != nil {
		t.Fatal(err)
	}
	assertClientStatus(t, store, "app", true, false)
	if err := store.saveIfCurrent(fresh, fresh); err == nil {
		t.Fatal("late refresh reconnected account")
	}
}

func TestGoogleDesktopClientPrecedence(t *testing.T) {
	store := desktopTestStore(t)
	creds, _, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	creds.AccessToken = "fake-access"
	if err := store.Save(creds); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, []byte(strings.Replace(installedClient, "desktop.apps", "other.apps", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(desktopClientEnv, path)
	reopened := &GoogleSecretStore{StorePath: store.StorePath}
	assertClientStatus(t, reopened, "app", true, false)
	other, _, err := reopened.Load()
	if err != nil || other.ClientID != "other.apps.googleusercontent.com" || other.AccessToken != "" {
		t.Fatal("changed app inherited tokens")
	}
	personal := GoogleCredentials{ClientID: "personal", AccessToken: "private-access"}
	if err := reopened.Save(personal); err != nil {
		t.Fatal(err)
	}
	assertClientStatus(t, reopened, "custom", true, true)
	if err := reopened.UseAppClient(); err == nil {
		t.Fatal("dropped a connected personal client")
	}
	if _, err := reopened.ClearTokens(); err != nil {
		t.Fatal(err)
	}
	assertClientStatus(t, reopened, "custom", true, false)
	if err := reopened.UseAppClient(); err != nil {
		t.Fatal(err)
	}
	assertClientStatus(t, reopened, "app", true, false)
	t.Setenv("HOMEROLL_VERIFY_HIDDEN", "1")
	assertClientStatus(t, reopened, "none", false, false)
	if err := reopened.UseAppClient(); err == nil {
		t.Fatal("fixture enabled default OAuth")
	}
}

func TestGoogleDesktopClientInvalidOverride(t *testing.T) {
	store := desktopTestStore(t)
	path := filepath.Join(t.TempDir(), "sensitive-path")
	t.Setenv(desktopClientEnv, path)
	assertClientStatus(t, store, "none", false, false)
	if err := store.UseAppClient(); err == nil || strings.Contains(err.Error(), "sensitive-path") {
		t.Fatal("missing client file accepted or exposed")
	}
	if err := os.WriteFile(path, []byte(`{"web":{"client_id":"bad","client_secret":"desktop-private"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	reopened := &GoogleSecretStore{StorePath: store.StorePath}
	assertClientStatus(t, reopened, "none", false, false)
	if err := reopened.UseCustomClient("personal", "personal-secret"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.UseAppClient(); err == nil {
		t.Fatal("web credentials accepted")
	}
	assertClientStatus(t, reopened, "custom", false, false)
}

func TestGoogleDesktopProviderErrorRedaction(t *testing.T) {
	store := desktopTestStore(t)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_client","error_description":"desktop-private"}`)
	}))
	defer mock.Close()
	session, err := StartGoogleOAuthFlow(store, GoogleOAuthEndpoints{TokenURL: mock.URL}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	w := httptest.NewRecorder()
	session.handleCallback(w, httptest.NewRequest("GET", session.RedirectURI+"?state="+session.State+"&code=denied", nil))
	state, msg := session.Status()
	if state != "error" || !strings.Contains(msg, "invalid_client") || strings.Contains(msg+w.Body.String(), "desktop-private") {
		t.Fatal("unsafe token endpoint error")
	}
}

func TestGoogleDesktopClientSwitchSafeguards(t *testing.T) {
	store := desktopTestStore(t)
	app, _, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UseCustomClient(app.ClientID, ""); err == nil {
		t.Fatal("inherited app secret")
	}
	app.AccessToken = "active"
	if err := store.Save(app); err != nil {
		t.Fatal(err)
	}
	if err := store.UseCustomClient(app.ClientID, "personal"); err == nil {
		t.Fatal("switched connected app client")
	}
	if _, err := store.ClearTokens(); err != nil {
		t.Fatal(err)
	}
	if err := store.UseCustomClient(app.ClientID, ""); err == nil {
		t.Fatal("reused secret of disconnected app client")
	}
	if err := store.UseCustomClient("custom", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := store.UseCustomClient("other", ""); err == nil {
		t.Fatal("reused secret with other client ID")
	}
	if err := store.UseCustomClient("custom", ""); err != nil {
		t.Fatal(err)
	}
	custom, _, err := store.Load()
	if err != nil || custom.ClientSecret != "secret" || custom.IsConnected() || custom.UsesAppClient() {
		t.Fatal("wrong personal credentials")
	}
	custom.RefreshToken = "refresh"
	if err := store.Save(custom); err != nil {
		t.Fatal(err)
	}
	if err := store.UseCustomClient("custom", "replacement"); err == nil {
		t.Fatal("switched connected personal client")
	}
}

func TestGoogleDesktopDisconnectWithoutBundle(t *testing.T) {
	store := desktopTestStore(t)
	creds, _, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	creds.AccessToken = "active"
	if err := store.Save(creds); err != nil {
		t.Fatal(err)
	}
	bundledGoogleDesktopClient = ""
	without := &GoogleSecretStore{StorePath: store.StorePath}
	assertClientStatus(t, without, "none", false, false)
	if _, err := without.ClearTokens(); err != nil {
		t.Fatal(err)
	}
	assertClientStatus(t, store, "app", true, false)
}
