package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestWorkspacePoster(t *testing.T) {
	f, state, ssd := workFixture(t, 1)
	add := func(name string, data []byte) (string, string) {
		t.Helper()
		path := filepath.Join(ssd, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		_, id, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: state.Layout.Workspace, URI: path, OriginalName: name, SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])})
		if err != nil {
			t.Fatal(err)
		}
		return path, "media/file?replica_id=" + id + "&workspace=" + state.Layout.Workspace
	}
	var still bytes.Buffer
	if err := jpeg.Encode(&still, image.NewGray(image.Rect(0, 0, 160, 90)), nil); err != nil {
		t.Fatal(err)
	}
	path, url := add("still.INSP", still.Bytes())
	f.call(url, nil, 404, nil)
	f.call(url+"&poster=0", nil, 404, nil)
	_, text := add("still.txt", still.Bytes())
	f.call(text+"&poster=1", nil, 404, nil)
	_, invalid := add("broken.insv", []byte("not a video"))
	f.call(invalid+"&poster=1", nil, 404, nil)

	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	protocols, err := exec.Command(bin, "-protocols").Output()
	if err != nil || !bytes.Contains(protocols, []byte("  fd\n")) {
		t.Skip("ffmpeg lacks descriptor input")
	}
	check := func(url string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/"+url+"&poster=1", nil)
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(w.Code, w.Header())
		}
		frame, err := jpeg.Decode(w.Body)
		if err != nil || frame.Bounds().Dx() != 640 || frame.Bounds().Dy() != 360 {
			t.Fatal(err, "expected a 16:9 JPEG frame")
		}
	}
	check(url)
	if err := os.Rename(path, filepath.Join(filepath.Dir(ssd), "outside.insp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(ssd), "outside.insp"), path); err == nil {
		f.call(url+"&poster=1", nil, 404, nil)
	}

	video := filepath.Join(t.TempDir(), "sample.mp4")
	cmd := exec.Command(bin, "-loglevel", "error", "-f", "lavfi", "-i", "color=c=yellow:s=160x90:r=2",
		"-frames:v", "2", "-c:v", "mpeg4", video)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("synthetic video unavailable: %s", out)
	}
	data, err := os.ReadFile(video)
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".INSV", ".360", ".mov", ".mp4", ".lrv"} {
		path, url := add("sample"+ext, data)
		f.call(url, nil, 404, nil)
		check(url)
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(data, after) {
			t.Fatal("poster changed input")
		}
	}
}
