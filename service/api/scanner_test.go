package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

type testMediaScan struct{ err error }

func (scan testMediaScan) Scan(_ context.Context, input io.Reader) error {
	data, err := io.ReadAll(input)
	if len(data) == 0 || err != nil {
		return errors.New("empty readiness probe")
	}
	return scan.err
}

func TestMediaScannerHealthUsesAttachmentScan(t *testing.T) {
	for _, test := range []struct {
		scan  testMediaScan
		ready bool
	}{
		{testMediaScan{}, true},
		{testMediaScan{errors.New("scanner failed")}, false},
	} {
		h := newHarness(t)
		h.server.opts.Scanner = test.scan
		w := h.do("GET", "/media/scanner", "")
		var data struct{ Ready bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Ready != test.ready {
			t.Fatalf("wrong scanner result: %d %s", w.Code, w.Body.String())
		}
	}
}
