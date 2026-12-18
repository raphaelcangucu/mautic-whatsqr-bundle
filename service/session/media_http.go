package session

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/macro-markets/whatsqr/media"
)

type mediaTransport struct{ transport http.RoundTripper }

func (t mediaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !allowedMediaRequest(r) {
		return nil, media.ErrUnsafe
	}
	response, err := t.transport.RoundTrip(r)
	if err == nil && response.ContentLength > media.MaxBytes+32 {
		response.Body.Close()
		return nil, media.ErrTooLarge
	}
	return response, err
}

func attachmentHTTPClient() *http.Client {
	return &http.Client{Timeout: 25 * time.Second, Transport: mediaTransport{http.DefaultTransport}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Audio, image, video and PDF uploads share whatsmeow's media client with downloads.
// Restrict upload requests to the supported media routes on WhatsApp's HTTPS CDN.
var attachmentUploadPath = regexp.MustCompile(`^/mms/(audio|image|document|video)/([A-Za-z0-9_-]{43}=)$`)

func allowedMediaRequest(r *http.Request) bool {
	if r.URL == nil || !allowedProfileURL(r.URL.String()) {
		return false
	}
	if r.Method == http.MethodGet {
		return true
	}
	host := strings.ToLower(r.URL.Hostname())
	if r.Method != http.MethodPost || (host != "whatsapp.net" && !strings.HasSuffix(host, ".whatsapp.net")) {
		return false
	}
	match := attachmentUploadPath.FindStringSubmatch(r.URL.Path)
	if match == nil || r.ContentLength <= 0 || r.ContentLength > media.MaxUploadBytes+32 {
		return false
	}
	query := r.URL.Query()
	return query.Get("auth") != "" && query.Get("token") == match[2]
}
