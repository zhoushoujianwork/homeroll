package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint"
)

type testPrinter struct {
	calls, searches int
	got             []byte
}

func (*testPrinter) ID() string   { return "demo" }
func (*testPrinter) Name() string { return "Test printer" }
func (f *testPrinter) Discover(context.Context) ([]photoprint.Device, error) {
	f.searches++
	return []photoprint.Device{{ReadStatus: func(_ context.Context, id string) (photoprint.Status, error) {
		s := photoprint.Status{PrinterState: "idle", JobID: id, Accepting: true}
		if id == "42" {
			n := 1
			s.JobState = "canceled"
			s.Impressions = &n
		}
		return s, nil
	}, ID: "demo-1", Plugin: "demo", Name: "Printer", Media: []string{"postcard", "jpn_hagaki_100x148mm"}}}, nil
}
func (f *testPrinter) Print(_ context.Context, d photoprint.Device, m string, data []byte) (string, error) {
	f.calls++
	if (m != "postcard" && m != "jpn_hagaki_100x148mm") || d.ID != "demo-1" {
		return "", fmt.Errorf("wrong printer or media")
	}
	f.got = data
	return "42", nil
}

func printRequest(t *testing.T, service *printService) func(string, string, int, ...func(*http.Request)) string {
	mux := http.NewServeMux()
	mux.Handle("POST /api/printing/{action}", service)
	return func(action, body string, code int, modify ...func(*http.Request)) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://127.0.0.1:1234/api/printing/"+action, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("Content-Type", "application/json")
		for _, f := range modify {
			f(r)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: got %d want %d: %s", action, w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
}

func TestPrintIdleStatusAndProfiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	service := &printService{}
	post := printRequest(t, service)
	// Opening the print tab requests profiles and the latest status together.
	// Profile enumeration must not participate in the print transaction lock.
	service.mu.Lock()
	post("profiles", "{}", 200)
	post("profiles", `{"extra":true}`, 400)
	post("status", "{}", 409)
	service.mu.Unlock()
	post("status", "{}", 404)
	service.latest = &trackedPrint{id: "42", device: photoprint.Device{
		ReadStatus: func(context.Context, string) (photoprint.Status, error) {
			return photoprint.Status{}, fmt.Errorf("printer offline")
		},
	}}
	post("status", "{}", 502)
}

func TestPrintApproval(t *testing.T) {
	root := t.TempDir()
	db, err := ledger.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, err := db.UpsertSource("Test", domain.SourceLocal, root, 1)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "test.jpg")
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 6)), nil); err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(b.Bytes())
	id, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: file, OriginalName: "test.jpg", SizeBytes: int64(b.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(b.Bytes())), MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}
	printer := &testPrinter{}
	service := &printService{server: &Server{db: db}, plugins: []photoprint.Plugin{printer}}
	post := printRequest(t, service)
	post("discover", "{}", 403, func(r *http.Request) { r.RemoteAddr = "192.0.2.1:5555" })
	post("discover", "{}", 403, func(r *http.Request) { r.Header.Set("Origin", "https://example.org") })
	post("discover", "{}", 403, func(r *http.Request) { r.Host = "example.org" })
	post("discover", "{}", 403, func(r *http.Request) { r.Header.Del("Content-Type") })
	if printer.searches != 0 {
		t.Fatal("unauthorized discovery")
	}
	post("discover", "{}", 200)
	post("status", "{}", 404)
	post("status", `{"device_id":"bad"}`, 404)
	post("status", `{"job_id":"42"}`, 400)
	if !strings.Contains(post("status", `{"device_id":"demo-1"}`, 200), `"printer_state":"idle"`) {
		t.Fatal("missing printer status")
	}
	body := fmt.Sprintf(`{"device_id":"demo-1","media":"postcard","asset_id":%q}`, id)
	post("preview", strings.Replace(body, "postcard", "a4", 1), 400)
	post("preview", strings.Replace(body, "demo-1", "ipp://example.org", 1), 400)
	post("preview", `{"path":"test.jpg"}`, 400)
	preview := func() string {
		t.Helper()
		var data struct{ Token string }
		if json.Unmarshal([]byte(post("preview", body, 200)), &data) != nil || data.Token == "" {
			t.Fatal("missing token")
		}
		return fmt.Sprintf(`{"token":%q,"confirm":true}`, data.Token)
	}
	truncated := b.Bytes()[:b.Len()-2]
	badFile := filepath.Join(root, "broken.jpg")
	if err := os.WriteFile(badFile, truncated, 0600); err != nil {
		t.Fatal(err)
	}
	badID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: badFile, OriginalName: "broken.jpg", SizeBytes: int64(len(truncated)), SHA256: fmt.Sprintf("%x", sha256.Sum256(truncated)), MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}
	post("preview", strings.Replace(body, id, badID, 1), 422)
	submit := preview()
	post("discover", "{}", 200)
	post("submit", submit, 409)
	submit = preview()
	post("submit", strings.Replace(submit, "true", "false", 1), 409)
	service.pending.until = time.Now().Add(-time.Minute)
	post("submit", submit, 409)
	submit = preview()
	write(make([]byte, b.Len()))
	post("submit", submit, 422)
	write(b.Bytes())
	post("submit", submit, 409)
	if printer.calls != 0 {
		t.Fatal("unexpected print")
	}
	submit = preview()
	post("submit", submit, 200)
	result := post("status", "{}", 200)
	if !strings.Contains(result, `"job_state":"canceled"`) || !strings.Contains(result, `"impressions":1`) || post("status", "{}", 200) != result {
		t.Fatal(result)
	}
	post("submit", submit, 409)
	if printer.calls != 1 || !bytes.Equal(printer.got, b.Bytes()) {
		t.Fatal("expected exact original once")
	}

	design := `,"design":{"template":"poster","fit":"fit","title":"TOUCH","footer":"LOOKING","temperature":-8,"red":-6}}`
	edited := strings.Replace(strings.TrimSuffix(body, "}"), "postcard", "jpn_hagaki_100x148mm", 1) + design
	post("profiles", "{}", 200)
	post("render", strings.Replace(edited, "-8", "-200", 1), 422)
	post("render", strings.Replace(edited, `"title"`, `"profile":"../fake.icc","title"`, 1), 422)
	var off, approved struct{ Token, Image string }
	if json.Unmarshal([]byte(post("render", edited, 200)), &off) != nil || off.Token != "" || !strings.HasPrefix(off.Image, "data:image/jpeg;base64,") || service.pending != nil {
		t.Fatal("offline render must never authorize printing")
	}
	if json.Unmarshal([]byte(post("preview", edited, 200)), &approved) != nil || approved.Token == "" || approved.Image != off.Image {
		t.Fatal("approved proof mismatch")
	}
	jobData, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(approved.Image, "data:image/jpeg;base64,"))
	if err != nil || bytes.Equal(jobData, b.Bytes()) {
		t.Fatal("missing rendered job")
	}
	submit = fmt.Sprintf(`{"token":%q,"confirm":true}`, approved.Token)
	post("submit", submit, 200)
	post("submit", submit, 409)
	if printer.calls != 2 || !bytes.Equal(jobData, printer.got) {
		t.Fatal("approved composition must reach the printer exactly once")
	}
}
