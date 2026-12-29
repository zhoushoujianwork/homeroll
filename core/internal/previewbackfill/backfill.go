// Package previewbackfill stages previews without touching any remote object.
package previewbackfill

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type Status struct {
	State      string `json:"state"`
	Candidates int    `json:"candidates"`
	Generated  int    `json:"generated"`
	Skipped    int    `json:"skipped"`
	Bytes      int    `json:"bytes"`
	PlanID     string `json:"plan_id"`
	Published  int    `json:"published"`
	Failed     int    `json:"failed"`
	Error      string `json:"error,omitempty"`
	Target     string `json:"target,omitempty"`
}

type source ledger.ColdPreviewSource
type preview struct {
	ID, Digest string
	Size       int
}
type plan struct {
	Location        string
	Entries         []preview
	RestoredAssetID string `json:",omitempty"`
}

func hash(b []byte) string  { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (s source) id() string { return hash([]byte(fmt.Sprintf("%s\n%d\n%s", s.Key, s.Size, s.Etag))) }

func current(db *ledger.DB) (connector.CloudSyncConfig, string, error) {
	a, err := db.GetArchiveConfig()
	var cfg connector.CloudSyncConfig
	if err != nil || !a.Configured || a.Cloud == nil || (a.TargetKind != "both" && a.TargetKind != "s3-oss") {
		return cfg, "", errors.New("请先配置云归档目标")
	}
	c := a.Cloud
	cfg = connector.CloudSyncConfig{Endpoint: c.Endpoint, Bucket: c.Bucket, Region: c.Region, Prefix: c.Prefix, PathStyle: c.PathStyle}
	if dest, err := connector.ArchiveS3Location(cfg); err != nil || dest != a.CloudLocation {
		return cfg, "", errors.New("云归档目标与索引不匹配")
	}
	return cfg, a.CloudLocation, nil
}

// CurrentTarget binds the displayed label to a full archive location, including endpoint.
func CurrentTarget(db *ledger.DB) (string, string, error) {
	c, loc, err := current(db)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSuffix(c.Bucket+"/"+c.Prefix, "/"), loc, nil
}

func generate(ctx context.Context, s source, dir string) (preview, bool) {
	var empty preview
	st, e := os.Lstat(s.File)
	if e != nil || !st.Mode().IsRegular() || st.Size() != s.Size {
		return empty, false
	}
	f, e := os.Open(s.File)
	if e != nil {
		return empty, false
	}
	defer f.Close()
	h := md5.New()
	n, e := io.Copy(h, f)
	if e != nil || n != s.Size || hex.EncodeToString(h.Sum(nil)) != s.Etag {
		return empty, false
	}
	file := s.File
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		tmp := filepath.Join(dir, s.id()+".resize.jpg")
		defer os.Remove(tmp)
		if exec.CommandContext(ctx, "/usr/bin/sips", "-Z", "560", "-s", "format", "jpeg", s.File, "--out", tmp).Run() == nil {
			file = tmp
		}
	}
	b, e := media.ReviewThumbnailContext(ctx, file)
	if e != nil || len(b) == 0 || len(b) > 512<<10 {
		return empty, false
	}
	now, e := os.Lstat(s.File)
	if e != nil || !os.SameFile(st, now) || !st.ModTime().Equal(now.ModTime()) || st.Size() != now.Size() {
		return empty, false
	}
	if os.WriteFile(filepath.Join(dir, s.id()+".jpg"), b, 0600) != nil {
		return empty, false
	}
	return preview{s.id(), hash(b), len(b)}, true
}

func Preview(ctx context.Context, db *ledger.DB, report func(Status)) error {
	return PreviewAt(ctx, db, "", report)
}

// PreviewAt rejects target changes between the user's action and job startup.
// Publish separately checks the staged location after generation.
func PreviewAt(ctx context.Context, db *ledger.DB, expectedLocation string, report func(Status)) error {
	c, loc, e := current(db)
	if e != nil {
		return e
	}
	if expectedLocation != "" && expectedLocation != loc {
		return stale
	}
	src, e := db.ColdPreviewSources(ctx, loc, c.Bucket, c.Prefix)
	if e != nil {
		return errors.New("无法读取云归档索引")
	}
	grouped := map[string][]source{}
	for _, r := range src {
		s := source(r)
		grouped[s.id()] = append(grouped[s.id()], s)
	}
	st := Status{State: "preparing", Candidates: len(grouped), Target: strings.TrimSuffix(c.Bucket+"/"+c.Prefix, "/")}
	report(st)
	dir, e := os.MkdirTemp("", "hr-preview-stage-")
	if e != nil {
		return errors.New("无法创建预览临时目录")
	}
	// Only disposable files created by this run are stored in dir.
	defer os.RemoveAll(dir)
	jobs := make(chan []source, len(grouped))
	results := make(chan preview, len(grouped))
	for _, group := range grouped {
		jobs <- group
	}
	close(jobs)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for group := range jobs {
				if ctx.Err() != nil {
					return
				}
				var item preview
				for _, s := range group {
					var ok bool
					item, ok = generate(ctx, s, dir)
					if ok {
						break
					}
				}
				results <- item
			}
		})
	}
	go func() { wg.Wait(); close(results) }()
	p := plan{Location: loc}
	for item := range results {
		if item.ID == "" {
			st.Skipped++
		} else {
			p.Entries = append(p.Entries, item)
			st.Generated++
			st.Bytes += item.Size
		}
		report(st)
	}
	if ctx.Err() != nil {
		return errors.New("生成预览已取消")
	}
	sort.Slice(p.Entries, func(i, j int) bool { return p.Entries[i].ID < p.Entries[j].ID })
	data, _ := json.Marshal(p)
	id := hash(data)
	if e = os.WriteFile(filepath.Join(dir, "plan.json"), data, 0600); e != nil {
		return errors.New("无法保存预览计划")
	}
	dest := filepath.Join(os.TempDir(), "hr-preview-"+id)
	if e = os.Rename(dir, dest); e != nil {
		if _, err := loadPlan(id, loc); err != nil {
			return errors.New("无法保存预览，请清理失效临时目录")
		}
	}
	st.State = "ready"
	st.PlanID = id
	report(st)
	return nil
}
