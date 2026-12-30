package runtime

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestYikePickerHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewHub()
		_, stop := hub.Subscribe()
		defer stop()
		p := YikePickerProgress{Open: true, Pending: 1}
		hub.ReportYikePicker(p)
		time.Sleep(8 * time.Second)
		hub.ReportYikePicker(p)
		time.Sleep(5 * time.Second)
		if got := hub.State().YikePicker; got == nil || *got != p {
			t.Fatalf("missing active picker %v", got)
		}
		time.Sleep(5 * time.Second)
		if hub.State().YikePicker != nil {
			t.Fatal("expired picker reported as active")
		}
	})
}
