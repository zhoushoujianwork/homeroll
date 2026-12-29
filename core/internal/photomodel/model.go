// Package photomodel runs the offline SigLIP and face helper over private pipes.
package photomodel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/albums"
)

// One offline child per build, not per image. Neither photo paths nor text
// queries go on the command line, in server logs, or over HTTP to a provider.
type Model struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	in     io.WriteCloser
	out    *bufio.Scanner
}

type Embedding struct {
	Ready  bool          `json:"ready"`
	Vector []float32     `json:"vector"`
	Faces  []albums.Face `json:"faces"`
	Error  string        `json:"error"`
}

var ErrModel = errors.New("本机图像模型不可用，请检查安装")

func Open(parent context.Context) (*Model, error) {
	path := os.Getenv("HOMEROLL_PHOTO_INDEX_HELPER")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, ErrModel
		}
		path = filepath.Join(home, ".local", "bin", "homeroll-photo-index")
	}
	if !filepath.IsAbs(path) {
		return nil, ErrModel
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, path)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, ErrModel
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		cancel()
		in.Close()
		if out != nil {
			out.Close()
		}
		return nil, ErrModel
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64<<10), 1<<20)
	return &Model{cmd, cancel, in, scan}, nil
}

func (m *Model) Close() {
	m.in.Close()
	m.cancel()
	_ = m.cmd.Wait()
}

func (m *Model) Infer(op, value string) (Embedding, error) {
	req := map[string]string{"op": op}
	switch op {
	case "text":
		req["text"] = value
	case "image", "visual":
		req["path"] = value
	}
	// A hung decoder can never monopolize subsequent builds.
	timeout := time.AfterFunc(90*time.Second, m.cancel)
	defer timeout.Stop()
	var result Embedding
	if json.NewEncoder(m.in).Encode(req) != nil || !m.out.Scan() || json.Unmarshal(m.out.Bytes(), &result) != nil || result.Error == "model" {
		return Embedding{}, ErrModel
	}
	if op != "status" && result.Error == "" && len(result.Vector) != 768 {
		return Embedding{}, ErrModel
	}
	return result, nil
}

func Ready(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	m, err := Open(ctx)
	if err != nil {
		return false
	}
	defer m.Close()
	result, err := m.Infer("status", "")
	return err == nil && result.Ready
}

func Text(ctx context.Context, text string) ([]float32, error) {
	m, err := Open(ctx)
	if err != nil {
		return nil, err
	}
	defer m.Close()
	result, err := m.Infer("text", text)
	if err != nil || result.Error != "" {
		return nil, ErrModel
	}
	return result.Vector, nil
}
