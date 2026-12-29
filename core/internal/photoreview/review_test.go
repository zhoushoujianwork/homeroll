package photoreview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestLocalReviewNoIndex(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("mock Vision runs on macOS")
	}
	ctx := context.Background()
	root := t.TempDir()
	db, err := ledger.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stub := func(env, body string) {
		p := filepath.Join(root, env)
		if err := os.WriteFile(p, []byte("#!/usr/bin/python3\nimport os,sys,json\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(env, p)
	}
	stub("HOMEROLL_VISION_HELPER", `
items=json.load(sys.stdin)
assert all(not i.get("review") for i in items)
print(json.dumps([{"asset_id":i["asset_id"],"ocr_snippet":"private OCR",
 "face_count":2 if i["path"].endswith("group.jpg") else 1} for i in items]))
`)
	stub("HOMEROLL_PHOTO_INDEX_HELPER", `
for line in sys.stdin:
 req=json.loads(line)
 assert req["op"] in ("text","visual")
 if req.get("path","").endswith("broken.jpg"):
  print('{"error":"decode"}',flush=True)
  continue
 x=1 if req["op"]=="text" else (.104 if req["path"].endswith("group.jpg") else .11)
 print(json.dumps({"vector":[x,(1-x*x)**.5]+[0]*766}),flush=True)
`)
	images := t.TempDir()
	for i, n := range []string{"group.jpg", "portrait.jpg", "broken.jpg"} {
		if err := os.WriteFile(filepath.Join(images, n), []byte{byte(i + 1)}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connector.ScanLocalDirectory(db, "local", domain.SourceLocal, images); err != nil {
		t.Fatal(err)
	}
	all, err := db.PhotoCandidates(ctx, nil, 10)
	if err != nil || len(all) != 3 {
		t.Fatal(err, len(all))
	}
	ids := map[string]string{}
	for _, p := range all {
		ids[p.Name] = p.AssetID
		src := "rule"
		if p.Name == "portrait.jpg" {
			src = "user"
		}
		if _, err := db.SetAssetTags(p.AssetID, []string{"聊天截图"}, nil, src, 1); err != nil {
			t.Fatal(err)
		}
	}
	first, err := db.ReviewCandidates(ctx, nil, 1, 0, true)
	if err != nil || len(first) != 1 {
		t.Fatal(err)
	}
	next, err := db.ReviewCandidates(ctx, nil, 1, 1, true)
	if err != nil || len(next) != 1 || first[0].AssetID == next[0].AssetID {
		t.Fatal("repeated audit page", err)
	}
	empty, err := db.ReviewCandidates(ctx, nil, 1, 2, true)
	if err != nil || len(empty) != 0 {
		t.Fatal("manual tag in rule audit", err)
	}
	r, err := Inspect(ctx, db, nil, 12, "多人合影")
	if err != nil || r.Reviewed != 2 || r.Skipped != 1 || r.TagConflicts != 1 || r.Items[0].AssetID != ids["group.jpg"] || r.Items[0].SemanticRank != 2 || !r.Items[0].TagConflict || r.Items[1].TagConflict {
		t.Fatal(err, r)
	}
	if r.SearchState != "matched" || !slices.Equal(r.MatchedIDs, []string{ids["group.jpg"]}) {
		t.Fatal("a group and a single portrait must not both match", r)
	}
	// The helper supplies the same embedding for every prompt, i.e. a
	// strong relative rank but insufficient scene evidence. No beach hit.
	noMatch, err := Inspect(ctx, db, nil, 12, "海边")
	if err != nil || noMatch.SearchState != "no_match" || noMatch.MatchedIDs == nil || len(noMatch.MatchedIDs) != 0 || noMatch.Reviewed != 2 {
		t.Fatal("full review lost or nearest neighbor mistaken for a match", noMatch, err)
	}
	wire, _ := json.Marshal(r)
	for _, secret := range []string{"private OCR", "jpg", "path", "replica", "name", "thumbnail", "vector", "preview_id", root} {
		if strings.Contains(string(wire), secret) {
			t.Fatal("private data in MCP output")
		}
	}
	t.Setenv("HOMEROLL_PHOTO_INDEX_HELPER", filepath.Join(root, "missing"))
	r, err = Inspect(ctx, db, []string{ids["group.jpg"], "missing"}, 2, "")
	if err != nil || r.Engine != "vision" || r.Reviewed != 1 || r.Skipped != 1 {
		t.Fatal(err, r)
	}
	if _, err := Inspect(ctx, db, nil, 12, "人像"); err == nil {
		t.Fatal("query silently degraded to plain review")
	}
	fallback, err := Analyze(ctx, db, all, Options{Query: "合影"})
	if err != nil || !fallback.SearchUnavailable || len(fallback.Items) != 3 || len(fallback.Ranked) != 0 {
		t.Fatal("desktop tags lost on failure")
	}
	path, err := db.DiscoveryPath(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("created private index")
	}
	tags, err := db.GetTagsForAssets([]string{ids["group.jpg"]})
	if err != nil || len(tags[ids["group.jpg"]]) != 1 || tags[ids["group.jpg"]][0] != "聊天截图" {
		t.Fatal("preview mutated ledger")
	}
}
