package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// A preview pins one source object and one vault destination, never credentials.
type libraryPreview struct {
	Rep      domain.Replica
	Location string
	Root     string
	Expires  time.Time
}

func alreadyRequested(rep domain.Replica) bool {
	switch status := strings.ToLower(strings.TrimSpace(rep.RestoreStatus)); status {
	case "restored", "in_progress", "restoring":
		return true
	default:
		return connector.IsRestoredInfo(status) || strings.Contains(status, `ongoing-request="true"`)
	}
}

func (s *Server) prepareLibrary(rep domain.Replica) (*libraryPreview, connector.CloudSyncConfig, error) {
	var empty connector.CloudSyncConfig
	switch s.libraryStatus(rep.AssetID).Status {
	case "waiting", "downloading", "saved":
		return nil, empty, errors.New("原片已保存或正在取回，请查看原片库状态")
	}
	cfg, err := s.libraryConfig(rep)
	if err != nil {
		return nil, empty, err
	}
	root, err := s.db.LibraryRoot()
	if err != nil || root == "" {
		return nil, empty, errors.New("本机原片库不可用")
	}
	if st, e := os.Lstat(root); e == nil && !st.IsDir() || e != nil && !os.IsNotExist(e) {
		return nil, empty, errors.New("本机原片库路径不可用")
	}
	if online, free, _ := connector.VolumeSpaceForPath(filepath.Dir(root)); online && free > 0 && free < rep.SizeBytes {
		return nil, empty, errors.New("本机空间不足")
	}
	loc, err := connector.ArchiveS3Location(cfg)
	if err != nil {
		return nil, empty, err
	}
	return &libraryPreview{Rep: rep, Location: loc, Root: root, Expires: time.Now().Add(10 * time.Minute)}, cfg, nil
}

func (s *Server) checkLibraryPreview(p *libraryPreview) (domain.Replica, connector.CloudSyncConfig, error) {
	var empty connector.CloudSyncConfig
	stale := errors.New("原片或取回目标已变化，请重新预览")
	if p == nil || time.Now().After(p.Expires) {
		return domain.Replica{}, empty, stale
	}
	rep, e := s.db.GetReplicaByID(p.Rep.ID)
	if e != nil || rep.AssetID != p.Rep.AssetID || rep.SourceID != p.Rep.SourceID || rep.URI != p.Rep.URI || rep.SHA256 != p.Rep.SHA256 || rep.MD5 != p.Rep.MD5 || rep.SizeBytes != p.Rep.SizeBytes || rep.StorageClass != p.Rep.StorageClass || alreadyRequested(p.Rep) != alreadyRequested(rep) {
		return rep, empty, stale
	}
	check, cfg, e := s.prepareLibrary(rep)
	if e != nil {
		return rep, empty, e
	}
	if check.Location != p.Location || check.Root != p.Root {
		return rep, empty, stale
	}
	return rep, cfg, nil
}

func (s *Server) libraryRoutes() {
	handle := func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "仅限本机操作"})
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("asset_id"))
		if r.Method == http.MethodPost {
			var req struct {
				AssetID string `json:"asset_id"`
				Confirm bool   `json:"confirm"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || !req.Confirm || strings.TrimSpace(req.AssetID) == "" {
				writeJSON(w, 400, map[string]string{"error": "asset_id and confirm=true are required"})
				return
			}
			id = req.AssetID
			if e := s.cancelLibrary(id); e != nil {
				writeJSON(w, 409, map[string]string{"error": e.Error()})
				return
			}
		}
		state := libraryState{Status: "none"}
		if id != "" {
			state = s.libraryStatus(id)
		}
		root, _ := s.db.LibraryRoot()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, struct {
			libraryState
			Root string `json:"library_path"`
		}{state, root})
	}
	s.mux.HandleFunc("GET /api/library/original", handle)
	s.mux.HandleFunc("POST /api/library/original/cancel", handle)
}
