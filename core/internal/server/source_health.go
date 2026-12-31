package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

type sourceHealth struct {
	ledger.SourceHealthEntry
	State string `json:"state"`
}

func probeDirectory(path string) string {
	info, err := os.Lstat(path)
	if err == nil {
		// Directory scans also reject symbolic links at the root.
		if !info.IsDir() {
			return "offline"
		}
		var dir *os.File
		dir, err = os.Open(path)
		if err == nil {
			defer dir.Close()
			// Opening a directory alone may not require listing permission.
			_, err = dir.Readdirnames(1)
			if err == nil || errors.Is(err, io.EOF) {
				return "online"
			}
		}
	}
	if errors.Is(err, fs.ErrPermission) {
		return "denied"
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "offline"
	}
	return "unknown"
}

// Directory syscalls may outlive the HTTP request on a disconnected network
// mount. Keep the slot until the syscall returns, even after a timeout. Never
// launch a second probe of the same blocked directory on a subsequent refresh.
type sourceProbes struct {
	slots chan struct{}
	busy  sync.Map
	check func(string) string
}

func (p *sourceProbes) inspect(ctx context.Context, sources []ledger.SourceHealthEntry) []sourceHealth {
	out := make([]sourceHealth, len(sources))
	byPath := make(map[string][]int)
	for i, src := range sources {
		out[i] = sourceHealth{SourceHealthEntry: src, State: "managed"}
		switch src.Kind {
		case domain.SourceLocal, domain.SourceYiKeImport, domain.SourceGooglePhotos:
			if strings.Contains(src.Location, "://") {
				continue
			}
			out[i].State = "unknown"
			if filepath.IsAbs(src.Location) {
				byPath[src.Location] = append(byPath[src.Location], i)
			}
		}
	}
	type result struct{ path, state string }
	results := make(chan result, len(byPath))
	pending := 0
	for path := range byPath {
		if ctx.Err() != nil {
			break
		}
		if _, busy := p.busy.LoadOrStore(path, true); busy {
			continue
		}
		select {
		case p.slots <- struct{}{}:
			pending++
			go func() {
				state := p.check(path)
				p.busy.Delete(path)
				<-p.slots
				results <- result{path, state}
			}()
		case <-ctx.Done():
			p.busy.Delete(path)
		}
	}
	// Preserve completed results even if another mount held the last slot
	// until the deadline. The buffered channel also lets late probes exit.
	apply := func(r result) {
		for _, i := range byPath[r.path] {
			out[i].State = r.state
		}
	}
	for pending > 0 {
		select {
		case r := <-results:
			apply(r)
			pending--
		case <-ctx.Done():
			for len(results) > 0 {
				apply(<-results)
			}
			return out
		}
	}
	return out
}

func (s *Server) sourceHealthHandler() http.HandlerFunc {
	probes := sourceProbes{slots: make(chan struct{}, 4), check: probeDirectory}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !allowedOrigin(r.Header.Get("Origin")) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "untrusted request origin"})
			return
		}
		sources, err := s.db.SourceHealthInventory(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read source coverage"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 1200*time.Millisecond)
		defer cancel()
		writeJSON(w, http.StatusOK, map[string]any{"sources": probes.inspect(ctx, sources)})
	}
}
