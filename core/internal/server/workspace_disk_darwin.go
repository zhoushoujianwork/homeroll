package server

import (
	"context"
	"encoding/xml"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	"golang.org/x/sys/unix"
)

func requiresWorkspaceVolume(path string) bool {
	return strings.HasPrefix(path, "/Volumes/")
}

// Only probe mounted external volumes. Recheck the UUID and directory on each
// access; diskutil is needed only for classification before the initial choice.
func probeWorkspaceDisk(path string, choose bool) workspaceDisk {
	if !requiresWorkspaceVolume(path) {
		return workspaceDisk{}
	}
	parts := strings.Split(strings.TrimPrefix(path, "/Volumes/"), "/")
	if len(parts) < 2 || parts[0] == "" || filepath.Clean(path) != path {
		return workspaceDisk{}
	}
	if choose {
		for _, part := range parts {
			if strings.HasPrefix(part, ".") {
				return workspaceDisk{}
			}
			switch strings.ToLower(part) {
			case "system volume information", "rollmori-originals", "homeroll-originals", "rollmori-transit", "homeroll-transit", "backups.backupdb", "$recycle.bin":
				return workspaceDisk{}
			}
		}
	}
	mount := "/Volumes/" + parts[0]
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return workspaceDisk{}
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) != nil || fs.Flags&unix.MNT_LOCAL == 0 || fs.Flags&unix.MNT_RDONLY != 0 || unix.Access(path, unix.W_OK|unix.X_OK) != nil {
		return workspaceDisk{}
	}
	var mounted []byte
	for _, c := range fs.Mntonname {
		if c == 0 {
			break
		}
		mounted = append(mounted, byte(c))
	}
	if string(mounted) != mount {
		return workspaceDisk{}
	}
	id, err := planner.MountedVolumeUUID(path)
	if err != nil || id == "" {
		return workspaceDisk{}
	}
	disk := workspaceDisk{volume: id, free: uint64(fs.Bavail) * uint64(fs.Bsize)}
	if choose {
		disk.ssd = externalSSD(mount, id)
	}
	return disk
}

var workspaceMedia sync.Map

func externalSSD(mount, id string) bool {
	if v, ok := workspaceMedia.Load(id); ok {
		return v.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", mount).Output()
	if err != nil {
		return false
	}
	ssd, known := parseWorkspaceMedia(data, mount, id)
	if known {
		workspaceMedia.Store(id, ssd)
	}
	return ssd
}

func parseWorkspaceMedia(data []byte, mount, id string) (bool, bool) {
	var plist struct {
		Dict struct {
			Fields []struct {
				XMLName xml.Name
				Text    string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if xml.Unmarshal(data, &plist) != nil {
		return false, false
	}
	values := map[string]string{}
	fields := plist.Dict.Fields
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i].XMLName.Local != "key" {
			return false, false
		}
		key := fields[i].Text
		value := fields[i+1]
		switch value.XMLName.Local {
		case "string":
			if key == "VolumeUUID" || key == "MountPoint" {
				values[key] = value.Text
			}
		case "true", "false":
			values[key] = value.XMLName.Local
		}
	}
	if values["MountPoint"] != mount || !strings.EqualFold(values["VolumeUUID"], id) {
		return false, false
	}
	return values["SolidState"] == "true" && values["Internal"] == "false" && values["OSInternalMedia"] != "true", true
}
