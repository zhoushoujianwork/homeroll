package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "./homeroll.db"
	}
	return filepath.Join(home, ".homeroll", "ledger.db")
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: homeroll-core <scan|summary|dedupe|plan|connectors|serve> [flags]")
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "connectors":
		printJSON(connector.BuiltinSpecs())
	case "scan":
		fs := flag.NewFlagSet("scan", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		sourceName := fs.String("source-name", "Local Folder", "Display name of source")
		kind := fs.String("kind", string(domain.SourceLocal), "Source kind (local|yike-import)")
		scanPath := fs.String("path", "", "Directory path to scan (read-only)")
		_ = fs.Parse(args)
		if *scanPath == "" {
			fmt.Fprintln(os.Stderr, "--path is required")
			os.Exit(2)
		}
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()

		stats, err := connector.ScanLocalDirectory(db, *sourceName, domain.SourceKind(*kind), *scanPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scan failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(stats)

	case "summary":
		fs := flag.NewFlagSet("summary", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		sum, err := db.Summary()
		if err != nil {
			fmt.Fprintf(os.Stderr, "summary failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(sum)

	case "dedupe":
		fs := flag.NewFlagSet("dedupe", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		clusters, err := db.ListDuplicateClusters()
		if err != nil {
			fmt.Fprintf(os.Stderr, "dedupe failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(clusters)

	case "plan":
		fs := flag.NewFlagSet("plan", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		targetKind := fs.String("target-kind", string(domain.SourceGooglePhotos), "Target kind")
		targetLoc := fs.String("target", "GooglePhotos/FamilyArchive", "Target location")
		persist := fs.Bool("save", true, "Persist dry-run plan to ledger")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		plan, err := planner.BuildArchivePlan(db, domain.SourceKind(*targetKind), *targetLoc, *persist)
		if err != nil {
			fmt.Fprintf(os.Stderr, "plan failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(plan)

	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		addr := fs.String("addr", "127.0.0.1:47891", "Listen address")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		srv := server.New(db)
		fmt.Fprintf(os.Stderr, "homeroll-core listening on http://%s (db=%s)\n", *addr, *dbPath)
		if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		os.Exit(2)
	}
}
