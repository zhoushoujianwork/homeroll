package connector_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
)

func TestRunVisionTaggerBatchNoOpWhenEmptyHelper(t *testing.T) {
	res, err := connector.RunVisionTaggerBatch(context.Background(), "", []connector.VisionInputItem{
		{AssetID: "ast_1", Path: "/tmp/a.jpg"},
	})
	if err != nil {
		t.Fatalf("expected no-op without error, got %v", err)
	}
	if len(res) != 0 {
		t.Fatalf("expected empty results, got %+v", res)
	}
}

func TestVisionTaggerHelperResolutionAndMockExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script mock skipped on Windows")
	}
	tmp := t.TempDir()
	mockBin := filepath.Join(tmp, "homeroll-vision-tagger")
	script := `#!/bin/sh
cat >/dev/null
echo 'warning: harmless framework stderr line' >&2
echo '[{"asset_id":"ast_1","tags":["美食","人像"],"ocr_snippet":"成都火锅 2026","vision_labels":["food","person"]}]'
`
	if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOMEROLL_VISION_HELPER", mockBin)
	resolved := connector.ResolveVisionTaggerHelper("")
	if resolved != mockBin {
		t.Fatalf("expected resolved=%q, got %q", mockBin, resolved)
	}
	if runtime.GOOS == "darwin" && !connector.CheckVisionTaggerAvailable("") {
		t.Fatalf("expected CheckVisionTaggerAvailable=true on darwin with executable mock")
	}

	results, err := connector.RunVisionTaggerBatch(context.Background(), resolved, []connector.VisionInputItem{
		{AssetID: "ast_1", Path: filepath.Join(tmp, "dinner.jpg")},
	})
	if err != nil {
		t.Fatalf("RunVisionTaggerBatch failed: %v", err)
	}
	if len(results) != 1 || results[0].AssetID != "ast_1" || len(results[0].Tags) != 2 || results[0].OCRSnippet != "成都火锅 2026" {
		t.Fatalf("unexpected vision batch results: %+v", results)
	}
}
