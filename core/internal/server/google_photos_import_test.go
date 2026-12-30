package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func TestGooglePickerPartialFailureAndSessionControl(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &connector.GoogleSecretStore{StorePath: filepath.Join(tmp, "secret.json")}
	if err := store.Save(connector.GoogleCredentials{ClientID: "test", AccessToken: "test-token"}); err != nil {
		t.Fatal(err)
	}
	var deleted atomic.Bool
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing auth")
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/sessions", "GET /v1/sessions/pick":
			fmt.Fprint(w, `{"id":"pick","pollingConfig":{"pollInterval":"3.5s","timeoutIn":"100s"}}`)
		case "GET /v1/mediaItems":
			fmt.Fprintf(w, `{"mediaItems":[{"id":"photo","type":"PHOTO","mediaFile":{"baseUrl":"http://%s/photo","filename":"IMG_20240216.jpg"}},{"id":"movie","type":"VIDEO","mediaFile":{"baseUrl":"http://%s/movie","filename":"v.mp4","mediaFileMetadata":{"videoMetadata":{"processingStatus":"PROCESSING"}}}}]}`, r.Host, r.Host)
		case "GET /photo=d":
			fmt.Fprint(w, "image bytes")
		case "DELETE /v1/sessions/pick":
			deleted.Store(true)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(400)
		}
	}))
	defer mock.Close()
	srv := server.New(db, hruntime.NewHub())
	srv.SetGoogleSecretStoreForTest(store)
	srv.SetGoogleEndpointsForTest(connector.GoogleOAuthEndpoints{}, mock.URL, "", mock.Client())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	request := func(method, route, body string, dst any) {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+"/api/"+route, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("%s: %s", route, resp.Status)
		}
		if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
			t.Fatal(err)
		}
	}
	var started struct {
		ID string `json:"session_id"`
	}
	request("POST", "google-photos/oauth/start", "{}", &started)
	for _, id := range []string{"obsolete", started.ID} {
		var result struct{ Cancelled bool }
		request("POST", "google-photos/oauth/cancel", fmt.Sprintf(`{"session_id":%q}`, id), &result)
		if result.Cancelled != (id == started.ID) {
			t.Fatalf("cancelled wrong session: %+v", result)
		}
	}
	for method, route := range map[string]string{"GET": "google-photos/picker/sessions/pick", "POST": "google-photos/picker/sessions"} {
		var result map[string]any
		request(method, route, "{}", &result)
		if result["poll_interval_ms"] != 3500.0 || result["timeout_in_ms"] != 100000.0 {
			t.Fatalf("missing polling config: %+v", result)
		}
	}
	dest := filepath.Join(tmp, "downloads")
	var job hruntime.ScanJob
	request("POST", "jobs/google-photos/picker-import", fmt.Sprintf(`{"session_id":"pick","download_dir":%q,"confirm":true}`, dest), &job)
	done := waitForJobTerminal(t, ts.URL, job.ID)
	if done.Status != hruntime.JobFailed || done.MediaIndexed != 1 || done.ProcessedItems != 2 || !strings.Contains(done.Error, "PROCESSING") || deleted.Load() {
		t.Fatalf("unexpected partial import: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(dest, "2024", "02", "IMG_20240216.jpg")); err != nil {
		t.Fatal(err)
	}
}
