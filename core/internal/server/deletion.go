package server

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

type deletionPreview struct {
	ID           string `json:"preview_id"`
	Local        int    `json:"local_count"`
	Cloud        int    `json:"cloud_count"`
	logID, scope string
	expires      time.Time
}

func (s *Server) deletionRoutes() {
	s.markedTrashRoutes()
	var mu sync.Mutex
	var pending deletionPreview
	s.mux.HandleFunc("POST /api/cleanup/mark/preview", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			http.Error(w, "local request required", 403)
			return
		}
		var req struct {
			ID    string `json:"log_id"`
			Scope string `json:"scope"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == "" {
			http.Error(w, "invalid deletion preview", 400)
			return
		}
		switch req.Scope {
		case "replica", "local_archive", "cloud_archive", "all_archives":
		default:
			http.Error(w, "invalid scope", 400)
			return
		}
		e, err := s.db.GetCleanupLogByID(req.ID)
		if err != nil || e.Status != "trashed" {
			http.Error(w, "stale cleanup log", 409)
			return
		}
		if !s.canChangeMark(w, e.ID) {
			return
		}
		e.DeletionScope = req.Scope
		l, c, err := s.db.DeletionTargets(&e)
		if err != nil {
			http.Error(w, "cannot determine archive scope", 500)
			return
		}
		p := deletionPreview{newPrefixedPreviewID("mark"), l, c, req.ID, req.Scope, time.Now().Add(5 * time.Minute)}
		mu.Lock()
		pending = p
		mu.Unlock()
		writeJSON(w, 200, p)
	})
	s.mux.HandleFunc("POST /api/cleanup/mark/apply", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			http.Error(w, "local request required", 403)
			return
		}
		var req struct {
			ID      string `json:"preview_id"`
			Confirm bool   `json:"confirm"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == "" || !req.Confirm {
			http.Error(w, "preview and confirmation required", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if pending.ID != req.ID || time.Now().After(pending.expires) {
			http.Error(w, "preview expired", 409)
			return
		}
		if !s.archiveScope.TryLock() {
			http.Error(w, "archive running", 409)
			return
		}
		defer s.archiveScope.Unlock()
		e, err := s.db.GetCleanupLogByID(pending.logID)
		if err != nil || e.Status != "trashed" {
			http.Error(w, "cleanup restored", 409)
			return
		}
		if !s.canChangeMark(w, e.ID) {
			return
		}
		e.DeletionScope = pending.scope
		l, c, err := s.db.DeletionTargets(&e)
		if err != nil || l != pending.Local || c != pending.Cloud {
			http.Error(w, "archive changed; preview again", 409)
			return
		}
		if err = s.db.SetDeletionScope(e.ID, pending.scope); err != nil {
			http.Error(w, "cannot save scope", 409)
			return
		}
		pending = deletionPreview{}
		s.archivePreview.Store(nil)
		if err = s.enrichCleanupLog(&e); err != nil {
			http.Error(w, "cannot read deletion mark", 500)
			return
		}
		s.hub.RecordLedgerMutation("cleanup_scope_changed", "ui", map[string]any{"log_id": e.ID, "asset_id": e.AssetID, "scope": e.DeletionScope})
		writeJSON(w, 200, e)
	})
}

func (s *Server) cleanupMetadata(logs []ledger.CleanupLog) error {
	for i := range logs {
		if err := s.enrichCleanupLog(&logs[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) enrichCleanupLog(e *ledger.CleanupLog) error {
	if err := s.db.DeletionMetadata(e); err != nil {
		return err
	}
	if e.DeletionScope != "local_archive" && e.DeletionScope != "all_archives" {
		return nil
	}
	return s.db.ArchiveTrashMetadata(e)
}
