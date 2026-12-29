//go:build unix

package connector

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/storagepath"
)

func statfsSpace(path string) (freeBytes int64, totalBytes int64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bsize := uint64(st.Bsize)
	total := uint64(st.Blocks) * bsize
	free := uint64(st.Bavail) * bsize
	return int64(free), int64(total), true
}

func isWritableZeroWrite(path string) bool {
	// W_OK == 2 on POSIX (macOS + Linux)
	return syscall.Access(path, 2) == nil
}

func unixMountPaths(baseDir string) []string {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return nil
	}
	var paths []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, ".") && !skipVolumeNames[strings.ToLower(name)] {
			paths = append(paths, filepath.Join(baseDir, name))
		}
	}
	return paths
}

func inspectUnixMount(mountPath string) domain.StorageVolume {
	// Use Lstat to skip symlinks (e.g. /Volumes/Macintosh HD -> /)
	linfo, err := os.Lstat(mountPath)
	if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
		return domain.StorageVolume{}
	}
	freeBytes, totalBytes, ok := statfsSpace(mountPath)
	if !ok || totalBytes <= 0 {
		return domain.StorageVolume{}
	}
	return domain.StorageVolume{
		Name:          filepath.Base(mountPath),
		MountPath:     mountPath,
		SuggestedPath: storagepath.DefaultDir(mountPath, "-Archive"),
		TotalBytes:    totalBytes,
		FreeBytes:     freeBytes,
		UsedBytes:     max(totalBytes-freeBytes, 0),
		Writable:      isWritableZeroWrite(mountPath),
		IsExternal:    true,
	}
}

func inspectUnixMountDir(baseDir string, configuredTarget string) []domain.StorageVolume {
	var out []domain.StorageVolume
	for _, path := range unixMountPaths(baseDir) {
		if vol := inspectUnixMount(path); vol.MountPath != "" {
			vol.AlreadyConfigured = isPathUnderMount(configuredTarget, path)
			out = append(out, vol)
		}
	}
	return out
}

// macOS can suspend filesystem calls while waiting for a permission prompt.
// Reuse the in-flight call for each path even after the HTTP caller times out.
type mountProbes[T any] struct {
	mu     sync.Mutex
	active map[string]func(context.Context) T
}

func (p *mountProbes[T]) start(path string, probe func(string) T) func(context.Context) T {
	p.mu.Lock()
	defer p.mu.Unlock()
	if wait := p.active[path]; wait != nil {
		return wait
	}
	// Bound outstanding syscalls even if mount points keep changing.
	if len(p.active) >= 32 {
		return func(context.Context) (zero T) { return }
	}
	if p.active == nil {
		p.active = make(map[string]func(context.Context) T)
	}
	done := make(chan struct{})
	var value T
	wait := func(ctx context.Context) T {
		select {
		case <-done:
			return value
		case <-ctx.Done():
			// Another mount may have consumed the shared budget.
			select {
			case <-done:
				return value
			default:
				var zero T
				return zero
			}
		}
	}
	p.active[path] = wait
	go func() {
		value = probe(path)
		p.mu.Lock()
		delete(p.active, path)
		close(done)
		p.mu.Unlock()
	}()
	return wait
}

var macMountList mountProbes[[]string]
var macMountInfo mountProbes[domain.StorageVolume]

func inspectMacVolumes(configuredTarget string) []domain.StorageVolume {
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	paths := macMountList.start("/Volumes", unixMountPaths)(ctx)
	var probes []func(context.Context) domain.StorageVolume
	for _, path := range paths {
		probes = append(probes, macMountInfo.start(path, inspectUnixMount))
	}
	var out []domain.StorageVolume
	for _, wait := range probes {
		if vol := wait(ctx); vol.MountPath != "" {
			vol.AlreadyConfigured = isPathUnderMount(configuredTarget, vol.MountPath)
			out = append(out, vol)
		}
	}
	return out
}

func detectStorageVolumesPlatform(configuredTarget string) []domain.StorageVolume {
	if runtime.GOOS == "darwin" {
		return inspectMacVolumes(configuredTarget)
	}
	var out []domain.StorageVolume
	if user := os.Getenv("USER"); user != "" {
		out = append(out, inspectUnixMountDir(filepath.Join("/media", user), configuredTarget)...)
	}
	out = append(out, inspectUnixMountDir("/mnt", configuredTarget)...)
	return out
}

func volumeSpaceForPathPlatform(targetPath string) (online bool, freeBytes int64, totalBytes int64) {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return false, 0, 0
	}
	cleaned = filepath.Clean(cleaned)

	// Guard against unplugged external volumes: if the path targets /Volumes/<Name>/...
	// on macOS and /Volumes/<Name> itself is missing, do NOT fall back to the root filesystem.
	if runtime.GOOS == "darwin" && strings.HasPrefix(cleaned, "/Volumes/") {
		parts := strings.Split(strings.TrimPrefix(cleaned, "/Volumes/"), "/")
		if len(parts) > 0 && parts[0] != "" {
			volRoot := filepath.Join("/Volumes", parts[0])
			if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
				return false, 0, 0
			}
		}
	}
	if runtime.GOOS == "linux" {
		if strings.HasPrefix(cleaned, "/mnt/") {
			parts := strings.Split(strings.TrimPrefix(cleaned, "/mnt/"), "/")
			if len(parts) > 0 && parts[0] != "" {
				volRoot := filepath.Join("/mnt", parts[0])
				if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
					return false, 0, 0
				}
			}
		} else if strings.HasPrefix(cleaned, "/media/") {
			parts := strings.Split(strings.TrimPrefix(cleaned, "/media/"), "/")
			if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
				volRoot := filepath.Join("/media", parts[0], parts[1])
				if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
					return false, 0, 0
				}
			}
		}
	}

	// Walk up to the nearest existing ancestor directory
	cur := cleaned
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			free, total, ok := statfsSpace(cur)
			if !ok {
				return false, 0, 0
			}
			return true, free, total
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false, 0, 0
		}
		cur = parent
	}
}
