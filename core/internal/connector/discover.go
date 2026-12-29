package connector

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type LocalCandidate struct {
	Path             string            `json:"path"`
	Name             string            `json:"name"`
	Kind             domain.SourceKind `json:"kind"`
	Tag              string            `json:"tag"`
	MediaCount       int               `json:"media_count"`
	TotalBytes       int64             `json:"total_bytes"`
	HasMore          bool              `json:"has_more"`
	SampleNames      []string          `json:"sample_names,omitempty"`
	AlreadyConnected bool              `json:"already_connected"`
	SourceID         string            `json:"source_id,omitempty"`
	Note             string            `json:"note,omitempty"`
}

type RescanReport struct {
	SourcesRescanned int         `json:"sources_rescanned"`
	MediaIndexed     int         `json:"media_indexed"`
	NewAssets        int         `json:"new_assets"`
	DuplicateHits    int         `json:"duplicate_hits"`
	SkippedUnchanged int         `json:"skipped_unchanged"`
	PerSource        []ScanStats `json:"per_source"`
	Errors           []string    `json:"errors,omitempty"`
}

var skipDiscoverDirNames = map[string]bool{
	"node_modules":    true,
	".git":            true,
	".svn":            true,
	".hg":             true,
	".trash":          true,
	".trashes":        true,
	".spotlight-v100": true,
	".fseventsd":      true,
	".documentrevisions-v100": true,
	".temporaryitems": true,
	"temporaryitems":  true,
	"library":         true,
	"applications":    true,
	"system":          true,
	"users":           true,
	"github":          true,
	"gitlab":          true,
	"dev-tools":       true,
	"parallels":       true,
	"squareline":      true,
	"target":          true,
	"__pycache__":     true,
	"venv":            true,
	".venv":           true,
	"caches":          true,
	"cache":           true,
	"volumes":         true,
	"opt":             true,
	"usr":             true,
	"var":             true,
	"private":         true,
	"bin":             true,
	"sbin":            true,
}

var skipVolumeNames = map[string]bool{
	"macintosh hd":        true,
	"macintosh hd - data": true,
	"preboot":             true,
	"recovery":            true,
	"vm":                  true,
	"update":              true,
	"timemachine":         true,
}

func readDirBounded(dir string, timeout time.Duration) ([]os.DirEntry, error) {
	type res struct {
		entries []os.DirEntry
		err     error
	}
	ch := make(chan res, 1)
	go func() {
		entries, err := os.ReadDir(dir)
		ch <- res{entries: entries, err: err}
	}()
	select {
	case r := <-ch:
		return r.entries, r.err
	case <-time.After(timeout):
		return nil, fmt.Errorf("readDir timeout: %s", dir)
	}
}

func isBundleDir(name string) bool {
	lower := strings.ToLower(name)
	for _, suf := range []string{".photoslibrary", ".photoboothlibrary", ".app", ".framework", ".bundle", ".xcodeproj", ".xcworkspace", ".sparsebundle", ".dmg"} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

func probeDirForMedia(dir string, maxDepth int, maxInspect int, deadline time.Time, excluded folderSet) (count int, totalBytes int64, hasMore bool, hasTakeoutJSON bool, samples []string) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return 0, 0, false, false, nil
	}
	baseDepth := strings.Count(filepath.Clean(absDir), string(os.PathSeparator))
	inspected := 0

	_ = filepath.WalkDir(absDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if time.Now().After(deadline) {
			hasMore = true
			return fs.SkipAll
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if path != absDir {
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if isBundleDir(name) || skipDiscoverDirNames[strings.ToLower(name)] || archiveFolder(name) || excluded.matches(path, d.Info) {
					return filepath.SkipDir
				}
				depth := strings.Count(filepath.Clean(path), string(os.PathSeparator)) - baseDepth
				if depth > maxDepth {
					hasMore = true
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() {
			return nil
		}

		inspected++
		if inspected > maxInspect {
			hasMore = true
			return fs.SkipAll
		}
		lowerName := strings.ToLower(d.Name())
		if strings.HasSuffix(lowerName, ".supplemental-metadata.json") || strings.HasSuffix(lowerName, ".jpg.json") || strings.HasSuffix(lowerName, ".heic.json") {
			hasTakeoutJSON = true
			return nil
		}
		if _, ok := media.ClassifyMedia(path); ok {
			count++
			if info, infoErr := d.Info(); infoErr == nil {
				totalBytes += info.Size()
			}
			if len(samples) < 3 {
				samples = append(samples, d.Name())
			}
		}
		return nil
	})
	return count, totalBytes, hasMore, hasTakeoutJSON, samples
}

func inferCandidateKindAndTag(absPath string, hasTakeoutJSON bool, isExternal bool) (domain.SourceKind, string) {
	lower := strings.ToLower(absPath)
	base := strings.ToLower(filepath.Base(absPath))
	if hasTakeoutJSON || strings.Contains(base, "takeout") || strings.Contains(base, "google photos") {
		return domain.SourceGooglePhotos, "Google Takeout"
	}
	if strings.Contains(base, "一刻") || strings.Contains(base, "yike") || strings.Contains(lower, "yike") {
		return domain.SourceYiKeImport, "一刻导出"
	}
	if isExternal {
		return domain.SourceLocal, "外接硬盘"
	}
	return domain.SourceLocal, "本机目录"
}

// DiscoverLocalCandidates safely probes standard local photo directories and mounted external volumes (read-only, bounded time).
func DiscoverLocalCandidates(db *ledger.DB, extraRoots []string) ([]LocalCandidate, error) {
	excluded := libraryFolders(db)
	appleConnectedID := ""
	if db != nil {
		if err := excluded.addArchive(db); err != nil {
			return nil, err
		}
		sources, err := db.ListSources()
		if err != nil {
			return nil, err
		}
		for _, src := range sources {
			switch src.Kind {
			case domain.SourceApplePhotos:
				appleConnectedID = src.ID
			case domain.SourceLocal, domain.SourceYiKeImport, domain.SourceGooglePhotos:
				excluded.add(src.Location)
			}
		}
	}
	blocked := func(path string) bool {
		abs, err := filepath.Abs(path)
		return err != nil || excluded.contains(abs, true)
	}

	readAllowed := func(dir string) ([]os.DirEntry, error) {
		if blocked(dir) {
			return nil, fs.ErrPermission
		}
		return readDirBounded(dir, 300*time.Millisecond)
	}
	seen := map[string]bool{}
	type probeTask struct {
		abs         string
		displayName string
		isExternal  bool
		maxDepth    int
	}
	var tasks []probeTask
	var out []LocalCandidate

	enqueueDir := func(dir string, displayName string, isExternal bool, maxDepth int) {
		abs, err := filepath.Abs(dir)
		if err != nil || seen[abs] || blocked(abs) {
			return
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return
		}
		seen[abs] = true
		tasks = append(tasks, probeTask{
			abs:         abs,
			displayName: displayName,
			isExternal:  isExternal,
			maxDepth:    maxDepth,
		})
	}

	if len(extraRoots) > 0 {
		for _, root := range extraRoots {
			if entries, err := readAllowed(root); err == nil {
				enqueueDir(root, filepath.Base(root), false, 3)
				for _, e := range entries {
					if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || isBundleDir(e.Name()) || skipDiscoverDirNames[strings.ToLower(e.Name())] {
						continue
					}
					enqueueDir(filepath.Join(root, e.Name()), e.Name(), false, 3)
				}
			}
		}
	} else {
		home, _ := os.UserHomeDir()
		if home != "" {
			// 1. macOS Apple Photos Library detection
			if runtime.GOOS == "darwin" {
				photosLib := filepath.Join(home, "Pictures", "Photos Library.photoslibrary")
				if st, err := os.Stat(photosLib); err == nil && st.IsDir() {
					out = append(out, LocalCandidate{
						Path:             "apple-photos://library",
						Name:             "Mac 苹果相册（系统图库）",
						Kind:             domain.SourceApplePhotos,
						Tag:              "macOS 原生",
						AlreadyConnected: appleConnectedID != "",
						SourceID:         appleConnectedID,
						Note:             "检测到系统图库，通过原生 PhotoKit 只读接入",
					})
				}
			}

			// 2. ~/Pictures subfolders & direct files
			picturesDir := filepath.Join(home, "Pictures")
			if entries, err := readAllowed(picturesDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || isBundleDir(e.Name()) || skipDiscoverDirNames[strings.ToLower(e.Name())] {
						continue
					}
					enqueueDir(filepath.Join(picturesDir, e.Name()), "图片 / "+e.Name(), false, 3)
				}
				enqueueDir(picturesDir, "本机图片目录 (Pictures)", false, 1)
			}

			// 3. ~/Desktop and ~/Downloads (common drop locations for exports, screenshots, Takeout)
			for _, sub := range []struct {
				rel   string
				label string
			}{
				{"Desktop", "桌面 (Desktop)"},
				{"Downloads", "下载 (Downloads)"},
			} {
				p := filepath.Join(home, sub.rel)
				if entries, err := readAllowed(p); err == nil {
					for _, e := range entries {
						if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || isBundleDir(e.Name()) || skipDiscoverDirNames[strings.ToLower(e.Name())] {
							continue
						}
						lower := strings.ToLower(e.Name())
						if strings.Contains(lower, "takeout") ||
							strings.Contains(lower, "photo") ||
							strings.Contains(lower, "dcim") ||
							strings.Contains(lower, "一刻") ||
							strings.Contains(lower, "yike") ||
							strings.Contains(lower, "相册") ||
							strings.Contains(lower, "照片") ||
							strings.Contains(lower, "媒体") {
							enqueueDir(filepath.Join(p, e.Name()), sub.rel+" / "+e.Name(), false, 3)
						}
					}
					enqueueDir(p, sub.label, false, 1)
				}
			}
		}

		// 4. Mounted external volumes on macOS (/Volumes/*)
		if runtime.GOOS == "darwin" {
			if vols, err := readDirBounded("/Volumes", 300*time.Millisecond); err == nil {
				for _, v := range vols {
					vName := v.Name()
					if strings.HasPrefix(vName, ".") || skipVolumeNames[strings.ToLower(vName)] {
						continue
					}
					volPath := filepath.Join("/Volumes", vName)
					if target, linkErr := os.Readlink(volPath); linkErr == nil && target == "/" {
						continue
					}
					if entries, err := readAllowed(volPath); err == nil {
						for _, e := range entries {
							if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || isBundleDir(e.Name()) || skipDiscoverDirNames[strings.ToLower(e.Name())] {
								continue
							}
							enqueueDir(filepath.Join(volPath, e.Name()), vName+" / "+e.Name(), true, 3)
						}
						enqueueDir(volPath, "外接盘 "+vName, true, 1)
					}
				}
			}
		}
	}

	overallDeadline := time.Now().Add(1500 * time.Millisecond)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)

	for _, task := range tasks {
		if time.Now().After(overallDeadline) {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(t probeTask) {
			defer wg.Done()
			defer func() { <-sem }()
			perDeadline := time.Now().Add(120 * time.Millisecond)
			if perDeadline.After(overallDeadline) {
				perDeadline = overallDeadline
			}
			cnt, totalBytes, hasMore, hasTakeoutJSON, samples := probeDirForMedia(t.abs, t.maxDepth, 260, perDeadline, excluded)
			if cnt == 0 && !hasTakeoutJSON {
				return
			}
			kind, tag := inferCandidateKindAndTag(t.abs, hasTakeoutJSON, t.isExternal)
			name := t.displayName
			if name == "" {
				name = filepath.Base(t.abs)
			}
			c := LocalCandidate{
				Path:        t.abs,
				Name:        name,
				Kind:        kind,
				Tag:         tag,
				MediaCount:  cnt,
				TotalBytes:  totalBytes,
				HasMore:     hasMore,
				SampleNames: samples,
			}
			mu.Lock()
			out = append(out, c)
			mu.Unlock()
		}(task)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	mu.Lock()
	result := append([]LocalCandidate{}, out...)
	mu.Unlock()

	sort.Slice(result, func(i, j int) bool {
		if result[i].AlreadyConnected != result[j].AlreadyConnected {
			return !result[i].AlreadyConnected
		}
		if (result[i].Kind == domain.SourceApplePhotos) != (result[j].Kind == domain.SourceApplePhotos) {
			return result[i].Kind == domain.SourceApplePhotos
		}
		if result[i].MediaCount != result[j].MediaCount {
			return result[i].MediaCount > result[j].MediaCount
		}
		return result[i].Path < result[j].Path
	})

	return result, nil
}

// RescanLocalSources performs incremental read-only rescans on one local source (if sourceID != "") or all filesystem sources.
func RescanLocalSources(db *ledger.DB, sourceID string) (RescanReport, error) {
	var targets []domain.Source
	if strings.TrimSpace(sourceID) != "" {
		src, err := db.GetSourceByID(sourceID)
		if err != nil {
			return RescanReport{}, fmt.Errorf("source not found: %w", err)
		}
		targets = []domain.Source{src}
	} else {
		all, err := db.ListSources()
		if err != nil {
			return RescanReport{}, err
		}
		for _, s := range all {
			if strings.Contains(s.Location, "://") {
				continue
			}
			if s.Kind == domain.SourceLocal || s.Kind == domain.SourceYiKeImport || s.Kind == domain.SourceGooglePhotos {
				targets = append(targets, s)
			}
		}
	}

	report := RescanReport{
		PerSource: make([]ScanStats, 0, len(targets)),
	}
	library := libraryFolders(db)
	for _, src := range targets {
		if library.contains(src.Location, false) {
			continue
		}
		var stats ScanStats
		var err error
		switch src.Kind {
		case domain.SourceGooglePhotos:
			stats, err = ScanGoogleTakeoutDirectory(db, src.Name, src.Location)
		case domain.SourceLocal, domain.SourceYiKeImport:
			stats, err = ScanLocalDirectory(db, src.Name, src.Kind, src.Location)
		default:
			report.Errors = append(report.Errors, fmt.Sprintf("%s (%s): remote/native source requires interactive scan", src.Name, src.Kind))
			continue
		}
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", src.Name, err))
			continue
		}
		report.SourcesRescanned++
		report.MediaIndexed += stats.MediaIndexed
		report.NewAssets += stats.NewAssets
		report.DuplicateHits += stats.DuplicateHits
		report.SkippedUnchanged += stats.SkippedUnchanged
		report.PerSource = append(report.PerSource, stats)
	}
	return report, nil
}
