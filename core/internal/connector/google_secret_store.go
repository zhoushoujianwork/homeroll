package connector

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/storagepath"
)

const (
	googleKeychainService = "com.homeroll.google-photos"
	googleKeychainAccount = "default"
)

// GoogleCredentials holds local Google OAuth client configuration and tokens.
// Secrets must NEVER be logged or exposed in HTTP/MCP/SSE payloads.
type GoogleCredentials struct {
	appBinding   string
	ClientID     string    `json:"client_id,omitempty"`
	ClientSecret string    `json:"client_secret,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scopes       []string  `json:"scopes,omitempty"`
	AccountEmail string    `json:"account_email,omitempty"`
	AccountName  string    `json:"account_name,omitempty"`
}

// App tokens on disk are tied to the public client ID digest. Changing
// the app client must never send an old account token to its replacement.
type storedGoogleCredentials struct {
	GoogleCredentials
	AppBinding string `json:"app_client_binding,omitempty"`
}

// HasWriteScope reports whether the granted OAuth scopes include photoslibrary.appendonly
// so Google Photos may be used as a full-backup archive destination.
func (c GoogleCredentials) HasWriteScope() bool {
	for _, s := range c.Scopes {
		if strings.TrimSpace(s) == GoogleScopePhotosAppendOnly {
			return true
		}
	}
	return false
}

// IsConfigured reports whether an OAuth client ID has been saved.
func (c GoogleCredentials) IsConfigured() bool {
	return strings.TrimSpace(c.ClientID) != ""
}

// IsConnected reports whether OAuth tokens are present.
func (c GoogleCredentials) IsConnected() bool {
	return c.IsConfigured() && (strings.TrimSpace(c.AccessToken) != "" || strings.TrimSpace(c.RefreshToken) != "")
}

// GooglePhotosStatus is the safe, secret-free status view returned by HTTP and MCP endpoints.
type GooglePhotosStatus struct {
	ClientSource       string   `json:"client_source"`
	AppClientAvailable bool     `json:"app_client_available"`
	Configured         bool     `json:"configured"`
	Connected          bool     `json:"connected"`
	WriteEnabled       bool     `json:"write_enabled"`
	ClientIDHint       string   `json:"client_id_hint"`
	AccountEmail       string   `json:"account_email"`
	AccountName        string   `json:"account_name"`
	Scopes             []string `json:"scopes"`
	ExpiresAt          string   `json:"expires_at"`
	DefaultDownloadDir string   `json:"default_download_dir"`
	IndexedCount       int      `json:"indexed_count"`
	UploadedCount      int      `json:"uploaded_count"`
	LastError          string   `json:"last_error"`
}

// DefaultGooglePhotosDownloadDir returns the default local folder for Google Photos Picker imports.
func DefaultGooglePhotosDownloadDir() string {
	return storagepath.PicturesDir(" Google Photos")
}

// ClientIDHint returns a redacted display hint for a Google OAuth Client ID.
func ClientIDHint(clientID string) string {
	id := strings.TrimSpace(clientID)
	if id == "" {
		return ""
	}
	if len(id) <= 14 {
		if len(id) <= 4 {
			return "****"
		}
		return id[:2] + "..." + id[len(id)-2:]
	}
	return id[:8] + "..." + id[len(id)-12:]
}

// BuildGooglePhotosStatus builds the safe, redacted status view combining secret store state and ledger counts.
func BuildGooglePhotosStatus(db *ledger.DB, store *GoogleSecretStore, lastErr string) GooglePhotosStatus {
	if store == nil {
		store = &GoogleSecretStore{}
	}
	app, _ := store.appClient()
	status := GooglePhotosStatus{
		ClientSource:       "none",
		AppClientAvailable: app.IsConfigured(),
		Scopes:             []string{},
		DefaultDownloadDir: DefaultGooglePhotosDownloadDir(),
		LastError:          strings.TrimSpace(lastErr),
	}
	if creds, ok, err := store.Load(); err == nil && ok {
		status.Configured = creds.IsConfigured()
		status.Connected = creds.IsConnected()
		status.WriteEnabled = creds.IsConnected() && creds.HasWriteScope()
		if creds.UsesAppClient() {
			status.ClientSource = "app"
		} else if status.Configured {
			status.ClientSource = "custom"
			status.ClientIDHint = ClientIDHint(creds.ClientID)
		}
		status.AccountEmail = creds.AccountEmail
		status.AccountName = creds.AccountName
		if len(creds.Scopes) > 0 {
			status.Scopes = slices.Clone(creds.Scopes)
		}
		if !creds.Expiry.IsZero() {
			status.ExpiresAt = creds.Expiry.UTC().Format(time.RFC3339)
		}
	} else if err != nil && status.LastError == "" {
		status.LastError = err.Error()
	}
	if db != nil {
		if indexed, uploaded, err := db.CountGooglePhotosStats(); err == nil {
			status.IndexedCount = indexed
			status.UploadedCount = uploaded
		}
	}
	return status
}

// GoogleSecretStore persists Google OAuth credentials securely on disk / macOS Keychain.
type GoogleSecretStore struct {
	StorePath string // Explicit file path; when non-empty, bypasses OS Keychain.
	mu        sync.Mutex
	appOnce   sync.Once
	app       GoogleCredentials
	appErr    error
}

var (
	googleSecretPathOverrideMu sync.RWMutex
	googleSecretPathOverride   string
)

// SetGoogleSecretPathForTest overrides the default secret store path for hermetic tests
// (preventing tests from touching macOS Keychain or ~/.homeroll) and returns a restore callback.
func SetGoogleSecretPathForTest(path string) func() {
	googleSecretPathOverrideMu.Lock()
	prev := googleSecretPathOverride
	googleSecretPathOverride = path
	googleSecretPathOverrideMu.Unlock()
	return func() {
		googleSecretPathOverrideMu.Lock()
		googleSecretPathOverride = prev
		googleSecretPathOverrideMu.Unlock()
	}
}

func (s *GoogleSecretStore) explicitFilePath() string {
	if s != nil && strings.TrimSpace(s.StorePath) != "" {
		return strings.TrimSpace(s.StorePath)
	}
	googleSecretPathOverrideMu.RLock()
	ov := strings.TrimSpace(googleSecretPathOverride)
	googleSecretPathOverrideMu.RUnlock()
	if ov == "" && os.Getenv("HOMEROLL_VERIFY_HIDDEN") == "1" {
		// Fixture HOME is private, but macOS Keychain is shared with the installed app.
		return defaultGoogleSecretFilePath()
	}
	return ov
}

func defaultGoogleSecretFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(".", ".homeroll", "credentials", "google_photos.json")
	}
	return filepath.Join(home, ".homeroll", "credentials", "google_photos.json")
}

func readSecretFile(path string) ([]byte, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, false, nil
	}
	return raw, true, nil
}

func writeSecretFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	tmp, err := os.CreateTemp(dir, ".google-photos-*.tmp")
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

func deleteSecretFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Load reads saved Google credentials. Returns (creds, false, nil) when none exist.
func (s *GoogleSecretStore) Load() (GoogleCredentials, bool, error) {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	return s.loadLocked()
}

func (s *GoogleSecretStore) readStoredLocked() (storedGoogleCredentials, error) {
	var (
		raw []byte
		ok  bool
		err error
	)
	if p := s.explicitFilePath(); p != "" {
		raw, ok, err = readSecretFile(p)
	} else {
		raw, ok, err = loadPlatformGoogleSecret()
	}
	if err != nil {
		return storedGoogleCredentials{}, err
	}
	var stored storedGoogleCredentials
	if ok && json.Unmarshal(raw, &stored) != nil {
		return storedGoogleCredentials{}, errors.New("cannot decode saved Google Photos credentials")
	}
	return stored, nil
}

func (s *GoogleSecretStore) loadLocked() (GoogleCredentials, bool, error) {
	stored, err := s.readStoredLocked()
	if err != nil {
		return GoogleCredentials{}, false, err
	}
	if stored.IsConfigured() && stored.AppBinding == "" {
		return stored.GoogleCredentials, true, nil
	}
	app, err := s.appClient()
	if err != nil || !app.IsConfigured() {
		return GoogleCredentials{}, false, err
	}
	if stored.AppBinding == app.appBinding {
		creds := stored.GoogleCredentials
		creds.ClientID, creds.ClientSecret, creds.appBinding = app.ClientID, app.ClientSecret, app.appBinding
		return creds, true, nil
	}
	return app, true, nil
}

// Save stores Google credentials securely.
func (s *GoogleSecretStore) Save(creds GoogleCredentials) error {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	return s.saveLocked(creds)
}

// A late OAuth response must not reconnect a disconnected account or replace a newer login.
func (s *GoogleSecretStore) saveIfCurrent(before, after GoogleCredentials) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok, err := s.loadLocked()
	if err != nil {
		return err
	}
	if !ok || current.appBinding != before.appBinding || current.ClientID != before.ClientID || current.ClientSecret != before.ClientSecret ||
		current.RefreshToken != before.RefreshToken || current.AccessToken != before.AccessToken {
		return errors.New("Google account changed during authorization; please reconnect")
	}
	return s.saveLocked(after)
}

func (s *GoogleSecretStore) saveLocked(creds GoogleCredentials) error {
	if creds.UsesAppClient() {
		creds.ClientID, creds.ClientSecret = "", ""
	}
	raw, err := json.Marshal(storedGoogleCredentials{GoogleCredentials: creds, AppBinding: creds.appBinding})
	if err != nil {
		return err
	}
	if p := s.explicitFilePath(); p != "" {
		return writeSecretFile(p, raw)
	}
	return savePlatformGoogleSecret(raw)
}

// ClearTokens removes OAuth tokens and account identity while preserving client_id and client_secret.
func (s *GoogleSecretStore) ClearTokens() (GoogleCredentials, error) {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	stored, err := s.readStoredLocked()
	if err != nil {
		return GoogleCredentials{}, err
	}
	// Always erase saved app tokens, even if this build has no default
	// client. Otherwise reinstalling the earlier build would reconnect.
	if stored.AppBinding != "" {
		app, _ := s.appClient()
		if err := s.saveLocked(app); err != nil {
			return GoogleCredentials{}, err
		}
		return app, nil
	}
	if !stored.IsConfigured() {
		return s.appClient()
	}
	creds := stored.GoogleCredentials
	creds.AccessToken = ""
	creds.RefreshToken = ""
	creds.Expiry = time.Time{}
	creds.Scopes = nil
	creds.AccountEmail = ""
	creds.AccountName = ""
	if err := s.saveLocked(creds); err != nil {
		return GoogleCredentials{}, err
	}
	return creds, nil
}

// Delete removes all saved Google Photos credentials and tokens.
func (s *GoogleSecretStore) Delete() error {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	if p := s.explicitFilePath(); p != "" {
		return deleteSecretFile(p)
	}
	return deletePlatformGoogleSecret()
}
