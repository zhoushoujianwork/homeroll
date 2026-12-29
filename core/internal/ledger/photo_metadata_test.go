package ledger

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func testPhotoDB(t *testing.T, path string) *DB {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func photoSource(t *testing.T, db *DB, kind domain.SourceKind, root string) string {
	t.Helper()
	s, err := db.UpsertSource("library", kind, root, 60)
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func putPhoto(t *testing.T, db *DB, item IngestItem) string {
	t.Helper()
	id, _, _, err := db.UpsertAssetReplica(item)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLegacyPhotoMetadataBackfill(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.db")
	db := testPhotoDB(t, path)
	day := time.Date(2023, 6, 2, 0, 0, 0, 0, time.UTC)
	a := IngestItem{SourceID: photoSource(t, db, domain.SourceLocal, dir), URI: filepath.Join(dir, "a.jpg"),
		SHA256: "a", SizeBytes: 100, MediaType: domain.MediaPhoto, CaptureTime: day,
		DateSource: domain.DateSourceFilename, DateReliable: true}
	id := putPhoto(t, db, a)
	b := a
	b.SourceID = photoSource(t, db, domain.SourceGooglePhotos, dir)
	b.URI, b.SHA256, b.DateSource = filepath.Join(dir, "b.jpg"), "b", domain.DateSourceEXIF
	putPhoto(t, db, b)
	apple := b
	apple.SourceID = photoSource(t, db, domain.SourceApplePhotos, "apple-photos://library")
	apple.URI, apple.SHA256 = "apple-photos://x", "x"
	putPhoto(t, db, apple)

	// Reopen a database with the pre-metadata schema and populated rows.
	_, err := db.sql.Exec(`DROP INDEX idx_replica_metadata_pending;
		ALTER TABLE assets DROP COLUMN photo_metadata;
		ALTER TABLE replicas DROP COLUMN metadata_indexed;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = testPhotoDB(t, path)
	if n, err := db.PendingAppleMetadataCount(); err != nil || n != 1 {
		t.Fatalf("apple pending %d %v", n, err)
	}
	if n, err := db.PendingPhotoMetadataCount(); err != nil || n != 2 {
		t.Fatalf("pending %d %v", n, err)
	}
	for _, source := range []string{"photokit", "takeout", "filename"} {
		rows, err := db.SearchAssets(AssetQuery{Facets: map[string]string{"date_source": source}})
		if err != nil || len(rows) != 1 {
			t.Fatalf("date_source %s: %#v %v", source, rows, err)
		}
	}
	apple.DateSource = domain.DateSourcePhotoKit
	apple.Metadata = &domain.PhotoMetadata{TimeBasis: "system", LocalTime: "2023-06-02T08:00:00"}
	putPhoto(t, db, apple)
	if n, err := db.PendingAppleMetadataCount(); err != nil || n != 0 {
		t.Fatalf("apple after reindex %d %v", n, err)
	}
	next := ""
	for i := 0; i < 2; i++ {
		candidates, err := db.PendingPhotoMetadata(next, 1)
		if err != nil || len(candidates) != 1 || candidates[0].ReplicaID <= next {
			t.Fatalf("pending after %s: %+v %v", next, candidates, err)
		}
		c := candidates[0]
		next = c.ReplicaID
		if c.AssetID != id {
			if err := db.SavePhotoMetadata(c, domain.PhotoMetadata{}, time.Time{}, domain.DateSourceUnknown); err != nil {
				t.Fatal(err)
			}
			continue
		}
		taken := time.Date(2025, 1, 1, 0, 30, 0, 0, time.FixedZone("CST", 8*3600))
		meta := domain.PhotoMetadata{Camera: "Test Camera", Place: "示例城市", LocalTime: "2025-01-01T00:30:00", Offset: "+08:00"}
		if err := db.WithBatchTx(func() error { return db.SavePhotoMetadata(c, meta, taken, domain.DateSourceEXIF) }); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	db = testPhotoDB(t, path)
	if n, err := db.PendingPhotoMetadataCount(); err != nil || n != 0 {
		t.Fatalf("indexed %d %v", n, err)
	}
	// An older copy with a weaker filename date cannot overwrite an EXIF date.
	a.URI = filepath.Join(dir, "weak.jpg")
	a.Metadata = &domain.PhotoMetadata{Camera: "weaker", Lens: "sidecar lens", LocalTime: "2023-06-02T00:00:00", TimeBasis: "system"}
	putPhoto(t, db, a)
	rows, err := db.SearchAssets(AssetQuery{IncludeMetadata: true, Facets: map[string]string{"year": "2025", "month": "2025-01", "day": "2025-01-01"}})
	if err != nil || len(rows) != 1 {
		t.Fatalf("original local day: %+v %v", rows, err)
	}
	got := rows[0]
	if got.ID != id || got.DateSource != domain.DateSourceEXIF || !got.DateReliable || got.CaptureTime == nil || got.CaptureTime.Format(time.RFC3339) != "2024-12-31T16:30:00Z" ||
		got.Metadata == nil || got.Metadata.Camera != "Test Camera" || got.Metadata.Lens != "sidecar lens" || got.Metadata.Offset != "+08:00" || got.Metadata.TimeBasis != "" {
		t.Fatalf("wrong merge %+v %+v", got, got.Metadata)
	}
	snap, err := db.ExportSnapshot("test")
	if err != nil {
		t.Fatal(err)
	}
	blob, err := json.Marshal(snap)
	if err != nil || strings.Contains(string(blob), "示例城市") || strings.Contains(string(blob), `"metadata":`) {
		t.Fatal("private metadata leaked to sync snapshot")
	}
}

func TestPendingMetadataStaleReplicaAndSourceScope(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	dir := t.TempDir()
	candidate := IngestItem{SourceID: photoSource(t, db, domain.SourceYiKeImport, dir), URI: filepath.Join(dir, "image.jpg"), SHA256: "old", SizeBytes: 10, MediaType: domain.MediaPhoto}
	putPhoto(t, db, candidate)
	for _, uri := range []string{"device://desktop/local.jpg", "../relative.jpg", "//remote/share.jpg", "google-photos://id"} {
		putPhoto(t, db, IngestItem{SourceID: candidate.SourceID, URI: uri, SHA256: uri})
	}
	putPhoto(t, db, IngestItem{SourceID: photoSource(t, db, domain.SourceS3OSS, "s3://test"), URI: filepath.Join(dir, "s3.jpg"), SHA256: "remote"})
	putPhoto(t, db, IngestItem{SourceID: candidate.SourceID, URI: filepath.Join(dir, "empty.jpg"), SHA256: "empty", Metadata: &domain.PhotoMetadata{}})
	rows, err := db.PendingPhotoMetadata("", 0)
	if err != nil || len(rows) != 1 || rows[0].SHA256 != "old" || rows[0].Kind != domain.SourceYiKeImport {
		t.Fatalf("bad queue %+v %v", rows, err)
	}
	c := rows[0]
	candidate.SHA256 = "replacement"
	putPhoto(t, db, candidate)
	if err := db.SavePhotoMetadata(c, domain.PhotoMetadata{Place: "stale"}, time.Now(), domain.DateSourceEXIF); err == nil {
		t.Fatal("accepted stale mapping")
	}
	rows, err = db.PendingPhotoMetadata("", 1)
	if err != nil || len(rows) != 1 || rows[0].SHA256 != "replacement" {
		t.Fatalf("new file not pending: %+v %v", rows, err)
	}
	if err := db.SavePhotoMetadata(rows[0], domain.PhotoMetadata{}, time.Time{}, domain.DateSourceUnknown); err != nil {
		t.Fatal(err)
	}
	if n, err := db.PendingPhotoMetadataCount(); err != nil || n != 0 {
		t.Fatalf("empty successful read still pending %d %v", n, err)
	}
	candidate.SHA256 = "new"
	putPhoto(t, db, candidate)
	if n, err := db.PendingPhotoMetadataCount(); err != nil || n != 1 {
		t.Fatalf("replaced file should need reindex %d %v", n, err)
	}
}

func TestPhotoGroupsAndSearch(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	dir := t.TempDir()
	src := photoSource(t, db, domain.SourceLocal, dir)
	base := IngestItem{SourceID: src, URI: filepath.Join(dir, "base.jpg"), OriginalName: "base.jpg", SHA256: "base", MediaType: domain.MediaPhoto, Width: 800, Height: 400, DateSource: domain.DateSourceEXIF, DateReliable: true, CaptureTime: time.Date(2024, 10, 2, 12, 0, 0, 0, time.UTC),
		Metadata: &domain.PhotoMetadata{Place: "杭州", Camera: "Pocket Cam", Lens: "Wide Prime"}}
	earlier := putPhoto(t, db, base)
	duplicate := base
	duplicate.URI = filepath.Join(dir, "duplicate.jpg")
	if id := putPhoto(t, db, duplicate); id != earlier {
		t.Fatal("duplicate asset")
	}
	newer := base
	newer.URI, newer.SHA256, newer.OriginalName = filepath.Join(dir, "new.jpg"), "new", "new.jpg"
	newer.CaptureTime = base.CaptureTime.AddDate(1, 0, 0)
	newer.Width, newer.Height = 300, 600
	latest := putPhoto(t, db, newer)
	unknown := IngestItem{SourceID: src, URI: filepath.Join(dir, "unknown.mov"), SHA256: "unknown", MediaType: domain.MediaVideo, DateSource: domain.DateSourceUnknown, Category: domain.CategoryScreenshot}
	putPhoto(t, db, unknown)
	square := unknown
	square.URI, square.SHA256, square.Width, square.Height = filepath.Join(dir, "square.jpg"), "square", 100, 100
	putPhoto(t, db, square)
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: earlier, TargetLocation: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetAssetTags(latest, []string{"出游"}, nil, "user", 1); err != nil {
		t.Fatal(err)
	}
	for dimension, keys := range map[string][]string{
		"year": {"2025", "2024", "unknown"}, "month": {"2025-10", "2024-10", "unknown"}, "day": {"2025-10-02", "2024-10-02", "unknown"},
		"place": {"杭州", "unknown"}, "lens": {"Wide Prime", "unknown"}, "camera": {"Pocket Cam", "unknown"},
		"date_source": {"exif", "unknown"}, "media_type": {"photo", "video"}, "orientation": {"landscape", "portrait", "square", "unknown"},
	} {
		groups, err := db.PhotoGroups(AssetQuery{Limit: 1, Offset: 1}, dimension)
		if err != nil || len(groups) != len(keys) {
			t.Fatalf("%s: %+v %v", dimension, groups, err)
		}
		n := 0
		for i, g := range groups {
			n += g.Count
			if g.Key != keys[i] || g.CoverID == "" || g.CoverReplicaID == "" || g.CoverURI == "" || g.CoverMediaType == "" {
				t.Fatalf("bad group %s %+v", dimension, g)
			}
			assets, err := db.SearchAssets(AssetQuery{Facets: map[string]string{dimension: g.Key}})
			if err != nil || len(assets) != g.Count || assets[0].ID != g.CoverID || assets[0].Metadata != nil {
				t.Fatalf("group disagrees with search %s %+v %+v %v", dimension, g, assets, err)
			}
		}
		if n != 4 {
			t.Fatalf("incorrect active count %d", n)
		}
	}
	for _, q := range []string{"杭州", "pOCkET", "prime"} {
		opts := AssetQuery{Query: q, ExcludeClutter: true, ExcludeArchived: true, Tag: "出游", Facets: map[string]string{"place": "杭州", "orientation": "portrait", "camera": "Pocket Cam"}}
		g, err := db.PhotoGroups(opts, "year")
		if err != nil || len(g) != 1 || g[0].Count != 1 || g[0].Key != "2025" || g[0].CoverID != latest || g[0].CoverName != "new.jpg" {
			t.Fatalf("filters %s %+v %v", q, g, err)
		}
	}
	all, err := db.SearchAssets(AssetQuery{})
	if err != nil || len(all) != 4 {
		t.Fatal(err)
	}
	for i, a := range all {
		page, err := db.SearchAssets(AssetQuery{Limit: 1, Offset: i})
		if err != nil || len(page) != 1 || page[0].ID != a.ID {
			t.Fatalf("unstable pagination: %d %v", i, err)
		}
	}
	if _, err := db.SearchAssets(AssetQuery{Facets: map[string]string{"name' OR 1=1": "x"}}); err == nil {
		t.Fatal("invalid facet accepted")
	}
	if _, err := db.PhotoGroups(AssetQuery{}, "year; DELETE FROM assets"); err == nil {
		t.Fatal("invalid dimension accepted")
	}
}

func TestPhotoGroupsCoverSelectionEdgeCases(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	dir := t.TempDir()
	src := photoSource(t, db, domain.SourceLocal, dir)

	// Seed one asset to read default family_id / owner_member_id, then delete it so all test rows have deterministic IDs and insertion order.
	seedID := putPhoto(t, db, IngestItem{
		SourceID: src, URI: filepath.Join(dir, "seed.jpg"), SHA256: "seed",
		MediaType: domain.MediaPhoto, DateSource: domain.DateSourceUnknown,
	})
	var familyID, memberID string
	if err := db.sql.QueryRow(`SELECT family_id, owner_member_id FROM assets WHERE id = ?`, seedID).Scan(&familyID, &memberID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec(`DELETE FROM replicas WHERE asset_id = ?; DELETE FROM assets WHERE id = ?`, seedID, seedID); err != nil {
		t.Fatal(err)
	}

	insertRow := func(assetID string, captureTime any, createdAt, place string, width, height int) {
		t.Helper()
		repID := "rep_" + assetID
		meta := `{"place":"` + place + `"}`
		_, err := db.sql.Exec(`
			INSERT INTO assets(
				id, family_id, owner_member_id, media_type, capture_time,
				date_source, date_reliable, pair_group, pair_role, category,
				canonical_replica_id, primary_sha256, created_at, photo_metadata
			) VALUES(?, ?, ?, 'photo', ?, 'exif', 1, '', '', 'unclassified', ?, ?, ?, ?)
		`, assetID, familyID, memberID, captureTime, repID, "sha_"+assetID, createdAt, meta)
		if err != nil {
			t.Fatalf("insert asset %s: %v", assetID, err)
		}
		_, err = db.sql.Exec(`
			INSERT INTO replicas(
				id, asset_id, source_id, uri, original_name, size_bytes,
				sha256, perceptual_hash, width, height, quality_score, status, discovered_at, metadata_indexed
			) VALUES(?, ?, ?, ?, ?, 100, ?, '', ?, ?, 100, 'active', ?, 1)
		`, repID, assetID, src, filepath.Join(dir, assetID+".jpg"), assetID+".jpg", "sha_"+assetID, width, height, createdAt)
		if err != nil {
			t.Fatalf("insert replica %s: %v", assetID, err)
		}
	}

	// 1. Tied capture_time: insert lexicographically largest ID first so scan order != winner.
	insertRow("ast_tied_z", "2024-06-15T08:00:00Z", "2025-01-01T00:00:00Z", "tied", 800, 600)
	insertRow("ast_tied_m", "2024-06-15T08:00:00Z", "2025-01-02T00:00:00Z", "tied", 800, 600)
	insertRow("ast_tied_a", "2024-06-15T08:00:00Z", "2025-01-03T00:00:00Z", "tied", 800, 600)

	// 2. Prefix capture_time: shorter prefix with larger ID must lose to longer timestamp with smaller ID.
	insertRow("ast_pfx_z", "2023-05-01", "2025-01-01T00:00:00Z", "prefix", 600, 800)
	insertRow("ast_pfx_a", "2023-05-01T10:00:00Z", "2025-01-01T00:00:00Z", "prefix", 600, 800)

	// 3. NULL vs empty capture_time + tied created_at: NULL falls back to created_at and beats '' (which stays '').
	insertRow("ast_null_z", nil, "2025-02-01T00:00:00Z", "null_vs_empty", 500, 500)
	insertRow("ast_null_a", nil, "2025-02-01T00:00:00Z", "null_vs_empty", 500, 500)
	insertRow("ast_null_old", nil, "2025-01-01T00:00:00Z", "null_vs_empty", 500, 500)
	insertRow("ast_empty_late_created", "", "2026-12-31T00:00:00Z", "null_vs_empty", 500, 500)

	// 4. Empty-only capture_time bucket: ties on '' break by id DESC.
	insertRow("ast_empty_z", "", "2025-01-01T00:00:00Z", "empty_only", 0, 0)
	insertRow("ast_empty_a", "", "2026-01-01T00:00:00Z", "empty_only", 0, 0)

	wantPlaceCover := map[string]string{
		"tied":          "ast_tied_z",
		"prefix":        "ast_pfx_a",
		"null_vs_empty": "ast_null_z",
		"empty_only":    "ast_empty_z",
	}

	for _, dim := range []string{"place", "year", "orientation"} {
		groups, err := db.PhotoGroups(AssetQuery{}, dim)
		if err != nil {
			t.Fatalf("PhotoGroups(%s): %v", dim, err)
		}
		for _, g := range groups {
			assets, err := db.SearchAssets(AssetQuery{Facets: map[string]string{dim: g.Key}})
			if err != nil {
				t.Fatalf("SearchAssets(%s=%s): %v", dim, g.Key, err)
			}
			if len(assets) != g.Count {
				t.Fatalf("%s=%s count mismatch: group=%d search=%d", dim, g.Key, g.Count, len(assets))
			}
			if assets[0].ID != g.CoverID {
				t.Fatalf("%s=%s cover mismatch: group=%s search=%s", dim, g.Key, g.CoverID, assets[0].ID)
			}
			if dim == "place" {
				if want := wantPlaceCover[g.Key]; g.CoverID != want {
					t.Fatalf("place=%s cover=%s, want %s", g.Key, g.CoverID, want)
				}
			}
		}
	}

	// Verify replica-dependent filters (orientation facet + query text) still work when grouping by non-replica dimension.
	filtered, err := db.PhotoGroups(AssetQuery{
		Query:  "ast_tied",
		Facets: map[string]string{"orientation": "landscape"},
	}, "year")
	if err != nil || len(filtered) != 1 || filtered[0].Key != "2024" || filtered[0].Count != 3 || filtered[0].CoverID != "ast_tied_z" {
		t.Fatalf("filtered PhotoGroups mismatch: %+v %v", filtered, err)
	}
}
