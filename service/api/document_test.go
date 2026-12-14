package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/macro-markets/whatsqr/media"
	"github.com/macro-markets/whatsqr/session"
)

const documentPath = "/sessions/paired/messages/document"
const samplePDF = "%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF\n"

func documentBody() map[string]string {
	return map[string]string{
		"to": "+5511999990000", "request_id": "document-test-00001",
		"data": base64.StdEncoding.EncodeToString([]byte(samplePDF)),
		"mime": "application/pdf", "filename": "Example.dev - Proposta comercial.pdf",
		"caption": "First line\n\nOlá! 📄",
	}
}

func documentJSON(t *testing.T, body map[string]string) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type documentScanner struct {
	scanned []byte
	err     error
}

func (s *documentScanner) Scan(_ context.Context, input io.Reader) error {
	b, err := io.ReadAll(input)
	if err != nil {
		return err
	}
	s.scanned = b
	return s.err
}

func documentHarness(t *testing.T, scanner media.Scanner) *harness {
	t.Helper()
	h := newHarness(t)
	store, err := media.NewOnDemand(t.TempDir(), scanner)
	if err != nil {
		t.Fatal(err)
	}
	h.server.opts.Media = store
	return h
}

func TestDocumentScanAndDelivery(t *testing.T) {
	scanner := &documentScanner{}
	h := documentHarness(t, scanner)
	body := documentBody()
	calls := 0
	h.openPaired("paired").sendDocument = func(to string, doc session.Document) (string, error) {
		calls++
		if !bytes.Equal(scanner.scanned, doc.Data) || string(doc.Data) != samplePDF {
			t.Fatal("not sending the exact scanned bytes")
		}
		if to != body["to"] || doc.Caption != body["caption"] || doc.Filename != body["filename"] || doc.RequestID != body["request_id"] {
			t.Fatal("document metadata changed")
		}
		return "wamid-pdf", nil
	}
	w := h.do(http.MethodPost, documentPath, documentJSON(t, body))
	var result map[string]string
	decode(t, w, &result)
	if w.Code != 200 || calls != 1 || len(result) != 2 || result["request_id"] != body["request_id"] || result["message_id"] != "wamid-pdf" {
		t.Fatalf("unexpected receipt %d %+v", w.Code, result)
	}
}

func TestDocumentMaxSizeAndUnicodeCaption(t *testing.T) {
	h := documentHarness(t, cleanMediaScanner{})
	body := documentBody()
	body["to"] = "1234567890123456@lid"
	body["filename"] = strings.Repeat("á", 125) + "1.PDF"
	body["caption"] = strings.Repeat("📝", 1024)
	pdf := "%PDF-1.7\n" + strings.Repeat(" ", media.MaxUploadBytes-len("%PDF-1.7\n%%EOF")) + "%%EOF"
	body["data"] = base64.StdEncoding.EncodeToString([]byte(pdf))
	h.openPaired("paired").sendDocument = func(to string, doc session.Document) (string, error) {
		if to != body["to"] || len(doc.Data) != media.MaxUploadBytes || doc.Caption != body["caption"] || doc.Filename != body["filename"] {
			t.Fatal("document unexpectedly truncated")
		}
		return "max-size-pdf", nil
	}
	if w := h.do("POST", documentPath, documentJSON(t, body)); w.Code != 200 {
		t.Fatalf("valid maximum size rejected: %d", w.Code)
	}
}

func TestDocumentInvalidRequestsNeverReachScanner(t *testing.T) {
	scanner := &documentScanner{}
	h := documentHarness(t, scanner)
	body := documentBody()
	for _, tc := range []struct {
		field string
		value string
	}{
		{"mime", "application/octet-stream"}, {"mime", "image/jpeg"},
		{"to", "123@g.us"}, {"to", ""}, {"to", "https://example.test"}, {"to", "+123@lid"},
		{"request_id", "short"}, {"caption", strings.Repeat("☺", 1025)},
		{"data", "https://example.test/test.pdf"}, {"data", ""}, {"data", "bad"},
		{"data", base64.StdEncoding.EncodeToString([]byte("not a PDF"))},
		{"data", base64.StdEncoding.EncodeToString([]byte("%PDF-1.7\n/Java#53cript\n%%EOF"))},
		{"data", base64.StdEncoding.EncodeToString([]byte("%PDF-1.7\n/#45#6D#62#65#64#64#65#64#46#69#6C#65\n%%EOF"))},
		{"data", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", media.MaxUploadBytes+1)))},
		{"filename", ""}, {"filename", ".pdf"}, {"filename", "../x.pdf"},
		{"filename", "x.exe.pdf"}, {"filename", "c:\\foo.pdf"}, {"filename", "test.png"},
		{"filename", "test.pdf\n"}, {"filename", "x\u202E.pdf"}, {"filename", strings.Repeat("é", 126) + ".pdf"},
	} {
		bad := maps.Clone(body)
		bad[tc.field] = tc.value
		w := h.do("POST", documentPath, documentJSON(t, bad))
		if w.Code != 422 || scanner.scanned != nil {
			t.Fatalf("invalid %s status %d", tc.field, w.Code)
		}
	}
	for _, raw := range []string{documentJSON(t, body) + "{}", `{"url":"https://example.test"}`, strings.Repeat(" ", 3<<20) + "{}"} {
		if w := h.do("POST", documentPath, raw); w.Code != 400 || scanner.scanned != nil {
			t.Fatalf("invalid JSON accepted: %d", w.Code)
		}
	}
}

func TestDocumentFailsClosedAndRedactsFailures(t *testing.T) {
	raw := documentJSON(t, documentBody())
	for _, tc := range []struct {
		scanner media.Scanner
		status  int
	}{
		{nil, 503},
		{testMediaScan{media.ErrScanner}, 503},
		{testMediaScan{errors.New("private socket and filename")}, 503},
		{testMediaScan{media.ErrUnsafe}, 422},
	} {
		h := documentHarness(t, tc.scanner)
		h.openPaired("paired").sendDocument = func(string, session.Document) (string, error) {
			t.Fatal("scanner failure reached sender")
			return "", nil
		}
		w := h.do("POST", documentPath, raw)
		var reply errorBody
		decode(t, w, &reply)
		if w.Code != tc.status || reply.Temporary != (tc.status == 503) ||
			strings.Contains(reply.Error, "private") || (reply.Temporary && w.Header().Get("Retry-After") == "") {
			t.Fatalf("unsafe failure: %d %+v", w.Code, reply)
		}
	}
	h := documentHarness(t, cleanMediaScanner{})
	if w := h.do("POST", documentPath, raw); w.Code != 404 {
		t.Fatalf("missing session: %d", w.Code)
	}
	c := h.openPaired("paired")
	for _, err := range []error{nil, errors.New("private remote error")} {
		c.sendDocument = func(string, session.Document) (string, error) { return "", err }
		w := h.do("POST", documentPath, raw)
		var reply errorBody
		decode(t, w, &reply)
		if w.Code != 502 || reply.Temporary || strings.Contains(reply.Error, "private") {
			t.Fatalf("ambiguous delivery: %d %+v", w.Code, reply)
		}
	}
}
