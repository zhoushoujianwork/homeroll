// Command preview-backfill stages small thumbnails from verified local copies.
// The default invocation reads no credentials and issues no network requests.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/previewbackfill"
	"os"
	"path/filepath"
)

func run() error {
	home, _ := os.UserHomeDir()
	path := flag.String("db", filepath.Join(home, ".homeroll", "ledger.db"), "read-only ledger")
	confirm := flag.Bool("confirm", false, "publish exactly the specified plan")
	id := flag.String("plan-id", "", "SHA-256 of the reviewed plan")
	flag.Parse()
	if *confirm != (*id != "") {
		return errors.New("confirmation requires a plan")
	}
	db, e := ledger.OpenPreviewReader(*path)
	if e != nil {
		return e
	}
	defer db.Close()
	st := previewbackfill.Status{PlanID: *id}
	report := func(next previewbackfill.Status) { st = next }
	if *confirm {
		e = previewbackfill.Publish(context.Background(), db, &connector.S3SecretStore{}, nil, st, report)
	} else {
		e = previewbackfill.Preview(context.Background(), db, report)
	}
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		previewbackfill.Status
		DryRun bool `json:"dry_run"`
	}{st, !*confirm})
}
func main() {
	if run() != nil {
		fmt.Fprintln(os.Stderr, "Backfill failed. Check target settings, approval and available storage.")
		os.Exit(1)
	}
}
