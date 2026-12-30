package mobile

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const (
	// ProtocolVersion is the open v1 RollMori Mobile LAN pairing & ingest contract version.
	ProtocolVersion = 1

	// PairingURIScheme is the private scheme required for RollMori pairing QR codes.
	PairingURIScheme = "homeroll-pair"

	// DefaultPairingTTL is the single-use ephemeral session lifetime.
	DefaultPairingTTL = 10 * time.Minute

	// DefaultDiscoveryTTL is the pending LAN discovery approval lifetime (2 minutes).
	DefaultDiscoveryTTL = 120 * time.Second

	// MaxPendingDiscovery bounds concurrent pending LAN discovery requests in memory.
	MaxPendingDiscovery = 16

	// DiscoveryApprovedRetention keeps an approved ciphertext briefly after first poll for idempotent retries.
	DiscoveryApprovedRetention = 15 * time.Second

	pairingInfoPrefix = "homeroll-pair-v1:"
	sasInfoPrefix     = "homeroll-sas-v1:"
)

var (
	ErrCredentialSAS           = errors.New("手机验证码不正确，请在手机上重新申请")
	ErrDiscoveryPurpose        = errors.New("请核对请求类型并单独确认凭证同步")
	ErrSessionNotFound         = errors.New("pairing session not found or already used")
	ErrSessionExpired          = errors.New("pairing session expired")
	ErrInvalidPubKey           = errors.New("invalid X25519 mobile public key")
	ErrDiscoveryNotFound       = errors.New("discovery pairing request not found")
	ErrDiscoveryExpired        = errors.New("discovery pairing request expired")
	ErrDiscoveryNotPending     = errors.New("discovery pairing request is no longer pending")
	ErrTooManyPendingDiscovery = errors.New("too many pending discovery pairing requests")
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
	ArchiveCoverage *domain.ArchiveCoverage `json:"archive_coverage,omitempty"`

	ArchiveMode          string `json:"archive_mode"` // "local" | "s3-oss" | "both"
	ArchiveConfigured    bool   `json:"archive_configured"`
	ArchiveTargetLabel   string `json:"archive_target_label"` // TargetLocation or CloudLocation
	ScreenshotMode       string `json:"screenshot_mode"`      // "compress" | "original" | "skip"
	BurstMode            string `json:"burst_mode"`           // "best_only" | "all"
	InboxDir             string `json:"inbox_dir"`
	CloudConfigured      bool   `json:"cloud_configured"`
	CloudEndpoint        string `json:"cloud_endpoint,omitempty"`
	CloudRegion          string `json:"cloud_region,omitempty"`
	CloudBucket          string `json:"cloud_bucket,omitempty"`
	CloudPrefix          string `json:"cloud_prefix"`
	StoragePipeline      string `json:"storage_pipeline,omitempty"`
	InboxDeviceSubdir    string `json:"inbox_device_subdir,omitempty"`
	AutoArchiveEnabled   bool   `json:"auto_archive_enabled,omitempty"`
	AutoArchiveState     string `json:"auto_archive_state,omitempty"`
	InboxStagingCount    int    `json:"inbox_staging_count,omitempty"`
	InboxStagingBytes    int64  `json:"inbox_staging_bytes,omitempty"`
	InboxReleasableCount int    `json:"inbox_releasable_count,omitempty"`
	InboxReleasableBytes int64  `json:"inbox_releasable_bytes,omitempty"`
}

// CredentialBinding is constructed by authenticated server code only.
// It identifies the destination and device, never the secrets themselves.
type CredentialBinding struct {
	DeviceID, FamilyID, Location, Region, Target string
}

// CloudCredentials is serialized only inside the approved encrypted grant.
type CloudCredentials struct {
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	Region          string `json:"region"`
	Prefix          string `json:"prefix"`
	PathStyle       bool   `json:"path_style"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

type FamilyAccess struct {
	URL       string `json:"url"`
	Token     string `json:"token"`
	MemberID  string `json:"member_id"`
	DeviceID  string `json:"device_id"`
	CanUpload bool   `json:"can_upload"`
}

// PairingGrant is the sensitive credential bundle encrypted inside the X25519+AES-256-GCM response.
type PairingGrant struct {
	SharedCloudV1    bool              `json:"shared_cloud_v1,omitempty"`
	MemberID         string            `json:"member_id,omitempty"`
	FamilyAccess     *FamilyAccess     `json:"family_access,omitempty"`
	CloudCredentials *CloudCredentials `json:"cloud_credentials,omitempty"`
	DeviceID         string            `json:"device_id"`
	DeviceName       string            `json:"device_name"`
	BearerToken      string            `json:"bearer_token"`
	FamilyID         string            `json:"family_id"`
	FamilyName       string            `json:"family_name"`
	DesktopName      string            `json:"desktop_name"`
	Host             string            `json:"host"`
	Port             int               `json:"port"`
	ProtocolVersion  int               `json:"protocol_version"`
	PairedAt         string            `json:"paired_at"`
	SyncConfig       *MobileSyncConfig `json:"sync_config,omitempty"`
}

// EncryptedPairingResponse is returned by POST /api/v1/mobile/pairing/complete.
type EncryptedPairingResponse struct {
	SessionID  string `json:"session_id"`
	IV         string `json:"iv"`
	Ciphertext string `json:"ciphertext"`
}

// StartPairingResult contains the public QR session data returned to the loopback desktop UI.
type StartPairingResult struct {
	ShareCloud bool   `json:"share_cloud,omitempty"`
	MemberID   string `json:"member_id,omitempty"`
	SessionID  string `json:"session_id"`
	URI        string `json:"uri"`
	QRSVG      string `json:"qr_svg"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	ExpiresAt  int64  `json:"expires_at"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// DiscoveryPairingRequest is submitted by a mobile device after discovering desktop via Bonjour/mDNS.
type DiscoveryPairingRequest struct {
	Credentials   CredentialBinding `json:"-"`
	MobilePubKey  string            `json:"mobile_pubkey"`
	DeviceName    string            `json:"device_name"`
	DeviceModel   string            `json:"device_model"`
	DeviceModelID string            `json:"device_model_id"`
	OSVersion     string            `json:"os_version"`
	Platform      string            `json:"platform"`
	AppVersion    string            `json:"app_version"`
}

// DiscoveryRequestResult is returned immediately by POST /api/v1/mobile/discovery/request.
type DiscoveryRequestResult struct {
	RequestID     string `json:"request_id"`
	DesktopPubKey string `json:"desktop_pubkey"`
	Nonce         string `json:"nonce"`
	DesktopName   string `json:"desktop_name"`
	FamilyName    string `json:"family_name"`
	ExpiresAt     int64  `json:"expires_at"`
}

// PendingDiscoveryView is shown in the desktop UI for out-of-band SAS confirmation.
type PendingDiscoveryView struct {
	Purpose       string            `json:"purpose,omitempty"`
	CloudTarget   string            `json:"cloud_target,omitempty"`
	Credentials   CredentialBinding `json:"-"`
	RequestID     string            `json:"request_id"`
	DeviceName    string            `json:"device_name"`
	DeviceModel   string            `json:"device_model"`
	DeviceModelID string            `json:"device_model_id"`
	OSVersion     string            `json:"os_version"`
	Platform      string            `json:"platform"`
	AppVersion    string            `json:"app_version"`
	SASCode       string            `json:"sas_code"`
	CreatedAt     int64             `json:"created_at"`
	ExpiresAt     int64             `json:"expires_at"`
}

// DiscoveryStatusResponse is returned by GET /api/v1/mobile/discovery/status?request_id=...
type DiscoveryStatusResponse struct {
	Credentials CredentialBinding `json:"-"`
	RequestID   string            `json:"request_id"`
	Status      string            `json:"status"` // "pending" | "approved" | "rejected" | "expired"
	IV          string            `json:"iv,omitempty"`
	Ciphertext  string            `json:"ciphertext,omitempty"`
	ExpiresAt   int64             `json:"expires_at,omitempty"`
}

type pairingSession struct {
	sharedDigest *[sha256.Size]byte
	memberID     string
	id           string
	host         string
	port         int
	desktopPriv  *ecdh.PrivateKey
	nonce        []byte // 16-byte raw HKDF salt
	expiresAt    time.Time
}

type discoveryEntry struct {
	credentials     CredentialBinding
	id              string
	host            string
	port            int
	desktopPriv     *ecdh.PrivateKey
	mobilePub       *ecdh.PublicKey
	sharedSecret    []byte
	nonce           []byte
	sasCode         string
	deviceName      string
	deviceModel     string
	deviceModelID   string
	osVersion       string
	platform        string
	appVersion      string
	status          string // "pending" | "approving" | "approved" | "rejected"
	iv              string
	ciphertext      string
	createdAt       time.Time
	expiresAt       time.Time
	firstPolledAt   time.Time
	consumeDeadline time.Time
}

// PairingManager manages ephemeral, single-use X25519 LAN pairing sessions and
// Bonjour SAS discovery approval requests in memory.
type PairingManager struct {
	mu           sync.Mutex
	sessions     map[string]*pairingSession
	discovery    map[string]*discoveryEntry
	ttl          time.Duration
	discoveryTTL time.Duration
	nowFn        func() time.Time
}

// NewPairingManager constructs a pairing session manager with DefaultPairingTTL
// and DefaultDiscoveryTTL.
func NewPairingManager() *PairingManager {
	return &PairingManager{
		sessions:     make(map[string]*pairingSession),
		discovery:    make(map[string]*discoveryEntry),
		ttl:          DefaultPairingTTL,
		discoveryTTL: DefaultDiscoveryTTL,
		nowFn:        time.Now,
	}
}

// SetTTL overrides the QR pairing session TTL (primarily for tests).
func (m *PairingManager) SetTTL(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d > 0 {
		m.ttl = d
	}
}

// SetDiscoveryTTL overrides the discovery approval TTL (primarily for tests).
func (m *PairingManager) SetDiscoveryTTL(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d > 0 {
		m.discoveryTTL = d
	}
}

// ComputeSASCode derives a deterministic 6-digit Short Authentication String ("NNN-NNN")
// from the X25519 shared secret and discovery request_id.
func ComputeSASCode(sharedSecret []byte, requestID string) string {
	h := sha256.New()
	h.Write(sharedSecret)
	h.Write([]byte(sasInfoPrefix + requestID))
	sum := h.Sum(nil)
	num := binary.BigEndian.Uint32(sum[:4]) % 1000000
	return fmt.Sprintf("%03d-%03d", num/1000, num%1000)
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
	return m.StartMemberSession(host, port, "")
}

// StartMemberSession keeps attribution on Desktop only. The phone cannot select
// a member by editing the public QR payload or the completion request.
func (m *PairingManager) StartMemberSession(host string, port int, memberID string) (StartPairingResult, error) {
	return m.StartInvitation(host, port, memberID, nil)
}

// StartInvitation keeps the credential fingerprint in the short-lived session only.
func (m *PairingManager) StartInvitation(host string, port int, memberID string, digest *[sha256.Size]byte) (StartPairingResult, error) {
	if digest != nil && strings.TrimSpace(memberID) == "" {
		return StartPairingResult{}, errors.New("shared invitations require a member")
	}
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
	// Reissuing an invitation also invalidates any old shared link for this member.
	for id, s := range m.sessions {
		if !now.Before(s.expiresAt) || (s.sharedDigest != nil && s.memberID == memberID) {
			delete(m.sessions, id)
		}
	}
	m.sessions[sessionID] = &pairingSession{
		sharedDigest: digest,
		memberID:     memberID,
		id:           sessionID,
		host:         host,
		port:         port,
		desktopPriv:  priv,
		nonce:        nonce,
		expiresAt:    expiresAt,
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
		ShareCloud: digest != nil,
		MemberID:   memberID,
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
	buildGrant func(host string, port int, memberID string) (PairingGrant, error),
) (EncryptedPairingResponse, error) {
	return m.CompleteInvitation(sessionID, mobilePubKeyB64, "", func(host string, port int, member string, _ *[sha256.Size]byte) (PairingGrant, error) {
		return buildGrant(host, port, member)
	})
}

// CompleteInvitation only passes a shared fingerprint to the issuer when
// the phone proved possession of the invitation nonce for its own public key.
func (m *PairingManager) CompleteInvitation(sessionID, mobilePubKeyB64, proof string,
	buildGrant func(host string, port int, memberID string, digest *[sha256.Size]byte) (PairingGrant, error),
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

	var digest *[sha256.Size]byte
	if sess.sharedDigest != nil {
		mac := hmac.New(sha256.New, sess.nonce)
		fmt.Fprintf(mac, "rollmori-shared-cloud-v1\n%s\n%s", sess.id, mobilePubKeyB64)
		if hmac.Equal([]byte(proof), []byte(hex.EncodeToString(mac.Sum(nil)))) {
			digest = sess.sharedDigest
		}
	}
	grant, err := buildGrant(sess.host, sess.port, sess.memberID, digest)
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

func (m *PairingManager) pruneDiscoveryLocked(now time.Time) {
	for id, entry := range m.discovery {
		switch entry.status {
		case "pending":
			if !now.Before(entry.expiresAt) {
				delete(m.discovery, id)
			}
		case "approved", "rejected":
			if !entry.consumeDeadline.IsZero() && !now.Before(entry.consumeDeadline) {
				delete(m.discovery, id)
			}
		}
	}
}

func (e *discoveryEntry) toPendingView() PendingDiscoveryView {
	view := PendingDiscoveryView{
		Credentials:   e.credentials,
		RequestID:     e.id,
		DeviceName:    e.deviceName,
		DeviceModel:   e.deviceModel,
		DeviceModelID: e.deviceModelID,
		OSVersion:     e.osVersion,
		Platform:      e.platform,
		AppVersion:    e.appVersion,
		SASCode:       e.sasCode,
		CreatedAt:     e.createdAt.Unix(),
		ExpiresAt:     e.expiresAt.Unix(),
	}
	if e.credentials.DeviceID != "" {
		view.SASCode = ""
		view.Purpose = "cloud_credentials"
		view.CloudTarget = e.credentials.Target
	}
	return view
}

// RequestDiscoveryPairing initiates a Bonjour/LAN SAS approval request from a mobile device.
func (m *PairingManager) RequestDiscoveryPairing(
	req DiscoveryPairingRequest,
	host string,
	port int,
	desktopName string,
	familyName string,
) (DiscoveryRequestResult, error) {
	mobilePubBytes, err := decodeBase64URLRaw(req.MobilePubKey)
	if err != nil || len(mobilePubBytes) != 32 {
		return DiscoveryRequestResult{}, ErrInvalidPubKey
	}
	mobilePub, err := ecdh.X25519().NewPublicKey(mobilePubBytes)
	if err != nil {
		return DiscoveryRequestResult{}, fmt.Errorf("%w: %v", ErrInvalidPubKey, err)
	}

	host = strings.TrimSpace(host)
	if host == "" {
		host = DetectLANIP()
	}
	if port <= 0 || port > 65535 {
		return DiscoveryRequestResult{}, fmt.Errorf("invalid discovery pairing port: %d", port)
	}

	desktopPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return DiscoveryRequestResult{}, fmt.Errorf("generate x25519 key: %w", err)
	}
	sharedSecret, err := desktopPriv.ECDH(mobilePub)
	if err != nil {
		return DiscoveryRequestResult{}, fmt.Errorf("x25519 ecdh: %w", err)
	}

	idBytes := make([]byte, 12)
	if _, err := rand.Read(idBytes); err != nil {
		return DiscoveryRequestResult{}, fmt.Errorf("generate request_id: %w", err)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return DiscoveryRequestResult{}, fmt.Errorf("generate nonce: %w", err)
	}
	requestID := "req_" + hex.EncodeToString(idBytes)
	sasCode := ComputeSASCode(sharedSecret, requestID)

	deviceName := strings.TrimSpace(req.DeviceName)
	if deviceName == "" {
		deviceName = "Mobile Device"
	}
	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	if platform == "" {
		platform = "unknown"
	}

	m.mu.Lock()
	now := m.nowFn().UTC()
	m.pruneDiscoveryLocked(now)

	pendingCount := 0
	for _, entry := range m.discovery {
		if entry.status == "pending" || entry.status == "approving" {
			pendingCount++
		}
	}
	if pendingCount >= MaxPendingDiscovery {
		m.mu.Unlock()
		return DiscoveryRequestResult{}, ErrTooManyPendingDiscovery
	}

	ttl := m.discoveryTTL
	if ttl <= 0 {
		ttl = DefaultDiscoveryTTL
	}
	expiresAt := now.Add(ttl)
	m.discovery[requestID] = &discoveryEntry{
		credentials:   req.Credentials,
		id:            requestID,
		host:          host,
		port:          port,
		desktopPriv:   desktopPriv,
		mobilePub:     mobilePub,
		sharedSecret:  sharedSecret,
		nonce:         nonce,
		sasCode:       sasCode,
		deviceName:    deviceName,
		deviceModel:   strings.TrimSpace(req.DeviceModel),
		deviceModelID: strings.TrimSpace(req.DeviceModelID),
		osVersion:     strings.TrimSpace(req.OSVersion),
		platform:      platform,
		appVersion:    strings.TrimSpace(req.AppVersion),
		status:        "pending",
		createdAt:     now,
		expiresAt:     expiresAt,
	}
	m.mu.Unlock()

	return DiscoveryRequestResult{
		RequestID:     requestID,
		DesktopPubKey: base64.RawURLEncoding.EncodeToString(desktopPriv.PublicKey().Bytes()),
		Nonce:         base64.RawURLEncoding.EncodeToString(nonce),
		DesktopName:   strings.TrimSpace(desktopName),
		FamilyName:    strings.TrimSpace(familyName),
		ExpiresAt:     expiresAt.Unix(),
	}, nil
}

// ListPendingDiscovery returns all active, non-expired pending discovery requests ordered newest-first.
func (m *PairingManager) ListPendingDiscovery() []PendingDiscoveryView {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn().UTC()
	m.pruneDiscoveryLocked(now)

	out := make([]PendingDiscoveryView, 0)
	for _, entry := range m.discovery {
		if entry.status == "pending" && now.Before(entry.expiresAt) {
			out = append(out, entry.toPendingView())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].RequestID < out[j].RequestID
	})
	return out
}

// ApproveDiscovery seals a PairingGrant for requestID using HKDF-SHA256 + AES-256-GCM
// so the mobile client can pick it up via PollDiscoveryStatus.
func (m *PairingManager) ApproveDiscovery(
	requestID string,
	buildGrant func(req PendingDiscoveryView, host string, port int) (PairingGrant, error),
) (PairingGrant, error) {
	return m.approveDiscovery(requestID, false, "", buildGrant)
}

// ApproveCredentials will not create a pairing or release a bearer token.
func (m *PairingManager) ApproveCredentials(requestID, code string, resolve func(CredentialBinding) (*CloudCredentials, error)) error {
	_, err := m.approveDiscovery(requestID, true, code, func(view PendingDiscoveryView, _ string, _ int) (PairingGrant, error) {
		b := view.Credentials
		keys, err := resolve(b)
		if err != nil {
			return PairingGrant{}, err
		}
		return PairingGrant{DeviceID: b.DeviceID, FamilyID: b.FamilyID, CloudCredentials: keys}, nil
	})
	return err
}

func (m *PairingManager) approveDiscovery(requestID string, credentials bool, code string,
	buildGrant func(req PendingDiscoveryView, host string, port int) (PairingGrant, error),
) (PairingGrant, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return PairingGrant{}, ErrDiscoveryNotFound
	}

	m.mu.Lock()
	now := m.nowFn().UTC()
	entry, ok := m.discovery[requestID]
	if !ok {
		m.mu.Unlock()
		return PairingGrant{}, ErrDiscoveryNotFound
	}
	if entry.status != "pending" {
		m.mu.Unlock()
		return PairingGrant{}, ErrDiscoveryNotPending
	}
	if !now.Before(entry.expiresAt) {
		delete(m.discovery, requestID)
		m.mu.Unlock()
		return PairingGrant{}, ErrDiscoveryExpired
	}
	if (entry.credentials.DeviceID != "") != credentials {
		m.mu.Unlock()
		return PairingGrant{}, ErrDiscoveryPurpose
	}
	if credentials {
		if len(code) == 6 {
			code = code[:3] + "-" + code[3:]
		}
		if subtle.ConstantTimeCompare([]byte(code), []byte(entry.sasCode)) != 1 {
			entry.status = "rejected"
			entry.consumeDeadline = now.Add(30 * time.Second)
			m.mu.Unlock()
			return PairingGrant{}, ErrCredentialSAS
		}
	}
	entry.status = "approving"
	view := entry.toPendingView()
	host := entry.host
	port := entry.port
	shared := append([]byte(nil), entry.sharedSecret...)
	nonce := append([]byte(nil), entry.nonce...)
	m.mu.Unlock()

	grant, err := buildGrant(view, host, port)
	if err != nil {
		m.mu.Lock()
		if cur, exists := m.discovery[requestID]; exists && cur == entry && cur.status == "approving" {
			cur.status = "pending"
			if credentials {
				cur.status = "rejected"
				cur.consumeDeadline = now.Add(30 * time.Second)
			}
		}
		m.mu.Unlock()
		return PairingGrant{}, err
	}

	if grant.ProtocolVersion == 0 {
		grant.ProtocolVersion = ProtocolVersion
	}
	if grant.PairedAt == "" {
		grant.PairedAt = now.Format(time.RFC3339)
	}
	grantJSON, err := json.Marshal(grant)
	if err != nil {
		m.mu.Lock()
		delete(m.discovery, requestID)
		m.mu.Unlock()
		return PairingGrant{}, fmt.Errorf("marshal discovery grant: %w", err)
	}

	key, err := hkdf.Key(sha256.New, shared, nonce, pairingInfoPrefix+requestID, 32)
	if err != nil {
		m.mu.Lock()
		delete(m.discovery, requestID)
		m.mu.Unlock()
		return PairingGrant{}, fmt.Errorf("hkdf-sha256: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		m.mu.Lock()
		delete(m.discovery, requestID)
		m.mu.Unlock()
		return PairingGrant{}, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		m.mu.Lock()
		delete(m.discovery, requestID)
		m.mu.Unlock()
		return PairingGrant{}, fmt.Errorf("aes-gcm: %w", err)
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		m.mu.Lock()
		delete(m.discovery, requestID)
		m.mu.Unlock()
		return PairingGrant{}, fmt.Errorf("generate gcm iv: %w", err)
	}
	aad := []byte(pairingInfoPrefix + requestID)
	sealed := gcm.Seal(nil, iv, grantJSON, aad)

	m.mu.Lock()
	resolvedAt := m.nowFn().UTC()
	entry.status = "approved"
	entry.iv = base64.RawURLEncoding.EncodeToString(iv)
	entry.ciphertext = base64.RawURLEncoding.EncodeToString(sealed)
	// Keep sealed grant available until the original request expiry or at least 60s,
	// then shrink to DiscoveryApprovedRetention (15s) after the first mobile poll.
	deadline := entry.expiresAt
	if minDeadline := resolvedAt.Add(60 * time.Second); !credentials && deadline.Before(minDeadline) {
		deadline = minDeadline
	}
	entry.consumeDeadline = deadline
	m.mu.Unlock()

	return grant, nil
}

// RejectDiscovery marks a pending discovery request as rejected.
func (m *PairingManager) RejectDiscovery(requestID string) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ErrDiscoveryNotFound
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn().UTC()
	entry, ok := m.discovery[requestID]
	if !ok {
		return ErrDiscoveryNotFound
	}
	if entry.status != "pending" {
		return ErrDiscoveryNotPending
	}
	if !now.Before(entry.expiresAt) {
		delete(m.discovery, requestID)
		return ErrDiscoveryExpired
	}
	entry.status = "rejected"
	entry.consumeDeadline = now.Add(30 * time.Second)
	return nil
}

// PollDiscoveryStatus returns the current status of a discovery pairing request.
// Once approved and read, the sealed grant stays available for 15s for idempotent retries.
func (m *PairingManager) PollDiscoveryStatus(requestID string) DiscoveryStatusResponse {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return DiscoveryStatusResponse{Status: "expired"}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn().UTC()
	m.pruneDiscoveryLocked(now)

	entry, ok := m.discovery[requestID]
	if !ok {
		return DiscoveryStatusResponse{
			RequestID: requestID,
			Status:    "expired",
		}
	}

	switch entry.status {
	case "pending", "approving":
		if !now.Before(entry.expiresAt) {
			delete(m.discovery, requestID)
			return DiscoveryStatusResponse{
				RequestID: requestID,
				Status:    "expired",
			}
		}
		return DiscoveryStatusResponse{
			RequestID: requestID,
			Status:    "pending",
			ExpiresAt: entry.expiresAt.Unix(),
		}
	case "approved":
		if !entry.consumeDeadline.IsZero() && !now.Before(entry.consumeDeadline) {
			delete(m.discovery, requestID)
			return DiscoveryStatusResponse{
				RequestID: requestID,
				Status:    "expired",
			}
		}
		if entry.firstPolledAt.IsZero() {
			entry.firstPolledAt = now
			retryDeadline := now.Add(DiscoveryApprovedRetention)
			if entry.consumeDeadline.IsZero() || retryDeadline.Before(entry.consumeDeadline) {
				entry.consumeDeadline = retryDeadline
			}
		}
		return DiscoveryStatusResponse{
			RequestID:   requestID,
			Status:      "approved",
			Credentials: entry.credentials,
			IV:          entry.iv,
			Ciphertext:  entry.ciphertext,
		}
	case "rejected":
		if !entry.consumeDeadline.IsZero() && !now.Before(entry.consumeDeadline) {
			delete(m.discovery, requestID)
			return DiscoveryStatusResponse{
				RequestID: requestID,
				Status:    "expired",
			}
		}
		return DiscoveryStatusResponse{
			RequestID: requestID,
			Status:    "rejected",
		}
	default:
		delete(m.discovery, requestID)
		return DiscoveryStatusResponse{
			RequestID: requestID,
			Status:    "expired",
		}
	}
}

// DecryptDiscoveryGrant is the reference client-side decryptor for an approved discovery response.
func DecryptDiscoveryGrant(
	mobilePriv *ecdh.PrivateKey,
	reqResult DiscoveryRequestResult,
	status DiscoveryStatusResponse,
) (PairingGrant, error) {
	if status.Status != "approved" {
		return PairingGrant{}, fmt.Errorf("discovery status is %q, not approved", status.Status)
	}
	payload := PairingQRPayload{
		SessionID:     reqResult.RequestID,
		DesktopPubKey: reqResult.DesktopPubKey,
		Nonce:         reqResult.Nonce,
		ExpiresAt:     reqResult.ExpiresAt,
	}
	resp := EncryptedPairingResponse{
		SessionID:  status.RequestID,
		IV:         status.IV,
		Ciphertext: status.Ciphertext,
	}
	return DecryptPairingGrant(mobilePriv, payload, resp)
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
