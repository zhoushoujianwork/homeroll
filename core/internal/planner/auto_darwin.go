package planner

import (
	"bytes"
	"context"
	"encoding/xml"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Device numbers can change after reconnecting a USB drive. diskutil exposes
// the persistent volume UUID without any write or marker in the archive.
func autoVolume(base, target string) (string, error) {
	var fs syscall.Statfs_t
	if syscall.Statfs(base, &fs) != nil {
		return "", ErrAutoOffline
	}
	var mount []byte
	for _, b := range fs.Mntonname {
		if b == 0 {
			break
		}
		mount = append(mount, byte(b))
	}
	path := string(mount)
	if strings.HasPrefix(target, "/Volumes/") {
		volume := "/Volumes/" + strings.SplitN(strings.TrimPrefix(target, "/Volumes/"), "/", 2)[0]
		if path != volume {
			return "", ErrAutoOffline
		}
		if filepath.Clean(target) == volume {
			return "", errAutoTarget
		}
	}
	if path == "" {
		return "", ErrAutoOffline
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", path).Output()
	if err != nil {
		return "", ErrAutoOffline
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	var key string
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", ErrAutoOffline
		}
		tag, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if tag.Name.Local == "key" {
			if decoder.DecodeElement(&key, &tag) != nil {
				return "", ErrAutoOffline
			}
		} else if key == "VolumeUUID" && tag.Name.Local == "string" {
			var id string
			if decoder.DecodeElement(&id, &tag) == nil && id != "" {
				return id, nil
			}
			return "", ErrAutoOffline
		}
	}
}
