package media

import (
	"bytes"
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxUploadBytes is the limit on plaintext sent through the local Inbox API.
const MaxUploadBytes = 2 << 20

// CheckOutboundPDF shares the inbound file policy and scan budget. Outbound
// bytes are never staged on disk or accepted pending a background scan.
func (s *Store) CheckOutboundPDF(ctx context.Context, filename string, data []byte) error {
	if len(data) == 0 || len(data) > MaxUploadBytes {
		return ErrTooLarge
	}
	if len(filename) > 255 || !utf8.ValidString(filename) || strings.HasPrefix(filename, ".") ||
		strings.TrimSpace(filename) != filename || strings.ContainsAny(filename, "/\\|") ||
		!validAttachmentName(filename, ".pdf") {
		return ErrUnsafe
	}
	for _, ch := range filename {
		if unicode.In(ch, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ErrUnsafe
		}
	}
	if s == nil || s.scanner == nil {
		return ErrScanner
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := validatePDFBytes(data); err != nil {
		return err
	}
	return s.scanner.Scan(ctx, bytes.NewReader(data))
}
