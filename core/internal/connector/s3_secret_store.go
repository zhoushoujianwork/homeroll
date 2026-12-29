package connector

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const (
	s3KeychainService = "com.homeroll.s3-oss"
	s3KeychainAccount = "default"

	S3BackendMacOSKeychain      = "macos-keychain"
	S3BackendWindowsDPAPI       = "windows-dpapi"
	S3BackendLinuxSecretService = "linux-secret-service"
	S3BackendFile0600           = "file-0600"
)

// S3StoredCredential holds S3/OSS credentials bound to a single canonical ArchiveS3Location.
// Raw AccessKeyID/SecretAccessKey must NEVER be logged or exposed in HTTP/MCP/SSE status payloads.
type S3StoredCredential struct {
	DestinationKey  string    `json:"destination_key"`
	Endpoint        string    `json:"endpoint"`
	Region          string    `json:"region"`
	Bucket          string    `json:"bucket"`
	Prefix          string    `json:"prefix"`
	PathStyle       bool      `json:"path_style"`
	AccessKeyID     string    `json:"access_key_id"`
	SecretAccessKey string    `json:"secret_access_key"`
	PermissionMode  string    `json:"permission_mode,omitempty"` // "readonly" | "backup_full" | "custom"
	RAMUserName     string    `json:"ram_user_name,omitempty"`
	DeviceLabel     string    `json:"device_label,omitempty"`
	SavedAt         time.Time `json:"saved_at"`
}

// S3CredentialStatus is the safe, secret-free vault status returned by HTTP and MCP endpoints.
type S3CredentialStatus struct {
	Saved          bool   `json:"saved"`
	MatchesConfig  bool   `json:"matches_config"`
	Backend        string `json:"backend"` // "macos-keychain" | "windows-dpapi" | "linux-secret-service" | "file-0600"
	AccessKeyHint  string `json:"access_key_hint"`
	Endpoint       string `json:"endpoint,omitempty"`
	Region         string `json:"region,omitempty"`
	Bucket         string `json:"bucket,omitempty"`
	Prefix         string `json:"prefix,omitempty"`
	PathStyle      bool   `json:"path_style,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	RAMUserName    string `json:"ram_user_name,omitempty"`
	DeviceLabel    string `json:"device_label,omitempty"`
	SavedAt        string `json:"saved_at,omitempty"`
}

// S3SecretStore persists S3/OSS credentials in the OS secure vault (macOS Keychain,
// Windows DPAPI, Linux Secret Service, or 0600 local file fallback).
type S3SecretStore struct {
	StorePath string // Explicit file path; when non-empty, bypasses OS Keychain/DPAPI/SecretService.
	mu        sync.Mutex
}

var (
	s3SecretPathOverrideMu sync.RWMutex
	s3SecretPathOverride   string
)

// SetS3SecretPathForTest overrides the default S3 secret store path for hermetic tests
// (preventing tests from touching macOS Keychain, Windows DPAPI, Linux Secret Service, or ~/.homeroll)
// and returns a restore callback.
func SetS3SecretPathForTest(path string) func() {
	s3SecretPathOverrideMu.Lock()
	prev := s3SecretPathOverride
	s3SecretPathOverride = path
	s3SecretPathOverrideMu.Unlock()
	return func() {
		s3SecretPathOverrideMu.Lock()
		s3SecretPathOverride = prev
		s3SecretPathOverrideMu.Unlock()
	}
}

func (s *S3SecretStore) explicitFilePath() string {
	if s != nil && strings.TrimSpace(s.StorePath) != "" {
		return strings.TrimSpace(s.StorePath)
	}
	s3SecretPathOverrideMu.RLock()
	ov := strings.TrimSpace(s3SecretPathOverride)
	s3SecretPathOverrideMu.RUnlock()
	return ov
}

func defaultS3SecretFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(".", ".homeroll", "credentials", "s3_oss.json")
	}
	return filepath.Join(home, ".homeroll", "credentials", "s3_oss.json")
}

// MaskAccessKeyID returns a redacted display hint such as "LTAI5t...9xYz".
// Never exposes full AccessKeyID or any part of SecretAccessKey.
func MaskAccessKeyID(ak string) string {
	id := strings.TrimSpace(ak)
	if id == "" {
		return ""
	}
	if len(id) <= 6 {
		return "****"
	}
	if len(id) <= 10 {
		return id[:2] + "..." + id[len(id)-2:]
	}
	return id[:6] + "..." + id[len(id)-4:]
}

func writeS3SecretFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	tmp, err := os.CreateTemp(dir, ".s3-oss-*.tmp")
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
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

func normalizeAndValidateS3Credential(cred S3StoredCredential) (S3StoredCredential, error) {
	cred.Endpoint = strings.TrimRight(strings.TrimSpace(cred.Endpoint), "/")
	cred.Region = strings.TrimSpace(cred.Region)
	cred.Bucket = strings.TrimSpace(cred.Bucket)
	cred.Prefix = strings.TrimSuffix(strings.TrimSpace(cred.Prefix), "/")
	cred.AccessKeyID = strings.TrimSpace(cred.AccessKeyID)
	cred.SecretAccessKey = strings.TrimSpace(cred.SecretAccessKey)
	cred.PermissionMode = strings.TrimSpace(cred.PermissionMode)
	cred.RAMUserName = strings.TrimSpace(cred.RAMUserName)
	cred.DeviceLabel = strings.TrimSpace(cred.DeviceLabel)

	if cred.AccessKeyID == "" || cred.SecretAccessKey == "" {
		return S3StoredCredential{}, errors.New("access_key_id and secret_access_key are required")
	}
	if cred.Region == "" {
		cred.Region = "oss-cn-hangzhou"
	}
	loc, err := ArchiveS3Location(CloudSyncConfig{
		Endpoint:  cred.Endpoint,
		Region:    cred.Region,
		Bucket:    cred.Bucket,
		Prefix:    cred.Prefix,
		PathStyle: cred.PathStyle,
	})
	if err != nil {
		return S3StoredCredential{}, err
	}
	cred.DestinationKey = loc
	switch cred.PermissionMode {
	case "readonly", "backup_full", "custom":
	case "":
		cred.PermissionMode = "custom"
	default:
		return S3StoredCredential{}, fmt.Errorf("unsupported permission_mode %q", cred.PermissionMode)
	}
	if cred.SavedAt.IsZero() {
		cred.SavedAt = time.Now().UTC()
	} else {
		cred.SavedAt = cred.SavedAt.UTC()
	}
	return cred, nil
}

func storedS3DestinationKey(cred S3StoredCredential) (string, error) {
	return ArchiveS3Location(CloudSyncConfig{
		Endpoint:  strings.TrimRight(strings.TrimSpace(cred.Endpoint), "/"),
		Region:    strings.TrimSpace(cred.Region),
		Bucket:    strings.TrimSpace(cred.Bucket),
		Prefix:    strings.TrimSuffix(strings.TrimSpace(cred.Prefix), "/"),
		PathStyle: cred.PathStyle,
	})
}

// Save validates and stores S3/OSS credentials in the OS secure vault (or explicit test file).
func (s *S3SecretStore) Save(cred S3StoredCredential) (string, error) {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	normalized, err := normalizeAndValidateS3Credential(cred)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	if p := s.explicitFilePath(); p != "" {
		if err := writeS3SecretFile(p, raw); err != nil {
			return "", err
		}
		return S3BackendFile0600, nil
	}
	return savePlatformS3Secret(raw)
}

// Load retrieves stored S3/OSS credentials. Returns (zero, false, backend, nil) when none exist.
func (s *S3SecretStore) Load() (S3StoredCredential, bool, string, error) {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	var (
		raw     []byte
		ok      bool
		backend string
		err     error
	)
	if p := s.explicitFilePath(); p != "" {
		raw, ok, err = readSecretFile(p)
		backend = S3BackendFile0600
	} else {
		raw, ok, backend, err = loadPlatformS3Secret()
	}
	if err != nil || !ok {
		return S3StoredCredential{}, false, backend, err
	}
	var cred S3StoredCredential
	if err := json.Unmarshal(raw, &cred); err != nil {
		return S3StoredCredential{}, false, backend, err
	}
	if strings.TrimSpace(cred.AccessKeyID) == "" || strings.TrimSpace(cred.SecretAccessKey) == "" {
		return S3StoredCredential{}, false, backend, nil
	}
	if loc, lErr := storedS3DestinationKey(cred); lErr == nil {
		cred.DestinationKey = loc
	}
	return cred, true, backend, nil
}

// Clear removes stored S3/OSS credentials from the OS secure vault (or explicit test file).
func (s *S3SecretStore) Clear() error {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	if p := s.explicitFilePath(); p != "" {
		return deleteSecretFile(p)
	}
	return deletePlatformS3Secret()
}

// Status returns a secret-free view of the stored credential and whether it matches the active cloud config.
func (s *S3SecretStore) Status(cloud *domain.ArchiveCloud) S3CredentialStatus {
	cred, ok, backend, err := s.Load()
	if backend == "" {
		if s.explicitFilePath() != "" {
			backend = S3BackendFile0600
		} else {
			backend = defaultPlatformS3Backend()
		}
	}
	if err != nil || !ok {
		return S3CredentialStatus{
			Saved:         false,
			MatchesConfig: false,
			Backend:       backend,
		}
	}
	matches := false
	if cloud != nil {
		cfgLoc, cfgErr := ArchiveS3Location(CloudSyncConfig{
			Endpoint:  strings.TrimRight(strings.TrimSpace(cloud.Endpoint), "/"),
			Region:    strings.TrimSpace(cloud.Region),
			Bucket:    strings.TrimSpace(cloud.Bucket),
			Prefix:    strings.TrimSuffix(strings.TrimSpace(cloud.Prefix), "/"),
			PathStyle: cloud.PathStyle,
		})
		storedLoc, storedErr := storedS3DestinationKey(cred)
		matches = cfgErr == nil && storedErr == nil && cfgLoc == storedLoc
	}
	savedAt := ""
	if !cred.SavedAt.IsZero() {
		savedAt = cred.SavedAt.UTC().Format(time.RFC3339)
	}
	return S3CredentialStatus{
		Saved:          true,
		MatchesConfig:  matches,
		Backend:        backend,
		AccessKeyHint:  MaskAccessKeyID(cred.AccessKeyID),
		Endpoint:       cred.Endpoint,
		Region:         cred.Region,
		Bucket:         cred.Bucket,
		Prefix:         cred.Prefix,
		PathStyle:      cred.PathStyle,
		PermissionMode: cred.PermissionMode,
		RAMUserName:    cred.RAMUserName,
		DeviceLabel:    cred.DeviceLabel,
		SavedAt:        savedAt,
	}
}

// ResolveForDestination returns stored (AccessKeyID, SecretAccessKey, true) ONLY when
// ArchiveS3Location(stored) strictly equals ArchiveS3Location(cfg).
func (s *S3SecretStore) ResolveForDestination(cfg CloudSyncConfig) (string, string, bool) {
	targetLoc, err := ArchiveS3Location(CloudSyncConfig{
		Endpoint:  strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/"),
		Region:    strings.TrimSpace(cfg.Region),
		Bucket:    strings.TrimSpace(cfg.Bucket),
		Prefix:    strings.TrimSuffix(strings.TrimSpace(cfg.Prefix), "/"),
		PathStyle: cfg.PathStyle,
	})
	if err != nil {
		return "", "", false
	}
	cred, ok, _, err := s.Load()
	if err != nil || !ok {
		return "", "", false
	}
	storedLoc, err := storedS3DestinationKey(cred)
	if err != nil || storedLoc != targetLoc {
		return "", "", false
	}
	if strings.TrimSpace(cred.AccessKeyID) == "" || strings.TrimSpace(cred.SecretAccessKey) == "" {
		return "", "", false
	}
	return cred.AccessKeyID, cred.SecretAccessKey, true
}
