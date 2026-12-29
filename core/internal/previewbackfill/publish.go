package previewbackfill

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

var stale = errors.New("预览计划已失效，请重新生成")

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	info, e := root.Lstat(name)
	if e != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, stale
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, stale
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(data)) != info.Size() {
		return nil, stale
	}
	return data, nil
}

func (item preview) read(root *os.Root) ([]byte, error) {
	data, e := readRegular(root, item.ID+".jpg", 512<<10)
	if e != nil || len(data) != item.Size || hash(data) != item.Digest {
		return nil, stale
	}
	dims, e := jpeg.DecodeConfig(bytes.NewReader(data))
	if e != nil || max(dims.Width, dims.Height) > 560 {
		return nil, stale
	}
	return data, nil
}

func loadPlan(id, loc string) (plan, error) {
	var p plan
	if _, e := hex.DecodeString(id); e != nil || len(id) != 64 {
		return p, stale
	}
	path := filepath.Join(os.TempDir(), "hr-preview-"+id)
	info, e := os.Lstat(path)
	if e != nil || !info.IsDir() {
		return p, stale
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		return p, stale
	}
	defer root.Close()
	raw, e := readRegular(root, "plan.json", 64<<20)
	if e != nil || hash(raw) != id || json.Unmarshal(raw, &p) != nil || p.Location != loc {
		return p, stale
	}
	seen := make(map[string]bool)
	for _, item := range p.Entries {
		if _, e := hex.DecodeString(item.ID); e != nil || len(item.ID) != 64 || seen[item.ID] {
			return p, stale
		}
		seen[item.ID] = true
		if _, e := item.read(root); e != nil {
			return p, stale
		}
	}
	return p, nil
}

// Publish validates the entire reviewed plan before retrieving credentials.
// Each staged image is checked again immediately before its conditional PUT.
func Publish(ctx context.Context, db *ledger.DB, store *connector.S3SecretStore, client *http.Client, st Status, report func(Status)) error {
	c, loc, e := current(db)
	if e != nil {
		return e
	}
	p, e := loadPlan(st.PlanID, loc)
	if e != nil || len(p.Entries) == 0 {
		return stale
	}
	var src []ledger.ColdPreviewSource
	if p.RestoredAssetID != "" {
		if len(p.Entries) != 1 {
			return stale
		}
		row, err := db.RestoredPreviewSource(ctx, loc, c.Bucket, c.Prefix, p.RestoredAssetID)
		if err != nil {
			return stale
		}
		src = []ledger.ColdPreviewSource{row}
	} else {
		src, e = db.ColdPreviewSources(ctx, loc, c.Bucket, c.Prefix)
	}
	if e != nil {
		return stale
	}
	valid := make(map[string]bool)
	for _, row := range src {
		valid[source(row).id()] = true
	}
	st.Bytes = 0
	for _, item := range p.Entries {
		if !valid[item.ID] {
			return stale
		}
		st.Bytes += item.Size
	}
	st.State = "publishing"
	st.Target = strings.TrimSuffix(c.Bucket+"/"+c.Prefix, "/")
	st.Generated = len(p.Entries)
	st.Candidates = len(valid)
	report(st)
	root, e := os.OpenRoot(filepath.Join(os.TempDir(), "hr-preview-"+st.PlanID))
	if e != nil {
		return stale
	}
	defer root.Close()
	var ok bool
	c.AccessKeyID, c.SecretAccessKey, ok = store.ResolveForDestination(c)
	if !ok {
		return errors.New("请先保存当前云归档目标的凭据")
	}
	c.HTTPClient = client
	for _, item := range p.Entries {
		b, e := item.read(root)
		if e != nil {
			return stale
		}
		if connector.PublishColdPreview(ctx, c, item.ID, b) != nil {
			st.Failed++
			report(st)
			return errors.New("发布中断，请检查云端权限和网络后重新预览")
		}
		st.Published++
		report(st)
	}
	st.State = "completed"
	report(st)
	return nil
}
