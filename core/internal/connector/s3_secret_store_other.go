//go:build !darwin && !windows

package connector

import (
	"bytes"
	"encoding/base64"
	"os/exec"
	"strings"
)

func hasLinuxSecretTool() bool {
	_, err := exec.LookPath("secret-tool")
	return err == nil
}

func defaultPlatformS3Backend() string {
	if hasLinuxSecretTool() {
		return S3BackendLinuxSecretService
	}
	return S3BackendFile0600
}

func savePlatformS3Secret(data []byte) (string, error) {
	if hasLinuxSecretTool() {
		encoded := base64.StdEncoding.EncodeToString(data)
		cmd := exec.Command("secret-tool", "store",
			"--label=RollMori OSS Credentials",
			"service", s3KeychainService,
			"account", s3KeychainAccount,
		)
		cmd.Stdin = bytes.NewBufferString(encoded)
		if err := cmd.Run(); err == nil {
			_ = deleteSecretFile(defaultS3SecretFilePath())
			return S3BackendLinuxSecretService, nil
		}
	}
	if err := writeS3SecretFile(defaultS3SecretFilePath(), data); err != nil {
		return "", err
	}
	return S3BackendFile0600, nil
}

func loadPlatformS3Secret() ([]byte, bool, string, error) {
	if hasLinuxSecretTool() {
		cmd := exec.Command("secret-tool", "lookup",
			"service", s3KeychainService,
			"account", s3KeychainAccount,
		)
		if out, err := cmd.Output(); err == nil {
			raw := strings.TrimSpace(string(out))
			if raw != "" {
				if decoded, decErr := base64.StdEncoding.DecodeString(raw); decErr == nil {
					return decoded, true, S3BackendLinuxSecretService, nil
				}
				return []byte(raw), true, S3BackendLinuxSecretService, nil
			}
		}
	}
	raw, ok, err := readSecretFile(defaultS3SecretFilePath())
	if ok {
		return raw, true, S3BackendFile0600, err
	}
	return nil, false, defaultPlatformS3Backend(), err
}

func deletePlatformS3Secret() error {
	if hasLinuxSecretTool() {
		_ = exec.Command("secret-tool", "clear",
			"service", s3KeychainService,
			"account", s3KeychainAccount,
		).Run()
	}
	return deleteSecretFile(defaultS3SecretFilePath())
}
