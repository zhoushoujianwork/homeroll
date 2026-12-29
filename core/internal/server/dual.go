package server

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type pullPreview struct {
	Count      int   `json:"count"`
	Bytes      int64 `json:"bytes"`
	Cold       int   `json:"cold_count"`
	Unverified int   `json:"unverified_count"`
	Deleted    int   `json:"deleted_count"`
	Matched    int   `json:"matched_count"`
	copies     []domain.Replica
}

func transferItem(i domain.SyncPlanItem) bool {
	return i.Action == domain.ActionArchiveCopy || i.Action == domain.ActionArchiveCompress || i.Action == domain.ActionQuarantine
}

func skipWrite(p *domain.SyncPlan, i *domain.SyncPlanItem, reason string) {
	switch i.Action {
	case domain.ActionArchiveCopy:
		p.CopyCount--
		p.TotalCopyBytes -= i.SizeBytes
		p.EstimatedWriteBytes -= i.SizeBytes
	case domain.ActionArchiveCompress:
		p.CompressCount--
		p.EstimatedWriteBytes -= i.EstimatedBytes
		p.EstimatedSavedBytes -= max(0, i.SizeBytes-i.EstimatedBytes)
	case domain.ActionQuarantine:
		p.QuarantineCount--
		p.EstimatedWriteBytes -= i.SizeBytes
	default:
		return
	}
	p.SkipCount++
	i.Action = domain.ActionSkipDuplicate
	i.Reason = reason
	i.TargetRelPath = ""
}
func etagKey(r domain.Replica) string {
	if h, ok := connector.IsSinglePartMD5ETag(r.MD5); ok && r.SizeBytes > 0 {
		return h + ":" + strconv.FormatInt(r.SizeBytes, 10)
	}
	return ""
}

// Build both directions from local metadata only. No download, restore, or
// cloud mutation may be performed by a preview.
func (s *Server) reconcileArchive(ctx context.Context, cfg domain.ArchiveConfig, plans []domain.SyncPlan) (*pullPreview, error) {
	blocks, err := s.db.ArchiveDeletionBlocks()
	if err != nil {
		return nil, err
	}
	dual := cfg.TargetKind == domain.ArchiveBoth && cfg.Cloud != nil
	if !dual && len(blocks.Local) == 0 && len(blocks.Cloud) == 0 {
		return nil, nil
	}
	local, err := s.db.ArchiveFingerprints()
	if err != nil {
		return nil, err
	}
	summary := &pullPreview{}
	known := map[string]bool{}
	covered := map[string]bool{}
	deleted := map[string]bool{}
	// Aliases from a prior OSS scan may have placeholder SHA values.
	// Compare an indexed single-part ETag plus size for suppression only.
	for _, r := range local {
		if key := etagKey(r); key != "" && (blocks.Local[r.AssetID] || blocks.Local[r.SHA256]) {
			blocks.Local[key] = true
		}
	}
	for n := range plans {
		p := &plans[n]
		for j := range p.Items {
			i := &p.Items[j]
			r := local[i.ReplicaID]
			blocked := blocks.Local
			if p.TargetKind == domain.SourceS3OSS {
				blocked = blocks.Cloud
			}
			if transferItem(*i) && (blocked[i.AssetID] || blocked[r.SHA256]) {
				deleted[i.AssetID] = true
				skipWrite(p, i, "deletion_mark")
				continue
			}
			if p.TargetKind == domain.SourceLocal && i.Action != domain.ActionSkipNonLocal && i.Action != domain.ActionSkipDuplicate {
				known[i.AssetID] = true
				if r.SHA256 != "" {
					known[r.SHA256] = true
				}
				if key := etagKey(r); key != "" {
					known[key] = true
				}
			}
		}
	}
	if !dual {
		return nil, nil
	}
	copies, err := s.db.DualCloudIndex(ctx, cfg)
	if err != nil {
		return nil, err
	}
	root := strings.TrimSuffix("s3://"+cfg.Cloud.Bucket+"/"+strings.Trim(cfg.Cloud.Prefix, "/"), "/") + "/"
	for _, c := range copies {
		key, ok := strings.CutPrefix(c.URI, root)
		if !ok || !fs.ValidPath(key) || strings.ContainsAny(key, "\\\x00") {
			continue
		}
		if _, ok := media.ClassifyMedia(path.Base(key)); !ok {
			continue
		}
		lower := "/" + strings.ToLower(key)
		if strings.Contains(lower, "/.homeroll") || strings.Contains(lower, "/homeroll-thumbs/") || strings.Contains(lower, "/homeroll-sync/") {
			continue
		}
		fp := etagKey(c.Replica)
		if c.Pinned && fp != "" {
			covered[fp] = true
		}
		if blocks.Local[c.AssetID] || blocks.Local[c.SHA256] || blocks.Local[fp] {
			deleted[c.AssetID] = true
			continue
		}
		if known[c.AssetID] || known[c.SHA256] || known[fp] {
			summary.Matched++
			continue
		}
		if connector.IsColdStorageClass(c.StorageClass) {
			summary.Cold++
			continue
		}
		if !c.Pinned || !strings.EqualFold(c.StorageClass, "Standard") || fp == "" || len(c.SHA256) != 64 {
			summary.Unverified++
			continue
		}
		known[fp] = true
		known[c.AssetID] = true
		summary.copies = append(summary.copies, c.Replica)
		summary.Count++
		summary.Bytes += c.SizeBytes
	}
	summary.Deleted = len(deleted)
	for n := range plans {
		p := &plans[n]
		if p.TargetKind != domain.SourceS3OSS {
			continue
		}
		for j := range p.Items {
			i := &p.Items[j]
			if transferItem(*i) && covered[etagKey(local[i.ReplicaID])] {
				skipWrite(p, i, "indexed_cloud_etag_and_size")
			}
		}
	}
	return summary, nil
}

func (s *Server) applyPull(ctx context.Context, preview *archivePreview, dest connector.CloudSyncConfig, offset int, result *domain.ApplyResult, progress func(int, string, domain.ApplyResult)) error {
	root := preview.settings.TargetLocation
	for j, rep := range preview.Pull.copies {
		if err := ctx.Err(); err != nil {
			return err
		}
		online, free, total := connector.VolumeSpaceForPath(root)
		if !online || total <= 0 || free-min(total/10, defaultReserve) < rep.SizeBytes {
			return errors.New("insufficient local space for cloud download")
		}
		n, err := connector.PullArchiveObject(ctx, s.db, dest, root, preview.ID, rep)
		if err != nil {
			return err
		}
		if n > 0 {
			result.CopiedCount++
			result.BytesWritten += n
		} else {
			result.SkippedExisting++
		}
		progress(offset+j+1, path.Base(rep.URI), *result)
	}
	return nil
}
