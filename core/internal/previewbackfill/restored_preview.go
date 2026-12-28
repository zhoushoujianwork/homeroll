package previewbackfill

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func PreviewRestored(ctx context.Context, db *ledger.DB, assetID string, report func(Status)) error {
	return PreviewRestoredWithStore(ctx, db, &connector.S3SecretStore{}, nil, assetID, report)
}

// PreviewRestoredWithStore stages a single user-confirmed download. Only
// plan.json and its generated JPEG can ever be moved into the publish stage.
func PreviewRestoredWithStore(ctx context.Context, db *ledger.DB, store *connector.S3SecretStore, client *http.Client, assetID string, report func(Status)) error {
	cfg, loc, e := current(db)
	if e != nil {
		return e
	}
	src, e := db.RestoredPreviewSource(ctx, loc, cfg.Bucket, cfg.Prefix, assetID)
	if e != nil {
		return e
	}
	var ok bool
	cfg.AccessKeyID, cfg.SecretAccessKey, ok = store.ResolveForDestination(cfg)
	if !ok {
		return errors.New("请先保存当前云归档目标的凭据")
	}
	cfg.HTTPClient = client
	st := Status{State: "preparing", Candidates: 1, Target: strings.TrimSuffix(cfg.Bucket+"/"+cfg.Prefix, "/")}
	report(st)
	failed := errors.New("无法为这张解冻原片生成预览")
	tmp, e := os.MkdirTemp("", "hr-restored-original-")
	if e != nil {
		return failed
	}
	defer os.RemoveAll(tmp)
	dir, e := os.MkdirTemp("", "hr-preview-stage-")
	if e != nil {
		return failed
	}
	defer os.RemoveAll(dir)
	local := source(src)
	local.File = filepath.Join(tmp, "original"+path.Ext(src.Key))
	f, e := os.OpenFile(local.File, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return failed
	}
	e = connector.DownloadRestoredPreviewSource(ctx, cfg, src, f)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return failed
	}
	item, ok := generate(ctx, local, dir)
	if !ok || os.Remove(local.File) != nil {
		return failed
	}
	if fresh, err := db.RestoredPreviewSource(ctx, loc, cfg.Bucket, cfg.Prefix, assetID); err != nil || fresh != src {
		return stale
	}
	data, e := json.Marshal(plan{Location: loc, Entries: []preview{item}, RestoredAssetID: assetID})
	if e != nil || os.WriteFile(filepath.Join(dir, "plan.json"), data, 0600) != nil {
		return failed
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	id := hash(data)
	dest := filepath.Join(os.TempDir(), "hr-preview-"+id)
	if e = os.Rename(dir, dest); e != nil {
		if _, err := loadPlan(id, loc); err != nil {
			return stale
		}
	}
	st.State = "ready"
	st.Generated = 1
	st.Bytes = item.Size
	st.PlanID = id
	report(st)
	return nil
}
