package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type VisionInputItem = ledger.VisionInputItem

type VisionTagResult struct {
	AssetID        string   `json:"asset_id"`
	Tags           []string `json:"tags"`
	OCRSnippet     string   `json:"ocr_snippet"`
	VisionLabels   []string `json:"vision_labels,omitempty"`
	Error          string   `json:"error,omitempty"`
	FaceCount      int      `json:"face_count"`
	HumanCount     int      `json:"human_count"`
	HasCamera      bool     `json:"has_camera"`
	Brightness     *float64 `json:"brightness"`
	Detail         *float64 `json:"detail"`
	AestheticScore *float64 `json:"aesthetic_score"`
	IsUtility      bool     `json:"is_utility"`
	Thumbnail      []byte   `json:"thumbnail,omitempty"`
}

// ResolveVisionTaggerHelper locates the macOS Vision helper binary using explicit path,
// environment variable, sibling executable directory, ~/.local/bin, and repo-relative build paths.
func ResolveVisionTaggerHelper(explicit string) string {
	candidates := []string{
		strings.TrimSpace(explicit),
		strings.TrimSpace(os.Getenv("HOMEROLL_VISION_HELPER")),
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "homeroll-vision-tagger"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "homeroll-vision-tagger"))
	}
	candidates = append(candidates,
		"helpers/vision-tagger/.build/homeroll-vision-tagger",
		filepath.Join("..", "helpers", "vision-tagger", ".build", "homeroll-vision-tagger"),
	)

	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// CheckVisionTaggerAvailable reports whether the macOS Vision helper exists and is executable on darwin.
func CheckVisionTaggerAvailable(helperPath string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	bin := ResolveVisionTaggerHelper(helperPath)
	if bin == "" {
		return false
	}
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() {
		return false
	}
	return (info.Mode() & 0o111) != 0
}

// RunVisionTaggerBatch runs the external Vision tagger helper on a batch of local photo files.
// Returns an empty slice without error when helperPath is empty or items is empty (graceful no-op on Windows/Linux).
func RunVisionTaggerBatch(ctx context.Context, helperPath string, items []VisionInputItem) ([]VisionTagResult, error) {
	if strings.TrimSpace(helperPath) == "" || len(items) == 0 {
		return []VisionTagResult{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	payload, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("marshal vision input: %w", err)
	}

	cmd := exec.CommandContext(ctx, helperPath, "--ocr=true", "--max-ocr-chars=360")
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("vision tagger helper failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	outBytes := bytes.TrimSpace(stdout.Bytes())
	if len(outBytes) == 0 {
		return []VisionTagResult{}, nil
	}

	var results []VisionTagResult
	if err := json.Unmarshal(outBytes, &results); err != nil {
		return nil, fmt.Errorf("parse vision tagger json: %w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return results, nil
}

// Check the source boundary again at review time. Never hydrate cloud
// placeholders or open a library package via a local directory alias.
func ReviewFileCurrent(c ledger.PhotoCandidate) bool {
	if !ReviewFileAvailable(c) {
		return false
	}
	sum, err := media.HashFileSHA256(c.Path)
	return err == nil && sum == c.SHA256
}

// ReviewFileAvailable uses metadata only. Listing candidates must neither
// hydrate placeholders nor read the whole library to compute digests.
func ReviewFileAvailable(c ledger.PhotoCandidate) bool {
	if !filepath.IsAbs(c.Root) || !filepath.IsAbs(c.Path) {
		return false
	}
	root, err := filepath.EvalSymlinks(c.Root)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(c.Path)
	if err != nil || strings.Contains(strings.ToLower(filepath.ToSlash(real)), ".photoslibrary/") {
		return false
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(rel) || filepath.Join(c.Root, rel) != filepath.Clean(c.Path) {
		return false
	}
	info, err := os.Lstat(c.Path)
	if err != nil || !info.Mode().IsRegular() || dataless(info) || info.Size() != c.Size {
		return false
	}
	return true
}
