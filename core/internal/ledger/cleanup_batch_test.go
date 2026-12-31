package ledger

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCleanupBatchMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.sql.Exec(`DROP INDEX idx_cleanup_batch;
 ALTER TABLE cleanup_logs DROP COLUMN batch_id;
 INSERT INTO cleanup_logs(id,replica_id,asset_id,original_name,original_uri,trashed_uri,size_bytes,created_at)
 VALUES('old','rep','asset','a','/a','/trash/a',100,'2026-01-01T00:00:00Z');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if b, err := db.CleanupBatches(context.Background()); err != nil || len(b) != 0 {
		t.Fatal(b, err)
	}
	if entries, err := db.ListCleanupLogs(60); err != nil || len(entries) != 1 || entries[0].BatchID != "" || entries[0].ID != "old" {
		t.Fatal(entries, err)
	}
	if ids, err := db.PendingCleanupIDs(context.Background(), ""); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
}
