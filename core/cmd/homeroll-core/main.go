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
	"github.com/zhoushoujianwork/homeroll/core/internal/mcp"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func defaultHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".homeroll")
}

func defaultDBPath() string {
	if env := os.Getenv("HOMEROLL_DB"); env != "" {
		return env
	}
	return filepath.Join(defaultHomeDir(), "ledger.db")
}

func defaultMCPSocketPath() string {
	if env := os.Getenv("HOMEROLL_MCP_SOCKET"); env != "" {
		return env
	}
	return filepath.Join(defaultHomeDir(), "mcp", "bridge.sock")
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: homeroll-core <scan|summary|dedupe|plan|connectors|serve|mcp> [flags]")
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
		addr := fs.String("addr", "127.0.0.1:47891", "HTTP listen address")
		mcpSocket := fs.String("mcp-socket", defaultMCPSocketPath(), "DeskLoop Unix domain socket path for live MCP control (empty to disable)")
		_ = fs.Parse(args)

		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()

		hub := hruntime.NewHub()
		router := mcp.NewRouter(db, hub)
		if *mcpSocket != "" {
			ln, err := router.ServeUnixSocket(*mcpSocket)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: mcp unix socket disabled (%v)\n", err)
			} else {
				defer ln.Close()
				defer os.Remove(*mcpSocket)
				fmt.Fprintf(os.Stderr, "homeroll-core MCP socket listening on %s\n", *mcpSocket)
			}
		}

		srv := server.New(db, hub)
		fmt.Fprintf(os.Stderr, "homeroll-core HTTP listening on http://%s (db=%s)\n", *addr, *dbPath)
		if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}

	case "mcp":
		fs := flag.NewFlagSet("mcp", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path for standalone fallback")
		socketPath := fs.String("socket", defaultMCPSocketPath(), "Live daemon MCP Unix socket path to bridge when running")
		standalone := fs.Bool("standalone", false, "Force standalone headless mode without checking live daemon socket")
		_ = fs.Parse(args)

		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()

		router := mcp.NewRouter(db, hruntime.NewHub())
		targetSocket := *socketPath
		if *standalone {
			targetSocket = ""
		}
		if err := router.ServeSmartStdio(targetSocket, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "mcp stdio error: %v\n", err)
			os.Exit(1)
		}

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		os.Exit(2)
	}
}
