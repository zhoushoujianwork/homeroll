package connector_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestBidirectionalCloudSyncBetweenTwoFamilyDevices(t *testing.T) {
	// In-memory mock S3/OSS/R2 bucket
	var mu sync.Mutex
	objects := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			key := strings.TrimPrefix(r.URL.Path, "/family-sync-bucket/")
			body, _ := io.ReadAll(r.Body)
			objects[key] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			if r.URL.Query().Get("list-type") == "2" {
				prefix := r.URL.Query().Get("prefix")
				var sb strings.Builder
				sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><IsTruncated>false</IsTruncated>`)
				for k, v := range objects {
					if strings.HasPrefix(k, prefix) {
						sb.WriteString(fmt.Sprintf(`<Contents><Key>%s</Key><Size>%d</Size><ETag>"e"</ETag><LastModified>2026-12-27T00:00:00Z</LastModified></Contents>`, k, len(v)))
					}
				}
				sb.WriteString(`</ListBucketResult>`)
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(sb.String()))
				return
			}
			key := strings.TrimPrefix(r.URL.Path, "/family-sync-bucket/")
			data, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	dbDad, err := ledger.Open(filepath.Join(tmp, "dad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbDad.Close()

	dbMom, err := ledger.Open(filepath.Join(tmp, "mom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbMom.Close()
	_, _ = dbMom.AddMember("妈妈", "member")

	shared := []byte("shared-family-trip-2026")
	dadDir := filepath.Join(tmp, "dad")
	momDir := filepath.Join(tmp, "mom")
	_ = os.MkdirAll(dadDir, 0o755)
	_ = os.MkdirAll(momDir, 0o755)
	_ = os.WriteFile(filepath.Join(dadDir, "IMG_20260501_100000.HEIC"), shared, 0o644)
	_ = os.WriteFile(filepath.Join(dadDir, "IMG_20260502_dad.HEIC"), []byte("dad-only"), 0o644)
	_ = os.WriteFile(filepath.Join(momDir, "yike_trip.jpg"), shared, 0o644)
	_ = os.WriteFile(filepath.Join(momDir, "IMG_20260503_mom.jpg"), []byte("mom-only"), 0o644)

	_, _ = connector.ScanLocalDirectory(dbDad, "Dad Mac", domain.SourceLocal, dadDir)
	_, _ = connector.ScanLocalDirectory(dbMom, "Mom Win", domain.SourceYiKeImport, momDir)

	baseCfg := connector.CloudSyncConfig{
		Endpoint:        srv.URL,
		Region:          "oss-cn-hangzhou",
		Bucket:          "family-sync-bucket",
		Prefix:          "our-family",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		PathStyle:       true,
		HTTPClient:      srv.Client(),
	}

	// Mom pushes her ledger snapshot to the cloud bucket
	momCfg := baseCfg
	momCfg.DeviceName = "mom-windows"
	pushRes, err := connector.SyncWithS3Cloud(context.Background(), dbMom, "push", momCfg)
	if err != nil {
		t.Fatalf("mom push: %v", err)
	}
	if pushRes.PushedKey != "our-family/homeroll-sync/devices/mom-windows.json" || pushRes.PushedBytes == 0 {
		t.Fatalf("unexpected push result: %+v", pushRes)
	}

	// Dad runs bidirectional sync: pushes dad-mac.json and pulls+merges mom-windows.json
	dadCfg := baseCfg
	dadCfg.DeviceName = "dad-mac"
	syncRes, err := connector.SyncWithS3Cloud(context.Background(), dbDad, "both", dadCfg)
	if err != nil {
		t.Fatalf("dad sync: %v", err)
	}
	if syncRes.PulledDevices != 1 || syncRes.MergedAssets != 1 || syncRes.CrossDeviceDupes != 1 {
		t.Fatalf("unexpected dad sync result: %+v", syncRes)
	}

	sum, _ := dbDad.Summary()
	if sum.AssetsCount != 3 || sum.MembersCount != 2 || sum.DuplicateGroups != 1 {
		t.Fatalf("unexpected merged family ledger summary: %+v", sum)
	}
}
