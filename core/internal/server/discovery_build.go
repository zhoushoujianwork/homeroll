package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/zhoushoujianwork/rollmori/core/internal/albums"
	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photomodel"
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
	model, store, code, message := d.prepareBuild(ctx)
	if code != 0 {
		discoveryError(w, code, message)
		return
	}
	defer model.Close()
	defer store.Close()
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	enc, ctrl := json.NewEncoder(w), http.NewResponseController(w)
	emit := func(data any) bool { return ctx.Err() == nil && enc.Encode(data) == nil && ctrl.Flush() == nil }
	progress := discoveryProgress{Stage: "start", Total: len(plan.photos)}
	if !emit(progress) {
		return
	}
	done, message := d.indexPlan(ctx, model, store, plan, func(update discoveryProgress) bool { return emit(update) })
	if message != "" {
		emit(map[string]string{"stage": "error", "message": message})
		return
	}
	emit(done)
}

func (d *discovery) buildBackground(w http.ResponseWriter, r *http.Request, slot *photoTaskSlot) {
	if !localPhotoTaskRequest(w, r) {
		return
	}
	if !d.write.TryLock() {
		discoveryError(w, 409, "本机图片任务正在运行，请稍后重试")
		return
	}
	plan, ok := d.consume(w, r, true)
	if !ok {
		d.write.Unlock()
		return
	}
	start := discoveryProgress{Stage: "start", Total: len(plan.photos)}
	task := slot.start(start, false, func(ctx context.Context, emit func(any) bool) photoTaskResult {
		model, store, code, message := d.prepareBuild(ctx)
		if code != 0 {
			return indexBuildFailure(message)
		}
		defer model.Close()
		defer store.Close()
		done, message := d.indexPlan(ctx, model, store, plan, func(update discoveryProgress) bool { return emit(update) })
		if message != "" {
			return indexBuildFailure(message)
		}
		return photoTaskResult{event: done}
	}, d.write.Unlock)
	if task == nil {
		discoveryError(w, 503, "暂时无法启动后台照片索引")
		return
	}
	writeJSON(w, 202, task)
}

func indexBuildFailure(msg string) photoTaskResult {
	return photoTaskResult{event: map[string]string{"stage": "error", "message": msg}, failed: true}
}

func (d *discovery) prepareBuild(ctx context.Context) (*photomodel.Model, *albums.Store, int, string) {
	model, err := photomodel.Open(ctx)
	if err != nil {
		return nil, nil, 503, photomodel.ErrModel.Error()
	}
	if probe, err := model.Infer("status", ""); err != nil || !probe.Ready {
		model.Close()
		return nil, nil, 503, photomodel.ErrModel.Error()
	}
	store, err := d.open(ctx, true)
	if err != nil {
		model.Close()
		return nil, nil, 500, indexError
	}
	return model, store, 0, ""
}

func (d *discovery) indexPlan(ctx context.Context, model *photomodel.Model, store *albums.Store, plan discoveryPreview, emit func(discoveryProgress) bool) (discoveryProgress, string) {
	progress := discoveryProgress{Stage: "progress", Total: len(plan.photos)}
	for _, c := range plan.photos {
		if ctx.Err() != nil {
			return progress, ""
		}
		saved, err := d.indexPhoto(ctx, store, model, c)
		if err != nil {
			if err == photomodel.ErrModel {
				return progress, photomodel.ErrModel.Error()
			}
			return progress, indexSaveError
		}
		if saved {
			progress.Indexed++
		} else {
			progress.Skipped++
		}
		if !emit(progress) {
			return progress, ""
		}
	}
	progress.Stage = "done"
	return progress, ""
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
