package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func familyInboxPath(root string, dev ledger.MobileDevice) string {
	return filepath.Join(root, sanitizePathComponent(dev.MemberID, "mem_owner"), sanitizePathComponent(dev.ID, "Mobile"))
}

func (s *Server) handleMobileOrigins(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authorizeMobileWrite(w, r)
	if !ok {
		return
	}
	var req struct {
		Hashes []string `json:"hashes"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || req.Hashes == nil || len(req.Hashes) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected an array of at most 500 hashes"})
		return
	}
	for i, hash := range req.Hashes {
		req.Hashes[i] = strings.ToLower(hash)
		if !isValidSHA256Hex(req.Hashes[i]) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid SHA-256"})
			return
		}
	}
	n, err := s.db.RecordMobileOrigins(dev, req.Hashes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot record device origins"})
		return
	}
	if n > 0 {
		s.notifyFamilyLibraryChanged()
	}
	writeJSON(w, http.StatusOK, map[string]int{"recorded": n})
}
