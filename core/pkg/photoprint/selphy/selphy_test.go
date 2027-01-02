package selphy

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint"
)

const (
	paper   = "jpn_hagaki_100x148mm"
	address = "ipp://192.168.1.7:631/ipp/print"
	uuid    = "urn:uuid:01234567-89ab-cdef-0123-456789abcdef"
)

func ready() attributes {
	return attributes{
		"printer-make-and-model":    {model},
		"printer-uuid":              {uuid},
		"printer-state":             {"3"},
		"printer-is-accepting-jobs": {"true"},
		"document-format-supported": {"image/jpeg"},
		"media-supported":           {paper, "iso_a6_105x148mm", "$filename"},
		"media-ready":               {paper},
	}
}

func TestEndpoint(t *testing.T) {
	ctx := t.Context()
	for _, s := range []string{
		"ipp://127.0.0.1/ipp/print",
		"ipp://8.8.8.8/ipp/print",
		"ipp://[::1]/ipp/print",
		"ipp://example.com/ipp/print",
		"http://192.168.1.7/ipp/print",
		address + "?admin",
		address + "#frag",
		"ipp://user@192.168.1.7/ipp/print",
		"ipp://192.168.1.7:9200/ipp/print",
		"ipp://192.168.1.7/admin",
	} {
		if endpoint(ctx, s, nil) != "" {
			t.Errorf("accepted %s", s)
		}
	}
	if endpoint(ctx, address, nil) != address {
		t.Fatal("LAN endpoint rejected")
	}
}

func TestDeviceRevalidation(t *testing.T) {
	ctx := t.Context()
	a := ready()
	dest := address
	submits := 0
	d := driver{
		browse: func(context.Context) ([]string, error) { return []string{dest}, nil },
		probe:  func(context.Context, string) (attributes, error) { return a, nil },
		submit: func(_ context.Context, uri, media string, data []byte) (string, error) {
			submits++
			if uri != address || media != paper || string(data) != "photo" {
				t.Fatal("wrong payload")
			}
			return "", errors.New("uncertain response")
		},
	}
	devices, err := d.Discover(ctx)
	if err != nil || len(devices) != 1 || !slices.Equal(devices[0].Media, []string{paper}) {
		t.Fatalf("discovery: %v %v", devices, err)
	}
	print := func() {
		t.Helper()
		if _, err := d.Print(ctx, devices[0], paper, []byte("photo")); err == nil {
			t.Fatal("expected error")
		}
	}
	for k, bad := range map[string]string{
		"printer-uuid":              uuid[:len(uuid)-1] + "0",
		"printer-state":             "5",
		"printer-is-accepting-jobs": "false",
		"media-ready":               "iso_a6_105x148mm",
		"document-format-supported": "image/png",
		"printer-make-and-model":    "Canon SELPHY CP15000",
	} {
		a[k] = []string{bad}
		print()
		a = ready()
	}
	dest = "ipp://192.168.1.8:631/ipp/print"
	print()
	if submits != 0 {
		t.Fatal("submitted to changed target")
	}
	dest = address
	print()
	if submits != 1 {
		t.Fatalf("submissions: %d", submits)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.Discover(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// A loopback-only fake speaks just enough binary IPP to test the real CUPS
// executable. No service discovery, local queue or physical device is used.
func TestIPPCUPS(t *testing.T) {
	if _, err := exec.LookPath("ipptool"); err != nil {
		t.Skip("CUPS not installed")
	}
	var calls atomic.Int32
	photo := []byte{0xff, 0xd8, 1, 2, 3, 0xff, 0xd9}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || len(data) < 8 || r.URL.Path != "/ipp/print" {
			t.Error("invalid IPP request")
			return
		}
		calls.Add(1)
		resp := bytes.NewBuffer([]byte{1, 1, 0, 0})
		resp.Write(data[4:8])
		attr := func(tag byte, key, value string) {
			resp.WriteByte(tag)
			for _, s := range []string{key, value} {
				resp.Write(binary.BigEndian.AppendUint16(nil, uint16(len(s))))
				resp.WriteString(s)
			}
		}
		resp.WriteByte(1)
		attr(71, "attributes-charset", "utf-8")
		attr(72, "attributes-natural-language", "en")
		switch binary.BigEndian.Uint16(data[2:4]) {
		case 11:
			if bytes.Contains(data, photo) {
				t.Error("photo in probe")
			}
			resp.WriteByte(4)
			attr(65, "printer-make-and-model", model+" HTTP")
			attr(69, "printer-uuid", uuid)
			attr(73, "document-format-supported", "application/pdf")
			attr(73, "", "image/jpeg")
			attr(68, "media-supported", paper)
			attr(68, "", "custom_min_53x85mm")
			attr(68, "", "custom_max_102x153mm")
			attr(35, "printer-state", "\x00\x00\x00\x03")
			attr(34, "printer-is-accepting-jobs", "\x01")
		case 9:
			if bytes.Contains(data, photo) || !bytes.Contains(data, []byte("job-id\x00\x04\x00\x00\x00\x26")) {
				t.Error("unexpected job query")
			}
			resp.WriteByte(2)
			attr(33, "job-id", "\x00\x00\x00\x26")
			attr(35, "job-state", "\x00\x00\x00\x07")
			attr(68, "job-state-reasons", "job-canceled-by-user")
			attr(33, "job-impressions-completed", "\x00\x00\x00\x01")
		case 2:
			if !bytes.HasSuffix(data, photo) ||
				!bytes.Contains(data, []byte("copies\x00\x04\x00\x00\x00\x01")) ||
				!bytes.Contains(data, []byte(paper)) ||
				!bytes.Contains(data, []byte("print-scaling\x00\x03fit")) ||
				!bytes.Contains(data, []byte("RollMori-")) ||
				!bytes.Contains(data, []byte("ipp-attribute-fidelity\x00\x01\x01")) {
				t.Error("incorrect print attributes")
			}
			resp.WriteByte(2)
			attr(33, "job-id", "\x00\x00\x00\x26")
		default:
			t.Error("unexpected IPP operation")
		}
		w.Header().Set("Content-Type", "application/ipp")
		resp.WriteByte(3)
		w.Write(resp.Bytes())
	}))
	defer srv.Close()
	uri := strings.Replace(srv.URL, "http:", "ipp:", 1) + "/ipp/print"
	a, err := probe(t.Context(), uri)
	if target, ok := identify(uri, a); err != nil || !ok || !slices.Equal(target.device.Media, []string{paper}) {
		t.Fatalf("probe: %v %v", a, err)
	}
	id, err := submit(t.Context(), uri, paper, photo)
	if err != nil || id != "38" || calls.Load() != 2 {
		t.Fatalf("print: %v %q %d", err, id, calls.Load())
	}
	s, err := monitor(uri, uuid)(t.Context(), id)
	if err != nil || s.JobState != "canceled" || !slices.Equal(s.JobReasons, []string{"job-canceled-by-user"}) || s.Impressions == nil || *s.Impressions != 1 || calls.Load() != 4 {
		t.Fatalf("job readback: %+v %v", s, err)
	}
	if _, err := monitor(uri, "different")(t.Context(), id); err == nil || calls.Load() != 5 {
		t.Fatal("queried a replacement printer")
	}
}

func TestRejectFailedResponses(t *testing.T) {
	for _, data := range []string{"", "<plist/>", "<plist><dict><key>Tests</key><array><dict><key>Successful</key><false/></dict></array></dict></plist>"} {
		if _, err := response([]byte(data), false); err == nil {
			t.Error("invalid response accepted")
		}
	}
}

func TestMissingTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := New().Discover(t.Context()); err == nil || !strings.Contains(err.Error(), "CUPS") {
		t.Fatal(err)
	}
}

func TestPreferIPPSAndNeverChangeTransportAfterPreview(t *testing.T) {
	plain := address
	secure := "ipps://192.168.1.7:443/ipp/print"
	uris := []string{plain, secure}
	d := driver{
		browse: func(context.Context) ([]string, error) { return uris, nil },
		probe:  func(context.Context, string) (attributes, error) { return ready(), nil },
		submit: func(context.Context, string, string, []byte) (string, error) {
			t.Fatal("downgraded transport")
			return "", nil
		},
	}
	devices, err := d.Discover(t.Context())
	if err != nil || len(devices) != 1 || !strings.Contains(devices[0].Name, "IPPS") {
		t.Fatalf("discovery: %v %v", devices, err)
	}
	uris = []string{plain}
	if _, err := d.Print(t.Context(), devices[0], paper, []byte("photo")); err == nil {
		t.Fatal("accepted new endpoint")
	}
}

func TestBonjourLookupPerDiscovery(t *testing.T) {
	var calls []string
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		calls = append(calls, network)
		if host == "v6.local." {
			if network == "ip4" {
				return nil, errors.New("no A record")
			}
			return []netip.Addr{netip.MustParseAddr("fd00::1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("192.168.1.7")}, nil
	}
	resolve := discoveryLookup(lookup)
	if endpoint(t.Context(), "ipps://CP1500.local.:443/ipp/print", resolve) != "ipps://192.168.1.7:443/ipp/print" ||
		endpoint(t.Context(), "ipp://cp1500.local/ipp/print", resolve) != address ||
		!slices.Equal(calls, []string{"ip4"}) {
		t.Fatal(calls)
	}
	if endpoint(t.Context(), "ipp://v6.local/ipp/print", resolve) != "ipp://[fd00::1]:631/ipp/print" ||
		!slices.Equal(calls, []string{"ip4", "ip4", "ip6"}) {
		t.Fatal(calls)
	}
	if endpoint(t.Context(), "ipp://cp1500.local/ipp/print", discoveryLookup(lookup)) != address || len(calls) != 4 {
		t.Fatal("stale resolution")
	}
}

func TestCalibrationFollowsPrinterNotNetworkAddress(t *testing.T) {
	a, _ := identify(address, ready())
	b, _ := identify("ipps://192.168.1.9:443/ipp/print", ready())
	other := ready()
	other["printer-uuid"] = []string{"urn:uuid:11234567-89ab-cdef-0123-456789abcdef"}
	c, _ := identify(address, other)
	if a.device.CalibrationID == "" || a.device.CalibrationID != b.device.CalibrationID || a.device.ID == b.device.ID || a.device.CalibrationID == c.device.CalibrationID {
		t.Fatal("calibration must bind physical printer while approval pins endpoint")
	}
}

func TestStatusSnapshot(t *testing.T) {
	a := ready()
	a["printer-state"] = []string{"5"}
	a["printer-state-reasons"] = []string{"media-empty", "bad/path"}
	a["queued-job-count"] = []string{"0"}
	job := attributes{"job-id": {"42"}, "job-impressions-completed": {"1"}, "job-state-reasons": {"job-canceled-by-user"}}
	for code, want := range map[string]string{"3": "pending", "4": "pending-held", "5": "processing", "6": "processing-stopped", "7": "canceled", "8": "aborted", "9": "completed", "10": "unknown"} {
		job["job-state"] = []string{code}
		s := snapshot(a, "42", job)
		if s.PrinterState != "stopped" || !slices.Equal(s.Reasons, []string{"media-empty"}) || s.JobState != want || *s.Impressions != 1 || *s.Queued != 0 {
			t.Fatal(s)
		}
	}
	if s := snapshot(a, "41", job); s.JobState != "unknown" || s.Impressions != nil {
		t.Fatal(s)
	}
}

func TestJobHintsAreNotAcknowledgements(t *testing.T) {
	data := []byte(`<plist><dict><key>Tests</key><array><dict>
 <key>Successful</key><true/><key>StatusCode</key><string>client-error-not-found</string>
 <key>ResponseAttributes</key><array><dict/><dict><key>job-id</key><integer>2</integer></dict></array>
 </dict></array></dict></plist>`)
	if _, err := response(data, false); err == nil {
		t.Fatal("error accepted as a job acknowledgement")
	}
	if hint, err := response(data, true); err != nil || hint.one("job-id") != "2" {
		t.Fatal("missing lookup hint")
	}
}

func TestSpecAndDeviceHints(t *testing.T) {
	p := New()
	if _, ok := p.(photoprint.DescribedPlugin); !ok {
		t.Fatal("selphy plugin must implement photoprint.DescribedPlugin")
	}
	spec := photoprint.Describe(p)
	if err := photoprint.ValidateSpec(spec); err != nil {
		t.Fatalf("selphy spec invalid: %v", err)
	}
	if spec.SchemaVersion != photoprint.SchemaVersion || spec.ID != kind || spec.Name != model ||
		spec.Vendor != "Canon" || spec.Status != "experimental" || spec.Transport != "ipp-bonjour" ||
		!slices.Equal(spec.Models, []string{"SELPHY CP1500"}) ||
		!slices.Equal(spec.Platforms, []string{"macos", "linux"}) ||
		!slices.Equal(spec.Requirements, []string{"ippfind", "ipptool"}) ||
		!spec.Capabilities.CreativePrint || !spec.Capabilities.DirectPrint ||
		!spec.Capabilities.StatusReadback || !spec.Capabilities.ColorProfiles || !spec.Capabilities.Borderless ||
		len(spec.Media) != 3 || spec.Media[0].ID != paper || !spec.Media[0].Default {
		t.Fatalf("unexpected selphy spec: %+v", spec)
	}

	plain, ok := identify(address, ready())
	if !ok {
		t.Fatal("identify failed for IPP")
	}
	if plain.device.Transport != "IPP" || plain.device.AddressHint != "192.168.1.7" ||
		plain.device.Name != model+" · 192.168.1.7 · IPP" {
		t.Fatalf("unexpected IPP device hints: %+v", plain.device)
	}
	secure, ok := identify("ipps://192.168.1.9:443/ipp/print", ready())
	if !ok {
		t.Fatal("identify failed for IPPS")
	}
	if secure.device.Transport != "IPPS" || secure.device.AddressHint != "192.168.1.9" ||
		secure.device.Name != model+" · 192.168.1.9 · IPPS" {
		t.Fatalf("unexpected IPPS device hints: %+v", secure.device)
	}
}
