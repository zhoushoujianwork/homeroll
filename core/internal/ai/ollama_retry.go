package ai

import (
	"bufio"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The regular daemon may have been started outside HomeRoll, without the
// system HTTPS proxy. Only retry a confirmed pull, never inference or probes.
func (p OllamaPlan) pull(ctx context.Context, emit func(OllamaProgress) error) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Hour)
	defer cancel()
	err := p.pullOnce(ctx, emit)
	if !errors.Is(err, errOllamaFakeIP) || ctx.Err() != nil || runtime.GOOS != "darwin" || p.root != defaultOllamaHost {
		return err
	}
	// Only the desktop supplies this executable. No paths or ports from the HTTP request.
	helper := os.Getenv("HOMEROLL_OLLAMA_HELPER")
	if !filepath.IsAbs(helper) {
		return err
	}
	return p.retryPull(ctx, emit, helper, err)
}

// The desktop owns the temporary Ollama child for exactly as long as stdin
// stays open. A core crash also closes the pipe, so the child won't be orphaned.
func (p OllamaPlan) retryPull(ctx context.Context, emit func(OllamaProgress) error, helper string, original error) error {
	if err := emit(OllamaProgress{Stage: "pulling", Message: "检测到代理 Fake-IP，正在尝试通过 HTTPS 代理下载…"}); err != nil {
		return err
	}
	lifetime, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(lifetime, helper, "--ollama-pull-helper")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return original
	}
	defer stdin.Close()
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = 3 * time.Second
	outR, outW, err := os.Pipe()
	if err != nil {
		return original
	}
	cmd.Stdout = outW
	if err := cmd.Start(); err != nil {
		_ = outW.Close()
		_ = outR.Close()
		return original
	}
	_ = outW.Close()

	ready := make(chan string, 1)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		line, err := bufio.NewReader(io.LimitReader(outR, 6)).ReadString('\n')
		if err != nil {
			ready <- ""
			return
		}
		ready <- strings.TrimSuffix(line, "\n")
	}()
	defer func() {
		stop()
		_ = cmd.Wait()
		_ = outR.Close()
		<-readDone
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(12 * time.Second):
		return original
	case value := <-ready:
		port, err := strconv.ParseUint(value, 10, 16)
		if err != nil || port < 1024 || port == 11434 {
			return original
		}
		// A separate Ollama app can have a custom model directory. Avoid
		// downloading into a detectably different catalog.
		root := "http://127.0.0.1:" + strconv.FormatUint(port, 10)
		if !sameOllamaCatalog(ctx, p.root, root) {
			return original
		}
		p.root = root // value receiver: verification and saved config still use the original daemon.
		return p.pullOnce(ctx, emit)
	}
}

func sameOllamaCatalog(ctx context.Context, a, b string) bool {
	catalog := func(root string) map[string]string {
		models, err := listOllama(ctx, root, "/api/tags", 3*time.Second)
		if err != nil {
			return nil
		}
		out := make(map[string]string, len(models))
		for _, model := range models {
			out[model.id()] = model.Digest
		}
		return out
	}
	left, right := catalog(a), catalog(b)
	return left != nil && right != nil && maps.Equal(left, right)
}
