package server

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zhoushoujianwork/homeroll/core/internal/albums"
	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	"github.com/zhoushoujianwork/homeroll/core/internal/photomodel"
	"github.com/zhoushoujianwork/homeroll/core/internal/photoreview"
)

// Explicit wire types keep the model inputs, source paths, and embeddings
// inside core. Private edits do not trigger ledger sync, jobs or SSE events.
type discoveryPhoto struct {
	AssetID   string      `json:"asset_id"`
	ReplicaID string      `json:"replica_id"`
	Name      string      `json:"name"`
	FaceID    string      `json:"face_id,omitempty"`
	Box       *[4]float64 `json:"box,omitempty"`
}
type discoveryPerson struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Count     int        `json:"count"`
	AssetID   string     `json:"asset_id"`
	ReplicaID string     `json:"replica_id"`
	Box       [4]float64 `json:"box"`
}

func displayPhoto(c ledger.PhotoCandidate) discoveryPhoto {
	return discoveryPhoto{AssetID: c.AssetID, ReplicaID: c.ReplicaID, Name: c.Name}
}

type discovery struct {
	searchBeta bool
	db         *ledger.DB
	write      sync.Mutex
	search     sync.Mutex
	pending    discoveryPreview
}

type discoveryPreview struct {
	id      string
	expires time.Time
	photos  []ledger.PhotoCandidate
	edit    discoveryEdit
	stamp   string
}

type discoveryEdit struct {
	Action string `json:"action"`
	Person string `json:"person_id"`
	Face   string `json:"face_id"`
	Target string `json:"target_id"`
	Name   string `json:"name"`
}
type discoveryConfirmation struct {
	ID      string `json:"preview_id"`
	Confirm bool   `json:"confirm"`
}

func (s *Server) discoveryRoutes() {
	d := &discovery{db: s.db, searchBeta: s.photoBeta}
	for name, fn := range map[string]http.HandlerFunc{
		"status": d.status, "search": d.find, "preview": d.preview,
		"build": d.build, "edit": d.edit, "apply": d.apply,
	} {
		s.mux.HandleFunc("POST /api/ai/discovery/"+name, func(w http.ResponseWriter, r *http.Request) {
			// Keep this private index local even if a developer starts the
			// core server with an externally reachable --addr.
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil || !net.ParseIP(host).IsLoopback() {
				discoveryError(w, 403, "仅允许本机访问")
				return
			}
			if name == "build" && r.URL.Query().Get("background") == "1" {
				d.buildBackground(w, r, &s.photoIndexTask)
				return
			}
			if name != "status" {
				mu := &d.write
				if name == "search" {
					mu = &d.search
				}
				if !mu.TryLock() {
					discoveryError(w, 409, "本机图片任务正在运行，请稍后重试")
					return
				}
				defer mu.Unlock()
			}
			fn(w, r)
		})
	}
}

func discoveryError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

const indexError = "无法读取本机照片索引"

// A preview without a prior build must leave no biometric database on disk.
func (d *discovery) open(ctx context.Context, create bool) (*albums.Store, error) {
	path, err := d.db.DiscoveryPath(ctx)
	if err != nil {
		return nil, err
	}
	if path == "" {
		if !create {
			return nil, nil
		}
		return nil, errors.New(indexError)
	}
	if !create {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	return albums.Open(path)
}

type discoveryCatalog struct {
	all    []ledger.PhotoCandidate
	byID   map[string]ledger.PhotoCandidate
	valid  map[string]string
	stored map[string]string
}

// Always intersect the private index with active local replicas. Removing a
// source or replacing a photo cannot make its old face or embedding searchable.
func (d *discovery) catalog(ctx context.Context, store *albums.Store, includeNew bool) (discoveryCatalog, error) {
	cat := discoveryCatalog{valid: map[string]string{}, byID: map[string]ledger.PhotoCandidate{}}
	var err error
	if store != nil {
		cat.stored, err = store.Indexed(ctx)
		if err != nil {
			return cat, err
		}
	}
	if !includeNew && len(cat.stored) == 0 {
		return cat, nil
	}
	// For the first batches, avoid reading tens of thousands of unrelated
	// asset records on every search or page change.
	var ids []string
	if !includeNew && len(cat.stored) <= 2000 {
		ids = slices.Collect(maps.Keys(cat.stored))
	}
	cat.all, err = d.db.PhotoCandidates(ctx, ids, -1)
	if err != nil || includeNew {
		return cat, err
	}
	for _, c := range cat.all {
		if ctx.Err() != nil {
			return cat, ctx.Err()
		}
		if c.SHA256 != "" && cat.stored[c.AssetID] == c.SHA256 && connector.ReviewFileAvailable(c) {
			cat.valid[c.AssetID] = c.SHA256
			cat.byID[c.AssetID] = c
		}
	}
	return cat, nil
}

func (d *discovery) status(w http.ResponseWriter, r *http.Request) {
	if !decodeReview(w, r, &struct{}{}) {
		return
	}
	ctx := r.Context()
	store, err := d.open(ctx, false)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	if store != nil {
		defer store.Close()
	}
	cat, err := d.catalog(ctx, store, false)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	people := []discoveryPerson{}
	if len(cat.valid) > 0 {
		groups, err := store.People(ctx, cat.valid)
		if err != nil {
			discoveryError(w, 500, indexError)
			return
		}
		for _, p := range groups {
			cover := cat.byID[p.AssetID]
			people = append(people, discoveryPerson{p.ID, p.Name, p.Count, p.AssetID, cover.ReplicaID, p.Box})
		}
	}
	writeJSON(w, 200, map[string]any{"ready": photomodel.Ready(ctx), "stored": len(cat.stored), "indexed": len(cat.valid), "people": people})
}

func (d *discovery) preview(w http.ResponseWriter, r *http.Request) {
	req := struct {
		Limit int `json:"limit"`
	}{Limit: 100}
	if !decodeReview(w, r, &req) {
		return
	}
	if req.Limit < 0 {
		discoveryError(w, 400, "请选择有效的照片数量")
		return
	}
	ctx := r.Context()
	if !photomodel.Ready(ctx) {
		discoveryError(w, 503, photomodel.ErrModel.Error())
		return
	}
	store, err := d.open(ctx, false)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	if store != nil {
		defer store.Close()
	}
	cat, err := d.catalog(ctx, store, true)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	plan := discoveryPreview{id: rand.Text(), expires: time.Now().Add(15 * time.Minute)}
	samples := []discoveryPhoto{}
	for _, c := range cat.all {
		if ctx.Err() != nil {
			return
		}
		if c.SHA256 == "" || cat.stored[c.AssetID] == c.SHA256 || !connector.ReviewFileAvailable(c) {
			continue
		}
		plan.photos = append(plan.photos, c)
		if len(samples) < 5 {
			samples = append(samples, displayPhoto(c))
		}
		if len(plan.photos) == req.Limit {
			break
		}
	}
	d.pending = plan
	writeJSON(w, 200, map[string]any{"preview_id": plan.id, "total": len(plan.photos), "samples": samples})
}

func (d *discovery) consume(w http.ResponseWriter, r *http.Request, build bool) (discoveryPreview, bool) {
	var req discoveryConfirmation
	if !decodeReview(w, r, &req) {
		return discoveryPreview{}, false
	}
	if !req.Confirm || req.ID == "" {
		discoveryError(w, 400, "请先预览并确认")
		return discoveryPreview{}, false
	}
	p := d.pending
	if req.ID != p.id || time.Now().After(p.expires) || build != (len(p.photos) > 0) || (!build && p.edit.Action == "") {
		discoveryError(w, 409, ledger.ErrStaleReview.Error())
		return discoveryPreview{}, false
	}
	d.pending = discoveryPreview{}
	return p, true
}

func validDiscoveryText(s string, limit int) bool {
	return utf8.RuneCountInString(s) <= limit && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (d *discovery) find(w http.ResponseWriter, r *http.Request) {
	req := struct {
		Person string `json:"person_id"`
		Query  string `json:"query"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}{Limit: 24}
	if !decodeReview(w, r, &req) {
		return
	}
	req.Query = strings.TrimSpace(req.Query)
	if req.Query != "" && !d.searchBeta {
		discoveryError(w, http.StatusForbidden, photoreview.SearchBetaOnly)
		return
	}
	if (req.Query == "" && req.Person == "") || !validDiscoveryText(req.Query, 160) || req.Offset < 0 || req.Limit < 1 || req.Limit > 100 {
		discoveryError(w, 400, "请指定人物或搜索内容，检查分页范围")
		return
	}
	ctx := r.Context()
	store, err := d.open(ctx, false)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	if store == nil {
		writeJSON(w, 200, map[string]any{"items": []discoveryPhoto{}, "total": 0})
		return
	}
	defer store.Close()
	cat, err := d.catalog(ctx, store, false)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	var search photoreview.Search
	if req.Query != "" {
		model, err := photomodel.Open(ctx)
		if err != nil {
			discoveryError(w, 503, photomodel.ErrModel.Error())
			return
		}
		search, err = photoreview.NewSearch(model, req.Query)
		model.Close()
		if err != nil {
			discoveryError(w, 503, photomodel.ErrModel.Error())
			return
		}
	}
	hits, err := store.Find(ctx, cat.valid, req.Person, search.Vector, 0)
	if err != nil {
		discoveryError(w, 500, indexError)
		return
	}
	if req.Query == "" {
		rank := map[string]int{}
		for i, c := range cat.all {
			rank[c.AssetID] = i
		}
		slices.SortFunc(hits, func(a, b albums.Hit) int { return rank[a.AssetID] - rank[b.AssetID] })
	} else {
		hits, err = rankIndexed(ctx, store, req.Query, search.Scale, cat.byID, hits)
		if err != nil {
			discoveryError(w, 500, indexError)
			return
		}
	}
	items := []discoveryPhoto{}
	start := min(req.Offset, len(hits))
	for _, hit := range hits[start:min(start+req.Limit, len(hits))] {
		photo := displayPhoto(cat.byID[hit.AssetID])
		if req.Person != "" && hit.FaceID != "" {
			photo.FaceID = hit.FaceID
			photo.Box = &hit.Box
		}
		items = append(items, photo)
	}
	writeJSON(w, 200, map[string]any{"total": len(hits), "items": items})
}

// Reuse evidence already collected by the private index. Searching never
// reruns face recognition, reads OCR text, or uses legacy messaging tags.
func rankIndexed(ctx context.Context, store *albums.Store, query string, scale float64, candidates map[string]ledger.PhotoCandidate, hits []albums.Hit) ([]albums.Hit, error) {
	var counts map[string]int
	if photoreview.NeedsFaceCount(query) {
		counts = map[string]int{}
		for batch := range slices.Chunk(hits, 500) {
			page, err := store.FaceCounts(ctx, batch)
			if err != nil {
				return nil, err
			}
			maps.Copy(counts, page)
		}
	}
	var items []photoreview.Item
	scores := make(map[string]float64, len(hits))
	byID := make(map[string]albums.Hit, len(hits))
	for _, h := range hits {
		item := photoreview.Item{AssetID: h.AssetID, FaceCount: counts[h.AssetID]}
		if !indexFaces(candidates[h.AssetID]) {
			item.Tags = []string{"截图"}
		}
		items = append(items, item)
		scores[h.AssetID], byID[h.AssetID] = h.Score*scale, h
	}
	// Filter before the result cap. Otherwise a page of irrelevant icons can
	// hide every specialist match further down the list.
	ranked := photoreview.Rank(query, items, scores)
	matches := photoreview.Matches(query, items, scores, ranked)
	matches = matches[:min(len(matches), 100)]
	ordered := make([]albums.Hit, 0, len(matches))
	for _, id := range matches {
		ordered = append(ordered, byID[id])
	}
	return ordered, nil
}

// Use the ledger category or an explicit screenshot filename. Avatar faces in
// screenshots should not populate family albums. They remain searchable.
func indexFaces(c ledger.PhotoCandidate) bool {
	return c.Category != domain.CategoryScreenshot && media.DetectCategory(c.Name) != domain.CategoryScreenshot
}
