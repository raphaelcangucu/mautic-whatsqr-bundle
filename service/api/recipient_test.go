package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/macro-markets/whatsqr/session"
)

func TestRecipientRefusalIsPermanentForTextAndMedia(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	upload := func(mime string, data []byte) string {
		body, err := json.Marshal(map[string]string{"to": "+5519930001234", "mime": mime, "data": base64.StdEncoding.EncodeToString(data), "request_id": "upload-test-123456789"})
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{session.ErrRecipientMismatch, http.StatusUnprocessableEntity, "whatsqr_recipient_mismatch"},
		{session.ErrRecipientUnconfirmed, http.StatusBadGateway, ""},
	} {
		h := documentHarness(t, &documentScanner{})
		c := h.client("paired", newFakeClient("", testJID))
		c.sendErr = fmt.Errorf("wrapped: %w", tc.err)
		c.sendDocument = func(string, session.Document) (string, error) { return "", c.sendErr }
		h.openPaired("paired")
		for path, body := range map[string]string{
			"":          `{"to":"5519930001234","text":"oi"}`,
			"/audio":    upload("audio/mp4", []byte("\x00\x00\x00\x20ftypM4A "+strings.Repeat("0", 30))),
			"/image":    upload("image/png", picture.Bytes()),
			"/document": documentJSON(t, documentBody()),
		} {
			rec := h.do(http.MethodPost, "/sessions/paired/messages"+path, body)
			var got errorBody
			decode(t, rec, &got)
			if rec.Code != tc.status || got.Temporary || got.Code != tc.code || got.Error != tc.err.Error() || rec.Header().Get("Retry-After") != "" {
				t.Errorf("path %s: got %d %+v, want permanent %d %v", path, rec.Code, got, tc.status, tc.err)
			}
		}
	}
}
