package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/macro-markets/whatsqr/media"
)

type cleanMediaScanner struct{}

func (cleanMediaScanner) Scan(_ context.Context, r io.Reader) error {
	_, err := io.Copy(io.Discard, r)
	return err
}

type observedMediaScanner struct{ calls chan struct{} }

func (s observedMediaScanner) Scan(_ context.Context, r io.Reader) error {
	s.calls <- struct{}{}
	_, err := io.Copy(io.Discard, r)
	return err
}

func TestOnDemandAttachmentAndHealthDoNotStartScanner(t *testing.T) {
	scanner := observedMediaScanner{calls: make(chan struct{}, 10)}
	s, err := media.NewOnDemand(t.TempDir(), scanner)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("attachment text\n")
	sum := sha256.Sum256(data)
	id, err := s.PutIncoming("one", "message", "sender", media.Record{Type: "document", Name: "document.txt", Size: uint64(len(data)), Descriptor: []byte("private"), SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewServer(Options{Token: "private-token", Media: s, Scanner: scanner}).Handler()
	call := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer private-token")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := call("/media/scanner")
	var state struct{ Ready, Standby bool }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil || state.Ready || !state.Standby {
		t.Fatalf("wrong scanner status: %d %s", w.Code, w.Body)
	}
	path := "/sessions/one/media/" + id
	w = call(path)
	if w.Code != http.StatusAccepted || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("Retry-After") != "3" || w.Header().Get("ETag") != "" {
		t.Fatalf("wrong pending response: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if len(scanner.calls) != 0 {
		t.Fatal("a read started a scan")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go s.RunPending(ctx, func(_ context.Context, _ string, _ media.Record, f *media.LimitedFile) error {
		_, err := f.Write(data)
		return err
	})
	for w.Code == http.StatusAccepted && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
		w = call(path)
	}
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatalf("wrong released response: %d %s", w.Code, w.Body)
	}
	if len(scanner.calls) != 1 {
		t.Fatalf("expected one scan at ingress, got %d", len(scanner.calls))
	}
}

func TestAttachmentAPIAuthIsolationRangeAndEtag(t *testing.T) {
	s, err := media.New(filepath.Join(t.TempDir(), "attachments"), cleanMediaScanner{})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	data := b.Bytes()
	sum := sha256.Sum256(data)
	id, err := s.Put("one", "external-message", "sender", media.Record{Type: "image", Size: uint64(len(data)), Descriptor: []byte("private"), SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	f, _, _, err := s.Open(context.Background(), "one", id, func(_ context.Context, _ media.Record, out *media.LimitedFile) error {
		_, err := out.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	h := NewServer(Options{Token: "private-token", Media: s, HasSecret: func(id string) bool { return id == "one" || id == "two" }}).Handler()
	call := func(url, token, rangeHeader, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if rangeHeader != "" {
			r.Header.Set("Range", rangeHeader)
		}
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	url := "/sessions/one/media/" + id
	if w := call(url, "", "", ""); w.Code != 401 {
		t.Fatal("public media")
	}
	if w := call("/sessions/two/media/"+id, "private-token", "", ""); w.Code != 404 {
		t.Fatal("cross-session media")
	}
	w := call(url, "private-token", "", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Body.Len() != len(data) || w.Header().Get("Cache-Control") != "private, max-age=300" {
		t.Fatalf("bad media response %d %v", w.Code, w.Header())
	}
	w = call(url, "private-token", "bytes=0-7", "")
	if w.Code != 206 || w.Body.Len() != 8 || w.Header().Get("Content-Range") == "" {
		t.Fatalf("range failed %d", w.Code)
	}
	w = call(url, "private-token", "bytes=999999-", "")
	if w.Code != 416 {
		t.Fatal("invalid range accepted")
	}
	if w = call(url, "private-token", "bytes=0-3,5-8", ""); w.Code != 416 {
		t.Fatal("multipart range allowed")
	}
	w = call(url, "private-token", "", "\""+id+"\"")
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("etag not honored")
	}
}
