package api

import (
	"context"
	"strings"
	"testing"

	"github.com/macro-markets/whatsqr/session"
)

func (c *fakeClient) CheckRecipients(ctx context.Context, n []string) ([]session.RecipientCheck, error) {
	return []session.RecipientCheck{{Number: n[0], Status: "same_account", Account: strings.Repeat("a", 64)}}, nil
}

func TestReadOnlyValidationAndBinding(t *testing.T) {
	h := newHarness(t)
	h.openPaired("paired")
	path := "/sessions/paired/recipients/validate"
	for _, body := range []string{`{"numbers":[]}`, `{"numbers":["123@lid"]}`, `{"numbers":["5531987654321","5531987654321"]}`, `{"numbers":["+5531987654321"]}`, `{"numbers":["5531987654321"],"text":"invalid"}`} {
		if h.do("POST", path, body).Code != 400 {
			t.Fatal(body)
		}
	}
	rec := h.do("POST", path, `{"numbers":["5531987654321"]}`)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "same_account") || strings.Contains(rec.Body.String(), "message_id") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	for _, account := range []string{"bad", strings.Repeat("a", 64)} {
		r := h.do("POST", "/sessions/paired/messages", `{"to":"5531987654321","text":"hello","expected_account":"`+account+`"}`)
		if r.Code != 422 {
			t.Fatal("unsupported binding must never fall back to a regular send", r.Code)
		}
	}
}
