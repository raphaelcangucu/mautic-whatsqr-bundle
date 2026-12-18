package session

import (
	"github.com/macro-markets/whatsqr/media"
	"go.mau.fi/whatsmeow"
	"testing"
)

func TestNativeVideo(t *testing.T) {
	v := Video{Caption: "demo", Info: media.VideoInfo{Width: 1600, Height: 900, Seconds: 36, Thumbnail: []byte{7}}}
	m := videoMessage(whatsmeow.UploadResponse{URL: "media", FileLength: 42}, v)
	x := m.GetVideoMessage()
	if x == nil || x.GetSeconds() != 36 || x.GetWidth() != 1600 || x.GetHeight() != 900 || x.GetURL() != "media" || x.GetMimetype() != "video/mp4" || x.GetCaption() != v.Caption || x.GetFileLength() != 42 || len(x.GetJPEGThumbnail()) != 1 || m.GetDocumentMessage() != nil {
		t.Fatal("missing native video")
	}
}
