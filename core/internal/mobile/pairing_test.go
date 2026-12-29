package mobile

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestPairingRoundTripSingleUseAndExpiry(t *testing.T) {
	mgr := NewPairingManager()
	baseNow := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	current := baseNow
	mgr.SetNowFunc(func() time.Time { return current })

	started, err := mgr.StartSession("192.168.1.42", 47892)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if !strings.HasPrefix(started.URI, "homeroll-pair://v1/lan?d=") {
		t.Fatalf("unexpected pairing URI: %s", started.URI)
	}
	if started.TTLSeconds != 600 {
		t.Fatalf("expected ttl_seconds=600, got %d", started.TTLSeconds)
	}
	if !strings.HasPrefix(started.QRSVG, "<svg ") || !strings.HasSuffix(started.QRSVG, "</svg>") {
		t.Fatalf("unexpected QRSVG wrapper")
	}

	if !strings.Contains(started.QRSVG, `aria-label="RollMori Pairing QR Code"`) {
		t.Fatal("pairing QR missing RollMori label")
	}
	payload, err := ParsePairingURI(started.URI)
	if err != nil {
		t.Fatalf("ParsePairingURI: %v", err)
	}
	if payload.Host != "192.168.1.42" || payload.Port != 47892 || payload.SessionID != started.SessionID {
		t.Fatalf("unexpected parsed payload: %+v", payload)
	}
	if payload.ExpiresAt != baseNow.Add(10*time.Minute).Unix() || started.ExpiresAt != payload.ExpiresAt {
		t.Fatalf("unexpected expires_at: %d", payload.ExpiresAt)
	}

	// Simulate mobile X25519 key pair.
	mobilePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate mobile x25519: %v", err)
	}
	mobilePubB64 := base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes())

	token, err := GenerateBearerToken()
	if err != nil {
		t.Fatalf("GenerateBearerToken: %v", err)
	}

	// A link remains usable in the last second of the ten-minute window.
	current = baseNow.Add(599 * time.Second)
	resp, err := mgr.CompletePairing(payload.SessionID, mobilePubB64, func(host string, port int, memberID string) (PairingGrant, error) {
		return PairingGrant{
			DeviceID:        "mob_test123",
			DeviceName:      "Mikas iPhone",
			BearerToken:     token,
			FamilyID:        "fam_default",
			FamilyName:      "我的家庭",
			DesktopName:     "MacBook-Pro",
			Host:            host,
			Port:            port,
			ProtocolVersion: ProtocolVersion,
			PairedAt:        current.Format(time.RFC3339),
		}, nil
	})
	if err != nil {
		t.Fatalf("CompletePairing: %v", err)
	}

	// Decrypt on mobile side using frozen X25519 + HKDF-SHA256 + AES-256-GCM contract.
	grant, err := DecryptPairingGrant(mobilePriv, payload, resp)
	if err != nil {
		t.Fatalf("DecryptPairingGrant: %v", err)
	}
	if grant.BearerToken != token || grant.DeviceID != "mob_test123" || grant.ProtocolVersion != 1 || grant.Port != 47892 {
		t.Fatalf("unexpected decrypted grant: %+v", grant)
	}

	// Replay MUST fail immediately because session is single-use.
	_, err = mgr.CompletePairing(payload.SessionID, mobilePubB64, func(host string, port int, memberID string) (PairingGrant, error) {
		t.Fatalf("buildGrant must not be called on replay")
		return PairingGrant{}, nil
	})
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound on replay, got %v", err)
	}

	// Wrong mobile key MUST fail decryption.
	wrongPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if _, err := DecryptPairingGrant(wrongPriv, payload, resp); err == nil {
		t.Fatalf("expected decryption failure with wrong private key")
	}

	// Expired session MUST be rejected.
	expSession, err := mgr.StartSession("192.168.1.42", 47892)
	if err != nil {
		t.Fatalf("StartSession(2): %v", err)
	}
	current = current.Add(600 * time.Second)
	_, err = mgr.CompletePairing(expSession.SessionID, mobilePubB64, func(host string, port int, memberID string) (PairingGrant, error) {
		t.Fatalf("buildGrant must not be called on expired session")
		return PairingGrant{}, nil
	})
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired, got %v", err)
	}
}

func TestPairingInvalidPubKeyConsumesSessionWithoutCallingBuildGrant(t *testing.T) {
	mgr := NewPairingManager()
	started, err := mgr.StartSession("127.0.0.1", 47892)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	_, err = mgr.CompletePairing(started.SessionID, "not-a-valid-key", func(host string, port int, memberID string) (PairingGrant, error) {
		t.Fatalf("buildGrant should not run for invalid pubkey")
		return PairingGrant{}, nil
	})
	if !errors.Is(err, ErrInvalidPubKey) {
		t.Fatalf("expected ErrInvalidPubKey, got %v", err)
	}

	// Session must already be consumed after first failed attempt.
	mobilePriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	mobilePubB64 := base64.RawURLEncoding.EncodeToString(mobilePriv.PublicKey().Bytes())
	_, err = mgr.CompletePairing(started.SessionID, mobilePubB64, func(host string, port int, memberID string) (PairingGrant, error) {
		return PairingGrant{}, nil
	})
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound after failed attempt, got %v", err)
	}
}

func TestDetectLANIPValidIPv4(t *testing.T) {
	ip := DetectLANIP()
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.To4() == nil {
		t.Fatalf("DetectLANIP returned invalid IPv4: %q", ip)
	}
}

func TestRollMoriBonjourDiscovery(t *testing.T) {
	args := BuildBonjourArgs(BonjourConfig{DesktopName: "Family Mac", Port: 47892})
	if args[1] != "RollMori (Family Mac)" || args[2] != "_homeroll._tcp" {
		t.Fatalf("expected RollMori display name and compatible Bonjour service: %v", args)
	}
}
