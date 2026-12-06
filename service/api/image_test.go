package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"testing"
)

func (c *fakeClient) SendImage(ctx context.Context, to string, data []byte, mime, caption, id string) (string, error) {
	return c.SendText(ctx, to, caption)
}

func TestImageReplyValidationAndReceipt(t *testing.T) {
	h := newHarness(t)
	h.openPaired("paired")
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	body := map[string]string{
		"to": "+551100000000", "data": base64.StdEncoding.EncodeToString(file.Bytes()),
		"mime": "image/png", "caption": "test image", "request_id": "image-test-123456789",
	}
	for _, test := range []struct {
		session string
		mime    string
		status  int
	}{
		{"paired", "image/png", http.StatusOK},
		{"paired", "image/jpeg", http.StatusUnprocessableEntity},
		{"missing", "image/png", http.StatusNotFound},
	} {
		body["mime"] = test.mime
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		response := h.do("POST", "/sessions/"+test.session+"/messages/image", string(data))
		if response.Code != test.status {
			t.Fatalf("image reply: got %d, want %d", response.Code, test.status)
		}
		if response.Code == http.StatusOK {
			var result map[string]string
			decode(t, response, &result)
			if result["request_id"] != body["request_id"] || result["message_id"] == "" {
				t.Fatalf("missing image delivery receipt: %+v", result)
			}
		}
	}
}
