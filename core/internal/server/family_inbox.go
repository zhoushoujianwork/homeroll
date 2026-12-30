package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

const inboxPolicyKey = "mobile.family.policy.v1"

type inboxPolicy struct {
	Gateway, Inbox string
	Devices        map[string]string
	// Only devices that actually received a direct share are eligible for
	// cloud import. LAN-only approvals must never expand implicitly.
	Shared   map[string]string `json:",omitempty"`
	Settings domain.ArchiveConfig
	Scope    planner.AutoScope
}
type familyInbox struct {
	mu          sync.Mutex
	offer       inboxPolicy
	ticket      string
	expires     time.Time
	cancel      context.CancelFunc
	wake        chan struct{}
	failed      bool
	lastSuccess time.Time
	queued      bool
}

func (s *Server) inboxPolicy() (inboxPolicy, error) {
	var policy inboxPolicy
	cfg, err := s.db.GetArchiveConfig()
	if err != nil || !cfg.Configured || cfg.Cloud == nil || (cfg.TargetKind != domain.ArchiveBoth && cfg.TargetKind != domain.SourceS3OSS) || validateDestinations(&cfg) != nil {
		return policy, errors.New("cloud archive unavailable")
	}
	if cfg.TargetKind == domain.ArchiveBoth {
		local := cfg
		local.TargetKind = domain.SourceLocal
		policy.Scope, err = planner.InspectAutoScope(s.db, local)
		if err != nil {
			return policy, err
		}
	}
	_, _, _, _, policy.Inbox = s.mobileStatusSnapshot()
	policy.Gateway = s.family.origin
	policy.Settings = cfg
	policy.Devices = map[string]string{}
	if s.desktopSession.required {
		if s.desktopSession.count.Load() == 0 {
			return policy, errors.New("desktop offline")
		}
		devices, err := s.db.ListMobileDevices()
		if err != nil {
			return policy, err
		}
		policy.Shared = make(map[string]string)
		for _, d := range devices {
			if !d.Revoked && d.MemberID != "" && s.db.MobileDeviceCanWrite(d) {
				policy.Devices[d.ID] = d.MemberID
				shared, err := s.hasSharedInbox(d, cfg.CloudLocation, cfg.Cloud.Region)
				if err != nil {
					return policy, err
				}
				if shared {
					policy.Shared[d.ID] = d.MemberID
				}
			}
		}
		if len(policy.Devices) == 0 {
			return policy, errors.New("no active family writers")
		}
		return policy, nil
	}
	entries, err := s.familyBindings()
	if err != nil {
		return policy, err
	}
	for id, b := range entries {
		if !b.Pending && b.Write && b.Location == cfg.CloudLocation && b.Origin == policy.Gateway {
			dev, err := s.db.GetMobileDeviceByID(id)
			if err == nil && !dev.Revoked && dev.MemberID == b.Member && s.db.MobileDeviceCanWrite(dev) {
				policy.Devices[id] = dev.MemberID
			}
		}
	}
	if len(policy.Devices) == 0 {
		return policy, errors.New("no active family writers")
	}
	return policy, nil
}

func (p inboxPolicy) matches(q inboxPolicy) bool {
	if !maps.Equal(p.Shared, q.Shared) || p.Gateway != q.Gateway || p.Inbox != q.Inbox || p.Scope != q.Scope || p.Settings.VolumeName != q.Settings.VolumeName || !sameArchiveSettings(p.Settings, q.Settings) || len(p.Devices) != len(q.Devices) {
		return false
	}
	for id, m := range p.Devices {
		if m == "" || q.Devices[id] != m {
			return false
		}
	}
	return true
}

func (s *Server) inboxDestination(p inboxPolicy) (connector.CloudSyncConfig, error) {
	cfg := cloudConnection(p.Settings.Cloud, "", "")
	var ok bool
	cfg.AccessKeyID, cfg.SecretAccessKey, ok = s.s3Store().ResolveForDestination(cfg)
	if !ok {
		return cfg, errors.New("no destination credentials")
	}
	return cfg, nil
}

func (s *Server) handleFamilyInbox(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localAutoRequest(r) {
		writeJSON(w, 403, map[string]string{"error": "local desktop required"})
		return
	}
	a := &s.family.inbox
	if r.Method == "GET" {
		raw, _, _ := s.db.GetSetting(inboxPolicyKey)
		pending := 0
		bindings, _ := s.familyBindings()
		for _, b := range bindings {
			if b.Pending {
				pending++
			}
		}
		ready := s.family.client != nil
		if s.desktopSession.required && s.desktopSession.count.Load() > 0 {
			cfg, err := s.db.GetArchiveConfig()
			ready = err == nil && cfg.Configured && cfg.Cloud != nil && (cfg.TargetKind == domain.ArchiveBoth || cfg.TargetKind == domain.SourceS3OSS)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		status := map[string]any{"ready": ready, "enabled": raw != "", "running": a.cancel != nil || a.queued, "failed": a.failed, "pending_revocations": pending}
		if !a.lastSuccess.IsZero() && raw != "" {
			status["last_success_at"] = a.lastSuccess.UTC()
		}
		writeJSON(w, 200, status)
		return
	}
	var req struct {
		Action  string `json:"action"`
		ID      string `json:"preview_id"`
		Confirm bool   `json:"confirm"`
	}
	if !decodeReview(w, r, &req) {
		return
	}
	fail := func() { writeJSON(w, 409, map[string]string{"error": "family inbox not ready"}) }
	if req.Action == "disable" && req.Confirm {
		a.mu.Lock()
		defer a.mu.Unlock()
		if s.db.SetSetting(inboxPolicyKey, "") != nil {
			fail()
			return
		}
		a.ticket = ""
		a.failed = false
		a.lastSuccess = time.Time{}
		a.queued = false
		if a.cancel != nil {
			a.cancel()
		}
		writeJSON(w, 200, map[string]bool{"enabled": false})
		return
	}
	if !s.desktopSession.required && s.family.client == nil {
		fail()
		return
	}
	p, err := s.inboxPolicy()
	if err != nil {
		fail()
		return
	}
	switch req.Action {
	case "check":
		// Never promote a preview to permission. Recheck the saved approval both
		// here and in the worker, in case the target changes while queued.
		a.mu.Lock()
		defer a.mu.Unlock()
		raw, _, err := s.db.GetSetting(inboxPolicyKey)
		if !req.Confirm || req.ID != "" || a.cancel != nil || a.queued || a.wake == nil || err != nil || raw == "" || len(s.ioSem) > 0 {
			fail()
			return
		}
		if !p.approvedBy(raw) {
			a.failed = true
			fail()
			return
		}
		a.queueLocked()
		writeJSON(w, http.StatusAccepted, map[string]bool{"queued": true})
	case "preview":
		dest, err := s.inboxDestination(p)
		if err != nil {
			fail()
			return
		}
		var count int
		var bytes int64
		err = s.visitFamilyInbox(r.Context(), p, dest, func(_ ledger.MobileDevice, obj connector.FamilyObject, _ string) error {
			count++
			bytes += obj.Size
			return nil
		})
		if err != nil {
			fail()
			return
		}
		reps, err := s.familyReplicas(p)
		if err != nil {
			fail()
			return
		}
		for _, rep := range reps {
			count++
			bytes += rep.SizeBytes
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.offer = p
		a.ticket = rand.Text()
		a.expires = time.Now().Add(10 * time.Minute)
		writeJSON(w, 200, map[string]any{"preview_id": a.ticket, "devices": len(p.Devices), "shared_devices": len(p.Shared), "count": count, "bytes": bytes, "target": p.Settings.CloudLocation, "local": p.Settings.TargetLocation})
	case "enable":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.cancel != nil || !req.Confirm || req.ID == "" || req.ID != a.ticket || time.Now().After(a.expires) || !a.offer.matches(p) {
			fail()
			return
		}
		raw, err := json.Marshal(p)
		if err != nil || s.db.SetSetting(inboxPolicyKey, string(raw)) != nil {
			fail()
			return
		}
		a.ticket = ""
		a.failed = false
		a.lastSuccess = time.Time{}
		a.queueLocked()
		writeJSON(w, 200, map[string]bool{"enabled": true})
	default:
		fail()
	}
}

func (p inboxPolicy) approvedBy(raw string) bool {
	var approved inboxPolicy
	return json.Unmarshal([]byte(raw), &approved) == nil && approved.matches(p)
}

// The buffered signal only wakes the worker. The flag remains set until
// the worker takes ownership under the same lock as the HTTP handler.
func (a *familyInbox) queueLocked() {
	a.queued = true
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (s *Server) visitFamilyInbox(ctx context.Context, p inboxPolicy, c connector.CloudSyncConfig, visit func(ledger.MobileDevice, connector.FamilyObject, string) error) error {
	remote := p.Devices
	if p.Gateway == "" {
		remote = p.Shared
	}
	for id, member := range remote {
		if member == "" || p.Devices[id] != member {
			return errors.New("invalid family inbox scope")
		}
		dev, err := s.db.GetMobileDeviceByID(id)
		if err != nil || dev.Revoked || dev.MemberID != member || !s.db.MobileDeviceCanWrite(dev) {
			return errors.New("device changed")
		}
		err = connector.ListFamilyInbox(ctx, c, member, id, func(o connector.FamilyObject) error {
			mark := fmt.Sprintf("family.received.%x", sha256.Sum256([]byte(p.Settings.CloudLocation+"\n"+o.Key+"\n"+o.ETag)))
			if _, ok, err := s.db.GetSetting(mark); err != nil || ok {
				return err
			}
			blocked, err := s.db.MobileLocalMarked(ctx, dev.FamilyID, o.SHA)
			if err != nil || blocked {
				return err
			}
			return visit(dev, o, mark)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Adapter for the shared, streaming ingest path. No loopback bearer or phone
// impersonation is required. The server verifies the digest before dedupe.
type inboxResponse struct {
	headers http.Header
	status  int
}

func (w *inboxResponse) WriteHeader(n int)           { w.status = n }
func (w *inboxResponse) Write(b []byte) (int, error) { return len(b), nil }
func (w *inboxResponse) Header() http.Header         { return w.headers }

func (s *Server) importFamilyInbox(ctx context.Context, p inboxPolicy, c connector.CloudSyncConfig) error {
	return s.visitFamilyInbox(ctx, p, c, func(dev ledger.MobileDevice, o connector.FamilyObject, mark string) error {
		body, err := connector.OpenFamilyObject(ctx, c, o)
		if err != nil {
			return err
		}
		defer body.Close()
		req, err := http.NewRequestWithContext(ctx, "POST", "/api/v1/mobile/ingest", body)
		if err != nil {
			return err
		}
		req.ContentLength = o.Size
		req.Header.Set("X-HomeRoll-Filename", url.PathEscape(o.Name))
		req.Header.Set("X-HomeRoll-SHA256", o.SHA)
		w := &inboxResponse{headers: make(http.Header)}
		s.ingestFromDevice(w, req, dev)
		if w.status != 200 && w.status != 201 {
			return fmt.Errorf("family inbox verification failed (%d)", w.status)
		}
		return s.db.SetSetting(mark, "verified")
	})
}

func (s *Server) familyReplicas(p inboxPolicy) (map[string]domain.Replica, error) {
	out := map[string]domain.Replica{}
	for id := range p.Devices {
		reps, err := s.db.ListActiveMobileInboxReplicas(p.Inbox, id)
		if err != nil {
			return nil, err
		}
		for _, rep := range reps {
			out[rep.ID] = rep
		}
	}
	return out, nil
}

var errFamilyArchiveBusy = errors.New("family archive busy")

func (s *Server) archiveFamilyInbox(ctx context.Context, p inboxPolicy, c connector.CloudSyncConfig) error {
	select {
	case s.ioSem <- struct{}{}:
		defer func() { <-s.ioSem }()
	default:
		return errFamilyArchiveBusy
	}
	s.archiveScope.RLock()
	defer s.archiveScope.RUnlock()
	current, err := s.inboxPolicy()
	if err != nil || !p.matches(current) {
		return errors.New("family scope changed")
	}
	reps, err := s.familyReplicas(p)
	if err != nil {
		return err
	}
	if len(reps) == 0 {
		c.FamilyDevices = p.Devices
		return connector.RefreshFamilyIndex(ctx, s.db, c)
	}
	plans, err := planner.BuildArchiveTargets(s.db, p.Settings)
	if err != nil {
		return err
	}
	c.FamilyDevices = p.Devices
	var selected []domain.SyncPlan
	var targets []hruntime.ArchiveTarget
	for _, plan := range plans {
		var items []domain.SyncPlanItem
		for _, it := range plan.Items {
			rep, ok := reps[it.ReplicaID]
			backfill := plan.TargetKind == domain.SourceS3OSS && it.Reason == "local_archive_backfill" && ledger.ArchiveOriginalPath(p.Settings.TargetLocation, it.SourceURI)
			if !ok || (!backfill && rep.URI != it.SourceURI) || rep.AssetID != it.AssetID || it.TargetRelPath == "" {
				continue
			}
			switch it.Action {
			case domain.ActionArchiveCopy, domain.ActionArchiveCompress, domain.ActionQuarantine:
				items = append(items, it)
			}
		}
		if len(items) == 0 {
			continue
		}
		plan.Items = items
		plan.TotalItems = len(items)
		selected = append(selected, plan)
		targets = append(targets, hruntime.ArchiveTarget{TargetKind: string(plan.TargetKind), TargetLocation: plan.TargetLocation, TotalItems: len(items), Status: "pending"})
	}
	if len(selected) == 0 {
		return connector.RefreshFamilyIndex(ctx, s.db, c)
	}
	preview := &archivePreview{ID: selected[0].ID, Plans: selected, settings: p.Settings}
	job, jctx, busy := s.hub.StartJobWithProgress("archive_align", "家庭手机归档", "archive-targets", func(j *hruntime.ScanJob) { j.PlanID = preview.ID; updateTargets(j, targets) })
	if busy {
		return errFamilyArchiveBusy
	}
	combined, cancel := context.WithCancel(jctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	status, err := s.executeArchive(planner.WithAutoReserve(combined, defaultReserve, connector.VolumeSpaceForPath), job.ID, preview, targets, c, false, nil)
	if err != nil {
		return err
	}
	if status != hruntime.JobCompleted {
		return context.Canceled
	}
	return nil
}
func (s *Server) runFamilyInbox(ctx context.Context) {
	a := &s.family.inbox
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		a.mu.Lock()
		a.queued = false
		select {
		case <-a.wake:
		default:
		}
		raw, _, err := s.db.GetSetting(inboxPolicyKey)
		run, cancel := context.WithCancel(ctx)
		if raw != "" {
			a.cancel = cancel
		}
		a.mu.Unlock()
		if raw != "" && err == nil {
			var current inboxPolicy
			current, err = s.inboxPolicy()
			if err == nil && !current.approvedBy(raw) {
				err = errors.New("scope changed")
			}
			if err == nil {
				var dest connector.CloudSyncConfig
				dest, err = s.inboxDestination(current)
				if err == nil {
					pullErr := s.importFamilyInbox(run, current, dest)
					if run.Err() == nil {
						err = s.archiveFamilyInbox(run, current, dest)
						if pullErr != nil {
							err = errors.Join(pullErr, err)
						}
					}
				}
			}
		}
		a.mu.Lock()
		if run.Err() == nil && raw != "" {
			a.failed = err != nil && err != errFamilyArchiveBusy
			if err == nil {
				a.lastSuccess = time.Now().UTC()
			}
		}
		a.cancel = nil
		cancel()
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		case <-ticker.C:
		}
	}
}
