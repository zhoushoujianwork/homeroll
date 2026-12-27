//go:build unix

package connector

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestMountProbeBudgetAndRetry(t *testing.T) {
	var probes mountProbes[string]
	var calls atomic.Int32
	block := make(chan struct{})
	defer close(block)
	started := make(chan struct{}, 1)
	slow := func(path string) string {
		calls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		return path
	}
	wait := probes.start("blocked", slow)
	<-started
	fast := probes.start("healthy", func(path string) string { return path })
	if fast(t.Context()) != "healthy" {
		t.Fatal("normal disk blocked by another probe")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	for range 100 {
		if probes.start("blocked", slow)(ctx) != "" {
			t.Fatal("blocked disk should time out")
		}
	}
	if calls.Load() != 1 || fast(ctx) != "healthy" {
		t.Fatal("repeated probes leaked work or lost an already available disk")
	}
	block <- struct{}{}
	if wait(t.Context()) != "blocked" || probes.start("blocked", func(string) string { return "fresh" })(t.Context()) != "fresh" {
		t.Fatal("probe did not recover after permission wait")
	}
}

func TestUnixMountProbePreservesMetadata(t *testing.T) {
	root := t.TempDir()
	mount := filepath.Join(root, "Photos")
	if err := os.Mkdir(mount, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mount, filepath.Join(root, "Link")); err != nil {
		t.Fatal(err)
	}
	volumes := inspectUnixMountDir(root, filepath.Join(mount, "Archive"))
	if len(volumes) != 1 || !volumes[0].AlreadyConfigured || volumes[0].MountPath != mount || volumes[0].TotalBytes <= 0 {
		t.Fatalf("unexpected volumes: %+v", volumes)
	}
}
