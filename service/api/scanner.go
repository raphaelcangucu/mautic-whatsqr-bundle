package api

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Check the same INSTREAM operation that releases received attachments.
func (s *Server) mediaScanner(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if s.opts.Media != nil && s.opts.Media.OnDemand() {
		writeJSON(w, http.StatusOK, map[string]bool{"ready": false, "standby": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	ready := s.opts.Scanner != nil && s.opts.Scanner.Scan(ctx, strings.NewReader("WhatsQR media check")) == nil
	writeJSON(w, http.StatusOK, map[string]bool{"ready": ready})
}
