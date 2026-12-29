package ledger

import (
	"path/filepath"
	"testing"
)

func TestMobileInboxPathRecognition(t *testing.T) {
	for _, base := range []string{"HomeRoll Mobile Inbox", "RollMori Mobile Inbox"} {
		root := filepath.Join(t.TempDir(), base)
		if !isLegacyMobileSource("", root) || !isLegacyMobileSource("", filepath.Join(root, "Phone")) || isLegacyMobileSource("", root+" extras") {
			t.Fatalf("unexpected inbox recognition for %q", root)
		}
	}
}
