package ledger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func (db *DB) ListMembers() ([]domain.Member, error) {
	rows, err := db.sql.Query(`SELECT id, family_id, name, role, created_at FROM members ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Member
	for rows.Next() {
		var m domain.Member
		var createdStr string
		if err := rows.Scan(&m.ID, &m.FamilyID, &m.Name, &m.Role, &createdStr); err != nil {
			return nil, err
		}
		m.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (db *DB) AddMember(name, role string) (domain.Member, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.Member{}, fmt.Errorf("member name is required")
	}
	role = strings.TrimSpace(role)
	if role == "" {
		role = "member"
	}
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.Member{}, err
	}
	now := time.Now().UTC()
	m := domain.Member{
		ID:        newID("mem"),
		FamilyID:  familyID,
		Name:      name,
		Role:      role,
		CreatedAt: now,
	}
	_, err = db.sql.Exec(
		`INSERT INTO members(id, family_id, name, role, created_at) VALUES(?, ?, ?, ?, ?)`,
		m.ID, m.FamilyID, m.Name, m.Role, now.Format(time.RFC3339),
	)
	return m, err
}

func (db *DB) upsertMemberByName(familyID, name, role string) (string, error) {
	var id string
	err := db.sql.QueryRow(`SELECT id FROM members WHERE family_id = ? AND name = ? LIMIT 1`, familyID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	m, err := db.AddMember(name, role)
	if err != nil {
		return "", err
	}
	return m.ID, nil
}

// ExportSnapshot serializes the family ledger into a portable BYOS sync snapshot (metadata only, no raw media bytes).
func (db *DB) ExportSnapshot(deviceName string) (domain.LedgerSnapshot, error) {
	if strings.TrimSpace(deviceName) == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			deviceName = h
		} else {
			deviceName = "homeroll-node"
		}
	}
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}

	var fam domain.Family
	var famCreated string
	if err := db.sql.QueryRow(`SELECT id, name, created_at FROM families WHERE id = ?`, familyID).Scan(&fam.ID, &fam.Name, &famCreated); err != nil {
		return domain.LedgerSnapshot{}, err
	}
	fam.CreatedAt, _ = time.Parse(time.RFC3339, famCreated)

	members, err := db.ListMembers()
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	sources, err := db.ListSources()
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	assets, err := db.ListAssets(1000000)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}

	rRows, err := db.sql.Query(`
		SELECT id, asset_id, source_id, uri, original_name, size_bytes, sha256,
		       perceptual_hash, width, height, quality_score, status, discovered_at
		FROM replicas WHERE status = 'active'
	`)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	defer rRows.Close()

	var replicas []domain.Replica
	for rRows.Next() {
		var rep domain.Replica
		var discStr string
		if err := rRows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginalName, &rep.SizeBytes, &rep.SHA256,
			&rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status, &discStr,
		); err != nil {
			return domain.LedgerSnapshot{}, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		replicas = append(replicas, rep)
	}

	return domain.LedgerSnapshot{
		SchemaVersion: 1,
		ExportedAt:    time.Now().UTC(),
		DeviceName:    deviceName,
		Family:        fam,
		Members:       members,
		Sources:       sources,
		Assets:        assets,
		Replicas:      replicas,
	}, nil
}

func (db *DB) ExportSnapshotToFile(deviceName, outPath string) (domain.LedgerSnapshot, error) {
	snap, err := db.ExportSnapshot(deviceName)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return domain.LedgerSnapshot{}, err
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return domain.LedgerSnapshot{}, err
	}
	return snap, nil
}

// ImportSnapshot idempotently merges another family member's / device's BYOS ledger snapshot.
func (db *DB) ImportSnapshot(snap domain.LedgerSnapshot) (domain.SnapshotMergeResult, error) {
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.SnapshotMergeResult{}, err
	}

	res := domain.SnapshotMergeResult{
		SourceDevice: snap.DeviceName,
	}

	memberIDMap := map[string]string{}
	for _, m := range snap.Members {
		localID, err := db.upsertMemberByName(familyID, m.Name, m.Role)
		if err != nil {
			return res, err
		}
		memberIDMap[m.ID] = localID
		res.MembersMerged++
	}

	sourceIDMap := map[string]string{}
	for _, s := range snap.Sources {
		// Namespace remote local paths with device name so Mac & Windows paths never collide.
		loc := s.Location
		if s.Kind == domain.SourceLocal && snap.DeviceName != "" && !strings.HasPrefix(loc, "device://") {
			loc = fmt.Sprintf("device://%s%s", snap.DeviceName, loc)
		}
		localSrc, err := db.UpsertSource(s.Name, s.Kind, loc, s.Priority)
		if err != nil {
			return res, err
		}
		if mappedMember, ok := memberIDMap[s.MemberID]; ok && mappedMember != "" {
			_, _ = db.sql.Exec(`UPDATE sources SET member_id = ? WHERE id = ?`, mappedMember, localSrc.ID)
		}
		sourceIDMap[s.ID] = localSrc.ID
		res.SourcesMerged++
	}

	assetMeta := map[string]domain.Asset{}
	for _, a := range snap.Assets {
		assetMeta[a.ID] = a
	}

	for _, rep := range snap.Replicas {
		localSourceID, ok := sourceIDMap[rep.SourceID]
		if !ok {
			continue
		}
		meta := assetMeta[rep.AssetID]
		uri := rep.URI
		if !strings.Contains(uri, "://") && snap.DeviceName != "" {
			uri = fmt.Sprintf("device://%s%s", snap.DeviceName, uri)
		}
		var capTime time.Time
		if meta.CaptureTime != nil {
			capTime = *meta.CaptureTime
		}
		mt := meta.MediaType
		if mt == "" {
			mt = domain.MediaPhoto
		}
		ds := meta.DateSource
		if ds == "" {
			ds = domain.DateSourceUnknown
		}
		cat := meta.Category
		if cat == "" {
			cat = domain.CategoryUnclassified
		}

		_, _, isDup, err := db.UpsertAssetReplica(IngestItem{
			SourceID:       localSourceID,
			URI:            uri,
			OriginalName:   rep.OriginalName,
			SizeBytes:      rep.SizeBytes,
			SHA256:         rep.SHA256,
			PerceptualHash: rep.PerceptualHash,
			Width:          rep.Width,
			Height:         rep.Height,
			MediaType:      mt,
			CaptureTime:    capTime,
			DateSource:     ds,
			DateReliable:   meta.DateReliable,
			PairGroup:      meta.PairGroup,
			PairRole:       meta.PairRole,
			Category:       cat,
			QualityScore:   rep.QualityScore,
		})
		if err != nil {
			return res, err
		}
		res.ReplicasMerged++
		if isDup {
			res.CrossDeviceDupes++
		} else {
			res.NewFamilyAssets++
		}
	}

	return res, nil
}

func (db *DB) ImportSnapshotFromFile(inPath string) (domain.SnapshotMergeResult, error) {
	raw, err := os.ReadFile(inPath)
	if err != nil {
		return domain.SnapshotMergeResult{}, err
	}
	var snap domain.LedgerSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return domain.SnapshotMergeResult{}, fmt.Errorf("parse snapshot json: %w", err)
	}
	return db.ImportSnapshot(snap)
}
