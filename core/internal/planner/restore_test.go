package planner

import (
	"context"
	"fmt"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

// Keep existing cleanup round-trip fixtures exercising both steps without
// exposing an unconfirmed restore operation in production.
func RestoreTrashedItem(db *ledger.DB, id string) (ledger.CleanupLog, error) {
	ctx := context.Background()
	p, err := PreviewRestore(ctx, db, id)
	if err != nil {
		return ledger.CleanupLog{}, err
	}
	if p.Blocked != "" {
		return ledger.CleanupLog{}, fmt.Errorf("restore blocked: %s", p.Blocked)
	}
	return ApplyRestore(ctx, db, p, true)
}
