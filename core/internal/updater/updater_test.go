package updater_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
	"github.com/zhoushoujianwork/rollmori/core/internal/version"
)

func ptrStr(s string) *string { return &s }
func ptrInt(n int) *int       { return &n }
func ptrBool(b bool) *bool    { return &b }

type signedArtifactFixture struct {
	KeyPair   updater.KeyPair
	Payload   []byte
	SHA256    string
	Size      int64
	Signature string
	Version   string
	Build     int
	Channel   string
	Platform  string
}

func makeSignedArtifact(t *testing.T, ver string, build int, channel, platform string, payload []byte) signedArtifactFixture {
	t.Helper()
	kp, err := updater.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	artPath := filepath.Join(t.TempDir(), fmt.Sprintf("RollMori-%s.dmg", ver))
	if err := os.WriteFile(artPath, payload, 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	sha, sz, sig, err := updater.SignArtifact(kp.PrivateKey, artPath, ver, build, channel, platform)
	if err != nil {
		t.Fatalf("SignArtifact: %v", err)
	}
	return signedArtifactFixture{
		KeyPair:   kp,
		Payload:   payload,
		SHA256:    sha,
		Size:      sz,
		Signature: sig,
		Version:   ver,
		Build:     build,
		Channel:   channel,
		Platform:  platform,
	}
}

func TestSemVerAndOSComparison(t *testing.T) {
	cases := []struct {
		candVer   string
		candBuild int
		instVer   string
		instBuild int
		wantNewer bool
	}{
		{"0.9.1", 10, "0.9.0", 9, true},
		{"0.9.0", 10, "0.9.0", 9, true},
		{"0.9.0", 9, "0.9.0", 9, false},
		{"0.9.0", 8, "0.9.0", 9, false},
		{"0.8.9", 99, "0.9.0", 9, false},
		{"0.9.0", 9, "0.9.0-beta.1", 9, true},
		{"0.9.0-beta.2", 9, "0.9.0-beta.1", 9, true},
		{"0.9.0-beta.1", 9, "0.9.0", 9, false},
	}
	for _, tc := range cases {
		got, err := updater.IsNewerVersion(tc.candVer, tc.candBuild, tc.instVer, tc.instBuild)
		if err != nil {
			t.Fatalf("IsNewerVersion(%+v): %v", tc, err)
		}
		if got != tc.wantNewer {
			t.Fatalf("IsNewerVersion(%s b%d vs %s b%d) = %v, want %v", tc.candVer, tc.candBuild, tc.instVer, tc.instBuild, got, tc.wantNewer)
		}
	}

	if !updater.IsOSCompatible("14.6.1", "13.0") {
		t.Fatalf("expected 14.6.1 >= 13.0")
	}
	if !updater.IsOSCompatible("13.0", "13.0") {
		t.Fatalf("expected 13.0 >= 13.0")
	}
	if updater.IsOSCompatible("12.6", "13.0") {
		t.Fatalf("expected 12.6 < 13.0")
	}
	if !version.IsPrerelease("0.9.0-beta.1", "release") {
		t.Fatalf("expected prerelease semver to report true")
	}
	if !version.IsPrerelease("0.9.0", "dev") {
		t.Fatalf("expected dev channel to report prerelease=true")
	}
	if version.IsPrerelease("0.9.0", "release") {
		t.Fatalf("expected release channel stable semver to report prerelease=false")
	}
}

func TestUpdateFeedNotesStringAndArrayUnmarshal(t *testing.T) {
	rawStr := `{"version":"0.9.1","build":10,"channel":"release","min_os":"13.0","notes":"- Line 1\n- Line 2\n","platforms":{}}`
	var f1 updater.UpdateFeed
	if err := json.Unmarshal([]byte(rawStr), &f1); err != nil {
		t.Fatalf("unmarshal string notes: %v", err)
	}
	if len(f1.Notes) != 2 || f1.Notes[0] != "Line 1" || f1.Notes[1] != "Line 2" {
		t.Fatalf("unexpected parsed string notes: %+v", f1.Notes)
	}

	rawArr := `{"version":"0.9.1","build":10,"channel":"release","min_os":"13.0","notes":["Item A","Item B"],"platforms":{}}`
	var f2 updater.UpdateFeed
	if err := json.Unmarshal([]byte(rawArr), &f2); err != nil {
		t.Fatalf("unmarshal array notes: %v", err)
	}
	if len(f2.Notes) != 2 || f2.Notes[0] != "Item A" || f2.Notes[1] != "Item B" {
		t.Fatalf("unexpected parsed array notes: %+v", f2.Notes)
	}
}

func TestUpdaterCurrentVersionUpToDate(t *testing.T) {
	platform := "darwin-aarch64"
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.0",
			Build:   9,
			Channel: "release",
			MinOS:   "13.0",
			Notes:   []string{"Current build"},
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 10, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseUpToDate {
		t.Fatalf("expected phase=up_to_date, got %+v", st)
	}
	if st.LastCheckedAt == "" || st.CheckCount != 1 {
		t.Fatalf("expected check metadata populated, got %+v", st)
	}
}

func TestUpdaterNewerSemVerDownloadAndVerifyReady(t *testing.T) {
	platform := "darwin-aarch64"
	payload := []byte("signed-homeroll-release-0.9.1-dmg-bytes-" + strings.Repeat("A", 4096))
	fix := makeSignedArtifact(t, "0.9.1", 10, "release", platform, payload)

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
				Version: fix.Version,
				Build:   fix.Build,
				Channel: fix.Channel,
				PubDate: "2026-12-27T10:00:00Z",
				MinOS:   "13.0",
				Notes:   []string{"Fix A", "Feature B"},
				Platforms: map[string]updater.FeedPlatform{
					platform: {
						URL:       ts.URL + "/RollMori-0.9.1.dmg",
						Size:      fix.Size,
						SHA256:    fix.SHA256,
						Signature: fix.Signature,
					},
				},
			})
		case "/RollMori-0.9.1.dmg":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	var observedPhases []string
	var phaseMu sync.Mutex
	staging := t.TempDir()
	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		PublicKey:        fix.KeyPair.PublicKey,
		StagingDir:       staging,
		OnChange: func(st updater.State) {
			phaseMu.Lock()
			observedPhases = append(observedPhases, st.Phase)
			phaseMu.Unlock()
		},
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseAvailable || st.TargetVersion != "0.9.1" || st.TargetBuild != 10 {
		t.Fatalf("expected available 0.9.1 b10, got %+v", st)
	}
	if len(st.ReleaseNotes) != 2 {
		t.Fatalf("expected 2 release notes, got %+v", st.ReleaseNotes)
	}

	dlState, err := mgr.Download(context.Background())
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if dlState.Phase != updater.PhaseReady || dlState.Progress != 100 || dlState.StagedSHA256 != fix.SHA256 {
		t.Fatalf("expected ready state after verified download, got %+v", dlState)
	}
	if dlState.StagedArtifactPath == "" {
		t.Fatalf("expected staged artifact path")
	}
	gotBytes, err := os.ReadFile(dlState.StagedArtifactPath)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("staged artifact mismatch: err=%v len=%d", err, len(gotBytes))
	}

	phaseMu.Lock()
	phasesJoined := strings.Join(observedPhases, ",")
	phaseMu.Unlock()
	for _, want := range []string{updater.PhaseChecking, updater.PhaseAvailable, updater.PhaseDownloading, updater.PhaseVerifying, updater.PhaseReady} {
		if !strings.Contains(phasesJoined, want) {
			t.Fatalf("expected phase %q in observed sequence %q", want, phasesJoined)
		}
	}
}

func TestUpdaterSameSemVerHigherBuildAvailable(t *testing.T) {
	platform := "darwin-aarch64"
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.0",
			Build:   10,
			Channel: "release",
			MinOS:   "13.0",
			Notes:   []string{"Build 10 hotfix"},
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 128, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseAvailable || st.TargetBuild != 10 {
		t.Fatalf("expected higher build 10 to be available, got %+v", st)
	}
}

func TestUpdaterOlderVersionNeverDowngrades(t *testing.T) {
	platform := "darwin-aarch64"
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.8.9",
			Build:   99,
			Channel: "release",
			MinOS:   "13.0",
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 128, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseUpToDate {
		t.Fatalf("expected older version to stay up_to_date, got %+v", st)
	}
}

func TestUpdaterWrongChannelRejected(t *testing.T) {
	platform := "darwin-aarch64"
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.5",
			Build:   15,
			Channel: "dev",
			MinOS:   "13.0",
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 128, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseError || st.ErrorCode != updater.ErrCodeWrongChannel {
		t.Fatalf("expected wrong_channel error, got %+v", st)
	}
}

func TestUpdaterIncompatibleOSRejected(t *testing.T) {
	platform := "darwin-aarch64"
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "1.0.0",
			Build:   20,
			Channel: "release",
			MinOS:   "99.0",
			Notes:   []string{"Requires future macOS"},
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 128, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseError || st.ErrorCode != updater.ErrCodeIncompatibleOS {
		t.Fatalf("expected incompatible_os error, got %+v", st)
	}
}

func TestUpdaterInvalidSignatureRejectedAndTempCleaned(t *testing.T) {
	platform := "darwin-aarch64"
	payload := []byte("valid-payload-wrong-signature")
	fix := makeSignedArtifact(t, "0.9.2", 11, "release", platform, payload)
	otherKP, err := updater.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
				Version: fix.Version,
				Build:   fix.Build,
				Channel: fix.Channel,
				MinOS:   "13.0",
				Platforms: map[string]updater.FeedPlatform{
					platform: {
						URL:       ts.URL + "/RollMori.dmg",
						Size:      fix.Size,
						SHA256:    fix.SHA256,
						Signature: fix.Signature, // signed by fix.KeyPair, verified against otherKP!
					},
				},
			})
		case "/RollMori.dmg":
			_, _ = w.Write(payload)
		}
	}))
	defer ts.Close()

	staging := t.TempDir()
	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		PublicKey:        otherKP.PublicKey,
		StagingDir:       staging,
	})

	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseAvailable {
		t.Fatalf("expected available before download, got %+v", st)
	}
	dlState, err := mgr.Download(context.Background())
	if err == nil {
		t.Fatalf("expected invalid signature error")
	}
	if dlState.Phase != updater.PhaseError || dlState.ErrorCode != updater.ErrCodeInvalidSignature {
		t.Fatalf("expected invalid_signature error state, got %+v", dlState)
	}
	if dlState.StagedArtifactPath != "" {
		t.Fatalf("expected empty staged artifact path on failure, got %q", dlState.StagedArtifactPath)
	}
	entries, _ := os.ReadDir(staging)
	if len(entries) != 0 {
		t.Fatalf("expected temp file deleted immediately on invalid signature, leftover: %+v", entries)
	}
}

func TestUpdaterChecksumMismatchRejectedAndTempCleaned(t *testing.T) {
	platform := "darwin-aarch64"
	origPayload := []byte("original-artifact-payload")
	tamperedPayload := []byte("tampered-artifact-payload")
	fix := makeSignedArtifact(t, "0.9.2", 11, "release", platform, origPayload)

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
				Version: fix.Version,
				Build:   fix.Build,
				Channel: fix.Channel,
				MinOS:   "13.0",
				Platforms: map[string]updater.FeedPlatform{
					platform: {
						URL:       ts.URL + "/RollMori.dmg",
						Size:      fix.Size,
						SHA256:    fix.SHA256,
						Signature: fix.Signature,
					},
				},
			})
		case "/RollMori.dmg":
			_, _ = w.Write(tamperedPayload)
		}
	}))
	defer ts.Close()

	staging := t.TempDir()
	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		PublicKey:        fix.KeyPair.PublicKey,
		StagingDir:       staging,
	})

	_ = mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	dlState, err := mgr.Download(context.Background())
	if err == nil {
		t.Fatalf("expected checksum mismatch error")
	}
	if dlState.Phase != updater.PhaseError || dlState.ErrorCode != updater.ErrCodeChecksumMismatch {
		t.Fatalf("expected checksum_mismatch error state, got %+v", dlState)
	}
	entries, _ := os.ReadDir(staging)
	if len(entries) != 0 {
		t.Fatalf("expected temp file deleted immediately on checksum mismatch, leftover: %+v", entries)
	}
}

func TestUpdaterOfflineAndHTTP503Recovery(t *testing.T) {
	platform := "darwin-aarch64"
	var healthy atomic.Bool
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("service unavailable"))
			return
		}
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.3",
			Build:   12,
			Channel: "release",
			MinOS:   "13.0",
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 100, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	// 1. HTTP 503 fails gracefully preserving installed metadata
	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseError || st.ErrorCode != updater.ErrCodeFeedError {
		t.Fatalf("expected feed_error on 503, got %+v", st)
	}
	if st.InstalledVersion != "0.9.0" || st.InstalledBuild != 9 {
		t.Fatalf("installed version/build must be preserved on error: %+v", st)
	}

	// 2. Retry when server recovers -> cleanly transitions to available
	healthy.Store(true)
	st2 := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st2.Phase != updater.PhaseAvailable || st2.TargetVersion != "0.9.3" || st2.Error != "" || st2.ErrorCode != "" {
		t.Fatalf("expected clean recovery to available, got %+v", st2)
	}

	// 3. Offline (closed server) -> error_code: offline
	ts.Close()
	st3 := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st3.Phase != updater.PhaseError || st3.ErrorCode != updater.ErrCodeOffline {
		t.Fatalf("expected offline error when server unreachable, got %+v", st3)
	}
	resetSt := mgr.ResetError()
	if resetSt.Phase != updater.PhaseIdle || resetSt.Error != "" || resetSt.ErrorCode != "" {
		t.Fatalf("expected ResetError -> idle, got %+v", resetSt)
	}
}

func TestUpdaterCoalescesConcurrentChecks(t *testing.T) {
	platform := "darwin-aarch64"
	var hits atomic.Int32
	gate := make(chan struct{})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-gate
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.4",
			Build:   14,
			Channel: "release",
			MinOS:   "13.0",
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/app.dmg", Size: 256, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          ts.URL + "/latest.json",
		StagingDir:       t.TempDir(),
	})

	const workers = 6
	results := make([]updater.State, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		idx := i
		go func() {
			defer wg.Done()
			results[idx] = mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
		}()
	}

	// Wait briefly so all goroutines coalesce on the single in-flight check.
	time.Sleep(60 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 HTTP feed fetch for %d concurrent checks, got %d", workers, got)
	}
	for i, st := range results {
		if st.Phase != updater.PhaseAvailable || st.TargetVersion != "0.9.4" {
			t.Fatalf("worker %d got unexpected state: %+v", i, st)
		}
	}
}

func TestUpdaterDevChannelDisabledAndTestFeedOverride(t *testing.T) {
	platform := "darwin-aarch64"
	var hits atomic.Int32
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.1-dev.1",
			Build:   12,
			Channel: "dev",
			MinOS:   "13.0",
			Platforms: map[string]updater.FeedPlatform{
				platform: {URL: ts.URL + "/dev.dmg", Size: 64, SHA256: "abc", Signature: "sig"},
			},
		})
	}))
	defer ts.Close()

	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0-dev.1",
		InstalledBuild:   9,
		Channel:          "dev",
		OSVersion:        "14.5",
		Platform:         platform,
		StagingDir:       t.TempDir(),
	})

	initSt := mgr.State()
	if initSt.Phase != updater.PhaseDisabled || initSt.FeedURL != "" || !initSt.Prerelease {
		t.Fatalf("expected dev channel without feed URL to be disabled, got %+v", initSt)
	}
	checkedSt := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if checkedSt.Phase != updater.PhaseDisabled || hits.Load() != 0 {
		t.Fatalf("expected disabled dev check to perform no HTTP request, got %+v hits=%d", checkedSt, hits.Load())
	}

	// Configure explicit localhost test feed -> enables checking cleanly
	cfgSt, err := mgr.Configure(updater.ConfigPatch{FeedURL: ptrStr(ts.URL + "/latest.json")})
	if err != nil {
		t.Fatalf("Configure dev test feed: %v", err)
	}
	if cfgSt.Phase != updater.PhaseIdle || cfgSt.FeedURL != ts.URL+"/latest.json" {
		t.Fatalf("expected dev channel with explicit feed URL to transition to idle, got %+v", cfgSt)
	}
	availSt := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if availSt.Phase != updater.PhaseAvailable || availSt.TargetVersion != "0.9.1-dev.1" || hits.Load() != 1 {
		t.Fatalf("expected dev channel test feed check to succeed, got %+v hits=%d", availSt, hits.Load())
	}
}

func TestUpdaterPreferencesAutoCheckAutoDownloadDeferInstallOnQuitAndPersistence(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	platform := "darwin-aarch64"
	payload := []byte("auto-download-verified-payload")
	fix := makeSignedArtifact(t, "0.9.5", 15, "release", platform, payload)

	var feedHits atomic.Int32
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			feedHits.Add(1)
			_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
				Version: fix.Version,
				Build:   fix.Build,
				Channel: fix.Channel,
				MinOS:   "13.0",
				Notes:   []string{"Auto download test"},
				Platforms: map[string]updater.FeedPlatform{
					platform: {
						URL:       ts.URL + "/RollMori-0.9.5.dmg",
						Size:      fix.Size,
						SHA256:    fix.SHA256,
						Signature: fix.Signature,
					},
				},
			})
		case "/RollMori-0.9.5.dmg":
			_, _ = w.Write(payload)
		}
	}))
	defer ts.Close()

	mgr := updater.NewManager(db, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		PublicKey:        fix.KeyPair.PublicKey,
		StagingDir:       filepath.Join(tmp, "staging"),
	})

	// 1. Disable auto_check -> background check must NOT hit server
	_, err = mgr.Configure(updater.ConfigPatch{
		AutoCheck:    ptrBool(false),
		AutoDownload: ptrBool(false),
		FeedURL:      ptrStr(ts.URL + "/latest.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	bgSt := mgr.Check(context.Background(), updater.CheckOptions{Manual: false})
	if feedHits.Load() != 0 || bgSt.Phase != updater.PhaseIdle {
		t.Fatalf("expected auto_check=false to skip background check, hits=%d state=%+v", feedHits.Load(), bgSt)
	}

	// 2. Manual check still works even with auto_check=false, and stops at available
	manSt := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if feedHits.Load() != 1 || manSt.Phase != updater.PhaseAvailable {
		t.Fatalf("expected manual check -> available, hits=%d state=%+v", feedHits.Load(), manSt)
	}

	// 3. Defer records deferred_version without clearing available state
	defSt := mgr.Defer("")
	if defSt.DeferredVersion != "0.9.5" || defSt.Phase != updater.PhaseAvailable {
		t.Fatalf("expected Defer to keep available state and record version, got %+v", defSt)
	}

	// 4. install_on_quit rejected before ready
	if _, err := mgr.SetInstallOnQuit(true); err == nil {
		t.Fatalf("expected SetInstallOnQuit(true) before ready to fail")
	}

	// 5. Enable auto_check=true + auto_download=true:
	//    - manual check still stops at available
	_, _ = mgr.Configure(updater.ConfigPatch{
		AutoCheck:    ptrBool(true),
		AutoDownload: ptrBool(true),
	})
	manSt2 := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if manSt2.Phase != updater.PhaseAvailable {
		t.Fatalf("expected manual check with auto_download=true to stop at available, got %+v", manSt2)
	}
	//    - background check automatically triggers download & verification to ready!
	_ = mgr.Check(context.Background(), updater.CheckOptions{Manual: false})
	readySt, err := mgr.WaitDownload(context.Background())
	if err != nil {
		t.Fatalf("WaitDownload failed: %v", err)
	}
	if readySt.Phase != updater.PhaseReady || readySt.StagedSHA256 != fix.SHA256 {
		t.Fatalf("expected background check + auto_download=true -> ready, got %+v", readySt)
	}

	// 6. Enable install_on_quit when ready
	ioqSt, err := mgr.SetInstallOnQuit(true)
	if err != nil || !ioqSt.InstallOnQuit || ioqSt.Phase != updater.PhaseReady {
		t.Fatalf("expected install_on_quit=true when ready, err=%v st=%+v", err, ioqSt)
	}

	// 7. Re-open a fresh Manager on the same SQLite DB -> persisted settings are restored
	mgr2 := updater.NewManager(db, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
	})
	restored := mgr2.State()
	if !restored.AutoCheck || !restored.AutoDownload || restored.FeedURL != ts.URL+"/latest.json" || restored.DeferredVersion != "0.9.5" {
		t.Fatalf("expected persisted updater settings restored from SQLite, got %+v", restored)
	}
}

func TestUpdaterUntrustedURLRejected(t *testing.T) {
	platform := "darwin-aarch64"

	// Case 1: Untrusted non-HTTPS remote feed URL
	mgr := updater.NewManager(nil, updater.Options{
		InstalledVersion: "0.9.0",
		InstalledBuild:   9,
		Channel:          "release",
		OSVersion:        "14.5",
		Platform:         platform,
		FeedURL:          "http://insecure.example.com/latest.json",
		StagingDir:       t.TempDir(),
	})
	st := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st.Phase != updater.PhaseError || st.ErrorCode != updater.ErrCodeUntrustedURL {
		t.Fatalf("expected untrusted_url for remote http feed, got %+v", st)
	}

	// Case 2: Valid localhost feed returning an untrusted remote http artifact URL
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
			Version: "0.9.6",
			Build:   16,
			Channel: "release",
			MinOS:   "13.0",
			Platforms: map[string]updater.FeedPlatform{
				platform: {
					URL:       "http://evil.example.com/RollMori.dmg",
					Size:      1024,
					SHA256:    "abc",
					Signature: "sig",
				},
			},
		})
	}))
	defer ts.Close()

	_, _ = mgr.Configure(updater.ConfigPatch{FeedURL: ptrStr(ts.URL + "/latest.json")})
	st2 := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st2.Phase != updater.PhaseError || st2.ErrorCode != updater.ErrCodeUntrustedURL {
		t.Fatalf("expected untrusted_url for remote http artifact URL, got %+v", st2)
	}

	// Case 3: Unsupported scheme (file://)
	_, _ = mgr.Configure(updater.ConfigPatch{FeedURL: ptrStr("file:///tmp/latest.json")})
	st3 := mgr.Check(context.Background(), updater.CheckOptions{Manual: true})
	if st3.Phase != updater.PhaseError || st3.ErrorCode != updater.ErrCodeUntrustedURL {
		t.Fatalf("expected untrusted_url for file:// feed URL, got %+v", st3)
	}
}
