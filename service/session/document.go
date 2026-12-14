package session

import (
	"context"
	"fmt"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Document is an outbound PDF that has passed the Inbox media checks.
type Document struct {
	Data      []byte
	Filename  string
	Caption   string
	RequestID string
}

type documentClient interface {
	SendDocument(context.Context, string, Document) (string, error)
}

func (m *Manager) SendDocument(ctx context.Context, id, to string, doc Document) (string, error) {
	client, err := m.connectedClient(id)
	if err != nil {
		return "", err
	}
	sender, ok := client.(documentClient)
	if !ok {
		return "", ErrNotConnected
	}
	return sender.SendDocument(ctx, to, doc)
}

func (c *whatsmeowClient) SendDocument(ctx context.Context, to string, doc Document) (string, error) {
	dest, err := c.mediaRecipient(ctx, to)
	if err != nil {
		return "", fmt.Errorf("document recipient: %w", err)
	}
	upload, err := c.cli.Upload(ctx, doc.Data, whatsmeow.MediaDocument)
	if err != nil {
		return "", fmt.Errorf("document upload: %w", err)
	}
	return c.sendUploaded(ctx, "document", dest, to, doc.RequestID, documentMessage(upload, doc))
}

func documentMessage(upload whatsmeow.UploadResponse, doc Document) *waE2E.Message {
	message := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		URL: proto.String(upload.URL), DirectPath: proto.String(upload.DirectPath),
		MediaKey: upload.MediaKey, FileSHA256: upload.FileSHA256,
		FileEncSHA256: upload.FileEncSHA256, FileLength: proto.Uint64(upload.FileLength),
		Mimetype: proto.String("application/pdf"), FileName: proto.String(doc.Filename),
	}}
	if doc.Caption == "" {
		return message
	}
	message.DocumentMessage.Caption = proto.String(doc.Caption)
	return &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: message}}
}
