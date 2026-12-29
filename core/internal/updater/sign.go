package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

// DefaultPublicKey can be overridden at build time via -ldflags -X
// github.com/zhoushoujianwork/rollmori/core/internal/updater.DefaultPublicKey=...
var DefaultPublicKey = ""

// KeyPair holds a base64-encoded Ed25519 signing key pair.
type KeyPair struct {
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}

// VerificationError carries a typed updater error code for artifact verification failures.
type VerificationError struct {
	Code    string
	Message string
}

func (e *VerificationError) Error() string {
	return e.Message
}

// CanonicalSignMessage returns the canonical Ed25519 signing payload for an update artifact.
func CanonicalSignMessage(version string, build int, channel, platform, sha256Hex string, size int64) string {
	return fmt.Sprintf(
		"homeroll-update-v1\n%s\n%d\n%s\n%s\n%s\n%d",
		strings.TrimSpace(version),
		build,
		strings.TrimSpace(channel),
		strings.TrimSpace(platform),
		strings.ToLower(strings.TrimSpace(sha256Hex)),
		size,
	)
}

// GenerateKeyPair generates a fresh Ed25519 keypair encoded as standard base64.
func GenerateKeyPair() (KeyPair, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, fmt.Errorf("generate ed25519 keypair: %w", err)
	}
	return KeyPair{
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		PrivateKey: base64.StdEncoding.EncodeToString(priv),
	}, nil
}

// HashFileSHA256 computes the lowercase hex SHA-256 digest and byte size of filePath.
func HashFileSHA256(filePath string) (string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// SignArtifact hashes filePath and signs the canonical update message with an Ed25519 private key (base64 64-byte key or 32-byte seed).
func SignArtifact(privKeyB64, filePath, ver string, build int, channel, platform string) (sha256Hex string, size int64, sigB64 string, err error) {
	rawPriv, err := decodeBase64Strict(privKeyB64)
	if err != nil {
		return "", 0, "", fmt.Errorf("decode private key: %w", err)
	}
	var privKey ed25519.PrivateKey
	switch len(rawPriv) {
	case ed25519.PrivateKeySize:
		privKey = ed25519.PrivateKey(rawPriv)
	case ed25519.SeedSize:
		privKey = ed25519.NewKeyFromSeed(rawPriv)
	default:
		return "", 0, "", fmt.Errorf("invalid ed25519 private key length %d (expected %d or %d)", len(rawPriv), ed25519.PrivateKeySize, ed25519.SeedSize)
	}

	sha256Hex, size, err = HashFileSHA256(filePath)
	if err != nil {
		return "", 0, "", fmt.Errorf("hash artifact: %w", err)
	}
	msg := CanonicalSignMessage(ver, build, channel, platform, sha256Hex, size)
	sig := ed25519.Sign(privKey, []byte(msg))
	return sha256Hex, size, base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyArtifact verifies exact file size, SHA-256 checksum, and Ed25519 signature against the canonical payload.
func VerifyArtifact(pubKeyB64, filePath, ver string, build int, channel, platform, expectedSHA256 string, expectedSize int64, sigB64 string) error {
	actualSHA, actualSize, err := HashFileSHA256(filePath)
	if err != nil {
		return &VerificationError{
			Code:    ErrCodeChecksumMismatch,
			Message: fmt.Sprintf("unable to read downloaded artifact for verification: %v", err),
		}
	}

	if expectedSize > 0 && actualSize != expectedSize {
		return &VerificationError{
			Code:    ErrCodeChecksumMismatch,
			Message: fmt.Sprintf("artifact size mismatch: expected %d bytes, got %d bytes", expectedSize, actualSize),
		}
	}
	wantSHA := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if wantSHA == "" || actualSHA != wantSHA {
		return &VerificationError{
			Code:    ErrCodeChecksumMismatch,
			Message: fmt.Sprintf("artifact SHA-256 mismatch: expected %s, got %s", wantSHA, actualSHA),
		}
	}

	rawPub, err := decodeBase64Strict(pubKeyB64)
	if err != nil || len(rawPub) != ed25519.PublicKeySize {
		return &VerificationError{
			Code:    ErrCodeInvalidSignature,
			Message: "missing or invalid Ed25519 updater public key",
		}
	}
	rawSig, err := decodeBase64Strict(sigB64)
	if err != nil || len(rawSig) != ed25519.SignatureSize {
		return &VerificationError{
			Code:    ErrCodeInvalidSignature,
			Message: "missing or malformed Ed25519 artifact signature",
		}
	}

	msg := CanonicalSignMessage(ver, build, channel, platform, actualSHA, actualSize)
	if !ed25519.Verify(ed25519.PublicKey(rawPub), []byte(msg), rawSig) {
		return &VerificationError{
			Code:    ErrCodeInvalidSignature,
			Message: "Ed25519 artifact signature verification failed",
		}
	}
	return nil
}

func decodeBase64Strict(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("empty base64 input")
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}
