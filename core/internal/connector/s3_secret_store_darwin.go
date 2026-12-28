//go:build darwin

package connector

import (
	"encoding/base64"
	"os/exec"
	"strings"
)

func defaultPlatformS3Backend() string {
	return S3BackendMacOSKeychain
}

func savePlatformS3Secret(data []byte) (string, error) {
	encoded := base64.StdEncoding.EncodeToString(data)
	cmd := exec.Command("/usr/bin/security", "add-generic-password",
		"-U",
		"-s", s3KeychainService,
		"-a", s3KeychainAccount,
		"-w", encoded,
	)
	if err := cmd.Run(); err == nil {
		// Remove any stale plaintext fallback file when Keychain succeeded.
		_ = deleteSecretFile(defaultS3SecretFilePath())
		return S3BackendMacOSKeychain, nil
	}
	if err := writeS3SecretFile(defaultS3SecretFilePath(), data); err != nil {
		return "", err
	}
	return S3BackendFile0600, nil
}

func loadPlatformS3Secret() ([]byte, bool, string, error) {
	cmd := exec.Command("/usr/bin/security", "find-generic-password",
		"-s", s3KeychainService,
		"-a", s3KeychainAccount,
		"-w",
	)
	if out, err := cmd.Output(); err == nil {
		raw := strings.TrimSpace(string(out))
		if raw != "" {
			if decoded, decErr := base64.StdEncoding.DecodeString(raw); decErr == nil {
				return decoded, true, S3BackendMacOSKeychain, nil
			}
			return []byte(raw), true, S3BackendMacOSKeychain, nil
		}
	}
	raw, ok, err := readSecretFile(defaultS3SecretFilePath())
	if ok {
		return raw, true, S3BackendFile0600, err
	}
	return nil, false, S3BackendMacOSKeychain, err
}

func deletePlatformS3Secret() error {
	_ = exec.Command("/usr/bin/security", "delete-generic-password",
		"-s", s3KeychainService,
		"-a", s3KeychainAccount,
	).Run()
	return deleteSecretFile(defaultS3SecretFilePath())
}
