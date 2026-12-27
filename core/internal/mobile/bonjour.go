package mobile

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// BonjourServiceType is the mDNS/DNS-SD service type advertised on the local LAN.
	BonjourServiceType = "_homeroll._tcp"

	// BonjourDomain is the mDNS local domain.
	BonjourDomain = "local"
)

// BonjourConfig configures the LAN mDNS/Bonjour advertisement for HomeRoll Desktop.
type BonjourConfig struct {
	InstanceName string
	Port         int
	FamilyID     string
	FamilyName   string
	DesktopName  string
}

// BonjourAdvertiser manages a background mDNS service advertisement.
// On darwin it wraps `dns-sd -R`; on non-darwin platforms or when disabled/unavailable
// it behaves as a safe no-op stub.
type BonjourAdvertiser struct {
	mu           sync.Mutex
	active       bool
	instanceName string
	port         int
	cancel       context.CancelFunc
	cmd          *exec.Cmd
	done         chan struct{}
	closeOnce    sync.Once
}

func isTruthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func sanitizeBonjourLabel(raw, fallback string, maxBytes int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) || r == '\x00' {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	if s == "" {
		s = fallback
	}
	if maxBytes > 0 && len(s) > maxBytes {
		for len(s) > maxBytes {
			_, size := utf8.DecodeLastRuneInString(s)
			if size <= 0 {
				break
			}
			s = s[:len(s)-size]
		}
		s = strings.TrimSpace(s)
		if s == "" {
			s = fallback
		}
	}
	return s
}

// BuildBonjourArgs constructs the exact `dns-sd -R` argument list for cfg.
func BuildBonjourArgs(cfg BonjourConfig) []string {
	desktop := sanitizeBonjourLabel(cfg.DesktopName, "HomeRoll Desktop", 63)
	instance := strings.TrimSpace(cfg.InstanceName)
	if instance == "" {
		instance = fmt.Sprintf("HomeRoll (%s)", desktop)
	}
	instance = sanitizeBonjourLabel(instance, "HomeRoll Desktop", 63)
	familyID := sanitizeBonjourLabel(cfg.FamilyID, "fam_default", 64)
	familyName := sanitizeBonjourLabel(cfg.FamilyName, "HomeRoll", 128)
	portStr := strconv.Itoa(cfg.Port)

	return []string{
		"-R",
		instance,
		BonjourServiceType,
		BonjourDomain,
		portStr,
		fmt.Sprintf("ver=%d", ProtocolVersion),
		"family_id=" + familyID,
		"family_name=" + familyName,
		"desktop=" + desktop,
		"port=" + portStr,
	}
}

func findDNSSDBinary() string {
	if p, err := exec.LookPath("dns-sd"); err == nil && p != "" {
		return p
	}
	if st, err := os.Stat("/usr/bin/dns-sd"); err == nil && !st.IsDir() {
		return "/usr/bin/dns-sd"
	}
	return ""
}

// StartBonjourAdvertiser starts advertising `_homeroll._tcp` on the local network.
// On non-darwin OSes, when `HOMEROLL_DISABLE_BONJOUR=1`, or when `dns-sd` is unavailable,
// it returns an inactive no-op advertiser with a nil error.
func StartBonjourAdvertiser(cfg BonjourConfig) (*BonjourAdvertiser, error) {
	if runtime.GOOS != "darwin" || isTruthyEnv(os.Getenv("HOMEROLL_DISABLE_BONJOUR")) || cfg.Port <= 0 || cfg.Port > 65535 {
		return &BonjourAdvertiser{}, nil
	}
	bin := findDNSSDBinary()
	if bin == "" {
		return &BonjourAdvertiser{}, nil
	}

	args := BuildBonjourArgs(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		cancel()
		return &BonjourAdvertiser{}, nil
	}

	adv := &BonjourAdvertiser{
		active:       true,
		instanceName: args[1],
		port:         cfg.Port,
		cancel:       cancel,
		cmd:          cmd,
		done:         make(chan struct{}),
	}

	go func() {
		_ = cmd.Wait()
		adv.mu.Lock()
		adv.active = false
		adv.mu.Unlock()
		close(adv.done)
	}()

	return adv, nil
}

// Active reports whether the Bonjour advertisement process is currently running.
func (a *BonjourAdvertiser) Active() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active
}

// InstanceName returns the advertised DNS-SD instance name (empty when inactive).
func (a *BonjourAdvertiser) InstanceName() string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.instanceName
}

// ServiceType returns the DNS-SD service type (`_homeroll._tcp`).
func (a *BonjourAdvertiser) ServiceType() string {
	return BonjourServiceType
}

// Close gracefully terminates the background Bonjour advertisement process.
func (a *BonjourAdvertiser) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		a.mu.Lock()
		cancel := a.cancel
		cmd := a.cmd
		done := a.done
		a.active = false
		a.mu.Unlock()

		if cancel != nil {
			cancel()
		}
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if done != nil {
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
	})
	return nil
}
