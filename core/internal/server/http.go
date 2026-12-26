package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

type Server struct {
	db  *ledger.DB
	mux *http.ServeMux
}

func New(db *ledger.DB) *Server {
	s := &Server{
		db:  db,
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" ||
			origin == "http://localhost:1420" ||
			origin == "http://127.0.0.1:1420" ||
			origin == "tauri://localhost" ||
			origin == "http://tauri.localhost" {
			if origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "homeroll-core", "version": "0.1.0"})
	})

	s.mux.HandleFunc("GET /api/connectors", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"connectors": connector.BuiltinSpecs()})
	})

	s.mux.HandleFunc("GET /api/summary", func(w http.ResponseWriter, r *http.Request) {
		sum, err := s.db.Summary()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, sum)
	})

	s.mux.HandleFunc("GET /api/assets", func(w http.ResponseWriter, r *http.Request) {
		limit := 200
		if q := r.URL.Query().Get("limit"); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n > 0 {
				limit = n
			}
		}
		assets, err := s.db.ListAssets(limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"assets": assets})
	})

	s.mux.HandleFunc("GET /api/duplicates", func(w http.ResponseWriter, r *http.Request) {
		clusters, err := s.db.ListDuplicateClusters()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"clusters": clusters})
	})

	s.mux.HandleFunc("POST /api/scan/local", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceName string            `json:"source_name"`
			Kind       domain.SourceKind `json:"kind"`
			Path       string            `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		if req.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		if req.SourceName == "" {
			req.SourceName = req.Path
		}
		stats, err := connector.ScanLocalDirectory(s.db, req.SourceName, req.Kind, req.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, stats)
	})

	s.mux.HandleFunc("POST /api/plans/preview", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetKind     domain.SourceKind `json:"target_kind"`
			TargetLocation string            `json:"target_location"`
			Persist        bool              `json:"persist"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.TargetKind == "" {
			req.TargetKind = domain.SourceLocal
		}
		if req.TargetLocation == "" {
			req.TargetLocation = "/Volumes/FamilyArchive"
		}
		plan, err := planner.BuildArchivePlan(s.db, req.TargetKind, req.TargetLocation, req.Persist)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, plan)
	})
}
