//go:build !darwin

package connector

func savePlatformGoogleSecret(data []byte) error {
	return writeSecretFile(defaultGoogleSecretFilePath(), data)
}

func loadPlatformGoogleSecret() ([]byte, bool, error) {
	return readSecretFile(defaultGoogleSecretFilePath())
}

func deletePlatformGoogleSecret() error {
	return deleteSecretFile(defaultGoogleSecretFilePath())
}
