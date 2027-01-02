package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/printstudio"
	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint"
	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint/selphy"
)

type printTarget struct {
	plugin photoprint.Plugin
	device photoprint.Device
}

type printApproval struct {
	printTarget
	asset, digest, paper, token string
	rendered                    []byte
	until                       time.Time
}

type printService struct {
	server  *Server
	plugins []photoprint.Plugin
	mu      sync.Mutex
	targets map[string]printTarget
	pending *printApproval
	latest  *trackedPrint
	reading sync.Mutex
}

func (s *Server) printRoutes() {
	p := &printService{server: s, plugins: []photoprint.Plugin{selphy.New()}}
	s.mux.Handle("POST /api/printing/{action}", p)
}

func (p *printService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	host := (&url.URL{Host: r.Host}).Hostname()
	if !localAutoRequest(r) || !(host == "localhost" || net.ParseIP(host).IsLoopback()) {
		fail(403, "仅限本机桌面操作")
		return
	}
	timeout := 60 * time.Second
	if r.PathValue("action") == "submit" {
		timeout = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	decode := func(dst any) bool {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		d.DisallowUnknownFields()
		if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
			fail(400, "打印参数无效")
			return false
		}
		return true
	}
	// The print tab loads plugin metadata, ICC profiles and job status
	// concurrently. Listing plugins or installed profiles reads no printer
	// state and must not block status or active print jobs.
	switch r.PathValue("action") {
	case "plugins":
		if decode(&struct{}{}) {
			specs := make([]photoprint.Spec, 0, len(p.plugins))
			for _, plugin := range p.plugins {
				specs = append(specs, photoprint.Describe(plugin))
			}
			writeJSON(w, 200, map[string]any{
				"schema_version": photoprint.SchemaVersion,
				"plugins":        specs,
			})
		}
		return
	case "profiles":
		if decode(&struct{}{}) {
			writeJSON(w, 200, map[string]any{"profiles": printstudio.Profiles()})
		}
		return
	case "status":
		var req struct {
			Device string `json:"device_id"`
		}
		if decode(&req) {
			p.status(ctx, w, req.Device)
		}
		return
	}
	// Serialize the entire preview/submit transition, including slow I/O.
	if !p.mu.TryLock() {
		fail(409, "打印服务正忙，请稍后再试")
		return
	}
	defer p.mu.Unlock()
	switch r.PathValue("action") {
	case "discover":
		if !decode(&struct{}{}) {
			return
		}
		p.pending = nil
		p.discover(ctx, w)
	case "preview", "render":
		var req struct {
			Asset  string              `json:"asset_id"`
			Device string              `json:"device_id"`
			Media  string              `json:"media"`
			Design *printstudio.Design `json:"design"`
		}
		p.pending = nil
		if !decode(&req) {
			return
		}
		offline := r.PathValue("action") == "render"
		t, ok := p.targets[req.Device]
		if offline && req.Design == nil {
			fail(400, "请提供排版设置")
			return
		}
		if !offline && (!ok || req.Media == "" || !slices.Contains(t.device.Media, req.Media)) {
			fail(400, "请重新搜索打印机并选择可用相纸")
			return
		}
		if !offline {
			if dp, described := t.plugin.(photoprint.DescribedPlugin); described {
				caps := dp.Spec().Capabilities
				if req.Design != nil && !caps.CreativePrint {
					fail(400, "当前打印机插件不支持创意排版打印")
					return
				}
				if req.Design == nil && !caps.DirectPrint {
					fail(400, "当前打印机插件不支持原图直出打印")
					return
				}
			}
		}
		data, digest, err := p.server.printJPEG(ctx, req.Asset, "")
		if err != nil {
			fail(422, err.Error())
			return
		}
		result := map[string]any{}
		var job []byte
		if req.Design != nil {
			var proof []byte
			var target *printTarget
			if ok {
				target = &t
			}
			if paper, matched := p.resolvePaper(target, req.Media, offline); matched {
				job, proof, err = renderPrintPaper(ctx, data, paper, *req.Design)
			} else {
				job, proof, err = renderPrint(ctx, data, req.Media, *req.Design)
			}
			if err != nil {
				fail(422, err.Error())
				return
			}
			result["image"] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(proof)
		}
		if !offline {
			// Use the approved bytes verbatim, even if fonts or profiles change.
			p.pending = &printApproval{printTarget: t, asset: req.Asset, digest: digest, paper: req.Media, token: rand.Text(), until: time.Now().Add(2 * time.Minute), rendered: job}
			token := p.pending.token
			// Drop the approved photo even if the user closes the preview
			// without submitting. Only retain the token in the timer.
			time.AfterFunc(time.Until(p.pending.until), func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.pending != nil && p.pending.token == token {
					p.pending = nil
				}
			})
			result["token"] = token
			result["expires_in"] = 120
		}
		writeJSON(w, 200, result)
	case "submit":
		var req struct {
			Token   string `json:"token"`
			Confirm bool   `json:"confirm"`
		}
		if !decode(&req) {
			return
		}
		a := p.pending
		if !req.Confirm || a == nil || a.token != req.Token || !time.Now().Before(a.until) {
			fail(409, "请重新预览并确认打印")
			return
		}
		// Consume before I/O. A lost reply must never result in an automatic reprint.
		p.pending = nil
		data, _, err := p.server.printJPEG(ctx, a.asset, a.digest)
		if err != nil {
			fail(422, err.Error())
			return
		}
		if a.rendered != nil {
			data = a.rendered
		}
		// Never associate a failed/ambiguous new submission with an older success.
		p.latest = nil
		// Closing the preview must not interrupt an already confirmed transfer.
		transfer, stop := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer stop()
		job, err := a.plugin.Print(transfer, a.device, a.paper, data)
		if err != nil || job == "" {
			fail(502, "未确认打印机接收任务，请先检查设备与队列，避免重复打印")
			return
		}
		p.latest = &trackedPrint{device: a.device, id: job}
		writeJSON(w, 200, map[string]string{"job_id": job})
	default:
		fail(404, "未知打印操作")
	}
}

func (p *printService) discover(ctx context.Context, w http.ResponseWriter) {
	type info struct {
		photoprint.Spec
		DeviceCount int    `json:"device_count"`
		Error       string `json:"error,omitempty"`
	}
	plugins := make([]info, 0, len(p.plugins))
	devices := []photoprint.Device{}
	p.targets = map[string]printTarget{}
	for _, plugin := range p.plugins {
		spec := photoprint.Describe(plugin)
		meta := info{Spec: spec}
		list, err := plugin.Discover(ctx)
		if err != nil {
			meta.Error = err.Error()
		} else {
			for _, d := range list {
				if d.ID == "" || d.Plugin != plugin.ID() || len(d.Media) == 0 {
					continue
				}
				if _, exists := p.targets[d.ID]; exists {
					continue
				}
				p.targets[d.ID] = printTarget{plugin, d}
				devices = append(devices, d)
				meta.DeviceCount++
			}
		}
		plugins = append(plugins, meta)
	}
	writeJSON(w, 200, map[string]any{
		"schema_version": photoprint.SchemaVersion,
		"plugins":        plugins,
		"devices":        devices,
	})
}

func findMediaPaper(plugin photoprint.Plugin, mediaID string) (printstudio.Paper, bool) {
	if plugin == nil || mediaID == "" {
		return printstudio.Paper{}, false
	}
	for _, m := range photoprint.Describe(plugin).Media {
		if m.ID == mediaID {
			return printstudio.Paper{WidthMM: m.WidthMM, HeightMM: m.HeightMM, DPI: m.DPI}, true
		}
	}
	return printstudio.Paper{}, false
}

func (p *printService) resolvePaper(target *printTarget, mediaID string, searchAll bool) (printstudio.Paper, bool) {
	if target != nil {
		if paper, ok := findMediaPaper(target.plugin, mediaID); ok {
			return paper, true
		}
		if !searchAll {
			return printstudio.Paper{}, false
		}
	}
	if !searchAll {
		return printstudio.Paper{}, false
	}
	for _, plugin := range p.plugins {
		if paper, ok := findMediaPaper(plugin, mediaID); ok {
			return paper, true
		}
	}
	return printstudio.Paper{}, false
}

// Resolve only catalog originals. Hash the exact bytes handed to the plugin,
// even when the catalog copy passed verification immediately before opening.
func (s *Server) printJPEG(ctx context.Context, id, want string) ([]byte, string, error) {
	const limit = 64 << 20
	invalid := errors.New("需要可校验的本地 JPEG 原件（最大 64 MiB），请检查文件是否已变更或离线")
	trace, err := s.db.CopyLocations(ctx, id)
	if err != nil || (want != "" && trace.SHA256 != want) {
		return nil, "", invalid
	}
	for _, loc := range trace.Copies {
		if ctx.Err() != nil {
			break
		}
		if loc.SizeBytes <= 0 || loc.SizeBytes > limit || locationStatus(ctx, loc.URI, loc.SizeBytes, trace.SHA256, false) != "verified" {
			continue
		}
		f, err := os.Open(loc.URI)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, loc.SizeBytes+1))
		f.Close()
		if err != nil || int64(len(data)) != loc.SizeBytes {
			continue
		}
		hash := sha256.Sum256(data)
		if hex.EncodeToString(hash[:]) != trace.SHA256 {
			continue
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || int64(cfg.Width)*int64(cfg.Height) > 64_000_000 {
			return nil, "", invalid
		}
		// Reject truncated originals during preview. At submission the digest
		// already binds these exact bytes to a successful decode.
		if want == "" {
			if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
				return nil, "", invalid
			}
		}
		if ctx.Err() != nil {
			return nil, "", invalid
		}
		return data, trace.SHA256, nil
	}
	return nil, "", invalid
}

func renderPrint(ctx context.Context, data []byte, paper string, d printstudio.Design) ([]byte, []byte, error) {
	src, err := printstudio.Source(ctx, data)
	if err != nil {
		return nil, nil, err
	}
	layout, err := printstudio.Render(ctx, media.OrientJPEG(data, src), paper, d)
	if err != nil {
		return nil, nil, err
	}
	return printstudio.Output(ctx, layout, d.Profile)
}

func renderPrintPaper(ctx context.Context, data []byte, paper printstudio.Paper, d printstudio.Design) ([]byte, []byte, error) {
	src, err := printstudio.Source(ctx, data)
	if err != nil {
		return nil, nil, err
	}
	layout, err := printstudio.RenderPaper(ctx, media.OrientJPEG(data, src), paper, d)
	if err != nil {
		return nil, nil, err
	}
	return printstudio.Output(ctx, layout, d.Profile)
}

// Keep only the last job in this Core session. No photo, token or raw IPP dump.
type trackedPrint struct {
	device photoprint.Device
	id     string
	final  *photoprint.Status
}

func (p *printService) status(ctx context.Context, w http.ResponseWriter, deviceID string) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if !p.reading.TryLock() {
		fail(409, "正在读取打印状态")
		return
	}
	defer p.reading.Unlock()
	if !p.mu.TryLock() {
		fail(409, "打印服务正忙，请稍后再试")
		return
	}
	job := p.latest
	device := p.targets[deviceID].device
	p.mu.Unlock()
	id := ""
	if deviceID == "" {
		if job == nil {
			fail(404, "没有可查询的打印任务")
			return
		}
		if job.final != nil {
			writeJSON(w, 200, job.final)
			return
		}
		device, id = job.device, job.id
	} else if device.ID == "" {
		fail(404, "请重新搜索打印机")
		return
	}
	if device.ReadStatus == nil {
		fail(501, "此插件不支持回读")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	s, err := device.ReadStatus(ctx, id)
	if err != nil || s.JobID != id {
		fail(502, "无法确认打印状态，请查看设备，避免重复打印")
		return
	}
	s.DeviceID = device.ID
	s.UpdatedAt = time.Now().UTC()
	if id != "" {
		switch s.JobState {
		case "completed", "canceled", "aborted":
			// Access serialized by reading. A later submit replaces the entire record.
			job.final = &s
		}
	}
	writeJSON(w, 200, s)
}
