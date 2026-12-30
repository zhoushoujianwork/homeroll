package server

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type desktopSession struct {
	required bool
	mu       sync.Mutex
	count    atomic.Int32
	closed   bool
}

func (s *Server) attachDesktop() bool {
	d := &s.desktopSession
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	if d.count.Add(1) == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		s.family.cancel = cancel
		s.family.wg.Add(1)
		go func() { defer s.family.wg.Done(); s.runFamilyInbox(ctx) }()
		// Bind errors already schedule retries. An explicit user disable always wins.
		_, _, started, _ := s.StartMobileListenerIfAllowed()
		if started {
			s.publishMobileListenerChanged("desktop")
		}
	}
	return true
}

func (s *Server) detachDesktop() {
	d := &s.desktopSession
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.count.Add(-1) != 0 {
		return
	}
	s.family.cancel()
	s.mobileControlMu.Lock()
	_ = s.shutdownMobileListener()
	s.mobileControlMu.Unlock()
	s.family.wg.Wait()
	s.family.inbox.mu.Lock()
	s.family.inbox.ticket = ""
	s.family.inbox.queued = false
	s.family.inbox.lastSuccess = time.Time{}
	s.family.inbox.failed = false
	s.family.inbox.mu.Unlock()
	s.publishMobileListenerChanged("desktop")
}

func (s *Server) closeDesktopSession() {
	d := &s.desktopSession
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.count.Store(0)
}

// Only the loopback native process holds this connection. Closing the last
// socket (including on process crash) leaves the persistent user switch intact.
func (s *Server) handleDesktopSession(w http.ResponseWriter, r *http.Request) {
	if !localAutoRequest(r) || r.Header.Get("Origin") != "" || r.ContentLength != 0 {
		http.Error(w, "native loopback only", 403)
		return
	}
	if !s.attachDesktop() {
		http.Error(w, "closing", 503)
		return
	}
	defer s.detachDesktop()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain")
	rc := http.NewResponseController(w)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := w.Write([]byte("\n")); err != nil || rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
