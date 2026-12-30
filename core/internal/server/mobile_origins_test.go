package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestMobilePhotoOrigins(t *testing.T) {
	t.Setenv("HOMEROLL_DISABLE_BONJOUR", "1")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inbox := t.TempDir()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	srv.SetMobileInboxDir(inbox)
	handler := srv.MobileHandler()
	pair := func(token, role string) ledger.MobileDevice {
		t.Helper()
		m, err := db.AddMember(token, role)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := db.CreateMemberMobileDevice(m.ID, "iPhone", "", "", "", "ios", "", token)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.UpsertMobileDeviceSource(dev, familyInboxPath(inbox, dev), 65); err != nil {
			t.Fatal(err)
		}
		return dev
	}
	first := pair("first", "member")
	second := pair("second", "member")
	pair("readonly", "viewer")
	call := func(token, path string, body []byte, want int, out any) {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/v1/mobile/"+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if path == "ingest" {
			req.Header.Set("X-HomeRoll-Filename", "family.jpg")
			req.Header.Set("X-HomeRoll-SHA256", sha256Hex(body))
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	photo := makeTestJPEG(t, 64)
	var stored struct {
		Path string `json:"stored_path"`
	}
	call("first", "ingest", photo, 201, &stored)
	if !strings.HasPrefix(stored.Path, filepath.Join(inbox, first.MemberID, first.ID)+string(filepath.Separator)) {
		t.Fatalf("unexpected inbox %q", stored.Path)
	}
	call("second", "ingest", photo, 200, nil)
	other := makeTestJPEG(t, 128)
	call("first", "ingest", other, 201, nil)
	page := func(query string, total, length int) []mobilePhotoEntry {
		t.Helper()
		var result struct {
			Total   int
			Photos  []mobilePhotoEntry
			Origins []ledger.MobileOrigin
		}
		call("second", "photos?"+query, nil, 200, &result)
		if result.Total != total || len(result.Photos) != length || len(result.Origins) != 2 {
			t.Fatalf("%s: %+v", query, result)
		}
		return result.Photos
	}
	if photos := page("member_id=me", 1, 1); len(photos[0].Origins) != 2 {
		t.Fatalf("missing duplicate origin: %+v", photos[0])
	}
	page("member_id="+first.MemberID+"&limit=1&offset=1", 2, 1)
	page("member_id="+first.MemberID+"&device_id="+second.ID, 0, 0)
	page("device_id=unrecognized", 0, 0)
	hash := sha256Hex(other)
	body := []byte(fmt.Sprintf(`{"hashes":[%q,%q,%q]}`, hash, hash, strings.Repeat("e", 64)))
	call("readonly", "origins", body, 403, nil)
	call("second", "origins", []byte(`{"hashes":[]}`), 200, nil)
	call("unknown", "origins", body, 401, nil)
	call("second", "origins", []byte(`{"hashes":["invalid"]}`), 400, nil)
	call("second", "origins", []byte(fmt.Sprintf(`{"hashes":[%q],"device_id":"untrusted"}`, hash)), 400, nil)
	oversized := []byte(`{"hashes":[` + strings.Repeat(`"`+hash+`",`, 500) + `"` + hash + `"]}`)
	call("second", "origins", oversized, 400, nil)
	for _, want := range []int{1, 0} {
		var result struct{ Recorded int }
		call("second", "origins", body, 200, &result)
		if result.Recorded != want {
			t.Fatalf("recorded %d want %d", result.Recorded, want)
		}
	}
	photos := page("device_id="+second.ID, 2, 2)
	for _, p := range photos {
		if len(p.Origins) != 2 {
			t.Fatalf("missing origin: %+v", p)
		}
	}
	reps, _, err := db.ListActiveReplicasForAssets([]string{photos[0].ID, photos[1].ID})
	if err != nil || len(reps[photos[0].ID]) != 1 || len(reps[photos[1].ID]) != 1 {
		t.Fatalf("duplicate copies: %+v, %v", reps, err)
	}
	assets, err := db.SearchAssets(ledger.AssetQuery{})
	if err != nil || len(assets) != 2 || assets[0].OwnerMemberID != first.MemberID || assets[1].OwnerMemberID != first.MemberID {
		t.Fatalf("changed ownership: %+v, %v", assets, err)
	}
	if err := db.RevokeMobileDevice(first.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteRevokedMobileDevice(first.ID); err != nil {
		t.Fatal(err)
	}
	page("device_id="+first.ID, 2, 2)
}
