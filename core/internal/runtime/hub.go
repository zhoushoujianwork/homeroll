package runtime

import (
	"fmt"
	"sync"
	"time"
)

type UIState struct {
	ActiveTab       string    `json:"active_tab"`
	SelectedAssetID string    `json:"selected_asset_id,omitempty"`
	LastAction      string    `json:"last_action,omitempty"`
	LastActionBy    string    `json:"last_action_by,omitempty"`
	LastPlanID      string    `json:"last_plan_id,omitempty"`
	WindowTitle     string    `json:"window_title"`
	ConnectedUI     int       `json:"connected_ui"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type Event struct {
	Type      string         `json:"type"`
	Actor     string         `json:"actor"`
	Payload   map[string]any `json:"payload,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

// AllowedAppActions defines the DeskLoop allowlisted UI actions callable by AI via MCP.
var AllowedAppActions = map[string]string{
	"navigate_overview": "Switch desktop shell to Family Overview & Sources tab",
	"navigate_timeline": "Switch desktop shell to Unified Timeline tab",
	"navigate_dedupe":   "Switch desktop shell to Dedupe Review tab",
	"navigate_plan":     "Switch desktop shell to Plan & Archive tab",
	"refresh_ledger":    "Force desktop shell to reload summary, timeline, and duplicate clusters",
}

type Hub struct {
	mu    sync.RWMutex
	state UIState
	subs  map[chan Event]struct{}
}

func NewHub() *Hub {
	return &Hub{
		state: UIState{
			ActiveTab:   "overview",
			WindowTitle: "HomeRoll — 家庭多源照片聚合中枢",
			UpdatedAt:   time.Now().UTC(),
		},
		subs: make(map[chan Event]struct{}),
	}
}

func (h *Hub) State() UIState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st := h.state
	st.ConnectedUI = len(h.subs)
	return st
}

func (h *Hub) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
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
	st := h.state
	st.ConnectedUI = len(h.subs)
	h.mu.Unlock()
	return st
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
	}
	if sel, ok := params["asset_id"].(string); ok && sel != "" {
		h.state.SelectedAssetID = sel
	}
	h.state.LastAction = action
	h.state.LastActionBy = actor
	h.state.UpdatedAt = time.Now().UTC()
	st := h.state
	st.ConnectedUI = len(h.subs)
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
