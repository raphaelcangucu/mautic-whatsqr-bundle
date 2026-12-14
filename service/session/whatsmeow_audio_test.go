package session

import "testing"

func TestMediaRetryIdentity(t *testing.T) {
	id := mediaMessageID("session-a", "recipient-a", "request-a")
	if len(id) != 28 || id != mediaMessageID("session-a", "recipient-a", "request-a") {
		t.Fatal("retry identity changed")
	}
	for _, other := range []string{string(mediaMessageID("session-b", "recipient-a", "request-a")), string(mediaMessageID("session-a", "recipient-b", "request-a")), string(mediaMessageID("session-a", "recipient-a", "request-b"))} {
		if string(id) == other {
			t.Fatal("media identity leaked across session, recipient or send")
		}
	}
}
