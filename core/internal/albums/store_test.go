package albums

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Unit vectors with a known angle exercise ranking and ambiguous matches
// deterministically without storing any personal photos or embeddings.
func testVector(dim int, degrees float64) []float32 {
	v := make([]float32, dim)
	sn, cs := math.Sincos(degrees * math.Pi / 180)
	v[0], v[1] = float32(cs), float32(sn)
	return v
}

func testFace(degrees float64) Face {
	return Face{[4]float64{0.1, 0.2, 0.3, 0.4}, testVector(faceDim, degrees)}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	check(t, err)
	t.Cleanup(func() { check(t, s.Close()) })
	return s
}

func TestRankingAndLiveFilter(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	large := testFace(20)
	large.Box = [4]float64{0.1, 0.2, 0.5, 0.5}
	check(t, s.Put(ctx, "A", "ha", testVector(imageDim, 120), []Face{testFace(0), testFace(110)}))
	check(t, s.Put(ctx, "B", "hb", testVector(imageDim, 60), []Face{large}))
	check(t, s.Put(ctx, "C", "hc", testVector(imageDim, 0), nil))
	valid, err := s.Indexed(ctx)
	check(t, err)
	people, err := s.People(ctx, valid)
	check(t, err)
	if len(people) != 2 || people[0].Count != 2 || people[0].Box != large.Box || people[0].AssetID != "B" {
		t.Fatalf("wrong grouping or cover: %+v", people)
	}
	id := people[0].ID
	for _, tc := range []struct {
		who   string
		query []float32
		limit int
		want  string
	}{
		{"", testVector(imageDim, 0), 0, "CBA"},
		{"", testVector(imageDim, 0), 2, "CB"},
		{id, testVector(imageDim, 0), 0, "BA"},
		{id, nil, 1, "A"},
		{id, nil, 0, "AB"},
		{"unknown", nil, 0, ""},
	} {
		hits, err := s.Find(ctx, valid, tc.who, tc.query, tc.limit)
		check(t, err)
		got := ""
		for _, h := range hits {
			got += h.AssetID
			if (h.FaceID != "") != (tc.who != "") {
				t.Fatal("unexpected face data")
			}
			if tc.query != nil && math.Abs(h.Score-map[string]float64{"A": -0.5, "B": 0.5, "C": 1}[h.AssetID]) > 1e-5 {
				t.Fatalf("wrong cosine %f", h.Score)
			}
		}
		if got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}

	valid["B"] = "changed"
	delete(valid, "C")
	people, err = s.People(ctx, valid)
	check(t, err)
	if len(people) != 2 || people[0].AssetID != "A" || people[0].Count != 1 {
		t.Fatal("stale cover or count")
	}
	hits, err := s.Find(ctx, valid, "", testVector(imageDim, 0), 1)
	check(t, err)
	if len(hits) != 1 || hits[0].AssetID != "A" {
		t.Fatal("stale result or premature limit")
	}
	if people, err = s.People(ctx, nil); err != nil || len(people) > 0 {
		t.Fatal("empty scope leaked an album")
	}
}

func TestConservativeGrouping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames [][]float64
		counts []int
	}{
		{"same frame", [][]float64{{0, 1}}, []int{1, 1}},
		{"similar siblings", [][]float64{{0, 20}, {10}}, []int{1, 1, 1}},
		{"two compete for one", [][]float64{{0}, {-40, 35}}, []int{1, 1, 1}},
		{"both look alike", [][]float64{{0}, {48, 5}}, []int{1, 1, 1}},
		{"only stronger match", [][]float64{{0}, {-48, 5}}, []int{2, 1}},
		{"no transitive chaining", [][]float64{{0}, {50}, {90}}, []int{2, 1}},
		{"below minimum", [][]float64{{0}, {55}}, []int{1, 1}},
		{"order independent", [][]float64{{0, 90}, {95, 10}}, []int{2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t, ":memory:")
			for frame, angles := range tc.frames {
				var faces []Face
				for i, a := range angles {
					f := testFace(a)
					f.Box[0] += 0.5 * float64(i)
					faces = append(faces, f)
				}
				check(t, s.Put(ctx, fmt.Sprint(frame), "hash", testVector(imageDim, 0), faces))
			}
			valid, err := s.Indexed(ctx)
			check(t, err)
			people, err := s.People(ctx, valid)
			check(t, err)
			if len(people) != len(tc.counts) {
				t.Fatalf("wrong groups: %+v", people)
			}
			for i, p := range people {
				if p.Count != tc.counts[i] || p.Name != "" {
					t.Fatalf("wrong group: %+v", p)
				}
			}
			if tc.name == "only stronger match" {
				hits, err := s.Find(ctx, valid, people[0].ID, nil, 0)
				check(t, err)
				if hits[1].Box[0] != 0.6 {
					t.Fatal("wrong face selected")
				}
			}
		})
	}
}

func TestCorrectionSurvivesRetryRestartAndReplacement(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "private", "v1.db")
	s := openTest(t, path)
	put := func(id string, angle float64) {
		check(t, s.Put(ctx, id, id, testVector(imageDim, 30), []Face{testFace(angle)}))
	}
	put("a", 0)
	put("b", 45)
	valid, err := s.Indexed(ctx)
	check(t, err)
	people, err := s.People(ctx, valid)
	check(t, err)
	id := people[0].ID
	check(t, s.Rename(ctx, id, "  测试甲  "))
	hits, err := s.Find(ctx, valid, id, nil, 0)
	check(t, err)
	faceID := hits[0].FaceID
	check(t, s.Split(ctx, id, faceID))
	if s.Split(ctx, id, faceID) == nil || s.Split(ctx, id, hits[1].FaceID) == nil {
		t.Fatal("stale or singleton split")
	}
	put("a", 45) // same SHA with different inference must not undo correction
	check(t, s.Close())
	s = openTest(t, path)
	put("c", 2)
	valid["c"] = "c"
	people, err = s.People(ctx, valid)
	check(t, err)
	if len(people) != 2 || people[0].ID != id || people[0].Name != "测试甲" || people[0].Count != 1 || people[1].Count != 2 || people[1].Name != "" {
		t.Fatalf("lost correction: %+v", people)
	}
	hits, err = s.Find(ctx, valid, people[1].ID, nil, 0)
	check(t, err)
	if hits[0].FaceID != faceID {
		t.Fatal("retry changed face ID")
	}
	check(t, s.Rename(ctx, people[1].ID, "测试甲"))
	check(t, s.Rename(ctx, people[1].ID, ""))
	check(t, s.Put(ctx, "b", "new", testVector(imageDim, 90), nil))
	if err := s.Rename(ctx, id, "stale"); !errors.Is(err, errStale) {
		t.Fatal("orphaned name")
	}
	valid["b"] = "new"
	people, err = s.People(ctx, valid)
	check(t, err)
	if len(people) != 1 || people[0].Count != 2 || people[0].Name != "" {
		t.Fatalf("bad replacement: %+v", people)
	}
	check(t, s.Rename(ctx, people[0].ID, "private-test-name"))
	s.db.SetMaxIdleConns(0) // force a replacement connection
	check(t, s.Clear(ctx))
	check(t, s.Close())
	raw, err := os.ReadFile(path)
	check(t, err)
	if bytes.Contains(raw, []byte("private-test-name")) {
		t.Fatal("cleared name in main database pages")
	}
	s = openTest(t, path)
	if ids, err := s.Indexed(ctx); err != nil || len(ids) > 0 {
		t.Fatal("clear failed")
	}
	put("d", 0)
}

func TestMergeKeepsNameAndTargetAnchor(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	put := func(id string, angle float64) {
		check(t, s.Put(ctx, id, id, testVector(imageDim, 0), []Face{testFace(angle)}))
	}
	put("source", 0)
	put("target", 90)
	valid := map[string]string{"source": "source", "target": "target", "next": "next"}
	people, err := s.People(ctx, valid)
	check(t, err)
	source, target := people[0].ID, people[1].ID
	check(t, s.Rename(ctx, source, "甲"))
	check(t, s.Rename(ctx, target, "乙"))
	for _, id := range []string{source, target, "missing"} {
		if s.Merge(ctx, target, id) == nil {
			t.Fatal("conflicting, duplicate or missing person accepted")
		}
	}
	check(t, s.Rename(ctx, target, ""))
	check(t, s.Merge(ctx, target, source))
	if s.Merge(ctx, target, source) == nil {
		t.Fatal("replayed stale merge")
	}
	put("next", 93)
	people, err = s.People(ctx, valid)
	check(t, err)
	if len(people) != 1 || people[0].ID != target || people[0].Name != "甲" || people[0].Count != 3 {
		t.Fatalf("lost target or its anchor: %+v", people)
	}
	// Removing the pinned face automatically falls back to a remaining face.
	check(t, s.Put(ctx, "target", "changed", testVector(imageDim, 90), nil))
	valid["last"] = "last"
	put("last", 5)
	people, err = s.People(ctx, valid)
	check(t, err)
	if len(people) != 1 || people[0].Count != 3 {
		t.Fatal("lost representative")
	}
}

func TestMergeRefusesSameImage(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	check(t, s.Put(ctx, "one", "sha", testVector(imageDim, 0), []Face{testFace(0), testFace(10)}))
	valid := map[string]string{"one": "sha"}
	people, err := s.People(ctx, valid)
	check(t, err)
	for _, p := range people {
		check(t, s.Rename(ctx, p.ID, "同名"))
	}
	if !errors.Is(s.Merge(ctx, people[0].ID, people[1].ID), errInvalid) {
		t.Fatal("co-occurrence must block merging")
	}
	people, err = s.People(ctx, valid)
	check(t, err)
	if len(people) != 2 || people[0].Name != "同名" || people[1].Name != "同名" {
		t.Fatal("partial merge")
	}
}

func TestRejectBadDataAndRollback(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	v := testVector(imageDim, 0)
	check(t, s.Put(ctx, "a", "original", v, []Face{testFace(0)}))
	bad := testVector(imageDim, 0)
	bad[42] = float32(math.NaN())
	for _, q := range [][]float32{bad, v[:128], make([]float32, imageDim), {}} {
		if s.Put(ctx, "a", "new", q, nil) == nil {
			t.Fatal("invalid embedding accepted")
		}
		if _, err := s.Find(ctx, nil, "", q, 1); err == nil {
			t.Fatal("invalid query accepted")
		}
	}
	for _, f := range []Face{
		{testFace(0).Box, v},
		{[4]float64{0, 0, 0, 0}, testFace(0).Vector},
		{[4]float64{0, 0.5, 0.5, 0.6}, testFace(0).Vector},
		{[4]float64{0, math.NaN(), 0.5, 0.5}, testFace(0).Vector},
	} {
		if s.Put(ctx, "a", "new", v, []Face{testFace(0), f}) == nil {
			t.Fatal("invalid face accepted")
		}
	}
	_, err := s.db.Exec(`CREATE TRIGGER fail_insert BEFORE INSERT ON faces BEGIN SELECT RAISE(ABORT,'test'); END`)
	check(t, err)
	if s.Put(ctx, "a", "new", v, []Face{testFace(40)}) == nil {
		t.Fatal("expected write failure")
	}
	valid, err := s.Indexed(ctx)
	check(t, err)
	if valid["a"] != "original" {
		t.Fatal("partial write")
	}
	people, err := s.People(ctx, valid)
	check(t, err)
	if len(people) != 1 || people[0].Count != 1 {
		t.Fatal("rollback lost face")
	}
	for _, name := range []string{"x\ny", strings.Repeat("长", 41), string([]byte{0xff})} {
		if s.Rename(ctx, people[0].ID, name) == nil {
			t.Fatal("invalid name accepted")
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Clear(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancel: %v", err)
	}
}

func TestPrivatePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions and links")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "专用 #?%")
	path := filepath.Join(dir, "db")
	check(t, os.Mkdir(dir, 0755))
	check(t, os.WriteFile(path, nil, 0644))
	s := openTest(t, path)
	check(t, s.Close())
	for file, perm := range map[string]os.FileMode{dir: 0700, path: 0600} {
		info, err := os.Stat(file)
		check(t, err)
		if info.Mode().Perm() != perm {
			t.Errorf("mode %v for %s", info.Mode(), file)
		}
	}
	link := filepath.Join(root, "link")
	check(t, os.Symlink(dir, link))
	check(t, os.Symlink(path, filepath.Join(dir, "alias")))
	check(t, os.Symlink(path, path+"-journal"))
	for _, unsafe := range []string{"relative", filepath.Join(link, "db"), filepath.Join(link, "nested", "db"), filepath.Join(dir, "alias"), path} {
		if _, err := Open(unsafe); !errors.Is(err, errUnsafe) {
			t.Errorf("unsafe path %s: %v", unsafe, err)
		}
	}
}

func TestConcurrentAndSecondHandle(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "index", "db")
	s, other := openTest(t, path), openTest(t, path)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			if err := s.Put(ctx, fmt.Sprint(i), "sha", testVector(imageDim, 0), []Face{testFace(0)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	valid, err := s.Indexed(ctx)
	check(t, err)
	people, err := s.People(ctx, valid)
	check(t, err)
	if len(people) != 1 || people[0].Count != 10 {
		t.Fatal("inconsistent grouping")
	}
	check(t, other.Clear(ctx))
	check(t, s.Put(ctx, "fresh", "sha", testVector(imageDim, 0), []Face{testFace(0)}))
	people, err = s.People(ctx, map[string]string{"fresh": "sha"})
	check(t, err)
	if len(people) != 1 || people[0].Count != 1 {
		t.Fatal("stale cache")
	}
}
