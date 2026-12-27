//go:build darwin

package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	darwinCmdTimeout     = 250 * time.Millisecond
	darwinDiskTimeout    = 300 * time.Millisecond
	darwinMetricsCache   = 1 * time.Second
	darwinStorageCache   = 5 * time.Minute
)

var (
	darwinSysMu       sync.Mutex
	darwinSysCached   SystemMetrics
	darwinSysCachedAt time.Time

	darwinStorageMu    sync.Mutex
	darwinStorageEntry = map[string]cachedStorage{}
)

type cachedStorage struct {
	kind      StorageKind
	expiresAt time.Time
}

func probeSystemPlatform() SystemMetrics {
	now := time.Now()
	darwinSysMu.Lock()
	if !darwinSysCachedAt.IsZero() && now.Sub(darwinSysCachedAt) < darwinMetricsCache {
		m := darwinSysCached
		darwinSysMu.Unlock()
		return m
	}
	darwinSysMu.Unlock()

	numCPU := max(1, runtime.NumCPU())
	m := SystemMetrics{
		NumCPU:         numCPU,
		LoadRatio:      -1,
		BatteryPercent: -1,
	}

	if load1m, ok := darwinLoad1m(); ok {
		m.Load1m = load1m
		m.LoadRatio = load1m / float64(numCPU)
	}
	m.OnBattery, m.BatteryPercent, m.LowPower = darwinPowerState()

	darwinSysMu.Lock()
	darwinSysCached = m
	darwinSysCachedAt = time.Now()
	darwinSysMu.Unlock()
	return m
}

func darwinLoad1m() (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), darwinCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return 0, false
	}
	return parseDarwinLoadAvg(string(out))
}

func parseDarwinLoadAvg(raw string) (float64, bool) {
	cleaned := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), "{}"))
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

func darwinPowerState() (onBattery bool, pct int, lowPower bool) {
	pct = -1
	ctx, cancel := context.WithTimeout(context.Background(), darwinCmdTimeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "batt").Output(); err == nil {
		onBattery, pct = parseDarwinPmsetBatt(string(out))
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), darwinCmdTimeout)
	defer cancel2()
	if out, err := exec.CommandContext(ctx2, "/usr/bin/pmset", "-g").Output(); err == nil {
		lowPower = parseDarwinLowPower(string(out))
	}
	return onBattery, pct, lowPower
}

func parseDarwinPmsetBatt(raw string) (onBattery bool, pct int) {
	pct = -1
	if strings.Contains(raw, "'Battery Power'") {
		onBattery = true
	}
	for _, field := range strings.Fields(raw) {
		trimmed := strings.TrimRight(field, ";,")
		if strings.HasSuffix(trimmed, "%") {
			if n, err := strconv.Atoi(strings.TrimSuffix(trimmed, "%")); err == nil && n >= 0 && n <= 100 {
				pct = n
				break
			}
		}
	}
	return onBattery, pct
}

func parseDarwinLowPower(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "lowpowermode") {
			return fields[1] == "1"
		}
	}
	return false
}

func probeStoragePlatform(targetPath string) StorageKind {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return StorageUnknown
	}
	cleaned = filepath.Clean(cleaned)

	// Guard unmounted external /Volumes/<Name> targets so we never probe the root volume instead.
	if strings.HasPrefix(cleaned, "/Volumes/") {
		parts := strings.Split(strings.TrimPrefix(cleaned, "/Volumes/"), "/")
		if len(parts) > 0 && parts[0] != "" {
			volRoot := filepath.Join("/Volumes", parts[0])
			if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
				return StorageExternal
			}
		}
	}

	mountRoot := darwinMountRoot(cleaned)
	if mountRoot == "" {
		return StorageUnknown
	}

	now := time.Now()
	darwinStorageMu.Lock()
	if entry, ok := darwinStorageEntry[mountRoot]; ok && now.Before(entry.expiresAt) {
		darwinStorageMu.Unlock()
		return entry.kind
	}
	darwinStorageMu.Unlock()

	kind := inspectDarwinDiskutil(mountRoot)

	darwinStorageMu.Lock()
	darwinStorageEntry[mountRoot] = cachedStorage{
		kind:      kind,
		expiresAt: time.Now().Add(darwinStorageCache),
	}
	darwinStorageMu.Unlock()
	return kind
}

func darwinMountRoot(path string) string {
	cur := path
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			var fs syscall.Statfs_t
			if syscall.Statfs(cur, &fs) == nil {
				var mount []byte
				for _, b := range fs.Mntonname {
					if b == 0 {
						break
					}
					mount = append(mount, byte(b))
				}
				if len(mount) > 0 {
					return string(mount)
				}
			}
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func inspectDarwinDiskutil(mountRoot string) StorageKind {
	ctx, cancel := context.WithTimeout(context.Background(), darwinDiskTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", mountRoot).Output()
	if err != nil {
		if strings.HasPrefix(mountRoot, "/Volumes/") {
			return StorageExternal
		}
		return StorageUnknown
	}
	return parseDarwinDiskutilInfo(string(out), mountRoot)
}

func parseDarwinDiskutilInfo(raw string, mountRoot string) StorageKind {
	var solidState, protocol, location, fsType string
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		switch key {
		case "Solid State":
			solidState = val
		case "Protocol":
			protocol = val
		case "Device Location":
			location = val
		case "Type (Bundle)", "File System Personality":
			if fsType == "" {
				fsType = val
			}
		}
	}

	protoUpper := strings.ToUpper(protocol)
	fsLower := strings.ToLower(fsType)
	if strings.Contains(protoUpper, "SMB") || strings.Contains(protoUpper, "AFP") ||
		strings.Contains(protoUpper, "NFS") || strings.Contains(protoUpper, "WEBDAV") ||
		strings.Contains(fsLower, "smb") || strings.Contains(fsLower, "afp") ||
		strings.Contains(fsLower, "nfs") || strings.Contains(fsLower, "webdav") {
		return StorageNetwork
	}
	if strings.EqualFold(solidState, "Yes") {
		return StorageSSD
	}
	if strings.EqualFold(solidState, "No") {
		return StorageHDD
	}
	// USB NVMe SSD enclosures on macOS often report "Solid State: Info not available" + "Protocol: USB".
	if strings.Contains(protoUpper, "USB") || strings.Contains(protoUpper, "THUNDERBOLT") ||
		strings.EqualFold(location, "External") || strings.HasPrefix(mountRoot, "/Volumes/") {
		return StorageExternal
	}
	return StorageUnknown
}
