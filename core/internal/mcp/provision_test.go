package mcp_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mcp"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestMCPProvisionAliyunOSSAndVaultAlign(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	aliyunCfg := filepath.Join(tmp, "aliyun-config.json")
	if err := os.WriteFile(aliyunCfg, []byte(`{
		"current": "admin",
		"profiles": [
			{"name": "admin", "mode": "AK", "access_key_id": "LTAI5tMcpAdmin0001", "access_key_secret": "McpAdminSecret", "region_id": "cn-shanghai"}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	mockAliyun := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		action := r.FormValue("Action")
		w.Header().Set("Content-Type", "application/json")
		switch action {
		case "GetCallerIdentity":
			_, _ = w.Write([]byte(`{"AccountId":"999","Arn":"acs:ram::999:root","IdentityType":"Account"}`))
		case "GetUser":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"Code":"EntityNotExist.User","Message":"not found"}`))
		case "GetPolicy":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"Code":"EntityNotExist.Policy","Message":"not found"}`))
		case "CreateUser", "CreatePolicy", "AttachPolicyToUser":
			_, _ = w.Write([]byte(`{"RequestId":"ok"}`))
		case "CreateAccessKey":
			_, _ = w.Write([]byte(`{"AccessKey":{"AccessKeyId":"LTAI5tMcpMinted5678","AccessKeySecret":"McpMintedSecretNeverExpose"}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer mockAliyun.Close()

	vault := &connector.S3SecretStore{StorePath: filepath.Join(tmp, "vault.json")}
	router := mcp.NewRouter(db, hruntime.NewHub())
	router.SetS3SecretStoreForTest(vault)
	router.SetAliyunProvisionEndpointsForTest(mockAliyun.URL, mockAliyun.URL, aliyunCfg, mockAliyun.Client())

	// 1. Dry-Run preview via MCP
	prevRPC := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      901,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_provision_aliyun_oss",
			"arguments": map[string]any{
				"bucket":       "mcp-family-bucket",
				"mode":         "backup_full",
				"device_label": "dad-mac",
				"confirm":      false,
			},
		},
	})
	if prevRPC["error"] != nil {
		t.Fatalf("MCP provision preview error: %v", prevRPC["error"])
	}
	prevText := prevRPC["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var prevRes connector.AliyunProvisionResult
	if err := json.Unmarshal([]byte(prevText), &prevRes); err != nil {
		t.Fatalf("parse preview result: %v", err)
	}
	if !prevRes.AllowRestore || !strings.Contains(prevRes.PolicyDocumentJSON, "oss:RestoreObject") || prevRes.Applied || !prevRes.CanAutoProvision || prevRes.Region != "oss-cn-shanghai" {
		t.Fatalf("unexpected MCP preview result: %+v", prevRes)
	}

	// 2. Confirmed apply via MCP with local vault save + encrypted multi-device bundle export
	bundlePath := filepath.Join(tmp, "mcp-device.homeroll-cred")
	applyRPC := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      902,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_provision_aliyun_oss",
			"arguments": map[string]any{
				"bucket":              "mcp-family-bucket",
				"mode":                "backup_full",
				"device_label":        "dad-mac",
				"save_to_local_vault": true,
				"export_bundle_path":  bundlePath,
				"bundle_passphrase":   "McpFamilyPass#26",
				"confirm":             true,
			},
		},
	})
	if applyRPC["error"] != nil {
		t.Fatalf("MCP provision apply error: %v", applyRPC["error"])
	}
	applyText := applyRPC["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(applyText, "McpMintedSecretNeverExpose") || strings.Contains(applyText, "LTAI5tMcpMinted5678") {
		t.Fatalf("MCP provision output leaked raw secret or full AK: %s", applyText)
	}
	var applyRes connector.AliyunProvisionResult
	if err := json.Unmarshal([]byte(applyText), &applyRes); err != nil {
		t.Fatalf("parse apply result: %v", err)
	}
	if !applyRes.AllowRestore || applyRes.PolicyDocumentJSON != prevRes.PolicyDocumentJSON || !applyRes.Applied || !applyRes.SavedToVault || applyRes.ExportedBundlePath != bundlePath || applyRes.AccessKeyHint != "LTAI5t...5678" {
		t.Fatalf("unexpected MCP apply result: %+v", applyRes)
	}

	// 3. Verify homeroll_align_s3_archive auto-resolves credentials from vault when AK/SK omitted!
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "LTAI5tMcpVaultAK") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>`))
	}))
	defer mockS3.Close()

	if _, err := vault.Save(connector.S3StoredCredential{
		Endpoint:        mockS3.URL,
		Region:          "us-east-1",
		Bucket:          "mcp-align-bucket",
		PathStyle:       true,
		AccessKeyID:     "LTAI5tMcpVaultAK",
		SecretAccessKey: "McpVaultSecret123",
	}); err != nil {
		t.Fatal(err)
	}

	alignRPC := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      903,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_align_s3_archive",
			"arguments": map[string]any{
				"endpoint":   mockS3.URL,
				"region":     "us-east-1",
				"bucket":     "mcp-align-bucket",
				"path_style": true,
				"confirm":    false,
			},
		},
	})
	if alignRPC["error"] != nil {
		t.Fatalf("MCP homeroll_align_s3_archive failed with vault resolution: %v", alignRPC["error"])
	}
}
