package ledger

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// Store the recovery ticket before rename. It survives a Core restart even if
// the process exited before the archive row could be moved out of circulation.
type ArchiveTrashTicket struct {
	LogID     string
	Record    domain.ArchivedRecord
	TrashPath string
	Moved     bool
}

func ticketKey(logID string) string { return "archive.trash.v1." + logID }

func (db *DB) ArchiveTrash(logID string) (ArchiveTrashTicket, bool, error) {
	var t ArchiveTrashTicket
	raw, ok, err := db.GetSetting(ticketKey(logID))
	if err != nil || !ok {
		return t, false, err
	}
	if json.Unmarshal([]byte(raw), &t) != nil || t.LogID != logID || t.TrashPath == "" {
		return t, false, errors.New("本地归档恢复记录损坏")
	}
	if !t.Moved {
		// An interrupted reservation with the intact source and no trash file
		// made no change. It can be retried without mutating a read-only preview.
		if _, e := os.Lstat(t.TrashPath); os.IsNotExist(e) {
			if _, e = os.Lstat(t.Record.DestAbsPath); e == nil {
				return t, false, nil
			}
		}
	}
	return t, true, nil
}

func (db *DB) HasMarkedTrash(logID string) (bool, error) {
	_, ok, err := db.ArchiveTrash(logID)
	return ok, err
}

// Do not move an archive that's also an indexed input or another asset's
// archive. Their independent lifecycles must not be affected by this log.
func (db *DB) MarkedTrashRecord(assetID, root string) (domain.ArchivedRecord, error) {
	return scanArchivedRecord(db.sql.QueryRow(`SELECT id,asset_id,replica_id,primary_sha256,target_kind,target_location,
 dest_rel_path,dest_abs_path,storage_class,compressed,source_bytes,written_bytes,saved_bytes,plan_id,archived_at
 FROM archived_records ar WHERE asset_id=? AND target_location=? AND target_kind='local'
 AND compressed=0 AND source_bytes=written_bytes AND written_bytes>0
 AND NOT EXISTS(SELECT 1 FROM replicas r WHERE r.status='active' AND r.uri=ar.dest_abs_path)
 AND NOT EXISTS(SELECT 1 FROM archived_records b WHERE b.id<>ar.id AND b.dest_abs_path=ar.dest_abs_path)`, assetID, root))
}

func (db *DB) ReserveArchiveTrash(t ArchiveTrashTicket) error {
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return db.SetSetting(ticketKey(t.LogID), string(data))
}

// The ticket retains the complete original row. Removing it from the active
// index atomically keeps every historical and current coverage query accurate.
func (db *DB) FinishArchiveTrash(t ArchiveTrashTicket, restore bool) error {
	tx, err := db.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	a := t.Record
	var result sql.Result
	if restore {
		if t.Moved {
			_, err = tx.Exec(`INSERT INTO archived_records(id, asset_id, replica_id, primary_sha256,target_kind,target_location,dest_rel_path,dest_abs_path,storage_class,compressed,source_bytes,written_bytes,saved_bytes,plan_id,archived_at)
 VALUES(?,?,?,?,?,?,?,?,?,0,?,?,?,?,?)`, a.ID, a.AssetID, a.ReplicaID, a.PrimarySHA256, a.TargetKind, a.TargetLocation, a.DestRelPath, a.DestAbsPath, a.StorageClass, a.SourceBytes, a.WrittenBytes, a.SavedBytes, a.PlanID, a.ArchivedAt.UTC().Format(time.RFC3339))
			if err != nil {
				return err
			}
		}
		result, err = tx.Exec("DELETE FROM app_settings WHERE key=?", ticketKey(t.LogID))
	} else {
		result, err = tx.Exec(`DELETE FROM archived_records WHERE id=? AND asset_id=? AND target_location=? AND dest_abs_path=? AND primary_sha256=?
 AND compressed=0 AND written_bytes=? AND target_kind='local'`, a.ID, a.AssetID, a.TargetLocation, a.DestAbsPath, a.PrimarySHA256, a.WrittenBytes)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return sql.ErrNoRows
		}
		t.Moved = true
		data, e := json.Marshal(t)
		if e != nil {
			return e
		}
		result, err = tx.Exec("UPDATE app_settings SET value=?, updated_at=? WHERE key=?", string(data), time.Now().UTC().Format(time.RFC3339), ticketKey(t.LogID))
	}
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func (db *DB) ArchiveTrashMetadata(entry *CleanupLog) error {
	t, active, err := db.ArchiveTrash(entry.ID)
	if err != nil || !active {
		return err
	}
	entry.ArchiveTrashed = true
	if entry.LocalState == "pending" {
		return nil
	}
	if _, err := os.Lstat(t.Record.DestAbsPath); err == nil {
		entry.LocalState = "pending"
	} else if !os.IsNotExist(err) {
		entry.LocalState = "unknown"
	} else if st, err := os.Lstat(t.TrashPath); err != nil || !st.Mode().IsRegular() || st.Size() != t.Record.WrittenBytes {
		entry.LocalState = "unknown"
	} else if entry.LocalState == "unknown" {
		var other bool
		if err := db.sql.QueryRow("SELECT EXISTS(SELECT 1 FROM archived_records WHERE asset_id=? AND target_kind='local' AND id<>?)", entry.AssetID, t.Record.ID).Scan(&other); err != nil {
			return err
		}
		if !other {
			entry.LocalState = "absent"
		}
	}
	return nil
}
