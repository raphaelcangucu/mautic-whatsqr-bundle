package session

import (
	"bytes"
	"testing"

	"go.mau.fi/whatsmeow"
)

func TestDocumentPayloadWithAndWithoutCaption(t *testing.T) {
	upload := whatsmeow.UploadResponse{URL: "https://mmg.whatsapp.net/fixture", DirectPath: "/fixture",
		FileLength: 331, MediaKey: []byte("key"), FileSHA256: []byte("plain"), FileEncSHA256: []byte("encrypted")}
	for _, caption := range []string{"", "Hi!\n\nProposta em português."} {
		input := Document{Filename: "Proposta.pdf", Caption: caption}
		message := documentMessage(upload, input)
		if (message.DocumentWithCaptionMessage != nil) != (caption != "") {
			t.Fatal("wrong caption envelope")
		}
		if caption != "" {
			message = message.GetDocumentWithCaptionMessage().GetMessage()
		}
		doc := message.GetDocumentMessage()
		if doc.GetFileName() != input.Filename || doc.GetMimetype() != "application/pdf" ||
			doc.GetCaption() != caption || doc.GetURL() != upload.URL ||
			doc.GetDirectPath() != upload.DirectPath || doc.GetFileLength() != upload.FileLength ||
			!bytes.Equal(doc.GetMediaKey(), upload.MediaKey) || !bytes.Equal(doc.GetFileSHA256(), upload.FileSHA256) ||
			!bytes.Equal(doc.GetFileEncSHA256(), upload.FileEncSHA256) {
			t.Fatal("document metadata lost")
		}
	}
}
