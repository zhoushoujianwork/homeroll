package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/zhoushoujianwork/homeroll/core/internal/albums"
	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/photomodel"
)

type discoveryProgress struct {
	Stage   string `json:"stage"`
	Total   int    `json:"total"`
	Indexed int    `json:"indexed"`
	Skipped int    `json:"skipped"`
}

const indexSaveError = "无法保存本机照片索引"

func (d *discovery) build(w http.ResponseWriter, r *http.Request) {
	plan, ok := d.consume(w, r, true)
	if !ok {
		return
	}
	ctx := r.Context()
	model, err := photomodel.Open(ctx)
	if err != nil {
		discoveryError(w, 503, photomodel.ErrModel.Error())
		return
	}
	defer model.Close()
	if probe, err := model.Infer("status", ""); err != nil || !probe.Ready {
		discoveryError(w, 503, photomodel.ErrModel.Error())
		return
	}
	store, err := d.open(ctx, true)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	defer store.Close()
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	enc, ctrl := json.NewEncoder(w), http.NewResponseController(w)
	emit := func(data any) bool { return ctx.Err() == nil && enc.Encode(data) == nil && ctrl.Flush() == nil }
	progress := discoveryProgress{Stage: "start", Total: len(plan.photos)}
	if !emit(progress) {
		return
	}
	progress.Stage = "progress"
	for _, c := range plan.photos {
		saved, err := d.indexPhoto(ctx, store, model, c)
		if err != nil {
			msg := indexSaveError
			if err == photomodel.ErrModel {
				msg = photomodel.ErrModel.Error()
			}
			emit(map[string]string{"stage": "error", "message": msg})
			return
		}
		if saved {
			progress.Indexed++
		} else {
			progress.Skipped++
		}
		if !emit(progress) {
			return
		}
	}
	progress.Stage = "done"
	emit(progress)
}

// A long-running build can overlap a rescan or removable-disk change. Re-read
// the exact previewed replica before inference and commit only unchanged bytes.
// Each successful image is its own transaction, so cancellation can resume.
func (d *discovery) indexPhoto(ctx context.Context, store *albums.Store, model *photomodel.Model, c ledger.PhotoCandidate) (bool, error) {
	current, err := d.db.PhotoCandidates(ctx, []string{c.AssetID}, 1)
	if err != nil {
		return false, err
	}
	if len(current) != 1 || current[0] != c || !connector.ReviewFileCurrent(c) {
		return false, nil
	}
	result, err := model.Infer("image", c.Path)
	if err != nil {
		return false, err
	}
	if result.Error != "" || ctx.Err() != nil || !connector.ReviewFileCurrent(c) {
		return false, nil
	}
	if !indexFaces(c) {
		result.Faces = nil
	}
	if err := store.Put(ctx, c.AssetID, c.SHA256, result.Vector, result.Faces); err != nil {
		return false, err
	}
	return true, nil
}
