package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
)

// Only destination and revocation metadata are persisted. Never store the
// gateway administrator secret, device bearer or its hash in app_settings.
const familySetting = "mobile.family.access.v1"

type familyBinding struct {
	Origin   string
	Member   string
	Location string
	Write    bool
	Pending  bool
}
type familyService struct {
	inbox         familyInbox
	mu            sync.Mutex
	origin, admin string
	client        *http.Client
	cancel        context.CancelFunc
	wg            sync.WaitGroup
}

func (s *Server) startFamilyService() {
	f := &s.family
	f.origin = strings.TrimRight(strings.TrimSpace(os.Getenv("ROLLMORI_GATEWAY_URL")), "/")
	u, err := url.Parse(f.origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || f.origin != "https://"+u.Host {
		f.origin = ""
		return
	}
	// Read a locally provisioned owner-only file. Do not expose the secret
	// through process arguments, environment passed to child helpers or HTTP.
	file := os.Getenv("ROLLMORI_GATEWAY_ADMIN_FILE")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 || info.Mode().Perm()&0077 != 0 {
		return
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return
	}
	f.admin = strings.TrimSpace(string(raw))
	if len(f.admin) < 32 {
		return
	}
	f.client = &http.Client{Timeout: 6 * time.Second, CheckRedirect: noFamilyRedirect}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.inbox.wake = make(chan struct{}, 1)
	f.wg.Add(2)
	go func() { defer f.wg.Done(); s.runFamilyInbox(ctx) }()
	go func() {
		defer f.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			s.reconcileFamily(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
func noFamilyRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func (f *familyService) close() {
	if f.cancel != nil {
		f.cancel()
		f.wg.Wait()
	}
}

func (f *familyService) post(ctx context.Context, route string, body any) bool {
	if f.client == nil {
		return false
	}
	data, err := json.Marshal(body)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "POST", f.origin+route, bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+f.admin)
	resp, err := f.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 204
}
func (s *Server) familyBindings() (map[string]familyBinding, error) {
	raw, ok, err := s.db.GetSetting(familySetting)
	if err != nil {
		return nil, err
	}
	m := map[string]familyBinding{}
	if ok && (json.Unmarshal([]byte(raw), &m) != nil || m == nil) {
		return nil, errors.New("invalid family grant registry")
	}
	return m, nil
}
func (s *Server) saveBindings(m map[string]familyBinding) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.db.SetSetting(familySetting, string(b))
}

// Called inside the serialized invitation exchange. A missing gateway must
// never turn a family invitation into a request for the desktop's S3 key.
func (s *Server) grantFamily(ctx context.Context, dev ledger.MobileDevice, supported bool) *mobile.FamilyAccess {
	f := &s.family
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := s.familyBindings()
	if err != nil {
		return nil
	}
	if old, ok := m[dev.ID]; ok {
		if !s.revokeFamilyLocked(ctx, m, dev.ID, old) {
			return nil
		}
	}
	if !supported || dev.MemberID == "" || f.client == nil {
		return nil
	}
	current, err := s.db.GetMobileDeviceByID(dev.ID)
	if err != nil || current.Revoked || current.MemberID != dev.MemberID {
		return nil
	}
	binding, cfg, ok := s.mobileCloudBinding(current)
	if !ok {
		return nil
	}
	token, err := mobile.GenerateBearerToken()
	if err != nil {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	write := s.db.MobileDeviceCanWrite(current)
	entry := familyBinding{Origin: f.origin, Member: current.MemberID, Location: binding.Location, Write: write, Pending: true}
	// Persist intent first so even a lost response or process crash can be revoked.
	m[dev.ID] = entry
	if s.saveBindings(m) != nil {
		return nil
	}
	if !f.post(ctx, "/v1/grant", map[string]any{
		"device_id": dev.ID, "member_id": dev.MemberID, "family_id": dev.FamilyID, "can_upload": write,
		"token_hash": hex.EncodeToString(sum[:]), "endpoint": cfg.Endpoint, "bucket": cfg.Bucket,
		"region": cfg.Region, "prefix": cfg.Prefix, "path_style": cfg.PathStyle,
	}) {
		return nil
	}
	entry.Pending = false
	m[dev.ID] = entry
	if s.saveBindings(m) != nil {
		return nil
	}
	return &mobile.FamilyAccess{URL: f.origin, Token: token, DeviceID: dev.ID, MemberID: dev.MemberID, CanUpload: write}
}

func (s *Server) revokeFamilyLocked(ctx context.Context, m map[string]familyBinding, id string, b familyBinding) bool {
	b.Pending = true
	m[id] = b
	if s.saveBindings(m) != nil || s.family.origin != b.Origin || !s.family.post(ctx, "/v1/revoke", map[string]string{"device_id": id}) {
		return false
	}
	delete(m, id)
	return s.saveBindings(m) == nil
}

func (s *Server) revokeFamily(ctx context.Context, id string) bool {
	s.family.mu.Lock()
	defer s.family.mu.Unlock()
	m, err := s.familyBindings()
	if err != nil {
		return false
	}
	b, ok := m[id]
	return !ok || s.revokeFamilyLocked(ctx, m, id, b)
}

func (s *Server) reconcileFamily(ctx context.Context) {
	s.family.mu.Lock()
	defer s.family.mu.Unlock()
	m, err := s.familyBindings()
	if err != nil {
		return
	}
	for id, b := range m {
		if ctx.Err() != nil {
			return
		}
		dev, err := s.db.GetMobileDeviceByID(id)
		binding, _, ok := s.mobileCloudBinding(dev)
		exists, _ := s.db.MobilePairingMemberExists(b.Member)
		if b.Pending || err != nil || dev.Revoked || !exists || !ok || b.Member != dev.MemberID || binding.Location != b.Location || b.Write != s.db.MobileDeviceCanWrite(dev) {
			s.revokeFamilyLocked(ctx, m, id, b)
		}
	}
}
