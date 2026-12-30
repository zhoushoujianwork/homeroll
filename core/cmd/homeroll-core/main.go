package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mcp"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
	"github.com/zhoushoujianwork/rollmori/core/internal/version"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/applephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/builtin"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/googlephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/s3oss"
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
		fmt.Fprintln(os.Stderr, "usage: homeroll-core <version|update-keygen|update-sign|scan|scan-s3|scan-takeout|scan-apple-photos|summary|dedupe|similar|plan|apply|sync-google-photos|snapshot|cloud-sync|connectors|serve|mcp> [flags]")
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "version":
		printJSON(version.Current())

	case "update-keygen":
		kp, err := updater.GenerateKeyPair()
		if err != nil {
			fmt.Fprintf(os.Stderr, "update-keygen failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(kp)

	case "update-sign":
		fs := flag.NewFlagSet("update-sign", flag.ExitOnError)
		privKey := fs.String("key", os.Getenv("HOMEROLL_UPDATE_PRIVATE_KEY"), "Base64 Ed25519 private key (or HOMEROLL_UPDATE_PRIVATE_KEY env)")
		filePath := fs.String("file", "", "Path to artifact file to hash and sign")
		ver := fs.String("version", version.Version, "Release SemVer string")
		buildNum := fs.Int("build", version.BuildNumber(), "Monotonic build number")
		channel := fs.String("channel", version.Channel, "Release channel (release|beta|dev)")
		platform := fs.String("platform", updater.DefaultPlatform(), "Platform key (e.g. darwin-aarch64, darwin-x86_64, windows-x86_64)")
		downloadURL := fs.String("url", "", "HTTPS (or localhost test) download URL for the artifact")
		minOS := fs.String("min-os", version.MinMacOS, "Minimum OS version required")
		notesFlag := fs.String("notes", "", "Release notes (newline-separated or ||-separated; defaults to built-in version notes)")
		feedOut := fs.String("feed-out", "", "Optional output path to write or merge UpdateFeed JSON")
		_ = fs.Parse(args)

		if strings.TrimSpace(*privKey) == "" {
			fmt.Fprintln(os.Stderr, "--key (or HOMEROLL_UPDATE_PRIVATE_KEY) is required")
			os.Exit(2)
		}
		if strings.TrimSpace(*filePath) == "" {
			fmt.Fprintln(os.Stderr, "--file is required")
			os.Exit(2)
		}
		if strings.TrimSpace(*downloadURL) == "" {
			fmt.Fprintln(os.Stderr, "--url is required")
			os.Exit(2)
		}

		shaHex, size, sigB64, err := updater.SignArtifact(*privKey, *filePath, *ver, *buildNum, *channel, *platform)
		if err != nil {
			fmt.Fprintf(os.Stderr, "update-sign failed: %v\n", err)
			os.Exit(1)
		}

		var notes []string
		if strings.TrimSpace(*notesFlag) != "" {
			rawNotes := strings.ReplaceAll(*notesFlag, "||", "\n")
			for _, line := range strings.Split(rawNotes, "\n") {
				if s := strings.TrimSpace(line); s != "" {
					notes = append(notes, s)
				}
			}
		}
		if len(notes) == 0 {
			notes = append(notes, version.ReleaseNotes...)
		}

		feed := updater.UpdateFeed{
			Version:   *ver,
			Build:     *buildNum,
			Channel:   strings.ToLower(strings.TrimSpace(*channel)),
			PubDate:   time.Now().UTC().Format(time.RFC3339),
			MinOS:     *minOS,
			Notes:     notes,
			Platforms: map[string]updater.FeedPlatform{},
		}

		if *feedOut != "" {
			if existingBytes, readErr := os.ReadFile(*feedOut); readErr == nil {
				var existing updater.UpdateFeed
				if json.Unmarshal(existingBytes, &existing) == nil &&
					existing.Version == feed.Version &&
					existing.Build == feed.Build &&
					strings.EqualFold(existing.Channel, feed.Channel) &&
					existing.Platforms != nil {
					feed.Platforms = existing.Platforms
				}
			}
		}

		feed.Platforms[*platform] = updater.FeedPlatform{
			URL:       *downloadURL,
			Size:      size,
			SHA256:    shaHex,
			Signature: sigB64,
		}

		if *feedOut != "" {
			if err := os.MkdirAll(filepath.Dir(*feedOut), 0o755); err != nil {
				fmt.Fprintf(os.Stderr, "create feed output dir: %v\n", err)
				os.Exit(1)
			}
			encoded, err := json.MarshalIndent(feed, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "marshal feed: %v\n", err)
				os.Exit(1)
			}
			if err := os.WriteFile(*feedOut, append(encoded, '\n'), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "write feed file: %v\n", err)
				os.Exit(1)
			}
		}

		printJSON(feed)

	case "connectors":
		printJSON(source.BuiltinSpecs())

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

		stats, err := builtin.ScanDirectory(context.Background(), scancatalog.Borrow(db), *sourceName, domain.SourceKind(*kind), *scanPath, nil)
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

	case "similar":
		fs := flag.NewFlagSet("similar", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		maxDist := fs.Int("max-distance", 8, "Max perceptual Hamming distance")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		clusters, err := db.ListSimilarClusters(*maxDist)
		if err != nil {
			fmt.Fprintf(os.Stderr, "similar failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(clusters)

	case "scan-s3":
		fs := flag.NewFlagSet("scan-s3", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		sourceName := fs.String("source-name", "", "Display name of S3/OSS bucket")
		endpoint := fs.String("endpoint", "", "S3-compatible endpoint URL")
		region := fs.String("region", "oss-cn-hangzhou", "Region")
		bucket := fs.String("bucket", "", "Bucket name")
		prefix := fs.String("prefix", "", "Optional key prefix")
		ak := fs.String("ak", os.Getenv("HOMEROLL_S3_AK"), "Access Key ID")
		sk := fs.String("sk", os.Getenv("HOMEROLL_S3_SK"), "Secret Access Key")
		pathStyle := fs.Bool("path-style", false, "Use path-style URLs")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		stats, err := s3oss.Bucket{
			SourceName:      *sourceName,
			Endpoint:        *endpoint,
			Region:          *region,
			Bucket:          *bucket,
			Prefix:          *prefix,
			AccessKeyID:     *ak,
			SecretAccessKey: *sk,
			PathStyle:       *pathStyle,
		}.Scan(context.Background(), scancatalog.Borrow(db), nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scan-s3 failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(stats)

	case "apply":
		fs := flag.NewFlagSet("apply", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		planID := fs.String("plan-id", "", "Dry-run plan ID to apply")
		confirm := fs.Bool("confirm", false, "Explicitly confirm non-destructive archive copy")
		_ = fs.Parse(args)
		if *planID == "" {
			fmt.Fprintln(os.Stderr, "--plan-id is required")
			os.Exit(2)
		}
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		res, err := planner.ApplyLocalPlan(db, *planID, *confirm)
		if err != nil {
			fmt.Fprintf(os.Stderr, "apply failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)

	case "scan-takeout":
		fs := flag.NewFlagSet("scan-takeout", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		sourceName := fs.String("source-name", "Google Photos Takeout", "Source label")
		takeoutPath := fs.String("path", "", "Extracted Google Takeout directory")
		_ = fs.Parse(args)
		if *takeoutPath == "" {
			fmt.Fprintln(os.Stderr, "--path is required")
			os.Exit(2)
		}
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		stats, err := googlephotos.Takeout{Name: *sourceName, Path: *takeoutPath}.Scan(context.Background(), scancatalog.Borrow(db), nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scan-takeout failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(stats)

	case "scan-apple-photos":
		fs := flag.NewFlagSet("scan-apple-photos", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		sourceName := fs.String("source-name", "Mac Apple Photos", "Source label")
		helperBin := fs.String("helper", "", "Optional explicit path to homeroll-apple-photos binary")
		limit := fs.Int("limit", 2000, "Maximum PhotoKit records to fetch")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		stats, err := applephotos.Library{Name: *sourceName, Helper: *helperBin, Limit: *limit}.Scan(context.Background(), scancatalog.Borrow(db), nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scan-apple-photos failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(stats)

	case "sync-google-photos":
		fs := flag.NewFlagSet("sync-google-photos", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		planID := fs.String("plan-id", "", "Dry-run plan ID")
		token := fs.String("token", os.Getenv("HOMEROLL_GOOGLE_TOKEN"), "Google OAuth access token (photoslibrary.appendonly)")
		album := fs.String("album", "RollMori Family", "Album title to create")
		confirm := fs.Bool("confirm", false, "Explicitly confirm upload")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		res, err := connector.SyncPlanToGooglePhotos(context.Background(), db, connector.GooglePhotosSyncConfig{
			PlanID:      *planID,
			AccessToken: *token,
			AlbumTitle:  *album,
			Confirm:     *confirm,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sync-google-photos failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)

	case "snapshot":
		fs := flag.NewFlagSet("snapshot", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		mode := fs.String("mode", "export", "export or import")
		filePath := fs.String("file", "", "JSON snapshot file path")
		device := fs.String("device", "", "Device label when exporting")
		_ = fs.Parse(args)
		if *filePath == "" {
			fmt.Fprintln(os.Stderr, "--file is required")
			os.Exit(2)
		}
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		if *mode == "export" {
			snap, err := db.ExportSnapshotToFile(*device, *filePath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "export failed: %v\n", err)
				os.Exit(1)
			}
			printJSON(map[string]any{"mode": "export", "file": *filePath, "device": snap.DeviceName, "assets": len(snap.Assets), "replicas": len(snap.Replicas)})
		} else {
			res, err := db.ImportSnapshotFromFile(*filePath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "import failed: %v\n", err)
				os.Exit(1)
			}
			printJSON(res)
		}

	case "cloud-sync":
		fs := flag.NewFlagSet("cloud-sync", flag.ExitOnError)
		dbPath := fs.String("db", defaultDBPath(), "SQLite ledger path")
		action := fs.String("action", "both", "push, pull, or both")
		endpoint := fs.String("endpoint", "", "S3/OSS/COS/R2 endpoint URL")
		region := fs.String("region", "oss-cn-hangzhou", "Region")
		bucket := fs.String("bucket", "", "Sync bucket name")
		prefix := fs.String("prefix", "", "Optional prefix")
		ak := fs.String("ak", os.Getenv("HOMEROLL_S3_AK"), "Access Key ID")
		sk := fs.String("sk", os.Getenv("HOMEROLL_S3_SK"), "Secret Access Key")
		device := fs.String("device", "", "Device label")
		pathStyle := fs.Bool("path-style", false, "Use path-style URLs")
		_ = fs.Parse(args)
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()
		res, err := connector.SyncWithS3Cloud(context.Background(), db, *action, connector.CloudSyncConfig{
			Endpoint:        *endpoint,
			Region:          *region,
			Bucket:          *bucket,
			Prefix:          *prefix,
			AccessKeyID:     *ak,
			SecretAccessKey: *sk,
			DeviceName:      *device,
			PathStyle:       *pathStyle,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "cloud-sync failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)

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

		// Claim the service address before restoring any persistent workers
		// or replacing the live daemon's MCP socket.
		listener, err := net.Listen("tcp", *addr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "listen: %v\n", err)
			os.Exit(1)
		}
		defer listener.Close()
		db, err := ledger.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()

		hub := hruntime.NewHub()
		upd := updater.NewManager(db, updater.Options{
			Channel:   os.Getenv("HOMEROLL_CHANNEL"),
			FeedURL:   os.Getenv("HOMEROLL_UPDATE_FEED_URL"),
			PublicKey: os.Getenv("HOMEROLL_UPDATE_PUBLIC_KEY"),
		})

		router := mcp.NewRouterWithUpdater(db, hub, upd)
		indexCtx, cancelIndex := context.WithCancel(context.Background())
		defer cancelIndex()
		go connector.IndexLiveExports(indexCtx, db, "")
		srv := server.NewDesktopServer(db, hub, upd)
		defer srv.Close()
		if root, err := db.LibraryRoot(); err == nil && root != "" {
			if err := os.MkdirAll(root, 0o700); err != nil {
				fmt.Fprintln(os.Stderr, "RollMori original library unavailable:", err)
			}
		}
		srv.StartLibraryWorker(indexCtx)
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

		fmt.Fprintf(os.Stderr, "homeroll-core HTTP listening on http://%s (db=%s)\n", *addr, *dbPath)
		if err := http.Serve(listener, srv.Handler()); err != nil {
			_ = srv.Close()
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

		upd := updater.NewManager(db, updater.Options{Channel: os.Getenv("HOMEROLL_CHANNEL")})
		router := mcp.NewRouterWithUpdater(db, hruntime.NewHub(), upd)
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
