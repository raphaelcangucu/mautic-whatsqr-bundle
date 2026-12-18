package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/macro-markets/whatsqr/session"
)

// A lookup does not create a message, mark a chat read or enqueue a send.
func (s *Server) checkRecipients(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Numbers []string `json:"numbers"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	checks, err := s.opts.Manager.CheckRecipients(ctx, r.PathValue("id"), req.Numbers)
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case errors.Is(err, session.ErrInvalidNumbers):
		writeError(w, http.StatusBadRequest, false, "expected 1-50 unique international numbers")
	case errors.Is(err, session.ErrUnknownSession):
		writeError(w, http.StatusNotFound, false, "unknown session")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, true, "recipient validation unavailable")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"results": checks})
	}
}
