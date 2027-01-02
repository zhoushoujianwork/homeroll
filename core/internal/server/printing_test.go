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
	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint/selphy"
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

type describedTestPrinter struct {
	spec        photoprint.Spec
	devices     []photoprint.Device
	discoverErr error
	calls       int
	gotMedia    string
	gotData     []byte
}

func (p *describedTestPrinter) ID() string            { return p.spec.ID }
func (p *describedTestPrinter) Name() string          { return p.spec.Name }
func (p *describedTestPrinter) Spec() photoprint.Spec { return p.spec }
func (p *describedTestPrinter) Discover(context.Context) ([]photoprint.Device, error) {
	if p.discoverErr != nil {
		return nil, p.discoverErr
	}
	return p.devices, nil
}
func (p *describedTestPrinter) Print(_ context.Context, _ photoprint.Device, media string, data []byte) (string, error) {
	p.calls++
	p.gotMedia = media
	p.gotData = append([]byte(nil), data...)
	return "job-99", nil
}

func TestPrintPluginsNonBlockingAndSecurity(t *testing.T) {
	if err := photoprint.ValidatePlugins([]photoprint.Plugin{selphy.New()}); err != nil {
		t.Fatalf("builtin selphy plugin invalid: %v", err)
	}
	service := &printService{plugins: []photoprint.Plugin{selphy.New(), &testPrinter{}}}
	post := printRequest(t, service)

	// Must reject non-loopback / bad Origin / bad Host / missing Content-Type.
	post("plugins", "{}", 403, func(r *http.Request) { r.RemoteAddr = "192.0.2.1:5555" })
	post("plugins", "{}", 403, func(r *http.Request) { r.Header.Set("Origin", "https://example.org") })
	post("plugins", "{}", 403, func(r *http.Request) { r.Host = "example.org" })
	post("plugins", "{}", 403, func(r *http.Request) { r.Header.Del("Content-Type") })

	// Must be non-blocking while p.mu is locked and reject unknown fields.
	service.mu.Lock()
	defer service.mu.Unlock()
	post("plugins", `{"unexpected":1}`, 400)
	raw := post("plugins", "{}", 200)

	var resp struct {
		SchemaVersion string            `json:"schema_version"`
		Plugins       []photoprint.Spec `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("decode plugins: %v", err)
	}
	if resp.SchemaVersion != photoprint.SchemaVersion || len(resp.Plugins) != 2 {
		t.Fatalf("unexpected plugins response: %+v", resp)
	}
	if resp.Plugins[0].ID != "canon-selphy-cp1500" || resp.Plugins[0].Vendor != "Canon" || len(resp.Plugins[0].Media) != 3 {
		t.Fatalf("unexpected selphy descriptor: %+v", resp.Plugins[0])
	}
	if resp.Plugins[1].ID != "demo" || resp.Plugins[1].Vendor != "Community" || resp.Plugins[1].Status != "community" {
		t.Fatalf("unexpected fallback descriptor: %+v", resp.Plugins[1])
	}
}

func TestMultiPluginDiscoverCustomPaperAndCapabilities(t *testing.T) {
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
	file := filepath.Join(root, "portrait.jpg")
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 60, 90)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	assetID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          file,
		OriginalName: "portrait.jpg",
		SizeBytes:    int64(b.Len()),
		SHA256:       fmt.Sprintf("%x", sha256.Sum256(b.Bytes())),
		MediaType:    domain.MediaPhoto,
	})
	if err != nil {
		t.Fatal(err)
	}

	epson := &describedTestPrinter{
		spec: photoprint.Spec{
			SchemaVersion: photoprint.SchemaVersion,
			ID:            "epson-picturemate",
			Name:          "Epson PictureMate",
			Vendor:        "Epson",
			Models:        []string{"PM-400"},
			Version:       "1.0.0",
			Status:        "ready",
			Transport:     "usb",
			Platforms:     []string{"macos", "windows"},
			Summary:       photoprint.LocalizedText{ZH: "爱普生照片打印机", EN: "Epson photo printer"},
			SetupHint:     photoprint.LocalizedText{ZH: "通过 USB 连接", EN: "Connect via USB"},
			Capabilities: photoprint.Capabilities{
				CreativePrint: true,
				DirectPrint:   true,
				Borderless:    true,
			},
			Limits: photoprint.Limits{
				Formats:   []string{"image/jpeg"},
				MaxBytes:  64 << 20,
				MaxPixels: 64_000_000,
			},
			Media: []photoprint.MediaSpec{
				{
					ID:       "epson_4x6_102x152mm",
					Name:     photoprint.LocalizedText{ZH: "4×6 照片", EN: "4x6 Photo"},
					WidthMM:  102,
					HeightMM: 152,
					DPI:      300,
					Default:  true,
				},
				{
					ID:       "epson_square_custom",
					Name:     photoprint.LocalizedText{ZH: "方形相纸", EN: "Square Photo"},
					WidthMM:  127,
					HeightMM: 127,
					DPI:      360,
				},
			},
		},
		devices: []photoprint.Device{
			{
				ID:          "epson-pm400-1",
				Plugin:      "epson-picturemate",
				Name:        "Epson PM-400 · USB",
				Transport:   "USB",
				AddressHint: "USB-01",
				Media:       []string{"epson_4x6_102x152mm", "epson_square_custom"},
			},
		},
	}
	failing := &describedTestPrinter{
		spec: photoprint.Spec{
			SchemaVersion: photoprint.SchemaVersion,
			ID:            "instax-link",
			Name:          "Fujifilm Instax Link",
			Vendor:        "Fujifilm",
			Models:        []string{"Instax Mini Link 3"},
			Version:       "0.1.0",
			Status:        "experimental",
			Transport:     "bluetooth",
			Platforms:     []string{"macos"},
			Capabilities:  photoprint.Capabilities{CreativePrint: false, DirectPrint: true},
			Limits:        photoprint.Limits{Formats: []string{"image/jpeg"}, MaxBytes: 64 << 20, MaxPixels: 64_000_000},
			Media: []photoprint.MediaSpec{
				{ID: "instax_mini_54x86mm", WidthMM: 54, HeightMM: 86, DPI: 318, Default: true},
			},
		},
		discoverErr: fmt.Errorf("蓝牙未开启"),
	}
	if err := photoprint.ValidatePlugins([]photoprint.Plugin{epson, failing}); err != nil {
		t.Fatalf("test plugins invalid: %v", err)
	}

	service := &printService{server: &Server{db: db}, plugins: []photoprint.Plugin{epson, failing}}
	post := printRequest(t, service)

	rawDiscover := post("discover", "{}", 200)
	var disc struct {
		SchemaVersion string `json:"schema_version"`
		Plugins       []struct {
			photoprint.Spec
			DeviceCount int    `json:"device_count"`
			Error       string `json:"error"`
		} `json:"plugins"`
		Devices []photoprint.Device `json:"devices"`
	}
	if err := json.Unmarshal([]byte(rawDiscover), &disc); err != nil {
		t.Fatalf("decode discover: %v", err)
	}
	if disc.SchemaVersion != photoprint.SchemaVersion || len(disc.Plugins) != 2 || len(disc.Devices) != 1 {
		t.Fatalf("unexpected discover response: %+v", disc)
	}
	if disc.Plugins[0].ID != "epson-picturemate" || disc.Plugins[0].DeviceCount != 1 || disc.Plugins[0].Error != "" || len(disc.Plugins[0].Media) != 2 {
		t.Fatalf("unexpected plugin[0]: %+v", disc.Plugins[0])
	}
	if disc.Plugins[1].ID != "instax-link" || disc.Plugins[1].DeviceCount != 0 || disc.Plugins[1].Error != "蓝牙未开启" {
		t.Fatalf("unexpected plugin[1]: %+v", disc.Plugins[1])
	}
	if disc.Devices[0].Transport != "USB" || disc.Devices[0].AddressHint != "USB-01" {
		t.Fatalf("unexpected device hints: %+v", disc.Devices[0])
	}

	// Offline render with custom non-PWG plugin paper size (127x127mm @ 360 DPI = 1800x1800).
	squareReq := fmt.Sprintf(`{"asset_id":%q,"media":"epson_square_custom","design":{"template":"plain","fit":"fill","border":0}}`, assetID)
	var squareResp struct{ Image string }
	if err := json.Unmarshal([]byte(post("render", squareReq, 200)), &squareResp); err != nil {
		t.Fatalf("decode square render: %v", err)
	}
	squareBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(squareResp.Image, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(squareBytes))
	if err != nil || cfg.Width != 1800 || cfg.Height != 1800 {
		t.Fatalf("unexpected custom paper output dimensions: %dx%d err=%v", cfg.Width, cfg.Height, err)
	}

	// Offline render + live preview + submit with epson_4x6_102x152mm.
	epson4x6Req := fmt.Sprintf(`{"asset_id":%q,"device_id":"epson-pm400-1","media":"epson_4x6_102x152mm","design":{"template":"plain","fit":"fill","border":0}}`, assetID)
	var offResp, liveResp struct{ Token, Image string }
	if err := json.Unmarshal([]byte(post("render", epson4x6Req, 200)), &offResp); err != nil || offResp.Token != "" {
		t.Fatalf("offline render failed: %+v %v", offResp, err)
	}
	if err := json.Unmarshal([]byte(post("preview", epson4x6Req, 200)), &liveResp); err != nil || liveResp.Token == "" || liveResp.Image != offResp.Image {
		t.Fatalf("live preview mismatch: %+v %v", liveResp, err)
	}
	post("submit", fmt.Sprintf(`{"token":%q,"confirm":true}`, liveResp.Token), 200)
	expectedBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(liveResp.Image, "data:image/jpeg;base64,"))
	if err != nil || epson.calls != 1 || epson.gotMedia != "epson_4x6_102x152mm" || !bytes.Equal(epson.gotData, expectedBytes) {
		t.Fatalf("custom paper submission mismatch: calls=%d media=%q", epson.calls, epson.gotMedia)
	}

	// Capabilities enforcement: CreativePrint=false rejects creative preview but allows direct preview.
	noCreative := &describedTestPrinter{
		spec: photoprint.Spec{
			SchemaVersion: photoprint.SchemaVersion,
			ID:            "direct-only",
			Name:          "Direct Only",
			Vendor:        "Test",
			Version:       "1.0.0",
			Status:        "ready",
			Transport:     "usb",
			Platforms:     []string{"macos"},
			Capabilities:  photoprint.Capabilities{CreativePrint: false, DirectPrint: true},
			Limits:        photoprint.Limits{Formats: []string{"image/jpeg"}},
		},
		devices: []photoprint.Device{{ID: "direct-1", Plugin: "direct-only", Name: "Direct", Media: []string{"jpn_hagaki_100x148mm"}}},
	}
	noDirect := &describedTestPrinter{
		spec: photoprint.Spec{
			SchemaVersion: photoprint.SchemaVersion,
			ID:            "creative-only",
			Name:          "Creative Only",
			Vendor:        "Test",
			Version:       "1.0.0",
			Status:        "ready",
			Transport:     "usb",
			Platforms:     []string{"macos"},
			Capabilities:  photoprint.Capabilities{CreativePrint: true, DirectPrint: false},
			Limits:        photoprint.Limits{Formats: []string{"image/jpeg"}},
		},
		devices: []photoprint.Device{{ID: "creative-1", Plugin: "creative-only", Name: "Creative", Media: []string{"jpn_hagaki_100x148mm"}}},
	}
	capService := &printService{server: &Server{db: db}, plugins: []photoprint.Plugin{noCreative, noDirect}}
	capPost := printRequest(t, capService)
	capPost("discover", "{}", 200)
	capPost("preview", fmt.Sprintf(`{"asset_id":%q,"device_id":"direct-1","media":"jpn_hagaki_100x148mm","design":{"template":"plain","fit":"fill"}}`, assetID), 400)
	capPost("preview", fmt.Sprintf(`{"asset_id":%q,"device_id":"direct-1","media":"jpn_hagaki_100x148mm"}`, assetID), 200)
	capPost("preview", fmt.Sprintf(`{"asset_id":%q,"device_id":"creative-1","media":"jpn_hagaki_100x148mm"}`, assetID), 400)
	capPost("preview", fmt.Sprintf(`{"asset_id":%q,"device_id":"creative-1","media":"jpn_hagaki_100x148mm","design":{"template":"plain","fit":"fill"}}`, assetID), 200)
}
