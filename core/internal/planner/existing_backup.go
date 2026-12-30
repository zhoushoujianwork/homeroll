package planner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

var ErrExistingDirectory = errors.New("请选择与接入来源分开的本地备份目录")

type ExistingPlan struct {
	SourceID             string                  `json:"source_id"`
	Root                 string                  `json:"root"`
	Checked              int                     `json:"checked"`
	Unmatched            int                     `json:"unmatched"`
	Deferred             int                     `json:"deferred"`
	Skipped              int                     `json:"skipped"`
	Items                []ledger.ExistingBackup `json:"items"`
	source               domain.Source
	target               string
	sourceDir, backupDir os.FileInfo
	pairs                []existingPair
}
type existingPair struct{ source, backup os.FileInfo }

func protectedExisting(path string) bool {
	if media.IsPhotoLibraryPath(path) {
		return true
	}
	for _, part := range strings.Split(strings.ToLower(filepath.ToSlash(path)), "/") {
		switch part {
		case ".trash", ".trashes", ".homeroll-trash", ".rollmori-trash", "$recycle.bin", "trash":
			return true
		}
		if strings.HasSuffix(part, ".icloud") || strings.HasSuffix(part, ".photolibrary") || strings.HasPrefix(part, ".trash-") {
			return true
		}
	}
	return false
}

// Check every path component, including directories above the user's selection.
// macOS exposes its temporary directories under system-owned /var and /tmp aliases.
func existingInfo(path string, dir bool) (os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || protectedExisting(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return nil, ErrExistingDirectory
	}
	if runtime.GOOS == "darwin" && (strings.HasPrefix(path, "/tmp/") || strings.HasPrefix(path, "/var/")) {
		path = "/private" + path
	}
	parent := filepath.Dir(path)
	if parent != path {
		if _, err := existingInfo(parent, true); err != nil {
			return nil, err
		}
	}
	st, err := os.Lstat(path)
	if err != nil || existingPlaceholder(st) || st.Mode()&os.ModeSymlink != 0 || st.IsDir() != dir || (!dir && !st.Mode().IsRegular()) {
		return nil, ErrExistingDirectory
	}
	return st, nil
}

func intersectsDir(path string, other os.FileInfo) bool {
	for {
		info, err := os.Stat(path)
		if err != nil || os.SameFile(info, other) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func (p *ExistingPlan) dirsCurrent() bool {
	for name, old := range map[string]os.FileInfo{p.source.Location: p.sourceDir, p.Root: p.backupDir} {
		now, err := existingInfo(name, true)
		if err != nil || !os.SameFile(old, now) {
			return false
		}
	}
	return true
}

func sameExisting(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && existingIdentity(a) == existingIdentity(b)
}

func hashExisting(ctx context.Context, root *os.Root, path string, old os.FileInfo, buf []byte, run *existingRun) (string, error) {
	rel, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", ErrExistingDirectory
	}
	before, err := existingInfo(path, false)
	if err != nil || !sameExisting(old, before) {
		return "", ledger.ErrExistingChanged
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !sameExisting(old, st) {
		return "", ledger.ErrExistingChanged
	}
	h := sha256.New()
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if run != nil {
			run.progress.ReadBytes += int64(n)
			if run.progress.ReadBytes >= run.next || err == io.EOF {
				run.next = run.progress.ReadBytes + 1<<20
				if err := run.notify(ctx); err != nil {
					return "", err
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if st, err := existingInfo(path, false); err != nil || !sameExisting(old, st) {
		return "", ledger.ErrExistingChanged
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func PreviewExisting(ctx context.Context, db *ledger.DB, sourceID, root string, large bool) (*ExistingPlan, error) {
	return previewExisting(ctx, db, sourceID, root, large, nil)
}

func previewExisting(ctx context.Context, db *ledger.DB, sourceID, root string, large bool, run *existingRun) (*ExistingPlan, error) {
	s, err := db.GetSourceByID(sourceID)
	if err != nil || (s.Kind != domain.SourceLocal && s.Kind != domain.SourceYiKeImport && s.Kind != domain.SourceGooglePhotos) {
		return nil, ErrExistingDirectory
	}
	root = filepath.Clean(root)
	sdir, err := existingInfo(s.Location, true)
	if err != nil {
		return nil, err
	}
	bdir, err := existingInfo(root, true)
	if err != nil || intersectsDir(root, sdir) || intersectsDir(s.Location, bdir) || filepath.Dir(root) == root {
		return nil, ErrExistingDirectory
	}
	cfg, err := db.GetArchiveConfig()
	if err != nil {
		return nil, err
	}
	p := &ExistingPlan{SourceID: sourceID, Root: root, source: s, target: cfg.TargetLocation, sourceDir: sdir, backupDir: bdir, Items: []ledger.ExistingBackup{}}
	src, err := os.OpenRoot(s.Location)
	if err != nil {
		return nil, ErrExistingDirectory
	}
	defer src.Close()
	backup, err := os.OpenRoot(root)
	if err != nil {
		return nil, ErrExistingDirectory
	}
	defer backup.Close()
	if !p.dirsCurrent() {
		return nil, ledger.ErrExistingChanged
	}
	bySize := map[int64]map[string]domain.Asset{}
	seen := map[string]bool{}
	for _, group := range []string{"missing", "cloud_only"} {
		candidates, err := db.LocalRepairCandidates(ctx, cfg, sourceID, group)
		if err != nil {
			return nil, err
		}
		for _, a := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			rel, err := filepath.Rel(s.Location, a.CanonicalURI)
			if err != nil || !filepath.IsLocal(rel) {
				p.Skipped++
				continue
			}
			st, statErr := existingInfo(a.CanonicalURI, false)
			if statErr != nil || a.SizeBytes <= 0 || a.SizeBytes != st.Size() || len(a.PrimarySHA256) != 64 {
				p.Skipped++
				continue
			}
			if (!large && a.SizeBytes > 50_000_000) || (run != nil && a.SizeBytes <= 50_000_000) {
				p.Deferred++
				continue
			}
			if bySize[a.SizeBytes] == nil {
				bySize[a.SizeBytes] = map[string]domain.Asset{}
			}
			bySize[a.SizeBytes][strings.ToLower(a.PrimarySHA256)] = a
			p.Checked++
		}
	}
	if run != nil {
		run.progress.Total = p.Checked
		if err := run.notify(ctx); err != nil {
			return nil, err
		}
	}
	// Size filters disk reads only. Hash each possible backup at most once,
	// regardless of how many same-size source files were indexed.
	if p.Checked == 0 {
		return p, ctx.Err()
	}
	buf := make([]byte, 256*1024)
	visited := 0
	err = fs.WalkDir(backup.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		visited++
		if run != nil && visited%100 == 0 {
			if err := run.notify(ctx); err != nil {
				return err
			}
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || protectedExisting(name) || entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		st, err := entry.Info()
		if err != nil {
			return err
		}
		if existingPlaceholder(st) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !st.Mode().IsRegular() {
			return nil
		}
		bucket := bySize[st.Size()]
		if len(bucket) == 0 {
			return nil
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		var key, digest string
		var srcInfo os.FileInfo
		if run != nil {
			key = existingKey(path, st)
			if key != "" {
				digest, srcInfo, err = p.reuse(ctx, db, key, st, bucket)
				if err != nil {
					return err
				}
			}
		}
		reused := srcInfo != nil
		if !reused {
			digest, err = hashExisting(ctx, backup, path, st, buf, run)
			if err != nil {
				return err
			}
		}
		a, ok := bucket[digest]
		if !ok {
			return nil
		}
		if !reused {
			srcInfo, err = existingInfo(a.CanonicalURI, false)
		}
		if err == nil && os.SameFile(st, srcInfo) {
			return nil
		}
		delete(bucket, digest)
		if err == nil && !reused {
			var h string
			h, err = hashExisting(ctx, src, a.CanonicalURI, srcInfo, buf, run)
			if run != nil && run.err != nil {
				return run.err
			}
			if h != digest {
				err = ledger.ErrExistingChanged
			}
		}
		if err != nil {
			p.Checked--
			p.Skipped++
			return ctx.Err()
		}
		if run != nil {
			if reused {
				run.progress.Reused++
			} else if key != "" {
				// Only checkpoint a full match that stayed stable throughout
				// both reads, including time spent paused in a callback.
				current, e := existingInfo(path, false)
				if e != nil || !sameExisting(st, current) {
					return ledger.ErrExistingChanged
				}
				if sourceKey := p.sourceKey(a, srcInfo); sourceKey != "" {
					if err := db.SaveExistingCheckpoint(ctx, sourceID, root, ledger.ExistingCheckpoint{
						AssetID: a.ID, BackupKey: key, SourceKey: sourceKey, SHA256: digest,
					}); err != nil {
						return err
					}
				}
			}
			run.progress.Matched++
			if err := run.notify(ctx); err != nil {
				return err
			}
		}
		p.Items = append(p.Items, ledger.ExistingBackup{AssetID: a.ID, SourcePath: a.CanonicalURI, BackupPath: path, Bytes: a.SizeBytes, SHA256: a.PrimarySHA256, ReplicaID: a.CanonicalReplicaID})
		p.pairs = append(p.pairs, existingPair{srcInfo, st})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if run != nil {
		if err := run.notify(ctx); err != nil {
			return nil, err
		}
		if err := p.checkPairs(ctx); err != nil {
			return nil, err
		}
	} else if !p.dirsCurrent() {
		return nil, ledger.ErrExistingChanged
	}
	p.Unmatched = p.Checked - len(p.Items)
	return p, ctx.Err()
}

func (p *ExistingPlan) Apply(ctx context.Context, db *ledger.DB, confirm bool) (ledger.EvidenceResult, error) {
	var empty ledger.EvidenceResult
	if !confirm || len(p.Items) == 0 || len(p.Items) != len(p.pairs) || !p.dirsCurrent() {
		return empty, ledger.ErrExistingChanged
	}
	src, err := os.OpenRoot(p.source.Location)
	if err != nil {
		return empty, ledger.ErrExistingChanged
	}
	defer src.Close()
	backup, err := os.OpenRoot(p.Root)
	if err != nil {
		return empty, ledger.ErrExistingChanged
	}
	defer backup.Close()
	buf := make([]byte, 256*1024)
	for i, b := range p.Items {
		pair := p.pairs[i]
		h, err := hashExisting(ctx, src, b.SourcePath, pair.source, buf, nil)
		if err != nil || !strings.EqualFold(h, b.SHA256) {
			return empty, ledger.ErrExistingChanged
		}
		h, err = hashExisting(ctx, backup, b.BackupPath, pair.backup, buf, nil)
		if err != nil || !strings.EqualFold(h, b.SHA256) {
			return empty, ledger.ErrExistingChanged
		}
	}
	// A large final file may have taken minutes. Recheck earlier identities,
	// then let the short SQLite transaction validate each active source row.
	if err := p.checkPairs(ctx); err != nil {
		return empty, err
	}
	return db.RegisterExistingBackups(ctx, p.source, p.target, p.Items)
}

func (p *ExistingPlan) checkPairs(ctx context.Context) error {
	if !p.dirsCurrent() {
		return ledger.ErrExistingChanged
	}
	for i, b := range p.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		a, err := existingInfo(b.SourcePath, false)
		if err != nil || !sameExisting(p.pairs[i].source, a) {
			return ledger.ErrExistingChanged
		}
		c, err := existingInfo(b.BackupPath, false)
		if err != nil || !sameExisting(p.pairs[i].backup, c) || os.SameFile(a, c) {
			return ledger.ErrExistingChanged
		}
	}
	return nil
}
