package connector

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestGoogleAccountTransitions(t *testing.T) {
	for _, mode := range []string{"switch", "cancel", "reconfigure", "denied"} {
		t.Run(mode, func(t *testing.T) {
			store := &GoogleSecretStore{StorePath: filepath.Join(t.TempDir(), "account.json")}
			old := GoogleCredentials{ClientID: "desktop", AccessToken: "old", RefreshToken: "old-refresh", AccountEmail: "first@example.org", AccountName: "First"}
			if err := store.Save(old); err != nil {
				t.Fatal(err)
			}
			var session *GoogleOAuthSession
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					scope := GoogleScopePickerReadOnly
					if mode == "denied" {
						scope = "openid"
					}
					json.NewEncoder(w).Encode(map[string]string{"access_token": "new", "scope": scope})
					return
				}
				http.Error(w, "unavailable", 503)
			}))
			defer mock.Close()
			var err error
			session, err = StartGoogleOAuthFlow(store, GoogleOAuthEndpoints{TokenURL: mock.URL + "/token", UserInfoURL: mock.URL + "/user"}, false)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			callback := func(query string) int {
				w := httptest.NewRecorder()
				session.handleCallback(w, httptest.NewRequest("GET", session.RedirectURI+"?"+query, nil))
				return w.Code
			}
			if callback("error=access_denied&state=wrong") != 400 {
				t.Fatal("accepted bad state")
			}
			if st, _ := session.Status(); st != "pending" {
				t.Fatal("invalid state consumed login")
			}
			if mode == "cancel" {
				session.Close()
			}
			if mode == "reconfigure" {
				old.ClientID = "other"
				if err := store.Save(old); err != nil {
					t.Fatal(err)
				}
			}
			code := callback("code=ok&state=" + session.State)
			current, ok, err := store.Load()
			if !ok || err != nil {
				t.Fatal("lost configuration")
			}
			if mode == "switch" {
				if code != 200 || current.AccessToken != "new" || current.RefreshToken != "" || current.AccountName != "" || current.AccountEmail != "" {
					t.Fatal("inherited previous identity")
				}
				if callback("code=again&state="+session.State) != 409 {
					t.Fatal("replayed callback")
				}
			} else if code == 200 || current.AccessToken != old.AccessToken || current.ClientID != old.ClientID {
				t.Fatal("stale login changed credentials")
			}
		})
	}
}

func TestGoogleRefreshAfterDisconnect(t *testing.T) {
	store := &GoogleSecretStore{StorePath: filepath.Join(t.TempDir(), "account.json")}
	old := GoogleCredentials{ClientID: "app", RefreshToken: "old"}
	if err := store.Save(old); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClearTokens(); err != nil {
		t.Fatal(err)
	}
	if err := store.saveIfCurrent(old, old); err == nil {
		t.Fatal("late refresh restored disconnected account")
	}
}
