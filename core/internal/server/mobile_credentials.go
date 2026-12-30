package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mobile"
)

// Bind to the trusted device row and archive settings, never the request body.
func (s *Server) mobileCloudBinding(dev ledger.MobileDevice) (mobile.CredentialBinding, connector.CloudSyncConfig, bool) {
	cfg, err := s.db.GetArchiveConfig()
	if err != nil || !cfg.Configured || cfg.Cloud == nil || (cfg.TargetKind != domain.SourceS3OSS && cfg.TargetKind != domain.ArchiveBoth) {
		return mobile.CredentialBinding{}, connector.CloudSyncConfig{}, false
	}
	dest := cloudConnection(cfg.Cloud, "", "")
	location, err := connector.ArchiveS3Location(dest)
	if err != nil || location != cfg.CloudLocation {
		return mobile.CredentialBinding{}, connector.CloudSyncConfig{}, false
	}
	return mobile.CredentialBinding{DeviceID: dev.ID, FamilyID: dev.FamilyID, Location: location, Region: dest.Region, Target: strings.TrimSuffix(dest.Bucket+"/"+dest.Prefix, "/")}, dest, true
}

func (s *Server) currentMobileCloud(binding mobile.CredentialBinding) (connector.CloudSyncConfig, bool) {
	dev, err := s.db.GetMobileDeviceByID(binding.DeviceID)
	if err != nil || dev.MemberID != "" || s.family.origin != "" || dev.Revoked || !s.db.MobileDeviceCanWrite(dev) {
		return connector.CloudSyncConfig{}, false
	}
	current, dest, ok := s.mobileCloudBinding(dev)
	return dest, ok && current == binding
}

// Only dereference the vault after the desktop user confirms the phone's SAS.
func (s *Server) resolveMobileCredentials(binding mobile.CredentialBinding) (*mobile.CloudCredentials, error) {
	dest, ok := s.currentMobileCloud(binding)
	if !ok {
		return nil, errors.New("配对或云归档目标已变化，请重新申请")
	}
	id, secret, ok := s.s3Store().ResolveForDestination(dest)
	if !ok {
		return nil, errors.New("请先在桌面保存当前云归档目标的凭证，再重新申请")
	}
	return &mobile.CloudCredentials{Endpoint: dest.Endpoint, Region: dest.Region, Bucket: dest.Bucket, Prefix: dest.Prefix, PathStyle: dest.PathStyle, AccessKeyID: id, SecretAccessKey: secret}, nil
}

func (s *Server) handleMobileCredentialRequest(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authorizeMobileWrite(w, r)
	if !ok {
		return
	}
	if dev.MemberID != "" || s.family.origin != "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请在家庭电脑上选择共享云端凭证并重新邀请此设备。"})
		return
	}
	var req struct {
		MobilePubKey string `json:"mobile_pubkey"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid json body"})
		return
	}
	binding, _, ok := s.mobileCloudBinding(dev)
	if !ok {
		writeJSON(w, 409, map[string]string{"error": "请先在桌面配置云归档"})
		return
	}
	s.startMobileDiscovery(w, mobile.DiscoveryPairingRequest{
		MobilePubKey: req.MobilePubKey, Credentials: binding, DeviceName: dev.Name, DeviceModel: dev.DeviceModel,
		DeviceModelID: dev.DeviceModelID, OSVersion: dev.OSVersion, Platform: dev.Platform, AppVersion: dev.AppVersion,
	})
}

// Read the actual destination and current vault contents twice, at issue and
// redemption. Neither the invitation nor its session stores a copy of the keys.
func (s *Server) sharedInvitationCredentials(dev ledger.MobileDevice) (connector.CloudSyncConfig, *mobile.CloudCredentials, *[sha256.Size]byte) {
	if dev.MemberID == "" || dev.Revoked || s.family.origin != "" || !s.db.MobileDeviceCanWrite(dev) {
		return connector.CloudSyncConfig{}, nil, nil
	}
	_, dest, ok := s.mobileCloudBinding(dev)
	if !ok || !strings.HasPrefix(dest.Endpoint, "https://") {
		return connector.CloudSyncConfig{}, nil, nil
	}
	id, secret, ok := s.s3Store().ResolveForDestination(dest)
	if !ok {
		return connector.CloudSyncConfig{}, nil, nil
	}
	cred := &mobile.CloudCredentials{Endpoint: dest.Endpoint, Region: dest.Region, Bucket: dest.Bucket, Prefix: dest.Prefix, PathStyle: dest.PathStyle, AccessKeyID: id, SecretAccessKey: secret}
	data, err := json.Marshal(cred)
	if err != nil {
		return connector.CloudSyncConfig{}, nil, nil
	}
	digest := sha256.Sum256(data)
	return dest, cred, &digest
}

func (s *Server) redeemSharedInvitation(dev ledger.MobileDevice, digest *[sha256.Size]byte) *mobile.CloudCredentials {
	s.archiveScope.RLock()
	defer s.archiveScope.RUnlock()
	dest, cred, current := s.sharedInvitationCredentials(dev)
	if current == nil || subtle.ConstantTimeCompare(current[:], digest[:]) != 1 || s.recordSharedCloud(dev, dest) != nil {
		return nil
	}
	return cred
}
