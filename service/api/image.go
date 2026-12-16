package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/macro-markets/whatsqr/media"
	"github.com/macro-markets/whatsqr/session"
)

type captionedUpload struct {
	To        string `json:"to"`
	Data      string `json:"data"`
	Mime      string `json:"mime"`
	Caption   string `json:"caption"`
	RequestID string `json:"request_id"`
}

func decodeUpload(w http.ResponseWriter, r *http.Request, body any) bool {
	// Allow the base64 payload plus JSON-escaped caption, name and metadata.
	limit := base64.StdEncoding.EncodedLen(media.MaxUploadBytes) + (16 << 10)
	r.Body = http.MaxBytesReader(w, r.Body, int64(limit))
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	return decoder.Decode(body) == nil && decoder.Decode(&trailing) == io.EOF
}

func (body *captionedUpload) valid() bool {
	return body.To != "" && utf8.RuneCountInString(body.Caption) <= 1024 && audioRequestID.MatchString(body.RequestID)
}

func (s *Server) sendImage(w http.ResponseWriter, r *http.Request) {
	var body captionedUpload
	if !decodeUpload(w, r, &body) {
		writeError(w, 400, false, "invalid image")
		return
	}
	data, err := base64.StdEncoding.DecodeString(body.Data)
	if err != nil || !body.valid() || !validImage(data, body.Mime) {
		writeError(w, 422, false, "invalid image")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	id, err := s.opts.Manager.SendImage(ctx, r.PathValue("id"), body.To, data, body.Mime, body.Caption, body.RequestID)
	writeUploadReceipt(w, "image", id, body.RequestID, err)
}

func writeUploadReceipt(w http.ResponseWriter, kind, id, requestID string, err error) {
	if writeRecipientError(w, err) {
		return
	}
	switch {
	case errors.Is(err, session.ErrUnknownSession):
		writeError(w, 404, false, "session unavailable")
	case errors.Is(err, session.ErrNotConnected), errors.Is(err, session.ErrSessionClosed):
		w.Header().Set("Retry-After", "5")
		writeError(w, 503, true, "session disconnected")
	case err != nil || id == "":
		writeError(w, 502, false, kind+" delivery not confirmed")
	default:
		writeJSON(w, 200, map[string]string{"message_id": id, "request_id": requestID})
	}
}

func validImage(data []byte, mime string) bool {
	if len(data) == 0 || len(data) > media.MaxUploadBytes {
		return false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || mime != "image/"+format {
		return false
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > media.MaxImagePixels {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err == nil
}
