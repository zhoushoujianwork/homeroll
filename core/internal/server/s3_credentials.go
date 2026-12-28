package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

type s3CredentialStatusResponse struct {
	connector.S3CredentialStatus
	AliyunCLIProfiles []connector.AliyunCLIProfileSummary `json:"aliyun_cli_profiles"`
}

// SetS3SecretStoreForTest overrides the S3 secret store for hermetic server tests.
func (s *Server) SetS3SecretStoreForTest(store *connector.S3SecretStore) {
	s.s3SecretMu.Lock()
	defer s.s3SecretMu.Unlock()
	if store == nil {
		s.s3SecretStore = &connector.S3SecretStore{}
	} else {
		s.s3SecretStore = store
	}
}

// SetAliyunProvisionEndpointsForTest overrides Aliyun RAM/STS URLs, config path, and HTTP client for hermetic tests.
func (s *Server) SetAliyunProvisionEndpointsForTest(ramBaseURL, stsBaseURL, configPath string, client *http.Client) {
	s.s3SecretMu.Lock()
	defer s.s3SecretMu.Unlock()
	s.aliyunRAMBaseURL = strings.TrimSpace(ramBaseURL)
	s.aliyunSTSBaseURL = strings.TrimSpace(stsBaseURL)
	s.aliyunConfigPath = strings.TrimSpace(configPath)
	s.aliyunHTTPClient = client
}

func (s *Server) s3Store() *connector.S3SecretStore {
	s.s3SecretMu.Lock()
	store := s.s3SecretStore
	s.s3SecretMu.Unlock()
	if store == nil {
		return &connector.S3SecretStore{}
	}
	return store
}

func (s *Server) aliyunProvisionOverrides() (ramBase, stsBase, cfgPath string, client *http.Client) {
	s.s3SecretMu.Lock()
	defer s.s3SecretMu.Unlock()
	return s.aliyunRAMBaseURL, s.aliyunSTSBaseURL, s.aliyunConfigPath, s.aliyunHTTPClient
}

func (s *Server) buildS3CredentialStatus() s3CredentialStatusResponse {
	var cloud *domain.ArchiveCloud
	if cfg, err := s.db.GetArchiveConfig(); err == nil {
		cloud = cfg.Cloud
	}
	status := s.s3Store().Status(cloud)
	_, _, cfgPath, _ := s.aliyunProvisionOverrides()
	profiles, err := connector.DiscoverAliyunCLIProfiles(cfgPath)
	if err != nil || profiles == nil {
		profiles = []connector.AliyunCLIProfileSummary{}
	}
	return s3CredentialStatusResponse{
		S3CredentialStatus: status,
		AliyunCLIProfiles:  profiles,
	}
}

func (s *Server) s3CredentialRoutes() {
	s.mux.HandleFunc("GET /api/s3/credentials/status", s.handleGetS3CredentialsStatus)
	s.mux.HandleFunc("POST /api/s3/credentials/save", s.handleSaveS3Credentials)
	s.mux.HandleFunc("POST /api/s3/credentials/clear", s.handleClearS3Credentials)
	s.mux.HandleFunc("POST /api/s3/credentials/export-bundle", s.handleExportS3CredentialBundle)
	s.mux.HandleFunc("POST /api/s3/credentials/import-bundle", s.handleImportS3CredentialBundle)
	s.mux.HandleFunc("POST /api/s3/aliyun/provision", s.handleAliyunOSSProvision)
}

func (s *Server) handleGetS3CredentialsStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildS3CredentialStatus())
}

func (s *Server) handleSaveS3Credentials(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint        string `json:"endpoint"`
		Region          string `json:"region"`
		Bucket          string `json:"bucket"`
		Prefix          string `json:"prefix"`
		PathStyle       bool   `json:"path_style"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
		PermissionMode  string `json:"permission_mode"`
		RAMUserName     string `json:"ram_user_name"`
		DeviceLabel     string `json:"device_label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	cred := connector.S3StoredCredential{
		Endpoint:        req.Endpoint,
		Region:          req.Region,
		Bucket:          req.Bucket,
		Prefix:          req.Prefix,
		PathStyle:       req.PathStyle,
		AccessKeyID:     req.AccessKeyID,
		SecretAccessKey: req.SecretAccessKey,
		PermissionMode:  req.PermissionMode,
		RAMUserName:     req.RAMUserName,
		DeviceLabel:     req.DeviceLabel,
	}
	if _, err := s.s3Store().Save(cred); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.buildS3CredentialStatus())
}

func (s *Server) handleClearS3Credentials(w http.ResponseWriter, r *http.Request) {
	if err := s.s3Store().Clear(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.cloudPreviewMu.Lock()
	s.cloudPreview.accessKeyID = ""
	s.cloudPreview.secretAccessKey = ""
	s.cloudPreviewMu.Unlock()
	writeJSON(w, http.StatusOK, s.buildS3CredentialStatus())
}

func writeBundleFile0600(targetPath string, data []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".homeroll-cred-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(targetPath, 0o600)
	return nil
}

func (s *Server) handleExportS3CredentialBundle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Passphrase  string `json:"passphrase"`
		FilePath    string `json:"file_path"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	cred, ok, _, err := s.s3Store().Load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no S3 credentials saved in vault"})
		return
	}
	if label := strings.TrimSpace(req.DeviceLabel); label != "" {
		cred.DeviceLabel = label
	}
	bundleBytes, err := connector.EncryptS3CredentialBundle(cred, req.Passphrase)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	filePath := strings.TrimSpace(req.FilePath)
	if filePath != "" {
		if err := writeBundleFile0600(filePath, bundleBytes); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	resp := map[string]any{
		"bundle_json":  string(bundleBytes),
		"bucket":       cred.Bucket,
		"endpoint":     cred.Endpoint,
		"device_label": cred.DeviceLabel,
	}
	if filePath != "" {
		resp["file_path"] = filePath
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleImportS3CredentialBundle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Passphrase       string `json:"passphrase"`
		BundleJSON       string `json:"bundle_json"`
		FilePath         string `json:"file_path"`
		ApplyCloudConfig bool   `json:"apply_cloud_config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	var raw []byte
	if strings.TrimSpace(req.BundleJSON) != "" {
		raw = []byte(req.BundleJSON)
	} else if fp := strings.TrimSpace(req.FilePath); fp != "" {
		data, err := os.ReadFile(fp)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read credential bundle file: " + err.Error()})
			return
		}
		raw = data
	} else {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bundle_json or file_path is required"})
		return
	}

	cred, err := connector.DecryptS3CredentialBundle(raw, req.Passphrase)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if _, err := s.s3Store().Save(cred); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	if req.ApplyCloudConfig {
		cur, err := s.db.GetArchiveConfig()
		if err == nil {
			cloud := &domain.ArchiveCloud{
				Endpoint:  cred.Endpoint,
				Region:    cred.Region,
				Bucket:    cred.Bucket,
				Prefix:    cred.Prefix,
				PathStyle: cred.PathStyle,
			}
			if cur.Cloud != nil && cur.Cloud.Endpoint == cred.Endpoint && cur.Cloud.Bucket == cred.Bucket {
				cloud.DefaultStorageClass = cur.Cloud.DefaultStorageClass
				cloud.RequireLocalPreview = cur.Cloud.RequireLocalPreview
				cloud.UploadStandardThumbnail = cur.Cloud.UploadStandardThumbnail
				cloud.LifecycleRules = cur.Cloud.LifecycleRules
			}
			cur.Cloud = cloud
			if err := validateDestinations(&cur); err == nil {
				_, _ = s.db.SaveArchiveConfig(cur)
			}
		}
	}

	writeJSON(w, http.StatusOK, s.buildS3CredentialStatus())
}

func (s *Server) handleAliyunOSSProvision(w http.ResponseWriter, r *http.Request) {
	var req connector.AliyunProvisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	ramBase, stsBase, cfgPath, client := s.aliyunProvisionOverrides()
	req.RAMBaseURL = ramBase
	req.STSBaseURL = stsBase
	req.AliyunConfigPath = cfgPath
	req.HTTPClient = client

	if !req.Confirm {
		res, err := connector.PreviewAliyunOSSProvision(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	res, err := connector.ApplyAliyunOSSProvision(r.Context(), s.db, s.s3Store(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.hub.RecordLedgerMutation("aliyun_oss_provisioned", "ui", map[string]any{
		"bucket":          res.Bucket,
		"ram_user_name":   res.RAMUserName,
		"policy_name":     res.PolicyName,
		"mode":            res.Mode,
		"saved_to_vault":  res.SavedToVault,
		"exported_bundle": res.ExportedBundlePath != "",
	})
	writeJSON(w, http.StatusOK, res)
}
