package photoprint

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
)

type minimalPlugin struct {
	id   string
	name string
}

func (m minimalPlugin) ID() string                                 { return m.id }
func (m minimalPlugin) Name() string                               { return m.name }
func (m minimalPlugin) Discover(context.Context) ([]Device, error) { return nil, nil }
func (m minimalPlugin) Print(context.Context, Device, string, []byte) (string, error) {
	return "", nil
}

type describedStub struct {
	minimalPlugin
	spec Spec
}

func (d describedStub) Spec() Spec { return d.spec }

func validSpec() Spec {
	return Spec{
		SchemaVersion: SchemaVersion,
		ID:            "acme-photo-100",
		Name:          "Acme Photo 100",
		Vendor:        "Acme",
		Models:        []string{"Photo 100"},
		Version:       "1.2.3",
		Status:        "ready",
		Transport:     "usb",
		Platforms:     []string{"macos", "linux", "windows"},
		Requirements:  []string{"libusb"},
		Summary:       LocalizedText{ZH: "测试插件", EN: "Test plugin"},
		SetupHint:     LocalizedText{ZH: "通过 USB 连接", EN: "Connect via USB"},
		DocURL:        "https://example.com/docs/acme-photo-100",
		Capabilities: Capabilities{
			CreativePrint:  true,
			DirectPrint:    true,
			StatusReadback: true,
			ColorProfiles:  false,
			Borderless:     true,
		},
		Limits: Limits{
			Formats:   []string{"image/jpeg"},
			MaxBytes:  64 << 20,
			MaxPixels: 64_000_000,
		},
		Media: []MediaSpec{
			{
				ID:       "na_index-4x6_4x6in",
				Name:     LocalizedText{ZH: "4×6 照片", EN: "4x6 Photo"},
				WidthMM:  101.6,
				HeightMM: 152.4,
				DPI:      300,
				Default:  true,
			},
		},
	}
}

func TestDescribeFallbackAndCopy(t *testing.T) {
	fallback := Describe(minimalPlugin{id: "demo-printer", name: "Demo Printer"})
	if err := ValidateSpec(fallback); err != nil {
		t.Fatalf("fallback spec invalid: %v", err)
	}
	if fallback.SchemaVersion != SchemaVersion || fallback.ID != "demo-printer" || fallback.Name != "Demo Printer" ||
		fallback.Vendor != "Community" || fallback.Version != "0.0.0" || fallback.Status != "community" ||
		fallback.Transport != "other" || !slices.Equal(fallback.Platforms, []string{"macos", "linux", "windows"}) ||
		!fallback.Capabilities.CreativePrint || !fallback.Capabilities.DirectPrint ||
		fallback.Capabilities.StatusReadback || fallback.Capabilities.ColorProfiles || fallback.Capabilities.Borderless ||
		!slices.Equal(fallback.Limits.Formats, []string{"image/jpeg"}) ||
		fallback.Limits.MaxBytes != 64<<20 || fallback.Limits.MaxPixels != 64_000_000 ||
		fallback.Models == nil || fallback.Media == nil {
		t.Fatalf("unexpected fallback spec: %+v", fallback)
	}

	orig := validSpec()
	stub := describedStub{minimalPlugin: minimalPlugin{id: orig.ID, name: orig.Name}, spec: orig}
	got := Describe(stub)
	got.Models[0] = "MUTATED"
	got.Platforms[0] = "MUTATED"
	got.Requirements[0] = "MUTATED"
	got.Limits.Formats[0] = "MUTATED"
	got.Media[0].ID = "MUTATED"
	if stub.spec.Models[0] != "Photo 100" || stub.spec.Platforms[0] != "macos" ||
		stub.spec.Requirements[0] != "libusb" || stub.spec.Limits.Formats[0] != "image/jpeg" ||
		stub.spec.Media[0].ID != "na_index-4x6_4x6in" {
		t.Fatal("Describe did not return a defensive copy")
	}

	nilSpec := Describe(nil)
	if nilSpec.SchemaVersion != SchemaVersion || nilSpec.Models == nil || nilSpec.Media == nil {
		t.Fatalf("unexpected nil describe: %+v", nilSpec)
	}
}

func TestValidateSpec(t *testing.T) {
	if err := ValidateSpec(validSpec()); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
	unsetLimits := validSpec()
	unsetLimits.Limits.MaxBytes = 0
	unsetLimits.Limits.MaxPixels = 0
	unsetLimits.DocURL = ""
	if err := ValidateSpec(unsetLimits); err != nil {
		t.Fatalf("unset optional limits/doc_url rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Spec)
	}{
		{"wrong schema", func(s *Spec) { s.SchemaVersion = "photoprint/v2" }},
		{"empty id", func(s *Spec) { s.ID = "" }},
		{"short id", func(s *Spec) { s.ID = "a" }},
		{"uppercase id", func(s *Spec) { s.ID = "Acme-100" }},
		{"leading hyphen id", func(s *Spec) { s.ID = "-acme" }},
		{"long id", func(s *Spec) { s.ID = "a" + strings.Repeat("b", 63) }},
		{"empty name", func(s *Spec) { s.Name = "  " }},
		{"empty vendor", func(s *Spec) { s.Vendor = "" }},
		{"empty version", func(s *Spec) { s.Version = "" }},
		{"bad status", func(s *Spec) { s.Status = "beta" }},
		{"bad transport", func(s *Spec) { s.Transport = "wifi" }},
		{"empty platforms", func(s *Spec) { s.Platforms = nil }},
		{"bad platform", func(s *Spec) { s.Platforms = []string{"ios"} }},
		{"duplicate platform", func(s *Spec) { s.Platforms = []string{"macos", "macos"} }},
		{"http doc url", func(s *Spec) { s.DocURL = "http://example.com/doc" }},
		{"doc url userinfo", func(s *Spec) { s.DocURL = "https://user:pass@example.com/doc" }},
		{"doc url no host", func(s *Spec) { s.DocURL = "https:///doc" }},
		{"empty formats", func(s *Spec) { s.Limits.Formats = nil }},
		{"blank format", func(s *Spec) { s.Limits.Formats = []string{" "} }},
		{"negative max bytes", func(s *Spec) { s.Limits.MaxBytes = -1 }},
		{"negative max pixels", func(s *Spec) { s.Limits.MaxPixels = -1 }},
		{"bad media id", func(s *Spec) { s.Media[0].ID = "$bad" }},
		{"duplicate media id", func(s *Spec) { s.Media = append(s.Media, s.Media[0]) }},
		{"width too small", func(s *Spec) { s.Media[0].WidthMM = 24.9 }},
		{"width too big", func(s *Spec) { s.Media[0].WidthMM = 320.1 }},
		{"width NaN", func(s *Spec) { s.Media[0].WidthMM = math.NaN() }},
		{"height too small", func(s *Spec) { s.Media[0].HeightMM = 24.9 }},
		{"height too big", func(s *Spec) { s.Media[0].HeightMM = 460.1 }},
		{"height Inf", func(s *Spec) { s.Media[0].HeightMM = math.Inf(1) }},
		{"dpi too low", func(s *Spec) { s.Media[0].DPI = 71 }},
		{"dpi too high", func(s *Spec) { s.Media[0].DPI = 601 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := validSpec()
			tc.mutate(&s)
			if err := ValidateSpec(s); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestValidatePlugins(t *testing.T) {
	p1 := describedStub{minimalPlugin: minimalPlugin{id: "acme-photo-100", name: "Acme"}, spec: validSpec()}
	p2 := minimalPlugin{id: "community-demo", name: "Community Demo"}
	if err := ValidatePlugins([]Plugin{p1, p2}); err != nil {
		t.Fatalf("valid plugins rejected: %v", err)
	}
	if err := ValidatePlugins([]Plugin{nil}); err == nil {
		t.Fatal("accepted nil plugin")
	}
	if err := ValidatePlugins([]Plugin{p1, p1}); err == nil {
		t.Fatal("accepted duplicate plugin id")
	}
	mismatch := p1
	mismatch.minimalPlugin.id = "different-id"
	if err := ValidatePlugins([]Plugin{mismatch}); err == nil {
		t.Fatal("accepted mismatched spec id")
	}
	bad := minimalPlugin{id: "BAD_ID", name: "Bad"}
	if err := ValidatePlugins([]Plugin{bad}); err == nil {
		t.Fatal("accepted invalid fallback spec")
	}
}

func TestParsePWGMediaSize(t *testing.T) {
	valid := []struct {
		media string
		wantW float64
		wantH float64
	}{
		{"jpn_hagaki_100x148mm", 100, 148},
		{"om_dsc-photo_89x119mm", 89, 119},
		{"om_card_54x86mm", 54, 86},
		{"na_index-4x6_4x6in", 101.6, 152.4},
		{"na_letter_8.5x11in", 215.9, 279.4},
		{"epson_4x6_102x152mm", 102, 152},
		{"iso_a3_297x420mm", 297, 420},
	}
	for _, tc := range valid {
		w, h, ok := ParsePWGMediaSize(tc.media)
		if !ok || math.Abs(w-tc.wantW) > 1e-6 || math.Abs(h-tc.wantH) > 1e-6 {
			t.Errorf("ParsePWGMediaSize(%q) = (%v, %v, %v), want (%v, %v, true)", tc.media, w, h, ok, tc.wantW, tc.wantH)
		}
	}
	for _, bad := range []string{
		"",
		"postcard",
		"100x148mm",
		"_100x148mm",
		"bad$char_100x148mm",
		"unit_100x148cm",
		"tiny_10x20mm",
		"too_wide_321x100mm",
		"too_tall_100x461mm",
		"too_big_13x19in",
	} {
		if w, h, ok := ParsePWGMediaSize(bad); ok {
			t.Errorf("ParsePWGMediaSize(%q) unexpectedly accepted: %v x %v", bad, w, h)
		}
	}
}
