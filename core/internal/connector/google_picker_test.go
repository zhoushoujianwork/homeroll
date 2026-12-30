package connector

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGooglePickerCollisionAndRetry(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("2025", 0700); err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("new")))
	names := []string{"photo.jpg", "photo_" + hash[:8] + ".jpg", "photo_" + hash[:16] + ".jpg"}
	for _, name := range names {
		if err := root.WriteFile(filepath.Join("2025", name), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := root.WriteFile("staged", []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		path, err := placeDownloadedFile(root, "staged", "2025", "photo.jpg", hash)
		if err != nil || filepath.Base(path) != "photo_"+hash[:32]+".jpg" {
			t.Fatalf("published: %s %v", path, err)
		}
	}
	for _, name := range names {
		data, err := root.ReadFile(filepath.Join("2025", name))
		if err != nil || string(data) != "old" {
			t.Fatalf("overwritten: %s", name)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "outside")); err == nil {
		if err := root.WriteFile("staged", []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := placeDownloadedFile(root, "staged", "outside", "photo.jpg", hash); err == nil {
			t.Fatal("followed symlink outside download root")
		}
	}
	if name := safePickedFilename(PickedMediaItem{ID: "../../escape"}); filepath.Base(name) != name {
		t.Fatalf("unsafe fallback %s", name)
	}
}

func TestGooglePickerRepeatedPageToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sessionId") != "id" || r.URL.Query().Get("pageSize") != "100" {
			t.Error("unexpected query")
		}
		fmt.Fprint(w, `{"mediaItems":[],"nextPageToken":"repeat"}`)
	}))
	defer srv.Close()
	if _, err := ListPickedMediaItems(t.Context(), srv.Client(), srv.URL, "token", "id"); err == nil || !strings.Contains(err.Error(), "repeated") {
		t.Fatalf("expected repeated page error: %v", err)
	}
}
