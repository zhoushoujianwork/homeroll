package connector

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	S3CredentialBundleFormat     = "homeroll-s3-cred-v1"
	S3CredentialBundleKDF        = "pbkdf2-sha256"
	S3CredentialBundleIterations = 210000

	minBundlePassphraseLen = 8
	minBundleIterations    = 100000
	maxBundleIterations    = 2000000
	bundleSaltBytes        = 16
	bundleKeyBytes         = 32
)

// S3CredentialBundleEnvelope is a portable AES-256-GCM passphrase-encrypted credential bundle
// for sharing least-privilege OSS credentials across family devices (macOS / Windows / Linux).
type S3CredentialBundleEnvelope struct {
	Format         string `json:"format"`
	KDF            string `json:"kdf"`
	Iterations     int    `json:"iterations"`
	SaltB64        string `json:"salt_b64"`
	NonceB64       string `json:"nonce_b64"`
	CiphertextB64  string `json:"ciphertext_b64"`
	Bucket         string `json:"bucket"`
	Endpoint       string `json:"endpoint"`
	Region         string `json:"region"`
	Prefix         string `json:"prefix,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	DeviceLabel    string `json:"device_label,omitempty"`
	CreatedAt      string `json:"created_at"`
}

// EncryptS3CredentialBundle encrypts an S3StoredCredential using PBKDF2-SHA256 (210,000 iterations)
// and AES-256-GCM into a portable JSON envelope.
func EncryptS3CredentialBundle(cred S3StoredCredential, passphrase string) ([]byte, error) {
	if len(strings.TrimSpace(passphrase)) < minBundlePassphraseLen {
		return nil, fmt.Errorf("bundle passphrase must be at least %d characters", minBundlePassphraseLen)
	}
	normalized, err := normalizeAndValidateS3Credential(cred)
	if err != nil {
		return nil, err
	}

	plaintext, err := json.Marshal(normalized)
	if err != nil {
		return nil, err
	}

	salt := make([]byte, bundleSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, S3CredentialBundleIterations, bundleKeyBytes)
	if err != nil {
		return nil, fmt.Errorf("derive bundle key: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	aad := []byte(S3CredentialBundleFormat)
	ciphertext := gcm.Seal(nil, nonce, plaintext, aad)

	env := S3CredentialBundleEnvelope{
		Format:         S3CredentialBundleFormat,
		KDF:            S3CredentialBundleKDF,
		Iterations:     S3CredentialBundleIterations,
		SaltB64:        base64.StdEncoding.EncodeToString(salt),
		NonceB64:       base64.StdEncoding.EncodeToString(nonce),
		CiphertextB64:  base64.StdEncoding.EncodeToString(ciphertext),
		Bucket:         normalized.Bucket,
		Endpoint:       normalized.Endpoint,
		Region:         normalized.Region,
		Prefix:         normalized.Prefix,
		PermissionMode: normalized.PermissionMode,
		DeviceLabel:    normalized.DeviceLabel,
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	return json.MarshalIndent(env, "", "  ")
}

// DecryptS3CredentialBundle authenticates and decrypts an S3CredentialBundleEnvelope JSON payload.
func DecryptS3CredentialBundle(raw []byte, passphrase string) (S3StoredCredential, error) {
	if strings.TrimSpace(passphrase) == "" {
		return S3StoredCredential{}, errors.New("bundle passphrase is required")
	}
	var env S3CredentialBundleEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return S3StoredCredential{}, errors.New("invalid credential bundle format")
	}
	if env.Format != S3CredentialBundleFormat {
		return S3StoredCredential{}, fmt.Errorf("unsupported credential bundle format %q", env.Format)
	}
	if env.KDF != S3CredentialBundleKDF {
		return S3StoredCredential{}, fmt.Errorf("unsupported credential bundle KDF %q", env.KDF)
	}
	if env.Iterations < minBundleIterations || env.Iterations > maxBundleIterations {
		return S3StoredCredential{}, fmt.Errorf("invalid credential bundle iterations %d", env.Iterations)
	}

	salt, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.SaltB64))
	if err != nil || len(salt) < bundleSaltBytes {
		return S3StoredCredential{}, errors.New("invalid credential bundle salt")
	}
	nonce, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.NonceB64))
	if err != nil {
		return S3StoredCredential{}, errors.New("invalid credential bundle nonce")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.CiphertextB64))
	if err != nil || len(ciphertext) == 0 {
		return S3StoredCredential{}, errors.New("invalid credential bundle ciphertext")
	}

	key, err := pbkdf2.Key(sha256.New, passphrase, salt, env.Iterations, bundleKeyBytes)
	if err != nil {
		return S3StoredCredential{}, fmt.Errorf("derive bundle key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return S3StoredCredential{}, fmt.Errorf("init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return S3StoredCredential{}, fmt.Errorf("init gcm: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return S3StoredCredential{}, errors.New("invalid credential bundle nonce size")
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertext, []byte(S3CredentialBundleFormat))
	if err != nil {
		return S3StoredCredential{}, errors.New("failed to decrypt credential bundle: wrong passphrase or corrupted data")
	}

	var cred S3StoredCredential
	if err := json.Unmarshal(plaintext, &cred); err != nil {
		return S3StoredCredential{}, errors.New("credential bundle payload is corrupted")
	}
	return normalizeAndValidateS3Credential(cred)
}
