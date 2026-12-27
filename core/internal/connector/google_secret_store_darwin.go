//go:build darwin

package connector

import (
	"encoding/base64"
	"os/exec"
	"strings"
)

func savePlatformGoogleSecret(data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	cmd := exec.Command("/usr/bin/security", "add-generic-password",
		"-U",
		"-s", googleKeychainService,
		"-a", googleKeychainAccount,
		"-w", encoded,
	)
	if err := cmd.Run(); err == nil {
		// Remove any stale plaintext fallback file when Keychain succeeded.
		_ = deleteSecretFile(defaultGoogleSecretFilePath())
		return nil
	}
	return writeSecretFile(defaultGoogleSecretFilePath(), data)
}

func loadPlatformGoogleSecret() ([]byte, bool, error) {
	cmd := exec.Command("/usr/bin/security", "find-generic-password",
		"-s", googleKeychainService,
		"-a", googleKeychainAccount,
		"-w",
	)
	if out, err := cmd.Output(); err == nil {
		raw := strings.TrimSpace(string(out))
		if raw != "" {
			if decoded, decErr := base64.StdEncoding.DecodeString(raw); decErr == nil {
				return decoded, true, nil
			}
			return []byte(raw), true, nil
		}
	}
	return readSecretFile(defaultGoogleSecretFilePath())
}

func deletePlatformGoogleSecret() error {
	_ = exec.Command("/usr/bin/security", "delete-generic-password",
		"-s", googleKeychainService,
		"-a", googleKeychainAccount,
	).Run()
	return deleteSecretFile(defaultGoogleSecretFilePath())
}
