package media

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// WorkspacePoster decodes one frame through a seekable inherited descriptor.
// This lets the MOV demuxer seek to a tail index without copying a large INSV
// to a pipe. Unsupported ffmpeg builds fail closed rather than reopening a path.
func WorkspacePoster(parent context.Context, f *os.File, ext string) ([]byte, error) {
	var format string
	switch strings.ToLower(ext) {
	case ".insv", ".mp4", ".mov", ".lrv", ".360":
		format = "mov"
	case ".insp":
		format = "mjpeg"
	default:
		return nil, errors.New("unsupported poster format")
	}
	bin := resolveFFmpegPath()
	if bin == "" {
		return nil, errors.New("no local poster decoder")
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	select {
	case videoThumbSem <- struct{}{}:
		defer func() { <-videoThumbSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// Force the container and allow only the input descriptor. No playlist
	// probing, external references, report files, or user-supplied arguments.
	cmd := exec.CommandContext(ctx, bin, "-nostdin", "-loglevel", "error",
		"-protocol_whitelist", "fd", "-f", format, "-threads", "1",
		"-max_alloc", "268435456", "-max_pixels", "100000000",
		"-probesize", "524288", "-analyzeduration", "200000", "-i", "fd:",
		"-map", "0:v:0", "-frames:v", "1", "-an", "-sn", "-dn",
		"-filter_threads", "1", "-vf", "scale=640:640:force_original_aspect_ratio=decrease",
		"-threads", "1", "-c:v", "mjpeg", "-q:v", "4", "-f", "image2pipe", "pipe:1")
	cmd.Env = []string{}
	cmd.Stdin = f
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	const maxOutput = 1 << 20
	frame, err := io.ReadAll(io.LimitReader(out, maxOutput+1))
	if err != nil || len(frame) > maxOutput {
		cancel()
		_ = cmd.Wait()
		return nil, errors.New("invalid poster output")
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(frame))
	if err != nil || config.Width > 640 || config.Height > 640 {
		return nil, errors.New("invalid poster dimensions")
	}
	return frame, nil
}
