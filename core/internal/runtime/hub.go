package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/version"
)

type CaptureResult struct {
	RequestID string `json:"request_id"`
	Path      string `json:"path"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Bytes     int    `json:"bytes"`
	Base64    string `json:"base64,omitempty"`
	Error     string `json:"error,omitempty"`
}

// YikePickerProgress describes native transfers only. It conveys no account state.
type YikePickerProgress struct {
	Open    bool `json:"open"`
	Saved   int  `json:"saved"`
	Pending int  `json:"pending"`
	Failed  int  `json:"failed"`
}

type UIState struct {
	ActiveTab         string    `json:"active_tab"`
	SelectedAssetID   string    `json:"selected_asset_id,omitempty"`
	LastAction        string    `json:"last_action,omitempty"`
	LastActionBy      string    `json:"last_action_by,omitempty"`
	LastPlanID        string    `json:"last_plan_id,omitempty"`
	WindowTitle       string    `json:"window_title"`
	ConnectedUI       int       `json:"connected_ui"`
	AppVersion        string    `json:"app_version,omitempty"`
	AppBuild          int       `json:"app_build,omitempty"`
	AppChannel        string    `json:"app_channel,omitempty"`
	BundleID          string    `json:"bundle_id,omitempty"`
	UpdatePopoverOpen bool      `json:"update_popover_open"`
	Updater           any       `json:"updater,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`

	YikePicker *YikePickerProgress `json:"yike_picker,omitempty"`
}

type Event struct {
	Type      string         `json:"type"`
	Actor     string         `json:"actor"`
	Payload   map[string]any `json:"payload,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

// AllowedAppActions defines the DeskLoop allowlisted UI actions callable by AI via MCP.
var AllowedAppActions = map[string]string{
	"navigate_overview":    "Switch desktop shell to Family Overview & Sources tab",
	"navigate_timeline":    "Switch desktop shell to Unified Timeline tab",
	"navigate_dedupe":      "Switch desktop shell to Dedupe Review tab",
	"navigate_plan":        "Switch desktop shell to Plan & Archive tab",
	"navigate_family":      "Switch desktop shell to Family Space tab",
	"navigate_settings":    "Switch desktop shell to Global Settings & Permissions tab",
	"navigate_ai":          "Switch desktop shell to AI Assistant & MCP Hub tab",
	"refresh_ledger":       "Force desktop shell to reload summary, timeline, and duplicate clusters",
	"check_updates":        "Trigger in-app update check through the shared updater controller",
	"open_update_popover":  "Open the toolbar version badge and update popover",
	"close_update_popover": "Close the toolbar version badge and update popover",
	"set_update_preview":   "(Dev QA only) Apply or clear a deterministic updater UI preview state",
	"restart_and_install":  "Stage a verified ready update and restart RollMori to install it",
	"install_on_quit":      "Arm a verified ready update to install automatically when RollMori quits",
}

type Hub struct {
	mu               sync.RWMutex
	state            UIState
	pickerReportedAt time.Time
	subs             map[chan Event]struct{}
	pendingCaptures  map[string]chan CaptureResult
	jobs             map[string]*managedJob
}

func NewHub() *Hub {
	return &Hub{
		state: UIState{
			ActiveTab:   "timeline",
			WindowTitle: "RollMori",
			AppVersion:  version.Version,
			AppBuild:    version.BuildNumber(),
			AppChannel:  version.Channel,
			UpdatedAt:   time.Now().UTC(),
		},
		subs:            make(map[chan Event]struct{}),
		pendingCaptures: make(map[string]chan CaptureResult),
		jobs:            make(map[string]*managedJob),
	}
}

// RequestWindowCapture asks a connected desktop UI window to perform a zero-permission
// in-process screenshot and awaits its POST /api/capture/result callback.
func (h *Hub) RequestWindowCapture(ctx context.Context, tab string, width, height int) (CaptureResult, error) {
	if h.State().ConnectedUI == 0 {
		return CaptureResult{}, fmt.Errorf("no RollMori desktop window is currently connected; open RollMori Dev.app first")
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	reqID := "cap_" + hex.EncodeToString(b)

	ch := make(chan CaptureResult, 1)
	h.mu.Lock()
	h.pendingCaptures[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pendingCaptures, reqID)
		h.mu.Unlock()
	}()

	payload := map[string]any{"request_id": reqID}
	if tab != "" {
		payload["tab"] = tab
	}
	if width > 0 && height > 0 {
		payload["width"] = width
		payload["height"] = height
	}
	h.Broadcast(Event{
		Type:    "capture_window",
		Actor:   "mcp",
		Payload: payload,
	})

	select {
	case res := <-ch:
		if res.Error != "" {
			return res, fmt.Errorf("window capture failed: %s", res.Error)
		}
		return res, nil
	case <-ctx.Done():
		return CaptureResult{}, fmt.Errorf("window capture timed out waiting for desktop shell")
	}
}

func (h *Hub) CompleteWindowCapture(res CaptureResult) bool {
	h.mu.RLock()
	ch, ok := h.pendingCaptures[res.RequestID]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case ch <- res:
		return true
	default:
		return false
	}
}

func (h *Hub) State() UIState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.snapshotLocked()
}

func (h *Hub) snapshotLocked() UIState {
	st := h.state
	st.ConnectedUI = len(h.subs)
	if p := st.YikePicker; p != nil {
		// Other SSE clients can outlive the desktop. Require a recent heartbeat
		// while the picker is open, even when the transfer counts are unchanged.
		if p.Open && time.Since(h.pickerReportedAt) >= 10*time.Second {
			st.YikePicker = nil
		} else {
			progress := *p
			st.YikePicker = &progress
		}
	}
	return st
}

func (h *Hub) ReportYikePicker(progress YikePickerProgress) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) == 0 {
		return // Ignore late reports after disconnect.
	}
	h.state.YikePicker = &progress
	h.pickerReportedAt = time.Now()
	h.state.UpdatedAt = h.pickerReportedAt.UTC()
}

func (h *Hub) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		if len(h.subs) == 0 {
			h.state.YikePicker = nil
		}
		close(ch)
		h.mu.Unlock()
	}
}

func (h *Hub) Broadcast(ev Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (h *Hub) UpdateUIState(activeTab, selectedAssetID, actor string) UIState {
	h.mu.Lock()
	if activeTab != "" {
		h.state.ActiveTab = activeTab
	}
	if selectedAssetID != "" {
		h.state.SelectedAssetID = selectedAssetID
	}
	h.state.LastActionBy = actor
	h.state.UpdatedAt = time.Now().UTC()
	st := h.snapshotLocked()
	h.mu.Unlock()
	return st
}

func (h *Hub) SetAppMetadata(ver string, build int, channel, bundleID string) UIState {
	h.mu.Lock()
	if ver != "" {
		h.state.AppVersion = ver
	}
	if build > 0 {
		h.state.AppBuild = build
	}
	if channel != "" {
		h.state.AppChannel = channel
	}
	if bundleID != "" {
		h.state.BundleID = bundleID
	}
	h.state.UpdatedAt = time.Now().UTC()
	st := h.snapshotLocked()
	h.mu.Unlock()
	return st
}

func (h *Hub) SetUpdatePopoverOpen(open bool) UIState {
	h.mu.Lock()
	h.state.UpdatePopoverOpen = open
	h.state.UpdatedAt = time.Now().UTC()
	st := h.snapshotLocked()
	h.mu.Unlock()
	return st
}

func (h *Hub) SetUpdaterState(st any) UIState {
	h.mu.Lock()
	h.state.Updater = st
	h.state.UpdatedAt = time.Now().UTC()
	snap := h.snapshotLocked()
	h.mu.Unlock()
	h.Broadcast(Event{
		Type:    "update_state",
		Actor:   "updater",
		Payload: map[string]any{"updater": st},
	})
	return snap
}

func (h *Hub) RecordPlan(planID, actor string) {
	h.mu.Lock()
	h.state.LastPlanID = planID
	h.state.LastAction = "preview_plan"
	h.state.LastActionBy = actor
	h.state.UpdatedAt = time.Now().UTC()
	h.mu.Unlock()
	h.Broadcast(Event{
		Type:    "plan_generated",
		Actor:   actor,
		Payload: map[string]any{"plan_id": planID},
	})
}

func (h *Hub) RecordLedgerMutation(eventType, actor string, payload map[string]any) {
	h.mu.Lock()
	h.state.LastAction = eventType
	h.state.LastActionBy = actor
	h.state.UpdatedAt = time.Now().UTC()
	h.mu.Unlock()
	h.Broadcast(Event{
		Type:    eventType,
		Actor:   actor,
		Payload: payload,
	})
}

func (h *Hub) TriggerAppAction(action, actor string, params map[string]any) (UIState, error) {
	if _, ok := AllowedAppActions[action]; !ok {
		return UIState{}, fmt.Errorf("disallowed app action: %s", action)
	}
	h.mu.Lock()
	switch action {
	case "navigate_overview":
		h.state.ActiveTab = "overview"
	case "navigate_timeline":
		h.state.ActiveTab = "timeline"
	case "navigate_dedupe":
		h.state.ActiveTab = "dedupe"
	case "navigate_plan":
		h.state.ActiveTab = "plan"
	case "navigate_family":
		h.state.ActiveTab = "family"
	case "navigate_settings":
		h.state.ActiveTab = "settings"
	case "navigate_ai":
		h.state.ActiveTab = "ai"
	case "open_update_popover":
		h.state.UpdatePopoverOpen = true
	case "close_update_popover":
		h.state.UpdatePopoverOpen = false
	}
	if sel, ok := params["asset_id"].(string); ok && sel != "" {
		h.state.SelectedAssetID = sel
	}
	h.state.LastAction = action
	h.state.LastActionBy = actor
	h.state.UpdatedAt = time.Now().UTC()
	st := h.snapshotLocked()
	h.mu.Unlock()

	payload := map[string]any{"action": action, "active_tab": st.ActiveTab}
	for k, v := range params {
		payload[k] = v
	}
	h.Broadcast(Event{
		Type:    "app_action",
		Actor:   actor,
		Payload: payload,
	})
	return st, nil
}
