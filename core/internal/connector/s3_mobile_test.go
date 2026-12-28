package connector_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
)

func TestDesktopHandoffOnConfirmedS3Archive(t *testing.T) {
	original := []byte("original")
	digest := sha256.Sum256(original)
	hash := fmt.Sprintf("%x", digest)
	var calls atomic.Int32
	var reject atomic.Bool
	snapshots := make(chan []byte, 8)
	family := fmt.Sprintf("%x", sha256.Sum256([]byte("fam_default")))
	mediaKey := "ours/homeroll-archive/FamilyArchive/2026/12/照片 1+_" + hash[:16] + ".png"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/photos/"+mediaKey && r.Method == "HEAD" {
			w.Header().Set("Content-Length", fmt.Sprint(len(original)))
			w.Header().Set("x-amz-checksum-sha256", base64.StdEncoding.EncodeToString(digest[:]))
			return
		}
		if r.URL.Path != "/photos/ours/.homeroll/sync-v1/"+family+"/desktop.json" || r.Method != "PUT" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		payload, err := io.ReadAll(r.Body)
		if err != nil || r.Header.Get("Authorization") == "" || r.Header.Get("x-amz-content-sha256") != fmt.Sprintf("%x", sha256.Sum256(payload)) {
			t.Error("invalid signature headers")
		}
		if reject.Load() {
			http.Error(w, "test-secret", 403)
			return
		}
		snapshots <- payload
	}))
	defer srv.Close()
	db, plan, cfg := archiveFixture(t, srv, original, []byte("removed"))
	device, err := db.CreateMobileDevice("private-phone", "", "", "", "ios", "", "private-token")
	if err != nil {
		t.Fatal(err)
	}
	removed, err := db.GetReplicaByID(plan.Items[1].ReplicaID)
	if err != nil {
		t.Fatal(err)
	}
	plan.Items = plan.Items[:1]
	log, err := db.MarkReplicaTrashed(removed, "trash", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetDeletionScope(log.ID, "cloud_archive"); err != nil {
		t.Fatal(err)
	}
	run := func(confirm bool) error {
		_, err := connector.ArchiveToS3(t.Context(), db, plan, cfg, confirm, nil)
		return err
	}
	if run(false) == nil || calls.Load() != 0 {
		t.Fatal("unconfirmed write")
	}
	check := func(marks []string, covered bool) {
		t.Helper()
		if err := run(true); err != nil {
			t.Fatal(err)
		}
		if len(snapshots) != 1 {
			t.Fatal("expected one desktop snapshot")
		}
		body := <-snapshots
		var doc struct {
			Version   int
			Family    string
			UpdatedAt string   `json:"updated_at"`
			Deleted   []string `json:"cloud_deleted"`
			Objects   map[string]struct {
				Key  string
				Size int
			}
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339, doc.UpdatedAt); err != nil {
			t.Fatal(err)
		}
		if doc.Version != 1 || doc.Family != family || doc.Deleted == nil || !slices.Equal(doc.Deleted, marks) || doc.Objects == nil || strings.Contains(string(body), "private-") || strings.Contains(string(body), "test-secret") {
			t.Fatalf("bad snapshot %s", body)
		}
		if covered {
			if len(doc.Objects) != 1 || doc.Objects[hash].Key != mediaKey || doc.Objects[hash].Size != len(original) {
				t.Fatalf("bad coverage %s", body)
			}
		} else if len(doc.Objects) != 0 {
			t.Fatal("other destination leaked")
		}
	}
	check([]string{removed.SHA256}, true)
	plan.Items = nil
	if err := db.SetDeletionScope(log.ID, "local_archive"); err != nil {
		t.Fatal(err)
	}
	check([]string{}, true)
	cfg.Endpoint = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	plan.TargetLocation, err = connector.ArchiveS3Location(cfg)
	if err != nil {
		t.Fatal(err)
	}
	check([]string{}, false)
	reject.Store(true)
	if err := run(true); err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("unsafe error %v", err)
	}
	if err := db.RevokeMobileDevice(device.ID); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	if err := run(true); err != nil || calls.Load() != before {
		t.Fatal("revoked family received snapshot", err)
	}
}
