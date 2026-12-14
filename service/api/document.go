package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/macro-markets/whatsqr/media"
	"github.com/macro-markets/whatsqr/session"
)

// The authenticated sender supplies the PDF bytes, never a URL or a local path.
func (s *Server) sendDocument(w http.ResponseWriter, r *http.Request) {
	var body struct {
		captionedUpload
		Filename string `json:"filename"`
	}
	if !decodeUpload(w, r, &body) {
		writeError(w, http.StatusBadRequest, false, "invalid document")
		return
	}
	data, err := base64.StdEncoding.Strict().DecodeString(body.Data)
	if err != nil || !body.valid() || body.Mime != "application/pdf" ||
		(strings.HasPrefix(body.To, "+") && strings.Contains(body.To, "@")) ||
		!validPrivateRecipient(strings.TrimPrefix(body.To, "+")) {
		writeError(w, http.StatusUnprocessableEntity, false, "invalid document")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	if err := s.opts.Media.CheckOutboundPDF(ctx, body.Filename, data); err != nil {
		if errors.Is(err, media.ErrUnsafe) || errors.Is(err, media.ErrTooLarge) {
			writeError(w, http.StatusUnprocessableEntity, false, "invalid document")
		} else {
			w.Header().Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, true, "document scan unavailable")
		}
		return
	}
	id, err := s.opts.Manager.SendDocument(ctx, r.PathValue("id"), body.To, session.Document{
		Data: data, Filename: body.Filename, Caption: body.Caption, RequestID: body.RequestID,
	})
	writeUploadReceipt(w, "document", id, body.RequestID, err)
}
