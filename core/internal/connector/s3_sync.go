package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

// CloudSyncConfig configures a BYOS S3-compatible bucket (Aliyun OSS, Tencent COS,
// Cloudflare R2, AWS S3, MinIO) as a serverless multi-device family ledger sync backend.
type CloudSyncConfig struct {
	FamilyDevices           map[string]string      `json:"-"`
	Endpoint                string                 `json:"endpoint"`
	Region                  string                 `json:"region"`
	Bucket                  string                 `json:"bucket"`
	Prefix                  string                 `json:"prefix"`
	AccessKeyID             string                 `json:"access_key_id"`
	SecretAccessKey         string                 `json:"secret_access_key"`
	DeviceName              string                 `json:"device_name"`
	PathStyle               bool                   `json:"path_style"`
	DefaultStorageClass     string                 `json:"default_storage_class,omitempty"`
	RequireLocalPreview     *bool                  `json:"require_local_preview,omitempty"`
	UploadStandardThumbnail bool                   `json:"upload_standard_thumbnail,omitempty"`
	LifecycleRules          []domain.CloudTierRule `json:"lifecycle_rules,omitempty"`
	HTTPClient              *http.Client           `json:"-"`
}

type CloudSyncResult struct {
	Action           string                       `json:"action"`
	Bucket           string                       `json:"bucket"`
	PushedKey        string                       `json:"pushed_key,omitempty"`
	PushedBytes      int                          `json:"pushed_bytes,omitempty"`
	PulledDevices    int                          `json:"pulled_devices"`
	MergedAssets     int                          `json:"merged_new_assets"`
	CrossDeviceDupes int                          `json:"cross_device_duplicates"`
	Merges           []domain.SnapshotMergeResult `json:"merges,omitempty"`
}

func normalizeSyncPrefix(prefix string) string {
	p := strings.Trim(prefix, "/")
	if p == "" {
		return "homeroll-sync/devices/"
	}
	return p + "/homeroll-sync/devices/"
}

func sanitizeDeviceName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			name = h
		} else {
			name = "homeroll-node"
		}
	}
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "homeroll-node"
	}
	return out
}

func buildS3ObjectURL(cfg CloudSyncConfig, key string) (string, error) {
	u, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil {
		return "", fmt.Errorf("invalid endpoint: %w", err)
	}
	cleanKey := strings.TrimPrefix(key, "/")
	if cfg.PathStyle {
		u.Path = "/" + cfg.Bucket + "/" + cleanKey
	} else {
		u.Host = cfg.Bucket + "." + u.Host
		u.Path = "/" + cleanKey
	}
	// S3 requires every reserved character except slash to be encoded.
	u.RawPath = strings.ReplaceAll(awsPercentEncode(u.Path), "%2F", "/")
	return u.String(), nil
}

func validateSnapshotTarget(cfg CloudSyncConfig) error {
	if _, err := ArchiveS3Location(cfg); err != nil {
		return err
	}
	if (cfg.AccessKeyID == "") != (cfg.SecretAccessKey == "") {
		return fmt.Errorf("incomplete S3 credentials")
	}
	return nil
}

// PushSnapshotToS3 uploads this device's deduplicated family ledger snapshot to the BYOS cloud bucket.
func PushSnapshotToS3(ctx context.Context, db *ledger.DB, cfg CloudSyncConfig) (string, int, error) {
	if err := validateSnapshotTarget(cfg); err != nil {
		return "", 0, err
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	client := s3Client(cfg.HTTPClient, 30*time.Second)

	device := sanitizeDeviceName(cfg.DeviceName)
	snap, err := db.ExportSnapshot(device)
	if err != nil {
		return "", 0, err
	}
	payload, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return "", 0, err
	}

	key := normalizeSyncPrefix(cfg.Prefix) + device + ".json"
	objURL, err := buildS3ObjectURL(cfg, key)
	if err != nil {
		return "", 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, objURL, bytes.NewReader(payload))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
		signS3V4WithPayload(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, payload, time.Now().UTC())
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("put snapshot: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("put snapshot failed (HTTP %d)", resp.StatusCode)
	}
	return key, len(payload), nil
}

// PullSnapshotsFromS3 downloads all family device snapshots from the BYOS cloud bucket and merges them idempotently.
func PullSnapshotsFromS3(ctx context.Context, db *ledger.DB, cfg CloudSyncConfig) (CloudSyncResult, error) {
	if err := validateSnapshotTarget(cfg); err != nil {
		return CloudSyncResult{}, err
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	client := s3Client(cfg.HTTPClient, 30*time.Second)

	syncPrefix := normalizeSyncPrefix(cfg.Prefix)
	scanCfg := S3ScanConfig{
		Endpoint:        cfg.Endpoint,
		Region:          cfg.Region,
		Bucket:          cfg.Bucket,
		Prefix:          syncPrefix,
		AccessKeyID:     cfg.AccessKeyID,
		SecretAccessKey: cfg.SecretAccessKey,
		PathStyle:       cfg.PathStyle,
		HTTPClient:      client,
	}

	res := CloudSyncResult{
		Action: "pull",
		Bucket: cfg.Bucket,
	}

	selfDevice := sanitizeDeviceName(cfg.DeviceName)
	continuation := ""
	for {
		page, err := listS3Page(ctx, client, scanCfg, continuation)
		if err != nil {
			return res, err
		}
		for _, obj := range page.Contents {
			if !strings.HasPrefix(obj.Key, syncPrefix) || strings.Contains(strings.TrimPrefix(obj.Key, syncPrefix), "/") ||
				!strings.HasSuffix(strings.ToLower(obj.Key), ".json") {
				continue
			}
			// Skip our own snapshot file when pulling to avoid unnecessary self-merge.
			if strings.TrimSuffix(path.Base(obj.Key), ".json") == selfDevice {
				continue
			}
			snap, err := getSnapshotFromS3(ctx, client, cfg, obj.Key)
			if err != nil {
				return res, fmt.Errorf("fetch %s: %w", obj.Key, err)
			}
			mRes, err := db.ImportSnapshot(snap)
			if err != nil {
				return res, fmt.Errorf("merge %s: %w", obj.Key, err)
			}
			res.PulledDevices++
			res.MergedAssets += mRes.NewFamilyAssets
			res.CrossDeviceDupes += mRes.CrossDeviceDupes
			res.Merges = append(res.Merges, mRes)
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			break
		}
		continuation = page.NextContinuationToken
	}

	return res, nil
}

// SyncWithS3Cloud performs push, pull, or bidirectional (both) family ledger synchronization.
func SyncWithS3Cloud(ctx context.Context, db *ledger.DB, action string, cfg CloudSyncConfig) (CloudSyncResult, error) {
	if action == "" {
		action = "both"
	}
	out := CloudSyncResult{
		Action: action,
		Bucket: cfg.Bucket,
	}
	if action == "push" || action == "both" {
		key, n, err := PushSnapshotToS3(ctx, db, cfg)
		if err != nil {
			return out, err
		}
		out.PushedKey = key
		out.PushedBytes = n
	}
	if action == "pull" || action == "both" {
		pulled, err := PullSnapshotsFromS3(ctx, db, cfg)
		if err != nil {
			return out, err
		}
		out.PulledDevices = pulled.PulledDevices
		out.MergedAssets = pulled.MergedAssets
		out.CrossDeviceDupes = pulled.CrossDeviceDupes
		out.Merges = pulled.Merges
	}
	if action != "push" && action != "pull" && action != "both" {
		return out, fmt.Errorf("action must be push, pull, or both")
	}
	return out, nil
}

func getSnapshotFromS3(ctx context.Context, client *http.Client, cfg CloudSyncConfig, key string) (domain.LedgerSnapshot, error) {
	objURL, err := buildS3ObjectURL(cfg, key)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, objURL, nil)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	if cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
		signS3V4(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, time.Now().UTC())
	}
	resp, err := client.Do(req)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.LedgerSnapshot{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return domain.LedgerSnapshot{}, err
	}
	var snap domain.LedgerSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return domain.LedgerSnapshot{}, err
	}
	return snap, nil
}
