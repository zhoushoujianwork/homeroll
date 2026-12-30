package server

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestMobileFamilyLibraryEvents(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	t.Setenv("HOMEROLL_MOBILE_ADDR", "127.0.0.1:0")
	t.Setenv("ROLLMORI_GATEWAY_URL", "")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, nil)
	srv.SetMobileInboxDir(t.TempDir())
	defer srv.Close()
	lan := srv.MobileHandler()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	read := func(frames <-chan testSSEFrame, event string) {
		t.Helper()
		select {
		case f, ok := <-frames:
			if !ok || f.Event != event {
				t.Fatalf("want %q, received %q", event, f.Event)
			}
			if event == familyLibraryChanged && f.Data != "{}" {
				t.Fatal("unexpected data in family refresh hint")
			}
		case <-ctx.Done():
			t.Fatalf("timed out awaiting %s", event)
		}
	}
	var streams []<-chan testSSEFrame
	connect := func(name string) string {
		t.Helper()
		member, err := db.AddMember(name, "member")
		if err != nil {
			t.Fatal(err)
		}
		var qr mobile.StartPairingResult
		mobileControlRequest(t, srv, "POST", "/api/mobile/pairing/start", fmt.Sprintf(`{"member_id":%q}`, member.ID), 200, &qr)
		grant := completeMobileInvite(t, lan, qr, "")
		r, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d/api/v1/mobile/events", grant.Port), nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+grant.BearerToken)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		frames, _ := startTestSSEReader(resp.Body)
		read(frames, "ready")
		streams = append(streams, frames)
		return grant.BearerToken
	}
	a, b := connect("A"), connect("B")
	expectBoth := func(event string) {
		t.Helper()
		for _, frames := range streams {
			read(frames, event)
		}
	}
	upload := func(token string, photo []byte, code int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/v1/mobile/ingest", bytes.NewReader(photo))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-HomeRoll-SHA256", sha256Hex(photo))
		r.Header.Set("X-HomeRoll-Filename", "private.jpg")
		w := httptest.NewRecorder()
		lan.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("upload returned %d want %d", w.Code, code)
		}
	}
	first, second := makeTestJPEG(t, 49), makeTestJPEG(t, 78)
	upload(a, first, 201)
	expectBoth(familyLibraryChanged)
	upload(b, first, 200) // Same content, new device association.
	expectBoth(familyLibraryChanged)
	upload(a, second, 201)
	expectBoth(familyLibraryChanged)
	origins := func() {
		t.Helper()
		body := fmt.Sprintf(`{"hashes":[%q]}`, sha256Hex(second))
		r := httptest.NewRequest("POST", "/api/v1/mobile/origins", bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+b)
		w := httptest.NewRecorder()
		lan.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	origins()
	expectBoth(familyLibraryChanged)
	// A sentinel on the same ordered hub proves that neither idempotent
	// retry published another refresh or private ingest frame.
	origins()
	upload(b, first, 200)
	srv.hub.Broadcast(hruntime.Event{Type: "scan_completed"})
	expectBoth("scan_completed")
	srv.hub.Broadcast(hruntime.Event{Type: familyLibraryChanged, Payload: map[string]any{"device_id": "private"}})
	expectBoth(familyLibraryChanged)
}
