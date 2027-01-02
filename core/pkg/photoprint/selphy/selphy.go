// Package selphy connects to Canon SELPHY CP1500 printers via Bonjour and IPP.
// It never creates a system queue or uses the host's default printer.
package selphy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint"
)

const (
	kind  = "canon-selphy-cp1500"
	model = "Canon SELPHY CP1500"
)

type driver struct {
	browse func(context.Context) ([]string, error)
	probe  func(context.Context, string) (attributes, error)
	submit func(context.Context, string, string, []byte) (string, error)
}

// New returns the built-in Bonjour/IPP adapter for the CP1500.
func New() photoprint.Plugin { return driver{browse, probe, submit} }
func (driver) ID() string    { return kind }
func (driver) Name() string  { return model }

var _ photoprint.DescribedPlugin = driver{}

func (driver) Spec() photoprint.Spec {
	return photoprint.Spec{
		SchemaVersion: photoprint.SchemaVersion,
		ID:            kind,
		Name:          model,
		Vendor:        "Canon",
		Models:        []string{"SELPHY CP1500"},
		Version:       "1.0.0",
		Status:        "experimental",
		Transport:     "ipp-bonjour",
		Platforms:     []string{"macos", "linux"},
		Requirements:  []string{"ippfind", "ipptool"},
		Summary: photoprint.LocalizedText{
			ZH: "通过局域网 Bonjour 与 IPP/IPPS 直连佳能炫飞 CP1500 热升华照片打印机，支持单张核验与任务状态回读。",
			EN: "Connects to Canon SELPHY CP1500 dye-sub photo printers over LAN Bonjour/IPP(S) with verified single-copy submission and job status readback.",
		},
		SetupHint: photoprint.LocalizedText{
			ZH: "将 CP1500 与电脑接入同一局域网：在打印机进入「Wi-Fi 设置 → 连接设置 → 其他 → 通过无线路由器」。",
			EN: "Connect CP1500 and this computer to the same LAN: on the printer open Wi-Fi Settings → Connection Settings → Other → Via Wireless Router.",
		},
		DocURL: "https://cam.start.canon/zh/P001/manual/html/UG-04_Print_PC_0010.html",
		Capabilities: photoprint.Capabilities{
			CreativePrint:  true,
			DirectPrint:    true,
			StatusReadback: true,
			ColorProfiles:  true,
			Borderless:     true,
		},
		Limits: photoprint.Limits{
			Formats:   []string{"image/jpeg"},
			MaxBytes:  64 << 20,
			MaxPixels: 64_000_000,
		},
		Media: []photoprint.MediaSpec{
			{
				ID: "jpn_hagaki_100x148mm",
				Name: photoprint.LocalizedText{
					ZH: "明信片 (P) · 100 × 148 mm",
					EN: "Postcard (P) · 100 × 148 mm",
				},
				WidthMM:  100,
				HeightMM: 148,
				DPI:      300,
				Default:  true,
			},
			{
				ID: "om_dsc-photo_89x119mm",
				Name: photoprint.LocalizedText{
					ZH: "L 尺寸 · 89 × 119 mm",
					EN: "L Size · 89 × 119 mm",
				},
				WidthMM:  89,
				HeightMM: 119,
				DPI:      300,
			},
			{
				ID: "om_card_54x86mm",
				Name: photoprint.LocalizedText{
					ZH: "卡片 (C) · 54 × 86 mm",
					EN: "Card (C) · 54 × 86 mm",
				},
				WidthMM:  54,
				HeightMM: 86,
				DPI:      300,
			},
		},
	}
}

var (
	uuidPattern    = regexp.MustCompile(`(?i)^urn:uuid:[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	paperPattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,254}$`)
	errUnavailable = errors.New("未找到就绪的 CP1500，请检查连接、相纸和 JPEG 打印支持")
)

func browse(ctx context.Context) ([]string, error) {
	for _, tool := range []string{"ippfind", "ipptool"} {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, errors.New("需要安装 CUPS 的 ippfind 和 ipptool 才能连接 CP1500")
		}
	}
	data, err := run(ctx, "ippfind", "-T", "3", "_ipps._tcp.local.", "_ipp._tcp.local.",
		"(", "--name", "CP1500", "--or", "--txt-ty", "CP1500", ")", "--print")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil
		}
		return nil, errors.New("无法通过 Bonjour 搜索 CP1500")
	}
	return strings.Fields(string(data)), nil
}

// Resolve once and use a literal LAN address on both requests. Neither the
// browser nor the public plugin caller can supply a destination to Print.
type lookupFunc func(context.Context, string, string) ([]netip.Addr, error)

// Keep answers local to one discovery. Resolving both record types together
// can stall for five seconds on IPv4-only Bonjour printers on macOS.
func discoveryLookup(lookup lookupFunc) func(context.Context, string) []netip.Addr {
	cache := make(map[string][]netip.Addr)
	return func(ctx context.Context, host string) []netip.Addr {
		if ips, ok := cache[host]; ok {
			return ips
		}
		ips, _ := lookup(ctx, "ip4", host)
		if len(ips) == 0 && ctx.Err() == nil {
			ips, _ = lookup(ctx, "ip6", host)
		}
		cache[host] = ips
		return ips
	}
}

func endpoint(ctx context.Context, raw string, resolve func(context.Context, string) []netip.Addr) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "ipp" && u.Scheme != "ipps") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if u.Port() != "" && u.Port() != "631" && !(u.Scheme == "ipps" && u.Port() == "443") {
		return ""
	}
	if u.Path != "/ipp/print" && u.Path != "/ipp/print/" {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	var addrs []netip.Addr
	if addr, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{addr}
	} else if strings.HasSuffix(host, ".local") {
		addrs = resolve(ctx, host+".")
	}
	for _, ip := range addrs {
		ip = ip.Unmap()
		if !ip.IsPrivate() && !ip.IsLinkLocalUnicast() {
			continue
		}
		if ip.Is6() && ip.IsLinkLocalUnicast() && ip.Zone() == "" {
			continue
		}
		port := u.Port()
		if port == "" {
			port = "631"
		}
		return (&url.URL{Scheme: u.Scheme, Host: net.JoinHostPort(ip.String(), port), Path: u.Path}).String()
	}
	return ""
}

type target struct {
	device photoprint.Device
	uri    string
}

func identityUUID(a attributes) (string, bool) {
	name := a.one("printer-make-and-model")
	uuid := strings.ToLower(a.one("printer-uuid"))
	// Some CP1500 firmware appends "HTTP" to printer-make-and-model.
	switch strings.ToLower(name) {
	case strings.ToLower(model), strings.ToLower(model + " series"), strings.ToLower(model + " HTTP"):
	default:
		return "", false
	}
	if !uuidPattern.MatchString(uuid) {
		return "", false
	}
	return uuid, true
}
func identify(uri string, a attributes) (target, bool) {
	uuid, ok := identityUUID(a)
	if !ok ||
		a.one("printer-state") != "3" || a.one("printer-is-accepting-jobs") != "true" ||
		!slices.Contains(a["document-format-supported"], "image/jpeg") {
		return target{}, false
	}
	var media []string
	for _, paper := range a["media-supported"] {
		// custom_min and custom_max describe limits, not loaded paper.
		if strings.HasPrefix(paper, "custom_") {
			continue
		}
		if paperPattern.MatchString(paper) && (len(a["media-ready"]) == 0 || slices.Contains(a["media-ready"], paper)) {
			media = append(media, paper)
		}
	}
	if len(media) == 0 {
		return target{}, false
	}
	slices.Sort(media)
	u, err := url.Parse(uri)
	if err != nil {
		return target{}, false
	}
	sum := sha256.Sum256([]byte(uuid + "\x00" + uri))
	identity := sha256.Sum256([]byte(kind + "\x00" + uuid))
	transport := strings.ToUpper(u.Scheme)
	addressHint := u.Hostname()
	device := photoprint.Device{
		ReadStatus:    monitor(uri, uuid),
		CalibrationID: fmt.Sprintf("%s-%x", kind, identity[:16]),
		ID:            fmt.Sprintf("%s-%x", kind, sum[:16]),
		Plugin:        kind,
		Name:          model + " · " + addressHint + " · " + transport,
		Transport:     transport,
		AddressHint:   addressHint,
		Media:         slices.Compact(media),
	}
	return target{device: device, uri: uri}, true
}

func (d driver) find(ctx context.Context) ([]target, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	uris, err := d.browse(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	// Prefer IPPS when the same printer publishes both schemes.
	slices.Sort(uris)
	slices.Reverse(uris)
	var found []target
	seen := map[string]bool{}
	resolve := discoveryLookup(net.DefaultResolver.LookupNetIP)
	for _, raw := range uris[:min(len(uris), 16)] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		uri := endpoint(ctx, raw, resolve)
		if uri == "" {
			continue
		}
		a, err := d.probe(ctx, uri)
		if err != nil {
			continue
		}
		t, ok := identify(uri, a)
		uuid := strings.ToLower(a.one("printer-uuid"))
		if ok && !seen[uuid] {
			found = append(found, t)
			seen[uuid] = true
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(uris) > 0 && len(found) == 0 {
		return nil, errUnavailable
	}
	return found, nil
}

func (d driver) Discover(ctx context.Context) ([]photoprint.Device, error) {
	targets, err := d.find(ctx)
	if err != nil {
		return nil, err
	}
	devices := make([]photoprint.Device, 0, len(targets))
	for _, t := range targets {
		devices = append(devices, t.device)
	}
	return devices, nil
}

func (d driver) Print(ctx context.Context, device photoprint.Device, media string, photo []byte) (string, error) {
	if device.Plugin != kind || !slices.Contains(device.Media, media) || len(photo) == 0 {
		return "", errUnavailable
	}
	targets, err := d.find(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range targets {
		if t.device.ID == device.ID && slices.Contains(t.device.Media, media) {
			ctx, cancel := context.WithTimeout(ctx, 140*time.Second)
			defer cancel()
			return d.submit(ctx, t.uri, media, photo)
		}
	}
	return "", errUnavailable
}
