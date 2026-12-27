//go:build linux

package runtime

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const linuxStorageCache = 5 * time.Minute

var (
	linuxStorageMu    sync.Mutex
	linuxStorageEntry = map[string]cachedLinuxStorage{}
)

type cachedLinuxStorage struct {
	kind      StorageKind
	expiresAt time.Time
}

func probeSystemPlatform() SystemMetrics {
	numCPU := max(1, runtime.NumCPU())
	m := SystemMetrics{
		NumCPU:         numCPU,
		LoadRatio:      -1,
		BatteryPercent: -1,
	}

	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v >= 0 {
				m.Load1m = v
				m.LoadRatio = v / float64(numCPU)
			}
		}
	}

	if entries, err := os.ReadDir("/sys/class/power_supply"); err == nil {
		for _, entry := range entries {
			base := filepath.Join("/sys/class/power_supply", entry.Name())
			typ, err := os.ReadFile(filepath.Join(base, "type"))
			if err != nil || !strings.EqualFold(strings.TrimSpace(string(typ)), "Battery") {
				continue
			}
			if st, err := os.ReadFile(filepath.Join(base, "status")); err == nil {
				if strings.EqualFold(strings.TrimSpace(string(st)), "Discharging") {
					m.OnBattery = true
				}
			}
			if capRaw, err := os.ReadFile(filepath.Join(base, "capacity")); err == nil {
				if pct, err := strconv.Atoi(strings.TrimSpace(string(capRaw))); err == nil && pct >= 0 && pct <= 100 {
					m.BatteryPercent = pct
				}
			}
			break
		}
	}

	return m
}

func probeStoragePlatform(targetPath string) StorageKind {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return StorageUnknown
	}
	cleaned = filepath.Clean(cleaned)

	cur := cleaned
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return StorageUnknown
		}
		cur = parent
	}

	dev, fstype, mountPoint := linuxMountForPath(cur)
	if mountPoint == "" {
		return StorageUnknown
	}

	now := time.Now()
	linuxStorageMu.Lock()
	if entry, ok := linuxStorageEntry[mountPoint]; ok && now.Before(entry.expiresAt) {
		linuxStorageMu.Unlock()
		return entry.kind
	}
	linuxStorageMu.Unlock()

	kind := classifyLinuxMount(dev, fstype)

	linuxStorageMu.Lock()
	linuxStorageEntry[mountPoint] = cachedLinuxStorage{
		kind:      kind,
		expiresAt: time.Now().Add(linuxStorageCache),
	}
	linuxStorageMu.Unlock()
	return kind
}

func linuxMountForPath(path string) (dev, fstype, mountPoint string) {
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return "", "", ""
	}
	bestLen := -1
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		mp := strings.ReplaceAll(fields[1], `\040`, " ")
		if path == mp || strings.HasPrefix(path, strings.TrimRight(mp, "/")+"/") {
			if len(mp) > bestLen {
				bestLen = len(mp)
				dev = fields[0]
				mountPoint = mp
				fstype = fields[2]
			}
		}
	}
	return dev, fstype, mountPoint
}

func classifyLinuxMount(dev, fstype string) StorageKind {
	fsLower := strings.ToLower(fstype)
	switch {
	case strings.HasPrefix(fsLower, "nfs"), fsLower == "cifs", fsLower == "smb3", strings.Contains(fsLower, "sshfs"):
		return StorageNetwork
	}
	if !strings.HasPrefix(dev, "/dev/") {
		return StorageUnknown
	}
	resolved, err := filepath.EvalSymlinks(dev)
	if err == nil {
		dev = resolved
	}
	base := linuxBaseBlockDevice(filepath.Base(dev))
	if base == "" {
		return StorageUnknown
	}
	rot, err := os.ReadFile(filepath.Join("/sys/block", base, "queue", "rotational"))
	if err != nil {
		return StorageUnknown
	}
	switch strings.TrimSpace(string(rot)) {
	case "0":
		return StorageSSD
	case "1":
		return StorageHDD
	default:
		return StorageUnknown
	}
}

func linuxBaseBlockDevice(name string) string {
	// Strip partition suffixes: nvme0n1p1 -> nvme0n1, mmcblk0p1 -> mmcblk0, sda1 -> sda.
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		if idx := strings.LastIndexByte(name, 'p'); idx > 0 {
			if _, err := strconv.Atoi(name[idx+1:]); err == nil {
				return name[:idx]
			}
		}
		return name
	}
	return strings.TrimRight(name, "0123456789")
}
