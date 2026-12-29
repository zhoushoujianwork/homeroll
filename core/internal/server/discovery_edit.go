package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/albums"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

const invalidPerson = "人物选择无效，请刷新后重试"

func (e discoveryEdit) valid() bool {
	switch e.Action {
	case "clear":
		return e.Person == "" && e.Target == "" && e.Name == "" && e.Face == ""
	case "rename":
		return e.Person != "" && e.Target == "" && e.Face == ""
	case "split":
		return e.Person != "" && e.Target == "" && e.Name == "" && e.Face != ""
	case "merge":
		return e.Person != "" && e.Target != "" && e.Person != e.Target && e.Name == "" && e.Face == ""
	}
	return false
}

// Include offline members in the confirmation count. Changes apply to entire
// albums, and clearing the index must work even if every disk is disconnected.
func (e discoveryEdit) inspect(ctx context.Context, store *albums.Store) (int, string, string) {
	stored, err := store.Indexed(ctx)
	if err != nil {
		return 0, "", indexError
	}
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if e.Action == "clear" {
		_ = enc.Encode(stored)
		return len(stored), string(hash.Sum(nil)), ""
	}
	groups, err := store.People(ctx, stored)
	if err != nil {
		return 0, "", indexError
	}
	var src, dst albums.Person
	for _, p := range groups {
		if p.ID == e.Person {
			src = p
		}
		if p.ID == e.Target {
			dst = p
		}
	}
	if src.ID == "" {
		return 0, "", invalidPerson
	}
	_ = enc.Encode(src)
	members, err := store.Find(ctx, stored, e.Person, nil, 0)
	if err != nil {
		return 0, "", indexError
	}
	_ = enc.Encode(members)
	stamp := func() string { return string(hash.Sum(nil)) }
	switch e.Action {
	case "rename":
		return src.Count, stamp(), ""
	case "split":
		for _, h := range members {
			if h.FaceID == e.Face && len(members) > 1 {
				return 1, stamp(), ""
			}
		}
	case "merge":
		if dst.ID == "" {
			return 0, "", invalidPerson
		}
		if src.Name != "" && dst.Name != "" && src.Name != dst.Name {
			return 0, "", "请先核对两组的不同姓名"
		}
		targets, err := store.Find(ctx, stored, e.Target, nil, 0)
		if err != nil {
			return 0, "", indexError
		}
		seen := map[string]bool{}
		for _, h := range targets {
			seen[h.AssetID] = true
		}
		for _, h := range members {
			if seen[h.AssetID] {
				return 0, "", "两组出现在同一张照片中，不能合并"
			}
		}
		_ = enc.Encode(dst)
		_ = enc.Encode(targets)
		return src.Count + dst.Count, stamp(), ""
	}
	return 0, "", invalidPerson
}

func (d *discovery) edit(w http.ResponseWriter, r *http.Request) {
	var req discoveryEdit
	if !decodeReview(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !req.valid() {
		discoveryError(w, 400, invalidPerson)
		return
	}
	if !validDiscoveryText(req.Name, 40) {
		discoveryError(w, 400, "名字最多 40 个字且不能包含控制字符")
		return
	}
	ctx := r.Context()
	store, err := d.open(ctx, false)
	if err != nil || store == nil {
		discoveryError(w, 409, indexError)
		return
	}
	defer store.Close()
	count, stamp, msg := req.inspect(ctx, store)
	if msg != "" {
		discoveryError(w, 409, msg)
		return
	}
	d.pending = discoveryPreview{id: rand.Text(), expires: time.Now().Add(5 * time.Minute), edit: req, stamp: stamp}
	writeJSON(w, 200, map[string]any{"preview_id": d.pending.id, "count": count})
}

func (d *discovery) apply(w http.ResponseWriter, r *http.Request) {
	plan, ok := d.consume(w, r, false)
	if !ok {
		return
	}
	ctx := r.Context()
	store, err := d.open(ctx, false)
	if err != nil || store == nil {
		discoveryError(w, 409, indexError)
		return
	}
	defer store.Close()
	e := plan.edit
	_, stamp, msg := e.inspect(ctx, store)
	if msg != "" || stamp != plan.stamp {
		discoveryError(w, 409, ledger.ErrStaleReview.Error())
		return
	}
	switch e.Action {
	case "clear":
		err = store.Clear(ctx)
	case "rename":
		err = store.Rename(ctx, e.Person, e.Name)
	case "split":
		err = store.Split(ctx, e.Person, e.Face)
	case "merge":
		err = store.Merge(ctx, e.Target, e.Person)
	default:
		discoveryError(w, 400, invalidPerson)
		return
	}
	if err != nil {
		discoveryError(w, 409, indexSaveError)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
