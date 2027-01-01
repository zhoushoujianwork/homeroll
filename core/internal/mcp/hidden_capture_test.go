package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
)

func TestHiddenArchiveCapture(t *testing.T) {
	for _, tc := range []struct {
		channel, hidden, noLAN string
		enabled                bool
	}{
		{"dev", "1", "1", true},
		{"dev", "", "1", false},
		{"dev", "1", "", false},
		{"release", "1", "1", false},
	} {
		t.Run(tc.channel+"-"+tc.hidden+"-"+tc.noLAN, func(t *testing.T) {
			t.Setenv("HOMEROLL_VERIFY_HIDDEN", tc.hidden)
			t.Setenv("HOMEROLL_MOBILE_DISABLE_LAN", tc.noLAN)
			db, err := ledger.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			r := NewRouterWithUpdater(db, nil, updater.NewManager(db, updater.Options{Channel: tc.channel}))
			capture := r.toolByName["homeroll_capture_window"]
			tabs := capture.Properties["tab"].(map[string]any)["enum"].([]string)
			for _, tab := range []string{"plan_coverage", "plan_repair", "plan_existing", "plan_workspace", "plan_stage", "plan_finish", "timeline_pending", "timeline_ready", "timeline_review", "timeline_batch", "timeline_poster", "timeline_recycle", "dedupe_batch"} {
				if slices.Contains(tabs, tab) != tc.enabled {
					t.Fatalf("unexpected schema for %s", tab)
				}
				_, err := capture.Handler(map[string]any{"tab": tab})
				want := "hidden Dev fixture"
				if tc.enabled {
					want = "no RollMori desktop window"
				}
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("%s: %v", tab, err)
				}
			}
		})
	}
}
