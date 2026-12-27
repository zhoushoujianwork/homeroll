package server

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

	"github.com/zhoushoujianwork/homeroll/core/internal/albums"
)

// One offline child per build, not per image. Neither photo paths nor text
// queries go on the command line, in server logs, or over HTTP to a provider.
type discoveryModel struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	in     io.WriteCloser
	out    *bufio.Scanner
}

type embedding struct {
	Ready  bool          `json:"ready"`
	Vector []float32     `json:"vector"`
	Faces  []albums.Face `json:"faces"`
	Error  string        `json:"error"`
}

var errModel = errors.New("本机图像模型不可用，请检查安装")

func startDiscoveryModel(parent context.Context) (*discoveryModel, error) {
	path := os.Getenv("HOMEROLL_PHOTO_INDEX_HELPER")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errModel
		}
		path = filepath.Join(home, ".local", "bin", "homeroll-photo-index")
	}
	if !filepath.IsAbs(path) {
		return nil, errModel
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, path)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errModel
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		cancel()
		in.Close()
		if out != nil {
			out.Close()
		}
		return nil, errModel
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64<<10), 1<<20)
	return &discoveryModel{cmd, cancel, in, scan}, nil
}

func (m *discoveryModel) close() {
	m.in.Close()
	m.cancel()
	_ = m.cmd.Wait()
}

func (m *discoveryModel) infer(op, value string) (embedding, error) {
	req := map[string]string{"op": op}
	switch op {
	case "text":
		req["text"] = value
	case "image":
		req["path"] = value
	}
	// A hung decoder can never monopolize subsequent builds.
	timeout := time.AfterFunc(90*time.Second, m.cancel)
	defer timeout.Stop()
	var result embedding
	if json.NewEncoder(m.in).Encode(req) != nil || !m.out.Scan() || json.Unmarshal(m.out.Bytes(), &result) != nil || result.Error == "model" {
		return embedding{}, errModel
	}
	if op != "status" && result.Error == "" && len(result.Vector) != 768 {
		return embedding{}, errModel
	}
	return result, nil
}

func discoveryReady(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	m, err := startDiscoveryModel(ctx)
	if err != nil {
		return false
	}
	defer m.close()
	result, err := m.infer("status", "")
	return err == nil && result.Ready
}

func discoveryText(ctx context.Context, text string) ([]float32, error) {
	m, err := startDiscoveryModel(ctx)
	if err != nil {
		return nil, err
	}
	defer m.close()
	result, err := m.infer("text", text)
	if err != nil || result.Error != "" {
		return nil, errModel
	}
	return result.Vector, nil
}
