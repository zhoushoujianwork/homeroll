package mobile

import (
	"fmt"
	"strings"
	"testing"
)

func TestQRCodeVersionSelectionAndStructure(t *testing.T) {
	cases := []struct {
		name       string
		payload    string
		wantMinVer int
		wantMaxVer int
	}{
		{"short_v1", "HELLO", 1, 1},
		{"medium_v4", strings.Repeat("A", 60), 4, 4},
		{"version_info_v7", strings.Repeat("B", 120), 7, 7},
		{"long_16bit_count_v10", strings.Repeat("C", 210), 10, 10},
		{"pairing_uri_typical", "homeroll-pair://v1/lan?d=" + strings.Repeat("aB3_-", 60), 13, 14},
		{"max_v16", strings.Repeat("Z", 450), 16, 16},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			qr, err := EncodeQRCode(tc.payload)
			if err != nil {
				t.Fatalf("EncodeQRCode(%s): %v", tc.name, err)
			}
			if qr.Version < tc.wantMinVer || qr.Version > tc.wantMaxVer {
				t.Fatalf("got version %d, want [%d, %d]", qr.Version, tc.wantMinVer, tc.wantMaxVer)
			}
			wantSize := 17 + 4*qr.Version
			if qr.Size != wantSize || len(qr.Modules) != wantSize {
				t.Fatalf("unexpected size %d, want %d", qr.Size, wantSize)
			}
			// Verify 3 finder pattern centers are dark and surrounded by light ring inside 7x7 dark border.
			for _, origin := range [][2]int{{0, 0}, {0, qr.Size - 7}, {qr.Size - 7, 0}} {
				r0, c0 := origin[0], origin[1]
				if !qr.Modules[r0][c0] || !qr.Modules[r0+3][c0+3] || qr.Modules[r0+1][c0+1] {
					t.Fatalf("invalid finder pattern at (%d,%d)", r0, c0)
				}
			}
			// Verify always-dark module at (size-8, 8).
			if !qr.Modules[qr.Size-8][8] {
				t.Fatalf("missing dark module at (%d,8)", qr.Size-8)
			}

			svg := qr.SVG(4)
			wantViewBox := fmt.Sprintf(`viewBox="0 0 %d %d"`, qr.Size+8, qr.Size+8)
			if !strings.Contains(svg, wantViewBox) {
				t.Fatalf("SVG missing expected %s", wantViewBox)
			}
			if !strings.Contains(svg, `<path fill="#000000" d="M`) {
				t.Fatalf("SVG missing dark module path")
			}
		})
	}
}

func TestQRCodeFormatAndVersionBitsSpecVectors(t *testing.T) {
	// ISO/IEC 18004 Table C.1 Level M (indicator 00)
	if got := computeFormatBitsM(0); got != 0x5412 {
		t.Fatalf("format bits M/mask0: got 0x%04X, want 0x5412", got)
	}
	if got := computeFormatBitsM(1); got != 0x5125 {
		t.Fatalf("format bits M/mask1: got 0x%04X, want 0x5125", got)
	}
	// ISO/IEC 18004 Table D.1 Version 7
	if got := computeVersionBits(7); got != 0x07C94 {
		t.Fatalf("version 7 bits: got 0x%05X, want 0x07C94", got)
	}
}

func TestQRCodeRejectsOversizedOrEmpty(t *testing.T) {
	if _, err := EncodeQRCode(""); err == nil {
		t.Fatalf("expected error for empty payload")
	}
	if _, err := EncodeQRCode(strings.Repeat("X", 451)); err == nil {
		t.Fatalf("expected error for >450 byte payload")
	}
}

func TestQRCodeSVGPathMatchesMatrix(t *testing.T) {
	mgr := NewPairingManager()
	started, err := mgr.StartSession("192.168.1.42", 47892)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	qr, err := EncodeQRCode(started.URI)
	if err != nil {
		t.Fatalf("EncodeQRCode: %v", err)
	}
	svg := qr.SVG(4)
	marker := `<path fill="#000000" d="`
	idx := strings.Index(svg, marker)
	if idx < 0 {
		t.Fatalf("SVG missing path")
	}
	rest := svg[idx+len(marker):]
	end := strings.Index(rest, `"/>`)
	if end < 0 {
		t.Fatalf("SVG path unterminated")
	}
	pathData := rest[:end]

	reconstructed := make([][]bool, qr.Size)
	for r := range reconstructed {
		reconstructed[r] = make([]bool, qr.Size)
	}

	// Parse M<x> <y>h<w>v1h-<w>z segments
	for _, seg := range strings.Split(pathData, "z") {
		if seg == "" {
			continue
		}
		var x, y, w, wNeg int
		if _, err := fmt.Sscanf(seg, "M%d %dh%dv1h-%d", &x, &y, &w, &wNeg); err != nil {
			t.Fatalf("failed to parse path segment %q: %v", seg, err)
		}
		if w != wNeg || w <= 0 {
			t.Fatalf("invalid run width in %q", seg)
		}
		r := y - 4
		for dx := 0; dx < w; dx++ {
			c := x - 4 + dx
			if r < 0 || r >= qr.Size || c < 0 || c >= qr.Size {
				t.Fatalf("path coord out of bounds (%d,%d)", r, c)
			}
			reconstructed[r][c] = true
		}
	}

	for r := 0; r < qr.Size; r++ {
		for c := 0; c < qr.Size; c++ {
			if reconstructed[r][c] != qr.Modules[r][c] {
				t.Fatalf("SVG mismatch at (%d,%d): svg=%v matrix=%v", r, c, reconstructed[r][c], qr.Modules[r][c])
			}
		}
	}
}
