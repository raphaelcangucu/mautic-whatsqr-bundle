package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"github.com/macro-markets/whatsqr/media"
	"github.com/macro-markets/whatsqr/session"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const videoPath = "/sessions/paired/messages/video"

func (c *fakeClient) SendVideo(_ context.Context, to string, v session.Video) (string, error) {
	if c.sendVideo == nil {
		return "", errors.New("unexpected send")
	}
	return c.sendVideo(to, v)
}
func videoBody(t *testing.T) (map[string]string, []byte) {
	t.Helper()
	file := "testdata/tiny.mp4"
	if custom := os.Getenv("WHATSQR_TEST_LOCAL_VIDEO"); custom != "" {
		file = custom
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"to": "+5511999990000", "request_id": "test-video-00123456", "mime": "video/mp4", "data": base64.StdEncoding.EncodeToString(data), "caption": "Demonstração"}, data
}
func TestVideoSendAfterScan(t *testing.T) {
	for _, tool := range []string{"ffprobe", "ffmpeg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	scanner := &documentScanner{}
	h := documentHarness(t, scanner)
	b, original := videoBody(t)
	calls := 0
	h.openPaired("paired").sendVideo = func(to string, v session.Video) (string, error) {
		calls++
		if to != "5511999990000" || v.Caption != b["caption"] || v.RequestID != b["request_id"] || !bytes.Equal(v.Data, original) || !bytes.Equal(v.Data, scanner.scanned) {
			t.Fatal("changed recipient, content or delivery ID")
		}
		if v.Info.Seconds == 0 || v.Info.Width == 0 || v.Info.Height == 0 || http.DetectContentType(v.Info.Thumbnail) != "image/jpeg" {
			t.Fatal("invalid video metadata")
		}
		t.Logf("verified %dx%d %ds jpeg=%d", v.Info.Width, v.Info.Height, v.Info.Seconds, len(v.Info.Thumbnail))
		return "wamid.test.video", nil
	}
	w := h.do("POST", videoPath, documentJSON(t, b))
	if calls != 1 || w.Code != 200 || !strings.Contains(w.Body.String(), "wamid.test.video") {
		t.Fatalf("status %d calls %d: %s", w.Code, calls, w.Body)
	}
}
func TestVideoRejectsInvalidOrUnscanned(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		scan       error
		status     int
	}{
		{"to", "123@g.us", nil, 422}, {"mime", "image/png", nil, 422}, {"data", "!!!!", nil, 422}, {"data", "Zm9v", nil, 422}, {"url", "https://example.org", nil, 400}, {"caption", strings.Repeat("x", 1025), nil, 422}, {"caption", "", media.ErrUnsafe, 422}, {"caption", "", media.ErrScanner, 503},
	} {
		b, _ := videoBody(t)
		b[tc.key] = tc.value
		h := documentHarness(t, &documentScanner{err: tc.scan})
		h.openPaired("paired").sendVideo = func(string, session.Video) (string, error) { t.Fatal("unexpected video send"); return "", nil }
		if w := h.do("POST", videoPath, documentJSON(t, b)); w.Code != tc.status {
			t.Errorf("%s: %d", tc.key, w.Code)
		}
	}
}

func TestVideoUnconfirmedIsNotRetryable(t *testing.T) {
	for _, tool := range []string{"ffprobe", "ffmpeg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	h := documentHarness(t, &documentScanner{})
	body, _ := videoBody(t)
	h.openPaired("paired").sendVideo = func(string, session.Video) (string, error) { return "", session.ErrVideoNotConfirmed }
	w := h.do("POST", videoPath, documentJSON(t, body))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"temporary":false`) {
		t.Errorf("ambiguous delivery allowed a retry: %d %s", w.Code, w.Body)
	}
}
