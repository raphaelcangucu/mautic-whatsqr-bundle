package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os/exec"
	"strconv"
	"time"
)

// VideoInfo is produced locally from the scanned file. The caller cannot
// substitute a thumbnail, duration, filename or URL.
type VideoInfo struct {
	Width, Height, Seconds uint32
	Thumbnail              []byte
}

func (s *Store) CheckOutboundVideo(ctx context.Context, data []byte) (VideoInfo, error) {
	if len(data) == 0 || len(data) > MaxUploadBytes {
		return VideoInfo{}, ErrTooLarge
	}
	if http.DetectContentType(data) != "video/mp4" {
		return VideoInfo{}, ErrUnsafe
	}
	if s == nil || s.scanner == nil {
		return VideoInfo{}, ErrScanner
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return VideoInfo{}, ctx.Err()
	}
	if err := s.scanner.Scan(ctx, bytes.NewReader(data)); err != nil {
		return VideoInfo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return probeVideo(ctx, data)
}

func videoTool(ctx context.Context, data []byte, tool string, args ...string) ([]byte, error) {
	// Only the uploaded bytes are available to the MOV demuxer.
	base := []string{"-v", "error", "-max_alloc", "33554432", "-protocol_whitelist", "pipe", "-f", "mov", "-threads", "1", "-i", "pipe:0"}
	cmd := exec.CommandContext(ctx, tool, append(base, args...)...)
	cmd.Stdin = bytes.NewReader(data)
	var output bytes.Buffer
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		var failed *exec.ExitError
		if ctx.Err() == nil && errors.As(err, &failed) {
			return nil, ErrUnsafe
		}
		return nil, ErrScanner
	}
	return output.Bytes(), nil
}

func probeVideo(ctx context.Context, data []byte) (VideoInfo, error) {
	raw, err := videoTool(ctx, data, "ffprobe", "-show_entries", "stream=codec_name,codec_type,width,height:format=duration", "-of", "json")
	if err != nil {
		return VideoInfo{}, err
	}
	var meta struct {
		Streams []struct {
			Kind          string `json:"codec_type"`
			Codec         string `json:"codec_name"`
			Width, Height uint32
		}
		Format struct{ Duration string }
	}
	if json.Unmarshal(raw, &meta) != nil || len(meta.Streams) > 2 {
		return VideoInfo{}, ErrUnsafe
	}
	duration, err := strconv.ParseFloat(meta.Format.Duration, 64)
	if err != nil || !(duration > 0 && duration <= 600) {
		return VideoInfo{}, ErrUnsafe
	}
	info := VideoInfo{Seconds: uint32(math.Ceil(duration))}
	for _, s := range meta.Streams {
		if s.Kind == "audio" && s.Codec == "aac" {
			continue
		}
		if s.Kind != "video" || s.Codec != "h264" || info.Width != 0 || s.Width == 0 || s.Height == 0 || s.Width > 4096 || s.Height > 4096 || s.Width*s.Height > 8294400 {
			return VideoInfo{}, ErrUnsafe
		}
		info.Width, info.Height = s.Width, s.Height
	}
	if info.Width == 0 {
		return VideoInfo{}, ErrUnsafe
	}
	info.Thumbnail, err = videoTool(ctx, data, "ffmpeg", "-map", "0:v:0", "-frames:v", "1", "-vf", "scale=240:240:force_original_aspect_ratio=decrease", "-threads", "1", "-c:v", "mjpeg", "-f", "image2pipe", "pipe:1")
	if err != nil {
		return VideoInfo{}, err
	}
	if len(info.Thumbnail) > 64<<10 || http.DetectContentType(info.Thumbnail) != "image/jpeg" {
		return VideoInfo{}, ErrUnsafe
	}
	return info, nil
}
