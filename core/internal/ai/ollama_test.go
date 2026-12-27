package ai

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLocalOllamaCatalog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[
				{"name":"glm-5:cloud","remote_host":"https://ollama.com"},
				{"name":"kimi-k2.5:cloud"},
				{"name":"local:latest","remote_model":"not-local"},
				{"name":"qwen2.5vl:7b","remote_host":"https://ollama.com"},
				{"name":"gemma3:1b","capabilities":["completion"],"size":123},
				{"name":"test-v:latest","capabilities":["vision","completion"],"size":345},
				{"name":"test-v"},
				{"name":"llama3.2-vision:latest"}
			]}`)
		case "/api/ps":
			fmt.Fprint(w, `{"models":[{"model":"test-v"}]}`)
		default:
			t.Errorf("unexpected request during read-only probe: %s", r.URL)
		}
	}))
	defer srv.Close()
	status := LocalOllamaStatus(t.Context(), srv.URL)
	if !status.Online || status.CloudCount != 4 || len(status.Models) < 4 {
		t.Fatalf("bad status: %+v", status)
	}
	seen := map[string]bool{}
	for _, m := range status.Models {
		key := modelKey(m.ID)
		if seen[key] || status.cloud[key] || m.SizeBytes == 0 && !m.Installed {
			t.Fatalf("bad catalog entry: %+v", m)
		}
		seen[key] = true
	}
	a, b := status.Models[0], status.Models[1]
	if !a.Installed || a.Vision || a.Running || a.SizeBytes != 123 ||
		!b.Installed || !b.Vision || !b.Running || b.SizeBytes != 345 || status.Models[3].Installed {
		t.Fatalf("capabilities, ordering or running status incorrect: %+v", status.Models)
	}
	preset := ListProviderPresets(t.Context(), srv.URL)[7]
	if preset.DefaultModel != "test-v:latest" || len(preset.LocalModels) != 3 {
		t.Fatalf("unsafe provider default: %+v", preset)
	}
	for _, id := range []string{"local", "library/local:latest", "QWEN2.5VL:7B"} {
		if _, err := PlanOllama(t.Context(), srv.URL, id); !errors.Is(err, errOllamaCloud) {
			t.Errorf("cloud alias %q allowed: %v", id, err)
		}
	}
	plan, err := PlanOllama(t.Context(), srv.URL, "test-v")
	if err != nil || plan.NeedsPull || plan.Model != "test-v:latest" {
		t.Fatalf("already installed: %+v, %v", plan, err)
	}
}

func TestOllamaSelectorsAndOfflineStatus(t *testing.T) {
	for _, id := range []string{"", "../etc", "evil.test/name", "a/b/c", "http://bad/test", "a:1/xx", "foo:cloud", "foo:70B-CLOUD", "foo-cloud:latest", "a b", "a\nb", "a?b", "-v", "m:tag:x"} {
		if err := validOllamaModel(id); err == nil {
			t.Errorf("accepted %q", id)
		}
	}
	for _, id := range []string{"qwen2.5vl:7b", "team/model:Q4_K_M", "gemma3"} {
		if err := validOllamaModel(id); err != nil {
			t.Errorf("rejected %q: %v", id, err)
		}
	}
	for _, host := range []string{"https://ollama.com", "http://foo@localhost", "http://[::1]/proxy", "http://example.org"} {
		if loopbackOllama(host) {
			t.Errorf("accepted host %s", host)
		}
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	status := LocalOllamaStatus(t.Context(), srv.URL)
	if status.Online || len(status.Models) < 2 || status.Models[0].ID != "qwen2.5vl:7b" || status.Models[0].Installed {
		t.Fatalf("offline suggestions missing: %+v", status)
	}
	if _, err := PlanOllama(t.Context(), srv.URL, "qwen2.5vl:7b"); !errors.Is(err, ErrOllamaOffline) {
		t.Fatalf("expected offline error, got %v", err)
	}
}

func TestOllamaFakeIPRequiresKnownTargetAndRange(t *testing.T) {
	const host = "dd20bb891979d25aebc8bec07b2b3bbc.r2.cloudflarestorage.com"
	for _, tc := range []struct {
		host, ip string
		want     bool
	}{
		{host, "198.18.0.88", true},
		{host, "198.19.255.255", true},
		{"registry.ollama.ai", "2001:2::58", true},
		{host, "2001:2:1::58", false},
		{host, "198.20.0.1", false},
		{host, "127.0.0.1", false},
		{host, "198.18.0.88.invalid", false},
		{host + ".example", "198.18.0.88", false},
	} {
		err := ollamaPullError("redirect target not allowed: " + tc.host + " resolves to non-public " + tc.ip)
		if errors.Is(err, errOllamaFakeIP) != tc.want {
			t.Errorf("unexpected classification for %s -> %s: %v", tc.host, tc.ip, err)
		}
	}
}

func TestOllamaPullErrorTruncatesUTF8Runes(t *testing.T) {
	// Byte 200 lands mid-rune on a 3-byte CJK character; truncation must stay valid UTF-8.
	detail := strings.Repeat("a", 199) + "下载地址" + strings.Repeat("错", 30) + " https://example.com/signed?X-Amz-Signature=secret"
	msg := ollamaPullError(detail).Error()
	if !utf8.ValidString(msg) {
		t.Fatalf("invalid UTF-8 after truncation: %q", msg)
	}
	if strings.Contains(msg, "secret") || strings.Contains(msg, "https://") {
		t.Fatalf("signed URL leaked: %q", msg)
	}
	if got := utf8.RuneCountInString(msg); got > len([]rune("模型下载失败："))+200 {
		t.Fatalf("expected rune count <= 207, got %d (%q)", got, msg)
	}
}
