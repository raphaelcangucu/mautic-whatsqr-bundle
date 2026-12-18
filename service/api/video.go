package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/macro-markets/whatsqr/media"
	"github.com/macro-markets/whatsqr/session"
)

var videoPhone = regexp.MustCompile(`^[1-9][0-9]{7,14}$`)

func (s *Server) sendVideo(w http.ResponseWriter, r *http.Request) {
	var body captionedUpload
	if !decodeUpload(w, r, &body) {
		writeError(w, 400, false, "invalid video")
		return
	}
	to := strings.TrimPrefix(body.To, "+")
	data, err := base64.StdEncoding.Strict().DecodeString(body.Data)
	if err != nil || !body.valid() || body.Mime != "video/mp4" || !videoPhone.MatchString(to) {
		writeError(w, 422, false, "invalid video")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	info, err := s.opts.Media.CheckOutboundVideo(ctx, data)
	if err != nil {
		if errors.Is(err, media.ErrUnsafe) || errors.Is(err, media.ErrTooLarge) {
			writeError(w, 422, false, "invalid video")
		} else {
			w.Header().Set("Retry-After", "5")
			writeError(w, 503, true, "video checks unavailable")
		}
		return
	}
	id, err := s.opts.Manager.SendVideo(ctx, r.PathValue("id"), to, session.Video{Data: data, Info: info, Caption: body.Caption, RequestID: body.RequestID})
	// Older DM clients automatically retry gateway errors. A missing receipt
	// after SendMessage requires reconciliation, never a blind retry.
	if errors.Is(err, session.ErrVideoNotConfirmed) || (err == nil && id == "") {
		writeError(w, http.StatusConflict, false, "video delivery needs reconciliation")
		return
	}
	writeUploadReceipt(w, "video", id, body.RequestID, err)
}
