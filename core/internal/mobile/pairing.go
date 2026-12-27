package mobile

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// ProtocolVersion is the open v1 HomeRoll Mobile LAN pairing & ingest contract version.
	ProtocolVersion = 1

	// PairingURIScheme is the private scheme required for HomeRoll pairing QR codes.
	PairingURIScheme = "homeroll-pair"

	// DefaultPairingTTL is the single-use ephemeral session lifetime (3 minutes).
	DefaultPairingTTL = 180 * time.Second

	pairingInfoPrefix = "homeroll-pair-v1:"
)

var (
	ErrSessionNotFound = errors.New("pairing session not found or already used")
	ErrSessionExpired  = errors.New("pairing session expired")
	ErrInvalidPubKey   = errors.New("invalid X25519 mobile public key")
)

// PairingQRPayload is the JSON payload base64url-encoded in homeroll-pair://v1/lan?d=<...>.
type PairingQRPayload struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	SessionID     string `json:"session_id"`
	DesktopPubKey string `json:"desktop_pubkey"`
	Nonce         string `json:"nonce"`
	ExpiresAt     int64  `json:"expires_at"`
}

// MobileSyncConfig exposes non-secret desktop archive & inbox settings to paired mobile clients
// so scanning the QR code automatically mirrors the family's archival configuration without leaking credentials.
type MobileSyncConfig struct {
	ArchiveMode        string `json:"archive_mode"` // "local" | "s3-oss" | "both"
	ArchiveConfigured  bool   `json:"archive_configured"`
	ArchiveTargetLabel string `json:"archive_target_label"` // TargetLocation or CloudLocation
	ScreenshotMode     string `json:"screenshot_mode"`      // "compress" | "original" | "skip"
	BurstMode          string `json:"burst_mode"`           // "best_only" | "all"
	InboxDir           string `json:"inbox_dir"`
	CloudConfigured    bool   `json:"cloud_configured"`
	CloudEndpoint      string `json:"cloud_endpoint,omitempty"`
	CloudRegion        string `json:"cloud_region,omitempty"`
	CloudBucket        string `json:"cloud_bucket,omitempty"`
	CloudPrefix        string `json:"cloud_prefix,omitempty"`
}

// PairingGrant is the sensitive credential bundle encrypted inside the X25519+AES-256-GCM response.
type PairingGrant struct {
	DeviceID        string            `json:"device_id"`
	DeviceName      string            `json:"device_name"`
	BearerToken     string            `json:"bearer_token"`
	FamilyID        string            `json:"family_id"`
	FamilyName      string            `json:"family_name"`
	DesktopName     string            `json:"desktop_name"`
	Host            string            `json:"host"`
	Port            int               `json:"port"`
	ProtocolVersion int               `json:"protocol_version"`
	PairedAt        string            `json:"paired_at"`
	SyncConfig      *MobileSyncConfig `json:"sync_config,omitempty"`
}

// EncryptedPairingResponse is returned by POST /api/v1/mobile/pairing/complete.
type EncryptedPairingResponse struct {
	SessionID  string `json:"session_id"`
	IV         string `json:"iv"`
	Ciphertext string `json:"ciphertext"`
}

// StartPairingResult contains the public QR session data returned to the loopback desktop UI.
type StartPairingResult struct {
	SessionID  string `json:"session_id"`
	URI        string `json:"uri"`
	QRSVG      string `json:"qr_svg"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	ExpiresAt  int64  `json:"expires_at"`
	TTLSeconds int    `json:"ttl_seconds"`
}

type pairingSession struct {
	id          string
	host        string
	port        int
	desktopPriv *ecdh.PrivateKey
	nonce       []byte // 16-byte raw HKDF salt
	expiresAt   time.Time
}

// PairingManager manages ephemeral, single-use X25519 LAN pairing sessions in memory.
type PairingManager struct {
	mu       sync.Mutex
	sessions map[string]*pairingSession
	ttl      time.Duration
	nowFn    func() time.Time
}

// NewPairingManager constructs a pairing session manager with DefaultPairingTTL (180s).
func NewPairingManager() *PairingManager {
	return &PairingManager{
		sessions: make(map[string]*pairingSession),
		ttl:      DefaultPairingTTL,
		nowFn:    time.Now,
	}
}

// SetTTL overrides the session TTL (primarily for tests).
func (m *PairingManager) SetTTL(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d > 0 {
		m.ttl = d
	}
}

// SetNowFunc overrides the clock (primarily for tests).
func (m *PairingManager) SetNowFunc(fn func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fn == nil {
		m.nowFn = time.Now
	} else {
		m.nowFn = fn
	}
}

// DiscardPendingSessions invalidates outstanding pairing codes when LAN reception stops.
func (m *PairingManager) DiscardPendingSessions() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.sessions)
}

// StartSession creates a fresh single-use ephemeral X25519 LAN pairing session and renders its QR SVG.
func (m *PairingManager) StartSession(host string, port int) (StartPairingResult, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = DetectLANIP()
	}
	if port <= 0 || port > 65535 {
		return StartPairingResult{}, fmt.Errorf("invalid pairing port: %d", port)
	}

	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return StartPairingResult{}, fmt.Errorf("generate x25519 key: %w", err)
	}
	sidBytes := make([]byte, 12)
	if _, err := rand.Read(sidBytes); err != nil {
		return StartPairingResult{}, fmt.Errorf("generate session_id: %w", err)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return StartPairingResult{}, fmt.Errorf("generate nonce: %w", err)
	}

	sessionID := "ps_" + hex.EncodeToString(sidBytes)

	m.mu.Lock()
	now := m.nowFn().UTC()
	ttl := m.ttl
	expiresAt := now.Add(ttl)
	// Opportunistically prune expired sessions.
	for id, s := range m.sessions {
		if !now.Before(s.expiresAt) {
			delete(m.sessions, id)
		}
	}
	m.sessions[sessionID] = &pairingSession{
		id:          sessionID,
		host:        host,
		port:        port,
		desktopPriv: priv,
		nonce:       nonce,
		expiresAt:   expiresAt,
	}
	m.mu.Unlock()

	payload := PairingQRPayload{
		Host:          host,
		Port:          port,
		SessionID:     sessionID,
		DesktopPubKey: base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Nonce:         base64.RawURLEncoding.EncodeToString(nonce),
		ExpiresAt:     expiresAt.Unix(),
	}
	uri, err := EncodePairingURI(payload)
	if err != nil {
		return StartPairingResult{}, err
	}
	qrSVG, err := RenderQRCodeSVG(uri)
	if err != nil {
		return StartPairingResult{}, fmt.Errorf("render pairing qr: %w", err)
	}

	return StartPairingResult{
		SessionID:  sessionID,
		URI:        uri,
		QRSVG:      qrSVG,
		Host:       host,
		Port:       port,
		ExpiresAt:  expiresAt.Unix(),
		TTLSeconds: int(ttl.Seconds()),
	}, nil
}

// CompletePairing validates and IMMEDIATELY consumes sessionID (single-use), derives the
// X25519 + HKDF-SHA256 session key, invokes buildGrant, and encrypts the grant with AES-256-GCM.
func (m *PairingManager) CompletePairing(
	sessionID string,
	mobilePubKeyB64 string,
	buildGrant func(host string, port int) (PairingGrant, error),
) (EncryptedPairingResponse, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return EncryptedPairingResponse{}, ErrSessionNotFound
	}

	m.mu.Lock()
	now := m.nowFn().UTC()
	sess, ok := m.sessions[sessionID]
	if ok {
		// Immediately invalidate on first attempt so replay always fails.
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()

	if !ok {
		return EncryptedPairingResponse{}, ErrSessionNotFound
	}
	if !now.Before(sess.expiresAt) {
		return EncryptedPairingResponse{}, ErrSessionExpired
	}

	mobilePubBytes, err := decodeBase64URLRaw(mobilePubKeyB64)
	if err != nil || len(mobilePubBytes) != 32 {
		return EncryptedPairingResponse{}, ErrInvalidPubKey
	}
	mobilePub, err := ecdh.X25519().NewPublicKey(mobilePubBytes)
	if err != nil {
		return EncryptedPairingResponse{}, fmt.Errorf("%w: %v", ErrInvalidPubKey, err)
	}

	key, err := derivePairingKey(sess.desktopPriv, mobilePub, sess.nonce, sess.id)
	if err != nil {
		return EncryptedPairingResponse{}, err
	}

	grant, err := buildGrant(sess.host, sess.port)
	if err != nil {
		return EncryptedPairingResponse{}, err
	}
	if grant.ProtocolVersion == 0 {
		grant.ProtocolVersion = ProtocolVersion
	}
	if grant.PairedAt == "" {
		grant.PairedAt = now.Format(time.RFC3339)
	}
	grantJSON, err := json.Marshal(grant)
	if err != nil {
		return EncryptedPairingResponse{}, fmt.Errorf("marshal pairing grant: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return EncryptedPairingResponse{}, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return EncryptedPairingResponse{}, fmt.Errorf("aes-gcm: %w", err)
	}

	iv := make([]byte, gcm.NonceSize()) // 12 bytes
	if _, err := rand.Read(iv); err != nil {
		return EncryptedPairingResponse{}, fmt.Errorf("generate gcm iv: %w", err)
	}
	aad := []byte(pairingInfoPrefix + sess.id)
	sealed := gcm.Seal(nil, iv, grantJSON, aad)

	return EncryptedPairingResponse{
		SessionID:  sess.id,
		IV:         base64.RawURLEncoding.EncodeToString(iv),
		Ciphertext: base64.RawURLEncoding.EncodeToString(sealed),
	}, nil
}

// DecryptPairingGrant is the reference client-side decryptor matching the frozen v1 contract.
func DecryptPairingGrant(
	mobilePriv *ecdh.PrivateKey,
	payload PairingQRPayload,
	resp EncryptedPairingResponse,
) (PairingGrant, error) {
	if mobilePriv == nil {
		return PairingGrant{}, errors.New("mobile private key is required")
	}
	if resp.SessionID != payload.SessionID {
		return PairingGrant{}, errors.New("session_id mismatch")
	}
	desktopPubBytes, err := decodeBase64URLRaw(payload.DesktopPubKey)
	if err != nil || len(desktopPubBytes) != 32 {
		return PairingGrant{}, errors.New("invalid desktop_pubkey")
	}
	desktopPub, err := ecdh.X25519().NewPublicKey(desktopPubBytes)
	if err != nil {
		return PairingGrant{}, fmt.Errorf("parse desktop_pubkey: %w", err)
	}
	salt, err := decodeBase64URLRaw(payload.Nonce)
	if err != nil || len(salt) != 16 {
		return PairingGrant{}, errors.New("invalid nonce")
	}
	iv, err := decodeBase64URLRaw(resp.IV)
	if err != nil || len(iv) != 12 {
		return PairingGrant{}, errors.New("invalid iv")
	}
	ct, err := decodeBase64URLRaw(resp.Ciphertext)
	if err != nil || len(ct) < 16 {
		return PairingGrant{}, errors.New("invalid ciphertext")
	}

	key, err := derivePairingKey(mobilePriv, desktopPub, salt, payload.SessionID)
	if err != nil {
		return PairingGrant{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return PairingGrant{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return PairingGrant{}, err
	}
	aad := []byte(pairingInfoPrefix + payload.SessionID)
	plain, err := gcm.Open(nil, iv, ct, aad)
	if err != nil {
		return PairingGrant{}, fmt.Errorf("decrypt pairing grant: %w", err)
	}
	var grant PairingGrant
	if err := json.Unmarshal(plain, &grant); err != nil {
		return PairingGrant{}, fmt.Errorf("unmarshal pairing grant: %w", err)
	}
	return grant, nil
}

func derivePairingKey(priv *ecdh.PrivateKey, peerPub *ecdh.PublicKey, salt []byte, sessionID string) ([]byte, error) {
	shared, err := priv.ECDH(peerPub)
	if err != nil {
		return nil, fmt.Errorf("x25519 ecdh: %w", err)
	}
	info := pairingInfoPrefix + sessionID
	key, err := hkdf.Key(sha256.New, shared, salt, info, 32)
	if err != nil {
		return nil, fmt.Errorf("hkdf-sha256: %w", err)
	}
	return key, nil
}

func decodeBase64URLRaw(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty base64url string")
	}
	return base64.RawURLEncoding.DecodeString(s)
}

// EncodePairingURI encodes a PairingQRPayload into homeroll-pair://v1/lan?d=<base64url-no-pad(JSON)>.
func EncodePairingURI(payload PairingQRPayload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal pairing qr payload: %w", err)
	}
	return fmt.Sprintf("%s://v1/lan?d=%s", PairingURIScheme, base64.RawURLEncoding.EncodeToString(raw)), nil
}

// ParsePairingURI decodes and validates a homeroll-pair://v1/lan?d=... URI.
func ParsePairingURI(uri string) (PairingQRPayload, error) {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil {
		return PairingQRPayload{}, fmt.Errorf("parse pairing uri: %w", err)
	}
	if u.Scheme != PairingURIScheme {
		return PairingQRPayload{}, fmt.Errorf("unexpected pairing uri scheme: %q", u.Scheme)
	}
	if u.Host != "v1" || u.Path != "/lan" {
		return PairingQRPayload{}, fmt.Errorf("unexpected pairing uri route: %s%s", u.Host, u.Path)
	}
	encoded := u.Query().Get("d")
	if encoded == "" {
		return PairingQRPayload{}, errors.New("missing d query parameter")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return PairingQRPayload{}, fmt.Errorf("decode pairing payload: %w", err)
	}
	var payload PairingQRPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return PairingQRPayload{}, fmt.Errorf("unmarshal pairing payload: %w", err)
	}
	if payload.Host == "" || payload.Port <= 0 || payload.SessionID == "" || payload.DesktopPubKey == "" || payload.Nonce == "" {
		return PairingQRPayload{}, errors.New("incomplete pairing payload")
	}
	return payload, nil
}

// GenerateBearerToken generates a 256-bit cryptographically random mobile bearer token.
func GenerateBearerToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate bearer token: %w", err)
	}
	return "hr_mob_" + base64.RawURLEncoding.EncodeToString(buf), nil
}

// DetectLANIP selects the best local LAN IPv4 address for mobile devices on the same Wi-Fi/Ethernet,
// preferring active non-virtual interfaces (en0/en1/eth/wlan) and RFC1918 private ranges,
// falling back to 127.0.0.1 when offline.
func DetectLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}

	bestIP := ""
	bestScore := -1

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&net.FlagRunning == 0 && iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		nameLower := strings.ToLower(iface.Name)
		isVirtual := isVirtualInterfaceName(nameLower)

		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsUnspecified() {
				continue
			}

			score := 10
			if isRFC1918(ip4) {
				score += 50
				// Prefer common home router subnets (192.168.x.x, then 10.x.x.x, then 172.16-31.x.x)
				switch {
				case ip4[0] == 192 && ip4[1] == 168:
					score += 12
				case ip4[0] == 10:
					score += 10
				default:
					score += 6
				}
			}

			if isVirtual {
				score -= 40
			} else {
				switch {
				case nameLower == "en0":
					score += 30
				case nameLower == "en1":
					score += 25
				case strings.HasPrefix(nameLower, "en") ||
					strings.HasPrefix(nameLower, "eth") ||
					strings.HasPrefix(nameLower, "wlan") ||
					strings.HasPrefix(nameLower, "wi-fi") ||
					strings.HasPrefix(nameLower, "wifi") ||
					strings.HasPrefix(nameLower, "ethernet"):
					score += 20
				}
			}

			if score > bestScore {
				bestScore = score
				bestIP = ip4.String()
			}
		}
	}

	if bestIP == "" {
		return "127.0.0.1"
	}
	return bestIP
}

func isRFC1918(ip4 net.IP) bool {
	if len(ip4) != 4 {
		return false
	}
	if ip4[0] == 10 {
		return true
	}
	if ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31 {
		return true
	}
	if ip4[0] == 192 && ip4[1] == 168 {
		return true
	}
	return false
}

func isVirtualInterfaceName(name string) bool {
	virtualPrefixes := []string{
		"lo", "utun", "tun", "tap", "awdl", "llw", "bridge", "docker",
		"veth", "virbr", "vmnet", "vbox", "tailscale", "wg", "zt", "anpi",
	}
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
