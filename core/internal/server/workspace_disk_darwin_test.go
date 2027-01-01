package server

import (
	"os"
	"strings"
	"testing"
)

func TestWorkspaceExternalDiskProbe(t *testing.T) {
	path := os.Getenv("HOMEROLL_TEST_SSD_PATH")
	if path == "" {
		t.Skip("requires external writable SSD fixture")
	}
	d := probeWorkspaceDisk(path, true)
	if !d.ssd || d.volume == "" || d.free == 0 {
		t.Fatalf("missing SSD: ssd=%v has ID=%v free=%d", d.ssd, d.volume != "", d.free)
	}
	if d.volume != probeWorkspaceDisk(path, false).volume {
		t.Fatal("unstable UUID")
	}
}

func TestWorkspaceDiskPlist(t *testing.T) {
	const good = `<plist><dict><key>MountPoint</key><string>/Volumes/foo</string><key>VolumeUUID</key><string>a-b</string><key>Internal</key><false/><key>SolidState</key><true/></dict></plist>`
	if ok, _ := parseWorkspaceMedia([]byte(good), "/Volumes/foo", "A-B"); !ok {
		t.Fatal("not recognised")
	}
	for _, bad := range []string{"", strings.Replace(good, "foo", "bar", 1), strings.Replace(good, "a-b", "a-c", 1), strings.Replace(good, "true", "false", 1), strings.Replace(good, "false", "true", 1), strings.Replace(good, "SolidState", "Other", 1), strings.Replace(good, "<true/>", "<string>true</string>", 1)} {
		if ok, _ := parseWorkspaceMedia([]byte(bad), "/Volumes/foo", "A-B"); ok {
			t.Fatal(bad)
		}
	}
}
