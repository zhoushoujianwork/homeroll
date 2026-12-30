package server

import (
	"encoding/json"
	"errors"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

// This records which remote inbox to include in a future desktop preview.
// It is neither an OSS authorization nor a copy of the credentials.
type sharedInboxBinding struct {
	Family, Member, Location, Region string
}

const sharedInboxPrefix = "mobile.shared-inbox.v1."

func (s *Server) recordSharedCloud(dev ledger.MobileDevice, cfg connector.CloudSyncConfig) error {
	loc, err := connector.ArchiveS3Location(cfg)
	if err != nil {
		return err
	}
	current, err := s.db.GetMobileDeviceByID(dev.ID)
	if err != nil || current.Revoked || current.MemberID == "" || current.MemberID != dev.MemberID || current.FamilyID != dev.FamilyID || !s.db.MobileDeviceCanWrite(current) {
		return errors.New("family writer unavailable")
	}
	binding, _, ok := s.mobileCloudBinding(current)
	if !ok || binding.Location != loc || binding.Region != cfg.Region {
		return errors.New("archive destination changed")
	}
	data, err := json.Marshal(sharedInboxBinding{dev.FamilyID, dev.MemberID, loc, cfg.Region})
	if err != nil {
		return err
	}
	return s.db.SetSetting(sharedInboxPrefix+dev.ID, string(data))
}

func (s *Server) hasSharedInbox(dev ledger.MobileDevice, location, region string) (bool, error) {
	raw, ok, err := s.db.GetSetting(sharedInboxPrefix + dev.ID)
	if err != nil || !ok {
		return false, err
	}
	var binding sharedInboxBinding
	if err = json.Unmarshal([]byte(raw), &binding); err != nil {
		return false, err
	}
	return binding == (sharedInboxBinding{dev.FamilyID, dev.MemberID, location, region}), nil
}
