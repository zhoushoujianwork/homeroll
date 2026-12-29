package connector

import (
	"context"
	"crypto/md5" // Single-part S3 ETag compatibility.
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

// PullArchiveRelativePath deliberately never maps an object key's directory
// components onto disk. The identity prefix keeps equal camera names apart.
func PullArchiveRelativePath(rep domain.Replica) string {
	name := path.Base(rep.URI)
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	if len(name) > 160 {
		name = sha256Hex(name)[:16] + path.Ext(name)
	}
	return fmt.Sprintf("Cloud/%s_%d_%s", strings.ToLower(rep.MD5), rep.SizeBytes, name)
}

var errPullChanged = errors.New("cloud photo or index changed; scan and preview again")
var errPullMismatch = errors.New("cloud photo verification failed; no file replaced")

func checkPullSource(ctx context.Context, db *ledger.DB, cfg CloudSyncConfig, location string, rep domain.Replica) (string, error) {
	key, ok := strings.CutPrefix(rep.URI, "s3://"+cfg.Bucket+"/")
	prefix := strings.TrimSuffix(cfg.Prefix, "/")
	if !ok || !fs.ValidPath(key) || strings.ContainsAny(key, "\\\x00") || (prefix != "" && !strings.HasPrefix(key, prefix+"/")) {
		return "", errPullChanged
	}
	if _, ok := media.ClassifyMedia(path.Base(key)); !ok {
		return "", errPullChanged
	}
	for part := range strings.SplitSeq(strings.ToLower(key), "/") {
		if strings.HasPrefix(part, ".homeroll") || part == "homeroll-thumbs" || part == "homeroll-sync" {
			return "", errPullChanged
		}
	}
	current, err := db.GetReplicaByIDContext(ctx, rep.ID)
	if err != nil || current.Status != "active" || current.AssetID != rep.AssetID ||
		current.SourceID != rep.SourceID || current.URI != rep.URI || current.MD5 != rep.MD5 || current.SizeBytes != rep.SizeBytes ||
		current.SHA256 != rep.SHA256 || !strings.EqualFold(current.StorageClass, "Standard") || !strings.EqualFold(rep.StorageClass, "Standard") {
		return "", errPullChanged
	}
	src, err := db.GetSourceByID(rep.SourceID)
	var index struct {
		Target  string    `json:"s3_target"`
		Started time.Time `json:"s3_scan_start"`
	}
	if err != nil || src.Kind != domain.SourceS3OSS ||
		strings.TrimSuffix(src.Location, "/") != strings.TrimSuffix("s3://"+cfg.Bucket+"/"+prefix, "/") || src.LastScanAt == nil ||
		json.Unmarshal([]byte(src.ConfigJSON), &index) != nil || index.Target != location || index.Started.IsZero() ||
		current.DiscoveredAt.Before(index.Started) || current.DiscoveredAt.After(*src.LastScanAt) {
		return "", errPullChanged
	}
	return key, nil
}

func pullRequest(ctx context.Context, cfg CloudSyncConfig, objectURL, method string, rep domain.Replica, etag string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, objectURL, nil)
	if err != nil {
		return nil, errPullChanged
	}
	req.Header.Set("Accept-Encoding", "identity")
	// The index normalizes ETags to lowercase. Preserve the exact casing
	// supplied by HEAD for providers comparing If-Match byte-for-byte.
	if method == http.MethodGet {
		req.Header.Set("If-Match", `"`+etag+`"`)
	}
	signCloudGetRequest(req, cfg, time.Now().UTC())
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("S3 photo retrieval failed")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("S3 photo retrieval failed (HTTP %d)", resp.StatusCode)
	}
	for _, header := range []string{"x-amz-storage-class", "x-oss-storage-class"} {
		if tier := strings.TrimSpace(resp.Header.Get(header)); tier != "" && !strings.EqualFold(tier, "Standard") {
			resp.Body.Close()
			return nil, errors.New("cloud storage tier changed; refusing retrieval")
		}
	}
	digest, valid := IsSinglePartMD5ETag(resp.Header.Get("ETag"))
	if !valid || !strings.EqualFold(digest, rep.MD5) || resp.ContentLength != rep.SizeBytes {
		resp.Body.Close()
		return nil, errPullChanged
	}
	return resp, nil
}

// PullArchiveObject is the execution step of a confirmed dual-target plan.
// No PUT, restore request, redirect or overwrite is permitted. A retry after
// publication but before the ledger commit re-verifies the existing file.
func PullArchiveObject(ctx context.Context, db *ledger.DB, cfg CloudSyncConfig, localRoot, planID string, rep domain.Replica) (int64, error) {
	location, err := ArchiveS3Location(cfg)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(planID) == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || !filepath.IsAbs(localRoot) || filepath.Clean(localRoot) != localRoot || media.IsPhotoLibraryPath(localRoot) {
		return 0, errors.New("invalid cloud pull plan or destination")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if etag, ok := IsSinglePartMD5ETag(rep.MD5); !ok || !strings.EqualFold(etag, rep.MD5) || rep.SizeBytes <= 0 || rep.SizeBytes == math.MaxInt64 {
		return 0, errPullChanged
	}
	if sha, err := hex.DecodeString(rep.SHA256); err != nil || len(sha) != sha256.Size {
		return 0, errPullChanged
	}
	key, err := checkPullSource(ctx, db, cfg, location, rep)
	if err != nil {
		return 0, err
	}
	objectURL, err := buildS3ObjectURL(cfg, key)
	if err != nil {
		return 0, errPullChanged
	}
	root, err := openPullRoot(localRoot)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	rel := PullArchiveRelativePath(rep)
	name := path.Base(rel)
	existing, err := root.Lstat(name)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	if existing != nil && (!existing.Mode().IsRegular() || existing.Size() != rep.SizeBytes) {
		return 0, errPullMismatch
	}
	if existing == nil {
		online, free, total := VolumeSpaceForPath(localRoot)
		if !online || total <= 0 || free < rep.SizeBytes {
			return 0, errors.New("local archive is offline or has insufficient space")
		}
	}
	cfg.HTTPClient = s3Client(cfg.HTTPClient, 30*time.Minute)
	head, err := pullRequest(ctx, cfg, objectURL, http.MethodHead, rep, rep.MD5)
	if err != nil {
		return 0, err
	}
	head.Body.Close()
	etag := strings.Trim(head.Header.Get("ETag"), `"`)
	wantSHA := strings.ToLower(rep.SHA256)
	// The scan does not download bytes. Its synthetic digest identifies a
	// listing, not media. Only the body hash may enter the archive records.
	for _, v := range []string{etag, strings.ToUpper(etag), strings.ToLower(etag)} {
		if wantSHA == sha256Hex(fmt.Sprintf("s3-etag:%s:%d", v, rep.SizeBytes)) {
			wantSHA = ""
			break
		}
	}
	var digest archiveDigest
	verified := existing
	var written int64
	if existing != nil {
		f, err := root.Open(name)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || !os.SameFile(existing, st) {
			return 0, errPullMismatch
		}
		digest, err = archiveFileDigest(ctx, f)
		if err != nil {
			return 0, err
		}
	} else {
		tmp := ".homeroll-pull-" + rand.Text()
		f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return 0, err
		}
		defer root.Remove(tmp)
		digest, err = streamPull(ctx, cfg, objectURL, rep, etag, f)
		var statErr error
		verified, statErr = f.Stat()
		closeErr := f.Close()
		if statErr != nil {
			return 0, statErr
		}
		if err != nil {
			return 0, err
		}
		if closeErr != nil {
			return 0, closeErr
		}
		name = tmp
		written = rep.SizeBytes
	}
	if digest.size != rep.SizeBytes || !strings.EqualFold(digest.etag, rep.MD5) || (wantSHA != "" && wantSHA != digest.sha256) || !matchesPullChecksum(head.Header, digest) {
		return 0, errPullMismatch
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if _, err := checkPullSource(ctx, db, cfg, location, rep); err != nil {
		return 0, err
	}
	dest := filepath.Join(localRoot, filepath.FromSlash(rel))
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, verified) || info.Size() != digest.size || !info.ModTime().Equal(verified.ModTime()) {
		return 0, errPullMismatch
	}
	if existing == nil {
		if err := publishPull(root, name, path.Base(rel)); err != nil {
			return 0, err
		}
	}
	info, err = root.Lstat(path.Base(rel))
	disk, statErr := os.Lstat(dest)
	if err != nil || statErr != nil || !info.Mode().IsRegular() || !os.SameFile(info, verified) || !os.SameFile(info, disk) || info.Size() != digest.size {
		return 0, errPullMismatch
	}
	rec := domain.ArchivedRecord{AssetID: rep.AssetID, ReplicaID: rep.ID, PrimarySHA256: digest.sha256, SourceBytes: digest.size, WrittenBytes: digest.size, PlanID: planID}
	err = db.WithBatchTx(func() error {
		rec.TargetKind, rec.TargetLocation, rec.DestAbsPath, rec.DestRelPath, rec.StorageClass = domain.SourceS3OSS, location, rep.URI, key, rep.StorageClass
		if err := db.UpsertArchivedRecord(rec); err != nil {
			return err
		}
		rec.TargetKind, rec.TargetLocation, rec.DestAbsPath, rec.DestRelPath, rec.StorageClass = domain.SourceLocal, localRoot, dest, rel, ""
		return db.UpsertArchivedRecord(rec)
	})
	return written, err
}

func matchesPullChecksum(h http.Header, d archiveDigest) bool {
	v := h.Get("x-amz-checksum-sha256")
	return v == "" || v == d.checksum
}

func streamPull(ctx context.Context, cfg CloudSyncConfig, objectURL string, rep domain.Replica, etag string, f *os.File) (archiveDigest, error) {
	resp, err := pullRequest(ctx, cfg, objectURL, http.MethodGet, rep, etag)
	if err != nil {
		return archiveDigest{}, err
	}
	defer resp.Body.Close()
	md, sha := md5.New(), sha256.New()
	n, err := io.Copy(io.MultiWriter(f, md, sha), io.LimitReader(resp.Body, rep.SizeBytes+1))
	if err != nil {
		return archiveDigest{}, err
	}
	digest := archiveDigest{size: n, etag: hex.EncodeToString(md.Sum(nil)), sha256: hex.EncodeToString(sha.Sum(nil)), checksum: base64.StdEncoding.EncodeToString(sha.Sum(nil))}
	if !matchesPullChecksum(resp.Header, digest) {
		return archiveDigest{}, errPullMismatch
	}
	return digest, f.Sync()
}

func openPullRoot(dir string) (*os.Root, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || media.IsPhotoLibraryPath(resolved) {
		return nil, errors.New("local archive is missing or protected")
	}
	// macOS aliases /var and /tmp under /private. No user-controlled
	// symlink in the archive path or child directory is allowed.
	if resolved != dir && !(resolved == "/private"+dir && (strings.HasPrefix(dir, "/var/") || strings.HasPrefix(dir, "/tmp/"))) {
		return nil, errors.New("local archive cannot be a symlink")
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("Cloud", 0755); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := root.Lstat("Cloud")
	if err != nil || !info.IsDir() {
		return nil, errors.New("unsafe local archive subdirectory")
	}
	return root.OpenRoot("Cloud")
}
