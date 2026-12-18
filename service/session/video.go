package session

import (
	"context"
	"errors"
	"fmt"
	"github.com/macro-markets/whatsqr/media"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// ErrVideoNotConfirmed means the message may already have reached WhatsApp.
var ErrVideoNotConfirmed = errors.New("video delivery needs reconciliation")

type Video struct {
	Data               []byte
	Info               media.VideoInfo
	Caption, RequestID string
}

type videoClient interface {
	SendVideo(context.Context, string, Video) (string, error)
}

func (m *Manager) SendVideo(ctx context.Context, id, to string, video Video) (string, error) {
	if !international.MatchString(to) {
		return "", ErrRecipientMismatch
	}
	client, err := m.connectedClient(id)
	if err != nil {
		return "", err
	}
	sender, ok := client.(videoClient)
	if !ok {
		return "", ErrNotConnected
	}
	return sender.SendVideo(ctx, to, video)
}

func (c *whatsmeowClient) SendVideo(ctx context.Context, to string, video Video) (string, error) {
	dest, err := verifiedDestination(ctx, c.JID(), to, "", c.cli.IsOnWhatsApp)
	if err != nil {
		return "", fmt.Errorf("video recipient: %w", err)
	}
	upload, err := c.cli.Upload(ctx, video.Data, whatsmeow.MediaVideo)
	if err != nil {
		return "", fmt.Errorf("video upload: %w", err)
	}
	id, err := c.sendUploaded(ctx, "video", dest, to, video.RequestID, videoMessage(upload, video))
	if err != nil || id == "" {
		return "", ErrVideoNotConfirmed
	}
	return id, nil
}

func videoMessage(upload whatsmeow.UploadResponse, video Video) *waE2E.Message {
	return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
		URL: proto.String(upload.URL), DirectPath: proto.String(upload.DirectPath),
		MediaKey: upload.MediaKey, FileSHA256: upload.FileSHA256, FileEncSHA256: upload.FileEncSHA256, FileLength: proto.Uint64(upload.FileLength),
		Mimetype: proto.String("video/mp4"), Caption: proto.String(video.Caption),
		Seconds: proto.Uint32(video.Info.Seconds), Width: proto.Uint32(video.Info.Width), Height: proto.Uint32(video.Info.Height), JPEGThumbnail: video.Info.Thumbnail,
	}}
}
