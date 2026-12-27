package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/version"
)

const (
	DefaultReleaseFeedURL = "https://github.com/zhoushoujianwork/homeroll/releases/latest/download/latest.json"

	PhaseIdle        = "idle"
	PhaseDisabled    = "disabled"
	PhaseChecking    = "checking"
	PhaseUpToDate    = "up_to_date"
	PhaseAvailable   = "available"
	PhaseDownloading = "downloading"
	PhaseVerifying   = "verifying"
	PhaseReady       = "ready"
	PhaseInstalling  = "installing"
	PhaseError       = "error"

	ErrCodeUntrustedURL        = "untrusted_url"
	ErrCodeWrongChannel        = "wrong_channel"
	ErrCodeIncompatibleOS      = "incompatible_os"
	ErrCodeUnsupportedPlatform = "unsupported_platform"
	ErrCodeInvalidSignature    = "invalid_signature"
	ErrCodeChecksumMismatch    = "checksum_mismatch"
	ErrCodeOffline             = "offline"
	ErrCodeFeedError           = "feed_error"
	ErrCodeDownloadError       = "download_error"

	settingAutoCheck       = "updater.auto_check"
	settingAutoDownload    = "updater.auto_download"
	settingFeedURL         = "updater.feed_url"
	settingDeferredVersion = "updater.deferred_version"
)

// FeedPlatform describes a downloadable platform update artifact in an UpdateFeed.
type FeedPlatform struct {
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// UpdateFeed represents a signed HomeRoll release feed document.
type UpdateFeed struct {
	Version   string                  `json:"version"`
	Build     int                     `json:"build"`
	Channel   string                  `json:"channel"`
	PubDate   string                  `json:"pub_date"`
	MinOS     string                  `json:"min_os"`
	Notes     []string                `json:"notes"`
	Platforms map[string]FeedPlatform `json:"platforms"`
}

// UnmarshalJSON accepts `notes` as either a JSON string array or a single newline-separated string.
func (f *UpdateFeed) UnmarshalJSON(data []byte) error {
	var raw struct {
		Version   string                  `json:"version"`
		Build     int                     `json:"build"`
		Channel   string                  `json:"channel"`
		PubDate   string                  `json:"pub_date"`
		MinOS     string                  `json:"min_os"`
		Notes     json.RawMessage         `json:"notes"`
		Platforms map[string]FeedPlatform `json:"platforms"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.Version = raw.Version
	f.Build = raw.Build
	f.Channel = raw.Channel
	f.PubDate = raw.PubDate
	f.MinOS = raw.MinOS
	f.Platforms = raw.Platforms
	f.Notes = parseFeedNotes(raw.Notes)
	return nil
}

func parseFeedNotes(raw json.RawMessage) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []string{}
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		lines := strings.Split(single, "\n")
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			s := strings.TrimSpace(line)
			s = strings.TrimLeft(s, "-*• ")
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return []string{}
}

// State is the single-source updater state serialized over HTTP, SSE, and MCP.
type State struct {
	InstalledVersion      string   `json:"installed_version"`
	InstalledBuild        int      `json:"installed_build"`
	Channel               string   `json:"channel"`
	Prerelease            bool     `json:"prerelease"`
	BundleID              string   `json:"bundle_id,omitempty"`
	Phase                 string   `json:"phase"`
	TargetVersion         string   `json:"target_version,omitempty"`
	TargetBuild           int      `json:"target_build,omitempty"`
	TargetChannel         string   `json:"target_channel,omitempty"`
	TargetMinOS           string   `json:"target_min_os,omitempty"`
	TargetPubDate         string   `json:"target_pub_date,omitempty"`
	ReleaseNotes          []string `json:"release_notes"`
	InstalledReleaseNotes []string `json:"installed_release_notes"`
	Progress              int      `json:"progress"`
	DownloadedBytes       int64    `json:"downloaded_bytes"`
	TotalBytes            int64    `json:"total_bytes"`
	StagedArtifactPath    string   `json:"staged_artifact_path,omitempty"`
	StagedSHA256          string   `json:"staged_sha256,omitempty"`
	InstallOnQuit         bool     `json:"install_on_quit"`
	DeferredVersion       string   `json:"deferred_version,omitempty"`
	AutoCheck             bool     `json:"auto_check"`
	AutoDownload          bool     `json:"auto_download"`
	FeedURL               string   `json:"feed_url"`
	Error                 string   `json:"error,omitempty"`
	ErrorCode             string   `json:"error_code,omitempty"`
	LastCheckedAt         string   `json:"last_checked_at,omitempty"`
	CheckCount            int      `json:"check_count"`
}

// ConfigPatch updates runtime metadata, feed settings, and user updater preferences.
type ConfigPatch struct {
	InstalledVersion      *string  `json:"installed_version"`
	InstalledBuild        *int     `json:"installed_build"`
	Channel               *string  `json:"channel"`
	Prerelease            *bool    `json:"prerelease"`
	BundleID              *string  `json:"bundle_id"`
	OSVersion             *string  `json:"os_version"`
	Platform              *string  `json:"platform"`
	AutoCheck             *bool    `json:"auto_check"`
	AutoDownload          *bool    `json:"auto_download"`
	FeedURL               *string  `json:"feed_url"`
	PublicKey             *string  `json:"public_key"`
	InstalledReleaseNotes []string `json:"installed_release_notes"`
}

// CheckOptions controls how an update check executes.
type CheckOptions struct {
	Manual bool `json:"manual"`
	Force  bool `json:"force"`
}

// Options configures a new updater Manager.
type Options struct {
	InstalledVersion      string
	InstalledBuild        int
	Channel               string
	BundleID              string
	OSVersion             string
	Platform              string
	FeedURL               string
	PublicKey             string
	StagingDir            string
	InstalledReleaseNotes []string
	HTTPClient            *http.Client
	OnChange              func(State)
}

type inflightCheck struct {
	done chan struct{}
	res  State
}

type inflightDownload struct {
	done chan struct{}
	res  State
	err  error
}

// Manager coordinates coalesced update checks, verified artifact downloads, and persisted preferences.
type Manager struct {
	mu              sync.Mutex
	db              *ledger.DB
	state           State
	customFeedURL   string
	osVersion       string
	platform        string
	publicKey       string
	stagingDir      string
	httpClient      *http.Client
	onChange        func(State)
	pendingFeed     *UpdateFeed
	pendingPlatform *FeedPlatform
	checkInflight   *inflightCheck
	dlInflight      *inflightDownload
}

// DefaultPlatform maps runtime.GOOS and runtime.GOARCH to HomeRoll feed platform keys.
func DefaultPlatform() string {
	arch := runtime.GOARCH
	switch arch {
	case "arm64":
		arch = "aarch64"
	case "amd64":
		arch = "x86_64"
	}
	return runtime.GOOS + "-" + arch
}

// DetectOSVersion returns the host OS version string (e.g. macOS productVersion) when available.
func DetectOSVersion() string {
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("sw_vers", "-productVersion").Output()
		if err == nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				return s
			}
		}
		return version.MinMacOS
	}
	return ""
}

// ValidateURL enforces HTTPS for remote URLs while allowing http://127.0.0.1 and http://localhost for local test feeds.
func ValidateURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("empty URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("malformed URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("URL host is required")
	}
	if scheme == "https" {
		return nil
	}
	if scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return nil
	}
	return fmt.Errorf("untrusted URL %q: only https:// or local http://127.0.0.1 / http://localhost URLs are allowed", rawURL)
}

func newSecureHTTPClient(base *http.Client) *http.Client {
	var client http.Client
	if base != nil {
		client = *base
	} else {
		client = http.Client{Timeout: 60 * time.Second}
	}
	origRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := ValidateURL(req.URL.String()); err != nil {
			return &VerificationError{Code: ErrCodeUntrustedURL, Message: err.Error()}
		}
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		if origRedirect != nil {
			return origRedirect(req, via)
		}
		return nil
	}
	return &client
}

// NewManager creates an updater Manager initialized from compiled version info and optional persisted settings.
func NewManager(db *ledger.DB, opts Options) *Manager {
	installedVer := strings.TrimSpace(opts.InstalledVersion)
	if installedVer == "" {
		installedVer = version.Version
	}
	installedBuild := opts.InstalledBuild
	if installedBuild <= 0 {
		installedBuild = version.BuildNumber()
	}
	channel := strings.ToLower(strings.TrimSpace(opts.Channel))
	if channel == "" {
		channel = strings.ToLower(strings.TrimSpace(version.Channel))
	}
	if channel == "" {
		channel = "release"
	}

	notes := opts.InstalledReleaseNotes
	if len(notes) == 0 {
		notes = make([]string, len(version.ReleaseNotes))
		copy(notes, version.ReleaseNotes)
	} else {
		cp := make([]string, len(notes))
		copy(cp, notes)
		notes = cp
	}

	osVer := strings.TrimSpace(opts.OSVersion)
	if osVer == "" {
		osVer = DetectOSVersion()
	}
	plat := strings.TrimSpace(opts.Platform)
	if plat == "" {
		plat = DefaultPlatform()
	}
	pubKey := strings.TrimSpace(opts.PublicKey)
	if pubKey == "" {
		pubKey = strings.TrimSpace(DefaultPublicKey)
	}
	stagingDir := strings.TrimSpace(opts.StagingDir)
	if stagingDir == "" {
		stagingDir = filepath.Join(os.TempDir(), "homeroll-updates")
	}

	m := &Manager{
		db:            db,
		customFeedURL: strings.TrimSpace(opts.FeedURL),
		osVersion:     osVer,
		platform:      plat,
		publicKey:     pubKey,
		stagingDir:    stagingDir,
		httpClient:    newSecureHTTPClient(opts.HTTPClient),
		onChange:      opts.OnChange,
		state: State{
			InstalledVersion:      installedVer,
			InstalledBuild:        installedBuild,
			Channel:               channel,
			Prerelease:            version.IsPrerelease(installedVer, channel),
			BundleID:              strings.TrimSpace(opts.BundleID),
			Phase:                 PhaseIdle,
			ReleaseNotes:          []string{},
			InstalledReleaseNotes: notes,
			AutoCheck:             true,
			AutoDownload:          false,
		},
	}

	// Load persisted settings from SQLite if available.
	if db != nil {
		if v, ok, err := db.GetSetting(settingAutoCheck); err == nil && ok {
			if b, err := strconv.ParseBool(v); err == nil {
				m.state.AutoCheck = b
			}
		}
		if v, ok, err := db.GetSetting(settingAutoDownload); err == nil && ok {
			if b, err := strconv.ParseBool(v); err == nil {
				m.state.AutoDownload = b
			}
		}
		if m.customFeedURL == "" {
			if v, ok, err := db.GetSetting(settingFeedURL); err == nil && ok {
				m.customFeedURL = strings.TrimSpace(v)
			}
		}
		if v, ok, err := db.GetSetting(settingDeferredVersion); err == nil && ok {
			m.state.DeferredVersion = strings.TrimSpace(v)
		}
	}

	m.recomputeFeedAndPhaseLocked(false)
	return m
}

// SetOnChange sets or replaces the state change callback.
func (m *Manager) SetOnChange(fn func(State)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func (m *Manager) recomputeFeedAndPhaseLocked(preserveActive bool) {
	if m.customFeedURL != "" {
		m.state.FeedURL = m.customFeedURL
	} else if m.state.Channel == "release" {
		m.state.FeedURL = DefaultReleaseFeedURL
	} else {
		m.state.FeedURL = ""
	}

	if m.state.Channel == "dev" && strings.TrimSpace(m.state.FeedURL) == "" {
		m.state.Phase = PhaseDisabled
		m.state.Error = ""
		m.state.ErrorCode = ""
		return
	}
	if !preserveActive || m.state.Phase == PhaseDisabled || m.state.Phase == "" {
		m.state.Phase = PhaseIdle
	}
}

func (m *Manager) snapshotLocked() State {
	st := m.state
	st.ReleaseNotes = cloneStrings(m.state.ReleaseNotes)
	st.InstalledReleaseNotes = cloneStrings(m.state.InstalledReleaseNotes)
	return st
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func (m *Manager) notify(st State) {
	m.mu.Lock()
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

// State returns a thread-safe snapshot of the current updater state.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// Configure updates runtime app metadata, verification keys, feed URL, and user preferences.
func (m *Manager) Configure(patch ConfigPatch) (State, error) {
	m.mu.Lock()
	versionOrChannelChanged := false
	if patch.InstalledVersion != nil && strings.TrimSpace(*patch.InstalledVersion) != "" {
		m.state.InstalledVersion = strings.TrimSpace(*patch.InstalledVersion)
		versionOrChannelChanged = true
	}
	if patch.InstalledBuild != nil && *patch.InstalledBuild > 0 {
		m.state.InstalledBuild = *patch.InstalledBuild
	}
	if patch.Channel != nil && strings.TrimSpace(*patch.Channel) != "" {
		m.state.Channel = strings.ToLower(strings.TrimSpace(*patch.Channel))
		versionOrChannelChanged = true
	}
	if patch.Prerelease != nil {
		m.state.Prerelease = *patch.Prerelease
	} else if versionOrChannelChanged {
		m.state.Prerelease = version.IsPrerelease(m.state.InstalledVersion, m.state.Channel)
	}
	if patch.BundleID != nil {
		m.state.BundleID = strings.TrimSpace(*patch.BundleID)
	}
	if patch.OSVersion != nil {
		m.osVersion = strings.TrimSpace(*patch.OSVersion)
	}
	if patch.Platform != nil && strings.TrimSpace(*patch.Platform) != "" {
		m.platform = strings.TrimSpace(*patch.Platform)
	}
	if patch.PublicKey != nil {
		m.publicKey = strings.TrimSpace(*patch.PublicKey)
	}
	if patch.InstalledReleaseNotes != nil {
		m.state.InstalledReleaseNotes = cloneStrings(patch.InstalledReleaseNotes)
	}
	if patch.AutoCheck != nil {
		m.state.AutoCheck = *patch.AutoCheck
		if m.db != nil {
			_ = m.db.SetSetting(settingAutoCheck, strconv.FormatBool(m.state.AutoCheck))
		}
	}
	if patch.AutoDownload != nil {
		m.state.AutoDownload = *patch.AutoDownload
		if m.db != nil {
			_ = m.db.SetSetting(settingAutoDownload, strconv.FormatBool(m.state.AutoDownload))
		}
	}
	if patch.FeedURL != nil {
		m.customFeedURL = strings.TrimSpace(*patch.FeedURL)
		if m.db != nil {
			_ = m.db.SetSetting(settingFeedURL, m.customFeedURL)
		}
	}

	m.recomputeFeedAndPhaseLocked(true)
	st := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(st)
	return st, nil
}

// Check queries the configured update feed with in-flight coalescing across concurrent callers.
func (m *Manager) Check(ctx context.Context, opts CheckOptions) State {
	m.mu.Lock()
	if m.checkInflight != nil {
		call := m.checkInflight
		m.mu.Unlock()
		select {
		case <-call.done:
			return call.res
		case <-ctx.Done():
			return m.State()
		}
	}

	if m.state.Phase == PhaseDownloading || m.state.Phase == PhaseVerifying || m.state.Phase == PhaseInstalling {
		st := m.snapshotLocked()
		m.mu.Unlock()
		return st
	}

	if !opts.Manual && !m.state.AutoCheck {
		st := m.snapshotLocked()
		m.mu.Unlock()
		return st
	}

	if m.state.Channel == "dev" && strings.TrimSpace(m.state.FeedURL) == "" {
		m.state.Phase = PhaseDisabled
		m.state.Error = ""
		m.state.ErrorCode = ""
		st := m.snapshotLocked()
		m.mu.Unlock()
		m.notify(st)
		return st
	}

	call := &inflightCheck{done: make(chan struct{})}
	m.checkInflight = call
	m.state.Phase = PhaseChecking
	m.state.Error = ""
	m.state.ErrorCode = ""
	m.state.CheckCount++

	feedURL := m.state.FeedURL
	installedVer := m.state.InstalledVersion
	installedBuild := m.state.InstalledBuild
	installedChannel := m.state.Channel
	osVer := m.osVersion
	platform := m.platform
	checkingSnap := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(checkingSnap)

	// Perform network fetch and validation outside the mutex.
	fetchCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res := m.executeCheck(fetchCtx, feedURL, installedVer, installedBuild, installedChannel, osVer, platform, opts.Force)

	m.mu.Lock()
	now := time.Now().UTC().Format(time.RFC3339)
	m.state.LastCheckedAt = now
	m.applyCheckOutcomeLocked(res)

	shouldAutoDownload := !opts.Manual && m.state.AutoDownload && m.state.Phase == PhaseAvailable
	var autoDL *inflightDownload
	if shouldAutoDownload {
		autoDL = m.beginDownloadLocked()
	}

	finalSnap := m.snapshotLocked()
	call.res = finalSnap
	m.checkInflight = nil
	close(call.done)
	m.mu.Unlock()

	m.notify(finalSnap)

	if autoDL != nil {
		go m.runDownload(autoDL)
	}
	return finalSnap
}

type checkOutcome struct {
	phase     string
	errCode   string
	errMsg    string
	feed      *UpdateFeed
	platform  *FeedPlatform
	keepReady bool
}

func (m *Manager) executeCheck(ctx context.Context, feedURL, installedVer string, installedBuild int, installedChannel, osVer, platform string, force bool) checkOutcome {
	if err := ValidateURL(feedURL); err != nil {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeUntrustedURL,
			errMsg:  err.Error(),
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeFeedError,
			errMsg:  fmt.Sprintf("build feed request: %v", err),
		}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", fmt.Sprintf("HomeRoll/%s (%s)", installedVer, platform))

	resp, err := m.httpClient.Do(req)
	if err != nil {
		var ve *VerificationError
		if errors.As(err, &ve) {
			return checkOutcome{phase: PhaseError, errCode: ve.Code, errMsg: ve.Message}
		}
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeOffline,
			errMsg:  fmt.Sprintf("unable to reach update feed: %v", err),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeFeedError,
			errMsg:  fmt.Sprintf("update feed returned HTTP %d", resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeOffline,
			errMsg:  fmt.Sprintf("read update feed: %v", err),
		}
	}

	var feed UpdateFeed
	if err := json.Unmarshal(body, &feed); err != nil {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeFeedError,
			errMsg:  fmt.Sprintf("parse update feed JSON: %v", err),
		}
	}

	feedChannel := strings.ToLower(strings.TrimSpace(feed.Channel))
	if feedChannel == "" || feedChannel != strings.ToLower(strings.TrimSpace(installedChannel)) {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeWrongChannel,
			errMsg:  fmt.Sprintf("feed channel %q does not match installed channel %q", feed.Channel, installedChannel),
		}
	}

	newer, err := IsNewerVersion(feed.Version, feed.Build, installedVer, installedBuild)
	if err != nil {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeFeedError,
			errMsg:  fmt.Sprintf("invalid feed version %q: %v", feed.Version, err),
		}
	}
	if !newer {
		return checkOutcome{
			phase: PhaseUpToDate,
			feed:  &feed,
		}
	}

	if !IsOSCompatible(osVer, feed.MinOS) {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeIncompatibleOS,
			errMsg:  fmt.Sprintf("update %s requires OS %s or newer (current OS: %s)", feed.Version, feed.MinOS, osVer),
			feed:    &feed,
		}
	}

	plat, ok := feed.Platforms[platform]
	if !ok || strings.TrimSpace(plat.URL) == "" {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeUnsupportedPlatform,
			errMsg:  fmt.Sprintf("update %s does not include an artifact for platform %s", feed.Version, platform),
			feed:    &feed,
		}
	}

	if err := ValidateURL(plat.URL); err != nil {
		return checkOutcome{
			phase:   PhaseError,
			errCode: ErrCodeUntrustedURL,
			errMsg:  err.Error(),
			feed:    &feed,
		}
	}

	// Preserve already-verified staged artifact if identical unless force=true.
	keepReady := false
	if !force {
		m.mu.Lock()
		if m.state.StagedArtifactPath != "" &&
			m.state.TargetVersion == feed.Version &&
			m.state.TargetBuild == feed.Build &&
			strings.EqualFold(m.state.StagedSHA256, plat.SHA256) {
			if _, statErr := os.Stat(m.state.StagedArtifactPath); statErr == nil {
				keepReady = true
			}
		}
		m.mu.Unlock()
	}

	platCopy := plat
	return checkOutcome{
		phase:     PhaseAvailable,
		feed:      &feed,
		platform:  &platCopy,
		keepReady: keepReady,
	}
}

func (m *Manager) applyCheckOutcomeLocked(res checkOutcome) {
	switch res.phase {
	case PhaseUpToDate:
		m.state.Phase = PhaseUpToDate
		m.state.TargetVersion = ""
		m.state.TargetBuild = 0
		m.state.TargetChannel = ""
		m.state.TargetMinOS = ""
		m.state.TargetPubDate = ""
		m.state.ReleaseNotes = []string{}
		m.state.Progress = 0
		m.state.DownloadedBytes = 0
		m.state.TotalBytes = 0
		m.state.Error = ""
		m.state.ErrorCode = ""
		m.pendingFeed = nil
		m.pendingPlatform = nil

	case PhaseAvailable:
		m.pendingFeed = res.feed
		m.pendingPlatform = res.platform
		m.state.TargetVersion = res.feed.Version
		m.state.TargetBuild = res.feed.Build
		m.state.TargetChannel = strings.ToLower(strings.TrimSpace(res.feed.Channel))
		m.state.TargetMinOS = res.feed.MinOS
		m.state.TargetPubDate = res.feed.PubDate
		m.state.ReleaseNotes = cloneStrings(res.feed.Notes)
		m.state.TotalBytes = res.platform.Size
		m.state.Error = ""
		m.state.ErrorCode = ""
		if res.keepReady {
			m.state.Phase = PhaseReady
			m.state.Progress = 100
			m.state.DownloadedBytes = res.platform.Size
		} else {
			m.state.Phase = PhaseAvailable
			m.state.Progress = 0
			m.state.DownloadedBytes = 0
			m.state.StagedArtifactPath = ""
			m.state.StagedSHA256 = ""
			m.state.InstallOnQuit = false
		}

	default:
		m.state.Phase = PhaseError
		m.state.Error = res.errMsg
		m.state.ErrorCode = res.errCode
		if res.feed != nil && res.errCode == ErrCodeIncompatibleOS {
			m.state.TargetVersion = res.feed.Version
			m.state.TargetBuild = res.feed.Build
			m.state.TargetChannel = strings.ToLower(strings.TrimSpace(res.feed.Channel))
			m.state.TargetMinOS = res.feed.MinOS
			m.state.TargetPubDate = res.feed.PubDate
			m.state.ReleaseNotes = cloneStrings(res.feed.Notes)
		}
	}
}

// StartDownload starts downloading and verifying the available update asynchronously (coalescing duplicates).
func (m *Manager) StartDownload() (State, error) {
	m.mu.Lock()
	if m.dlInflight != nil {
		st := m.snapshotLocked()
		m.mu.Unlock()
		return st, nil
	}
	if m.state.Phase == PhaseReady && m.state.StagedArtifactPath != "" {
		if _, err := os.Stat(m.state.StagedArtifactPath); err == nil {
			st := m.snapshotLocked()
			m.mu.Unlock()
			return st, nil
		}
	}
	if m.pendingFeed == nil || m.pendingPlatform == nil {
		st := m.snapshotLocked()
		m.mu.Unlock()
		return st, fmt.Errorf("no available update to download")
	}

	dl := m.beginDownloadLocked()
	st := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(st)
	go m.runDownload(dl)
	return st, nil
}

// Download downloads and verifies the available update, waiting until completion (coalesced if already running).
func (m *Manager) Download(ctx context.Context) (State, error) {
	m.mu.Lock()
	if m.dlInflight != nil {
		dl := m.dlInflight
		m.mu.Unlock()
		select {
		case <-dl.done:
			return dl.res, dl.err
		case <-ctx.Done():
			return m.State(), ctx.Err()
		}
	}
	if m.state.Phase == PhaseReady && m.state.StagedArtifactPath != "" {
		if _, err := os.Stat(m.state.StagedArtifactPath); err == nil {
			st := m.snapshotLocked()
			m.mu.Unlock()
			return st, nil
		}
	}
	if m.pendingFeed == nil || m.pendingPlatform == nil {
		st := m.snapshotLocked()
		m.mu.Unlock()
		return st, fmt.Errorf("no available update to download")
	}

	dl := m.beginDownloadLocked()
	st := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(st)
	go m.runDownload(dl)

	select {
	case <-dl.done:
		return dl.res, dl.err
	case <-ctx.Done():
		return m.State(), ctx.Err()
	}
}

// WaitDownload waits for any in-flight download (such as one triggered by auto_download) to complete.
func (m *Manager) WaitDownload(ctx context.Context) (State, error) {
	m.mu.Lock()
	dl := m.dlInflight
	st := m.snapshotLocked()
	m.mu.Unlock()
	if dl == nil {
		return st, nil
	}
	select {
	case <-dl.done:
		return dl.res, dl.err
	case <-ctx.Done():
		return m.State(), ctx.Err()
	}
}

func (m *Manager) beginDownloadLocked() *inflightDownload {
	dl := &inflightDownload{done: make(chan struct{})}
	m.dlInflight = dl
	m.state.Phase = PhaseDownloading
	m.state.Progress = 0
	m.state.DownloadedBytes = 0
	if m.pendingPlatform != nil {
		m.state.TotalBytes = m.pendingPlatform.Size
	}
	m.state.Error = ""
	m.state.ErrorCode = ""
	return dl
}

func (m *Manager) runDownload(dl *inflightDownload) {
	m.mu.Lock()
	feed := m.pendingFeed
	plat := m.pendingPlatform
	platformKey := m.platform
	pubKey := m.publicKey
	stagingDir := m.stagingDir
	installedVer := m.state.InstalledVersion
	m.mu.Unlock()

	failDownload := func(code, msg string, retErr error) {
		m.mu.Lock()
		m.state.Phase = PhaseError
		m.state.ErrorCode = code
		m.state.Error = msg
		m.state.Progress = 0
		m.state.DownloadedBytes = 0
		m.state.StagedArtifactPath = ""
		m.state.StagedSHA256 = ""
		m.state.InstallOnQuit = false
		st := m.snapshotLocked()
		dl.res = st
		dl.err = retErr
		m.dlInflight = nil
		close(dl.done)
		m.mu.Unlock()
		m.notify(st)
	}

	if feed == nil || plat == nil {
		err := fmt.Errorf("no pending update artifact")
		failDownload(ErrCodeDownloadError, err.Error(), err)
		return
	}
	if err := ValidateURL(plat.URL); err != nil {
		failDownload(ErrCodeUntrustedURL, err.Error(), err)
		return
	}
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		failDownload(ErrCodeDownloadError, fmt.Sprintf("create update staging dir: %v", err), err)
		return
	}

	tmpFile, err := os.CreateTemp(stagingDir, "homeroll-update-*.part")
	if err != nil {
		failDownload(ErrCodeDownloadError, fmt.Sprintf("create temp update file: %v", err), err)
		return
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	dlCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, plat.URL, nil)
	if err != nil {
		_ = tmpFile.Close()
		failDownload(ErrCodeDownloadError, fmt.Sprintf("build download request: %v", err), err)
		return
	}
	req.Header.Set("User-Agent", fmt.Sprintf("HomeRoll/%s (%s)", installedVer, platformKey))

	resp, err := m.httpClient.Do(req)
	if err != nil {
		_ = tmpFile.Close()
		var ve *VerificationError
		if errors.As(err, &ve) {
			failDownload(ve.Code, ve.Message, ve)
			return
		}
		failDownload(ErrCodeOffline, fmt.Sprintf("download failed: %v", err), err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_ = tmpFile.Close()
		err := fmt.Errorf("artifact download returned HTTP %d", resp.StatusCode)
		failDownload(ErrCodeDownloadError, err.Error(), err)
		return
	}

	totalBytes := plat.Size
	if totalBytes <= 0 && resp.ContentLength > 0 {
		totalBytes = resp.ContentLength
	}

	buf := make([]byte, 32*1024)
	var downloaded int64
	lastPct := -1
	lastEmit := time.Time{}

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := tmpFile.Write(buf[:n]); wErr != nil {
				_ = tmpFile.Close()
				failDownload(ErrCodeDownloadError, fmt.Sprintf("write update artifact: %v", wErr), wErr)
				return
			}
			downloaded += int64(n)
			pct := 0
			if totalBytes > 0 {
				pct = int((downloaded * 100) / totalBytes)
				if pct > 100 {
					pct = 100
				}
			}
			if pct != lastPct && (pct == 100 || lastPct < 0 || pct-lastPct >= 5 || time.Since(lastEmit) >= 150*time.Millisecond) {
				lastPct = pct
				lastEmit = time.Now()
				m.mu.Lock()
				m.state.DownloadedBytes = downloaded
				m.state.TotalBytes = totalBytes
				m.state.Progress = pct
				progSnap := m.snapshotLocked()
				m.mu.Unlock()
				m.notify(progSnap)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = tmpFile.Close()
			failDownload(ErrCodeOffline, fmt.Sprintf("download interrupted: %v", readErr), readErr)
			return
		}
	}

	if err := tmpFile.Close(); err != nil {
		failDownload(ErrCodeDownloadError, fmt.Sprintf("close downloaded artifact: %v", err), err)
		return
	}

	// Transition to verifying phase.
	m.mu.Lock()
	m.state.Phase = PhaseVerifying
	m.state.DownloadedBytes = downloaded
	if totalBytes > 0 {
		m.state.TotalBytes = totalBytes
	} else {
		m.state.TotalBytes = downloaded
	}
	m.state.Progress = 100
	verifySnap := m.snapshotLocked()
	m.mu.Unlock()
	m.notify(verifySnap)

	if err := VerifyArtifact(pubKey, tmpPath, feed.Version, feed.Build, feed.Channel, platformKey, plat.SHA256, plat.Size, plat.Signature); err != nil {
		_ = os.Remove(tmpPath)
		cleanupTmp = false
		code := ErrCodeInvalidSignature
		var ve *VerificationError
		if errors.As(err, &ve) {
			code = ve.Code
		}
		failDownload(code, err.Error(), err)
		return
	}

	finalName := safeArtifactFilename(plat.URL, feed.Version, feed.Build)
	finalPath := filepath.Join(stagingDir, finalName)
	_ = os.Remove(finalPath)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		failDownload(ErrCodeDownloadError, fmt.Sprintf("stage verified artifact: %v", err), err)
		return
	}
	cleanupTmp = false

	m.mu.Lock()
	m.state.Phase = PhaseReady
	m.state.Progress = 100
	m.state.DownloadedBytes = downloaded
	if plat.Size > 0 {
		m.state.TotalBytes = plat.Size
	} else {
		m.state.TotalBytes = downloaded
	}
	m.state.StagedArtifactPath = finalPath
	m.state.StagedSHA256 = strings.ToLower(strings.TrimSpace(plat.SHA256))
	m.state.Error = ""
	m.state.ErrorCode = ""
	readySnap := m.snapshotLocked()
	dl.res = readySnap
	dl.err = nil
	m.dlInflight = nil
	close(dl.done)
	m.mu.Unlock()

	m.notify(readySnap)
}

func safeArtifactFilename(rawURL, ver string, build int) string {
	base := ""
	if u, err := url.Parse(rawURL); err == nil {
		base = filepath.Base(u.Path)
	}
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == "/" || strings.Contains(base, "..") {
		base = "update.bin"
	}
	safeVer := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, ver)
	return fmt.Sprintf("homeroll-%s-b%d-%s", safeVer, build, base)
}

// Defer marks a version as deferred ("稍后提醒") without discarding available/ready state.
func (m *Manager) Defer(ver string) State {
	m.mu.Lock()
	target := strings.TrimSpace(ver)
	if target == "" {
		target = m.state.TargetVersion
	}
	m.state.DeferredVersion = target
	if m.db != nil {
		_ = m.db.SetSetting(settingDeferredVersion, target)
	}
	st := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(st)
	return st
}

// SetInstallOnQuit toggles deferred installation on app quit when a verified update is ready.
func (m *Manager) SetInstallOnQuit(enabled bool) (State, error) {
	m.mu.Lock()
	if enabled && m.state.Phase != PhaseReady {
		st := m.snapshotLocked()
		m.mu.Unlock()
		return st, fmt.Errorf("install_on_quit requires a verified ready update (current phase: %s)", st.Phase)
	}
	m.state.InstallOnQuit = enabled
	st := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(st)
	return st, nil
}

// ResetError clears an error state back to idle (or disabled on dev without a custom feed).
func (m *Manager) ResetError() State {
	m.mu.Lock()
	if m.state.Phase == PhaseError {
		m.state.Error = ""
		m.state.ErrorCode = ""
		if m.state.Channel == "dev" && strings.TrimSpace(m.state.FeedURL) == "" {
			m.state.Phase = PhaseDisabled
		} else {
			m.state.Phase = PhaseIdle
		}
	}
	st := m.snapshotLocked()
	m.mu.Unlock()

	m.notify(st)
	return st
}
