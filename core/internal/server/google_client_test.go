package server_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func TestGoogleDesktopClientSelection(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "desktop.json")
	if err := os.WriteFile(file, []byte(`{"installed":{"client_id":"example.apps.googleusercontent.com","client_secret":"app-example"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROLLMORI_GOOGLE_DESKTOP_CLIENT_FILE", file)
	t.Setenv("HOMEROLL_VERIFY_HIDDEN", "")
	db, err := ledger.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &connector.GoogleSecretStore{StorePath: filepath.Join(dir, "account.json")}
	srv := server.New(db, hruntime.NewHub())
	srv.SetGoogleSecretStoreForTest(store)
	handler := srv.Handler()
	check := func(endpoint, body string, code int, source string) {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/google-photos/"+endpoint, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != code || strings.Contains(w.Body.String(), "app-example") || strings.Contains(w.Body.String(), "custom-example") {
			t.Fatalf("%s: unexpected response (%d)", endpoint, w.Code)
		}
		if source != "" {
			var status struct {
				Configured   bool
				ClientSource string `json:"client_source"`
				Available    bool   `json:"app_client_available"`
			}
			if json.Unmarshal(w.Body.Bytes(), &status) != nil || status.ClientSource != source || !status.Configured || !status.Available {
				t.Errorf("unexpected client on %s", endpoint)
			}
		}
	}
	check("status", "", 200, "app")
	check("config", `{"client_id":"example.apps.googleusercontent.com"}`, 409, "")
	check("config", `{"client_id":"mine","client_secret":"custom-example"}`, 200, "custom")
	check("config/default", `{}`, 400, "")
	check("status", "", 200, "custom")
	creds, _, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	creds.RefreshToken = "fake"
	if err := store.Save(creds); err != nil {
		t.Fatal(err)
	}
	check("config/default", `{"confirm":true}`, 409, "")
	check("config", `{"client_id":"other","client_secret":"custom-example"}`, 409, "")
	check("oauth/disconnect", `{}`, 200, "custom")
	check("config/default", `{"confirm":true}`, 200, "app")
}
