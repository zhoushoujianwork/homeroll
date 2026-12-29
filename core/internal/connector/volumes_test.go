package connector_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
)

func TestDetectStorageVolumesAndVolumeSpaceForPath(t *testing.T) {
	vols := connector.DetectStorageVolumes("")
	if vols == nil {
		t.Fatalf("expected non-nil slice from DetectStorageVolumes")
	}
	for i, v := range vols {
		if v.Name == "" || v.MountPath == "" {
			t.Fatalf("invalid volume entry: %+v", v)
		}
		if v.SuggestedPath != filepath.Join(v.MountPath, "RollMori-Archive") && v.SuggestedPath != filepath.Join(v.MountPath, "HomeRoll-Archive") {
			t.Fatalf("expected archive directory under volume root, got %s", v.SuggestedPath)
		}
		if i > 0 && vols[i-1].FreeBytes < v.FreeBytes {
			t.Fatalf("expected volumes sorted by FreeBytes descending: %+v", vols)
		}
	}

	// Existing local directory with non-existent child subdir should resolve online with real space
	tmp := t.TempDir()
	futureArchive := filepath.Join(tmp, "RollMori-Archive", "Sub")
	online, freeBytes, totalBytes := connector.VolumeSpaceForPath(futureArchive)
	if !online {
		t.Fatalf("expected local temp path %s to be online", futureArchive)
	}
	if runtime.GOOS != "windows" && (totalBytes <= 0 || freeBytes <= 0) {
		t.Fatalf("expected positive space on unix, got free=%d total=%d", freeBytes, totalBytes)
	}

	// Unplugged external volume guard on macOS must report online=false
	if runtime.GOOS == "darwin" {
		unpluggedOnline, uFree, uTotal := connector.VolumeSpaceForPath("/Volumes/__HomeRoll_Unplugged_Disk_Test__/HomeRoll-Archive")
		if unpluggedOnline || uFree != 0 || uTotal != 0 {
			t.Fatalf("expected unplugged /Volumes path to be offline, got online=%v free=%d total=%d", unpluggedOnline, uFree, uTotal)
		}
	}
}
