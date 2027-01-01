package planner

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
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
		return MountedVolumeUUID(path)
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

// DiskManagement may be unavailable to a headless Core. Ask the mounted
// filesystem for the same UUID. Never fall back to a reusable device number.
// MountedVolumeUUID reads the persistent volume identity without spawning diskutil.
func MountedVolumeUUID(path string) (string, error) {
	name, err := unix.BytePtrFromString(path)
	if err != nil {
		return "", ErrAutoOffline
	}
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Volattr: unix.ATTR_VOL_INFO | unix.ATTR_VOL_UUID}
	var reply struct {
		Length uint32
		UUID   [16]byte
	}
	_, _, errno := syscall.Syscall6(unix.SYS_GETATTRLIST, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&reply)), unsafe.Sizeof(reply), 0, 0)
	id := reply.UUID
	if errno != 0 || reply.Length != uint32(unsafe.Sizeof(reply)) || id == [16]byte{} {
		return "", ErrAutoOffline
	}
	return fmt.Sprintf("%X-%X-%X-%X-%X", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}
