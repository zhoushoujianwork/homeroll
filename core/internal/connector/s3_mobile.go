package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

type desktopHandoff struct {
	Version      int                                   `json:"version"`
	Family       string                                `json:"family"`
	UpdatedAt    string                                `json:"updated_at"`
	CloudDeleted []string                              `json:"cloud_deleted"`
	Objects      map[string]ledger.MobileArchiveObject `json:"objects"`
}

// Only called at the end of a confirmed archive. Keep the timestamp before
// reading the deletion snapshot so a newer LAN refresh wins a concurrent race.
func publishDesktopHandoff(ctx context.Context, db *ledger.DB, cfg CloudSyncConfig, target string) error {
	family, err := db.PairedArchiveFamily(ctx)
	if err != nil {
		return errors.New("cannot check mobile pairings")
	}
	if family == "" {
		return nil
	}
	objects, err := db.MobileArchiveObjects(ctx, family, target, cfg.Bucket, ArchivePrefix(cfg))
	if err != nil {
		return errors.New("cannot read mobile archive objects")
	}
	stamp := time.Now().UTC().Format(time.RFC3339)
	marks, err := db.MobileDeletionSnapshot(ctx, family)
	if err != nil {
		return errors.New("cannot read mobile deletion snapshot")
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(family)))
	body, err := json.Marshal(desktopHandoff{Version: 1, Family: id, UpdatedAt: stamp, CloudDeleted: marks.Cloud, Objects: objects})
	if err != nil {
		return errors.New("cannot encode desktop index")
	}
	key := path.Join(cfg.Prefix, ".homeroll/sync-v1", id, "desktop.json")
	objURL, err := buildS3ObjectURL(cfg, key)
	if err != nil || len(key) > 1024 {
		return errors.New("invalid desktop index key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, objURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid desktop index request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		signAliyunOSSV4WithHeaders(req, cfg.Bucket, normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region), cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", time.Now().UTC())
	} else {
		signS3V4WithPayload(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, body, time.Now().UTC())
	}
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return errors.New("desktop index request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("desktop index upload failed (HTTP %d)", resp.StatusCode)
	}
	return nil
}
