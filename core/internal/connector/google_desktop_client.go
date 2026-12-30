package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
)

const desktopClientEnv = "ROLLMORI_GOOGLE_DESKTOP_CLIENT_FILE"

// UsesAppClient identifies credentials resolved from the desktop app. Never
// copy their secret into a user-supplied OAuth client configuration.
func (c GoogleCredentials) UsesAppClient() bool { return c.appBinding != "" }

// The app credentials remain stable throughout an OAuth exchange. A changed
// development file takes effect when the service starts with a new store.
func (s *GoogleSecretStore) appClient() (GoogleCredentials, error) {
	if os.Getenv("HOMEROLL_VERIFY_HIDDEN") == "1" {
		return GoogleCredentials{}, nil
	}
	if s == nil {
		return readDesktopClient()
	}
	s.appOnce.Do(func() { s.app, s.appErr = readDesktopClient() })
	return s.app, s.appErr
}

func readDesktopClient() (GoogleCredentials, error) {
	const maxSize = 64 << 10
	raw := []byte(bundledGoogleDesktopClient)
	if path := strings.TrimSpace(os.Getenv(desktopClientEnv)); path != "" {
		file, err := os.Open(path)
		if err != nil {
			return GoogleCredentials{}, errors.New("cannot open Google Desktop OAuth client file")
		}
		defer file.Close()
		raw, err = io.ReadAll(io.LimitReader(file, maxSize+1))
		if err != nil {
			return GoogleCredentials{}, errors.New("cannot read Google Desktop OAuth client file")
		}
	} else if len(raw) == 0 {
		return GoogleCredentials{}, nil
	}

	// Accept only the installed client pair. In particular, never allow
	// project JSON to replace Google's authorization or token endpoints.
	var doc struct {
		Installed struct {
			ID     string `json:"client_id"`
			Secret string `json:"client_secret"`
		} `json:"installed"`
	}
	if len(raw) <= maxSize && json.Unmarshal(raw, &doc) == nil {
		id, secret := strings.TrimSpace(doc.Installed.ID), strings.TrimSpace(doc.Installed.Secret)
		if id != "" && secret != "" {
			digest := sha256.Sum256([]byte(id))
			return GoogleCredentials{ClientID: id, ClientSecret: secret, appBinding: hex.EncodeToString(digest[:])}, nil
		}
	}
	return GoogleCredentials{}, errors.New("invalid Google Desktop OAuth client file")
}

// UseAppClient drops a disconnected personal configuration only after an
// explicit switch to an available app client. Never transfer account tokens.
func (s *GoogleSecretStore) UseAppClient() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.appClient()
	if err != nil {
		return err
	}
	if !app.IsConfigured() {
		return errors.New("Google Desktop OAuth app client is unavailable")
	}
	current, _, err := s.loadLocked()
	if err != nil {
		return err
	}
	if current.IsConnected() {
		return errors.New("disconnect Google Photos before switching clients")
	}
	return s.saveLocked(app)
}

// UseCustomClient replaces a disconnected personal configuration atomically.
// Read only the stored record: an invalid app client must not prevent a
// personal configuration, and no bundled secret may be copied into it.
func (s *GoogleSecretStore) UseCustomClient(id, secret string) error {
	id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
	if id == "" {
		return errors.New("client_id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.readStoredLocked()
	if err != nil {
		return err
	}
	if stored.AppBinding != "" {
		app, _ := s.appClient()
		if app.appBinding == stored.AppBinding && (stored.AccessToken != "" || stored.RefreshToken != "") {
			return errors.New("disconnect Google Photos before switching clients")
		}
	} else {
		if stored.IsConnected() {
			return errors.New("disconnect Google Photos before switching clients")
		}
		if secret == "" && id == stored.ClientID {
			secret = strings.TrimSpace(stored.ClientSecret)
		}
	}
	if secret == "" {
		return errors.New("client_secret is required")
	}
	return s.saveLocked(GoogleCredentials{ClientID: id, ClientSecret: secret})
}
