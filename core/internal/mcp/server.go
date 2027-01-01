package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photoreview"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
	"github.com/zhoushoujianwork/rollmori/core/internal/version"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/applephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/builtin"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/googlephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/s3oss"
)

var ServerVersion = version.Version

var supportedProtocolVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
	"2025-11-25": true,
}

type Tool struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
	ReadOnly    bool
	Handler     func(args map[string]any) (any, error)
}

func (t Tool) Definition() map[string]any {
	props := t.Properties
	if props == nil {
		props = map[string]any{}
	}
	req := t.Required
	if req == nil {
		req = []string{}
	}
	return map[string]any{
		"name":        t.Name,
		"description": t.Description,
		"inputSchema": map[string]any{
			"type":                 "object",
			"properties":           props,
			"required":             req,
			"additionalProperties": false,
		},
		"annotations": map[string]any{
			"readOnlyHint":    t.ReadOnly,
			"destructiveHint": false,
			"openWorldHint":   false,
		},
	}
}

type Router struct {
	db               *ledger.DB
	hub              *hruntime.Hub
	updater          *updater.Manager
	s3SecretStore    *connector.S3SecretStore
	aliyunRAMBaseURL string
	aliyunSTSBaseURL string
	aliyunConfigPath string
	aliyunHTTPClient *http.Client
	tools            []Tool
	toolByName       map[string]Tool
}

// SetS3SecretStoreForTest overrides the S3 secret store used by MCP tools in hermetic tests.
func (r *Router) SetS3SecretStoreForTest(store *connector.S3SecretStore) {
	if store == nil {
		r.s3SecretStore = &connector.S3SecretStore{}
	} else {
		r.s3SecretStore = store
	}
}

// SetAliyunProvisionEndpointsForTest overrides Aliyun RAM/STS endpoints and config path in hermetic tests.
func (r *Router) SetAliyunProvisionEndpointsForTest(ramBaseURL, stsBaseURL, configPath string, client *http.Client) {
	r.aliyunRAMBaseURL = strings.TrimSpace(ramBaseURL)
	r.aliyunSTSBaseURL = strings.TrimSpace(stsBaseURL)
	r.aliyunConfigPath = strings.TrimSpace(configPath)
	r.aliyunHTTPClient = client
}

func (r *Router) s3Store() *connector.S3SecretStore {
	if r.s3SecretStore == nil {
		return &connector.S3SecretStore{}
	}
	return r.s3SecretStore
}

func NewRouter(db *ledger.DB, hub *hruntime.Hub) *Router {
	return NewRouterWithUpdater(db, hub, nil)
}

// Select the Beta tools before registering any schemas. Changing the updater
// later must not change which tools a running MCP server can invoke.
func NewRouterWithUpdater(db *ledger.DB, hub *hruntime.Hub, upd *updater.Manager) *Router {
	if hub == nil {
		hub = hruntime.NewHub()
	}
	if upd == nil {
		upd = updater.NewManager(db, updater.Options{})
	}
	upd.SetOnChange(func(st updater.State) {
		hub.SetAppMetadata(st.InstalledVersion, st.InstalledBuild, st.Channel, st.BundleID)
		hub.SetUpdaterState(st)
	})

	r := &Router{
		db:            db,
		hub:           hub,
		s3SecretStore: &connector.S3SecretStore{},
		toolByName:    map[string]Tool{},
	}
	r.SetUpdater(upd)
	r.registerBuiltins(version.PhotoBetaEnabled(upd.State().Channel))
	return r
}

// SetUpdater attaches a shared updater.Manager so HTTP and MCP operate on the same instance.
func (r *Router) SetUpdater(u *updater.Manager) {
	if u == nil {
		return
	}
	r.updater = u
	initSt := u.State()
	r.hub.SetAppMetadata(initSt.InstalledVersion, initSt.InstalledBuild, initSt.Channel, initSt.BundleID)
	r.hub.SetUpdaterState(initSt)
}

// Updater returns the updater.Manager attached to this MCP router.
func (r *Router) Updater() *updater.Manager {
	return r.updater
}

func (r *Router) register(t Tool) {
	r.tools = append(r.tools, t)
	r.toolByName[t.Name] = t
}

func (r *Router) registerBuiltins(photoBeta bool) {
	r.register(Tool{
		Name:        "homeroll_get_summary",
		Description: "Return the family photo ledger summary: connected sources with per-source total indexed and newly contributed asset counts, unique assets, physical replicas, duplicate clusters, and reclaimable space.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			return r.db.Summary()
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_connectors",
		Description: "List RollMori's supported storage connectors (Local, Apple Photos, Aliyun OSS/S3, Google Photos, YiKe) and their status.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			return map[string]any{"connectors": source.BuiltinSpecs()}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_assets",
		Description: "List deduplicated logical family assets from the SQLite ledger, optionally filtered by media_type or category.",
		Properties: map[string]any{
			"media_type": map[string]any{"type": "string", "enum": []string{"photo", "raw", "video", "panorama360"}},
			"category":   map[string]any{"type": "string", "enum": []string{"family", "non_photo", "screenshot", "unclassified"}},
			"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			mt, _ := args["media_type"].(string)
			cat, _ := args["category"].(string)
			limit := 100
			if v, ok := args["limit"].(float64); ok && v > 0 {
				limit = int(v)
			}
			assets, err := r.db.ListAssetsFiltered(mt, cat, limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(assets), "assets": assets}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_duplicates",
		Description: "List cross-source duplicate clusters with the automatically chosen canonical master replica and redundant copies.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			clusters, err := r.db.ListDuplicateClusters()
			if err != nil {
				return nil, err
			}
			return map[string]any{"cluster_count": len(clusters), "clusters": clusters}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_scan_local",
		Description: "Perform a strictly read-only scan of a local folder, external drive, or YiKe export directory into the family ledger.",
		Properties: map[string]any{
			"path":        map[string]any{"type": "string", "description": "Absolute path to directory to scan (read-only)."},
			"source_name": map[string]any{"type": "string", "description": "Human-friendly source label."},
			"kind":        map[string]any{"type": "string", "enum": []string{"local", "yike-import"}},
		},
		Required: []string{"path"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			path, _ := args["path"].(string)
			name, _ := args["source_name"].(string)
			kindStr, _ := args["kind"].(string)
			if strings.TrimSpace(path) == "" {
				return nil, fmt.Errorf("path is required")
			}
			if name == "" {
				name = filepath.Base(path)
			}
			kind := domain.SourceLocal
			if kindStr != "" {
				kind = domain.SourceKind(kindStr)
			}
			stats, err := builtin.ScanDirectory(context.Background(), scancatalog.Borrow(r.db), name, kind, path, nil)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("scan_completed", "mcp", map[string]any{
				"source_id":      stats.SourceID,
				"source_name":    stats.SourceName,
				"media_indexed":  stats.MediaIndexed,
				"duplicate_hits": stats.DuplicateHits,
			})
			return stats, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_set_asset_category",
		Description: "Classify a logical asset as family, non_photo, screenshot, or unclassified for human-in-the-loop review.",
		Properties: map[string]any{
			"asset_id": map[string]any{"type": "string"},
			"category": map[string]any{"type": "string", "enum": []string{"family", "non_photo", "screenshot", "unclassified"}},
		},
		Required: []string{"asset_id", "category"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			assetID, _ := args["asset_id"].(string)
			cat, _ := args["category"].(string)
			if err := r.db.SetAssetCategory(assetID, domain.AssetCategory(cat)); err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("asset_categorized", "mcp", map[string]any{
				"asset_id": assetID,
				"category": cat,
			})
			return map[string]any{"ok": true, "asset_id": assetID, "category": cat}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_preview_plan",
		Description: "Generate a safe, non-destructive Dry-Run archive/sync plan from canonical masters without modifying any source files. Supports optional screenshot compression and best-only burst filtering.",
		Properties: map[string]any{
			"target_kind":         map[string]any{"type": "string", "enum": []string{"google-photos", "local", "s3-oss"}},
			"target_location":     map[string]any{"type": "string"},
			"persist":             map[string]any{"type": "boolean"},
			"screenshot_mode":     map[string]any{"type": "string", "enum": []string{"compress", "original", "skip"}},
			"screenshot_quality":  map[string]any{"type": "integer", "minimum": 55, "maximum": 95},
			"screenshot_max_edge": map[string]any{"type": "integer", "minimum": 0, "maximum": 8192},
			"burst_mode":          map[string]any{"type": "string", "enum": []string{"best_only", "all"}},
		},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			tk := domain.SourceGooglePhotos
			if v, ok := args["target_kind"].(string); ok && v != "" {
				tk = domain.SourceKind(v)
			}
			tl := "GooglePhotos/FamilyArchive"
			if v, ok := args["target_location"].(string); ok && v != "" {
				tl = v
			}
			persist := true
			if v, ok := args["persist"].(bool); ok {
				persist = v
			}
			opts := planner.PlanOptions{
				ScreenshotMode: strArg(args, "screenshot_mode"),
				BurstMode:      strArg(args, "burst_mode"),
			}
			if v, ok := args["screenshot_quality"].(float64); ok && v > 0 {
				opts.ScreenshotQuality = int(v)
			}
			if v, ok := args["screenshot_max_edge"].(float64); ok && v > 0 {
				opts.ScreenshotMaxEdge = int(v)
			}
			plan, err := planner.BuildArchivePlanWithOptions(r.db, tk, tl, persist, opts)
			if err != nil {
				return nil, err
			}
			r.hub.RecordPlan(plan.ID, "mcp")
			return plan, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_get_ui_state",
		Description: "Inspect the live RollMori desktop UI state (active tab, connected UI count, last AI action, latest plan ID, optional yike_picker download counts). Picker activity does not establish login status.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			return r.hub.State(), nil
		},
	})

	appActions := []string{
		"navigate_overview", "navigate_timeline", "navigate_dedupe", "navigate_plan",
		"navigate_family", "navigate_settings", "navigate_ai", "refresh_ledger",
		"check_updates", "open_update_popover", "close_update_popover", "set_update_preview",
		"restart_and_install", "install_on_quit",
	}
	r.register(Tool{
		Name:        "homeroll_trigger_app_action",
		Description: "Drive the live RollMori desktop window via the listed DeskLoop App Actions.",
		Properties: map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": appActions,
			},
			"asset_id":     map[string]any{"type": "string"},
			"preview":      map[string]any{"type": "object", "description": "Optional deterministic preview payload for set_update_preview (Dev QA only)."},
			"open_popover": map[string]any{"type": "boolean", "description": "Optional flag for set_update_preview to open or close the update popover."},
		},
		Required: []string{"action"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			action, _ := args["action"].(string)
			params := map[string]any{}
			if aid, ok := args["asset_id"].(string); ok && aid != "" {
				params["asset_id"] = aid
			}
			if prev, ok := args["preview"]; ok && prev != nil {
				params["preview"] = prev
			}
			if openPop, ok := args["open_popover"].(bool); ok {
				params["open_popover"] = openPop
			}
			return r.hub.TriggerAppAction(action, "mcp", params)
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_similar",
		Description: "List 64-bit dHash visual comparisons for manual review only. The reference is not proof of an original or backup. Never use these results for cleanup.",
		Properties: map[string]any{
			"max_distance": map[string]any{"type": "integer", "minimum": 1, "maximum": 24, "description": "Maximum Hamming distance (default 8)."},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			maxDist := 8
			if v, ok := args["max_distance"].(float64); ok && v > 0 {
				maxDist = int(v)
			}
			clusters, err := r.db.ListSimilarClusters(maxDist)
			if err != nil {
				return nil, err
			}
			return map[string]any{"max_distance": maxDist, "cluster_count": len(clusters), "clusters": clusters}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_scan_s3",
		Description: "Perform a strictly read-only scan of an Aliyun OSS, Tencent COS, or S3-compatible bucket into the family ledger via SigV4 ListObjectsV2.",
		Properties: map[string]any{
			"source_name":       map[string]any{"type": "string"},
			"endpoint":          map[string]any{"type": "string", "description": "S3-compatible endpoint URL, e.g. https://oss-cn-hangzhou.aliyuncs.com"},
			"region":            map[string]any{"type": "string"},
			"bucket":            map[string]any{"type": "string"},
			"prefix":            map[string]any{"type": "string"},
			"access_key_id":     map[string]any{"type": "string"},
			"secret_access_key": map[string]any{"type": "string"},
			"path_style":        map[string]any{"type": "boolean"},
			"max_keys":          map[string]any{"type": "integer", "minimum": 1, "maximum": 50000},
		},
		Required: []string{"endpoint", "bucket"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			cfg := s3oss.Bucket{
				SourceName:      strArg(args, "source_name"),
				Endpoint:        strArg(args, "endpoint"),
				Region:          strArg(args, "region"),
				Bucket:          strArg(args, "bucket"),
				Prefix:          strArg(args, "prefix"),
				AccessKeyID:     strArg(args, "access_key_id"),
				SecretAccessKey: strArg(args, "secret_access_key"),
			}
			if ps, ok := args["path_style"].(bool); ok {
				cfg.PathStyle = ps
			}
			if strings.TrimSpace(cfg.AccessKeyID) == "" && strings.TrimSpace(cfg.SecretAccessKey) == "" {
				if vak, vsk, ok := r.s3Store().ResolveForDestination(connector.CloudSyncConfig{
					Endpoint:  cfg.Endpoint,
					Region:    cfg.Region,
					Bucket:    cfg.Bucket,
					Prefix:    cfg.Prefix,
					PathStyle: cfg.PathStyle,
				}); ok {
					cfg.AccessKeyID = vak
					cfg.SecretAccessKey = vsk
				}
			}
			if mk, ok := args["max_keys"].(float64); ok && mk > 0 {
				cfg.MaxKeys = int(mk)
			}
			stats, err := cfg.Scan(context.Background(), scancatalog.Borrow(r.db), nil)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("scan_completed", "mcp", map[string]any{
				"source_id":     stats.SourceID,
				"source_name":   stats.SourceName,
				"media_indexed": stats.MediaIndexed,
			})
			return stats, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_apply_plan",
		Description: "Execute an approved Dry-Run archive plan to a local/staging directory idempotently without modifying or deleting source files. Requires explicit confirm=true.",
		Properties: map[string]any{
			"plan_id": map[string]any{"type": "string"},
			"confirm": map[string]any{"type": "boolean", "description": "Must be true after explicit user confirmation."},
		},
		Required: []string{"plan_id", "confirm"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			planID := strArg(args, "plan_id")
			confirm, _ := args["confirm"].(bool)
			res, err := planner.ApplyLocalPlan(r.db, planID, confirm)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("plan_applied", "mcp", map[string]any{
				"plan_id":      res.PlanID,
				"copied_count": res.CopiedCount,
				"status":       res.Status,
			})
			return res, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_scan_takeout",
		Description: "Perform a strictly read-only scan of an extracted Google Photos Takeout folder, recovering capture dates from sidecar JSON files for cross-source deduplication.",
		Properties: map[string]any{
			"path":        map[string]any{"type": "string", "description": "Absolute path to extracted Google Takeout directory."},
			"source_name": map[string]any{"type": "string"},
		},
		Required: []string{"path"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			path := strArg(args, "path")
			name := strArg(args, "source_name")
			stats, err := googlephotos.Takeout{Name: name, Path: path}.Scan(context.Background(), scancatalog.Borrow(r.db), nil)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("scan_completed", "mcp", map[string]any{
				"source_id":     stats.SourceID,
				"source_name":   stats.SourceName,
				"media_indexed": stats.MediaIndexed,
			})
			return stats, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_scan_apple_photos",
		Description: "Invoke the macOS native Swift PhotoKit helper read-only to index Apple Photos metadata without touching .photoslibrary database files.",
		Properties: map[string]any{
			"source_name": map[string]any{"type": "string"},
			"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 50000},
		},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			name := strArg(args, "source_name")
			limit := 2000
			if v, ok := args["limit"].(float64); ok && v > 0 {
				limit = int(v)
			}
			stats, err := applephotos.Library{Name: name, Limit: limit}.Scan(context.Background(), scancatalog.Borrow(r.db), nil)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("scan_completed", "mcp", map[string]any{
				"source_id":     stats.SourceID,
				"source_name":   stats.SourceName,
				"media_indexed": stats.MediaIndexed,
			})
			return stats, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_sync_google_photos",
		Description: "Upload canonical family assets from an approved plan to Google Photos using official photoslibrary.appendonly API (idempotent, requires confirm=true and OAuth access_token).",
		Properties: map[string]any{
			"plan_id":      map[string]any{"type": "string"},
			"access_token": map[string]any{"type": "string", "description": "Google OAuth 2.0 access token with photoslibrary.appendonly scope."},
			"album_title":  map[string]any{"type": "string", "description": "Optional album name to create and attach uploaded items to."},
			"confirm":      map[string]any{"type": "boolean", "description": "Must be true after explicit user confirmation."},
		},
		Required: []string{"plan_id", "access_token", "confirm"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			confirm, _ := args["confirm"].(bool)
			res, err := connector.SyncPlanToGooglePhotos(context.Background(), r.db, connector.GooglePhotosSyncConfig{
				PlanID:      strArg(args, "plan_id"),
				AccessToken: strArg(args, "access_token"),
				AlbumTitle:  strArg(args, "album_title"),
				Confirm:     confirm,
			})
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("plan_applied", "mcp", map[string]any{
				"plan_id":        res.PlanID,
				"uploaded_count": res.UploadedCount,
				"status":         res.Status,
			})
			return res, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_members",
		Description: "List all family members registered in the RollMori family ledger.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			members, err := r.db.ListMembers()
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(members), "members": members}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_add_member",
		Description: "Add a new family member (e.g. Mom, Dad, Grandparents) to the family photo ledger.",
		Properties: map[string]any{
			"name": map[string]any{"type": "string", "description": "Display name of the family member."},
			"role": map[string]any{"type": "string", "enum": []string{"owner", "member", "viewer"}},
		},
		Required: []string{"name"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			m, err := r.db.AddMember(strArg(args, "name"), strArg(args, "role"))
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("member_added", "mcp", map[string]any{"member_id": m.ID, "name": m.Name})
			return m, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_sync_snapshot",
		Description: "Export or idempotently import a BYOS cross-device family ledger snapshot JSON file (metadata only) to aggregate photos across Mac, Windows, and family members without a central server.",
		Properties: map[string]any{
			"mode":        map[string]any{"type": "string", "enum": []string{"export", "import"}},
			"file_path":   map[string]any{"type": "string", "description": "Path to write or read the JSON snapshot file."},
			"device_name": map[string]any{"type": "string", "description": "Optional device label when exporting (e.g. dad-macbook, mom-windows)."},
		},
		Required: []string{"mode", "file_path"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			mode := strArg(args, "mode")
			filePath := strArg(args, "file_path")
			switch mode {
			case "export":
				snap, err := r.db.ExportSnapshotToFile(strArg(args, "device_name"), filePath)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"mode":        "export",
					"file_path":   filePath,
					"device_name": snap.DeviceName,
					"members":     len(snap.Members),
					"sources":     len(snap.Sources),
					"assets":      len(snap.Assets),
					"replicas":    len(snap.Replicas),
				}, nil
			case "import":
				res, err := r.db.ImportSnapshotFromFile(filePath)
				if err != nil {
					return nil, err
				}
				r.hub.RecordLedgerMutation("snapshot_merged", "mcp", map[string]any{
					"source_device": res.SourceDevice,
					"new_assets":    res.NewFamilyAssets,
					"dupes":         res.CrossDeviceDupes,
				})
				return res, nil
			default:
				return nil, fmt.Errorf("mode must be export or import")
			}
		},
	})
	captureTabs := []string{"timeline", "timeline_year", "timeline_month", "timeline_day", "timeline_bursts", "explore", "explore_places", "printing", "overview", "dedupe", "dedupe_similar", "dedupe_compare", "dedupe_cloud", "plan", "plan_results", "plan_quicklook", "plan_disks", "plan_history", "plan_release", "family", "mobile", "settings", "sources_config", "yike_login", "google_login", "discover_sources", "oss_wizard", "restore_settings", "restore_preview", "ai", "ai_models"}
	// Fixture views open previews. Do not expose them in normal desktop sessions.
	fixtureTabs := []string{"plan_coverage", "plan_repair", "plan_existing", "plan_workspace", "plan_stage", "plan_finish", "timeline_pending", "timeline_ready", "timeline_review", "timeline_batch", "timeline_poster", "timeline_recycle", "dedupe_batch"}
	hiddenFixture := r.Updater().State().Channel == "dev" && os.Getenv("HOMEROLL_VERIFY_HIDDEN") == "1" &&
		os.Getenv("HOMEROLL_MOBILE_DISABLE_LAN") == "1"
	if hiddenFixture {
		captureTabs = append(captureTabs, fixtureTabs...)
	}
	if photoBeta {
		captureTabs = append(captureTabs, "ai_search")
	}
	r.register(Tool{
		Name:        "homeroll_capture_window",
		Description: "Capture a zero-permission in-process PNG screenshot of the live RollMori desktop window (optional tab switch and window width/height for responsive visual verification).",
		Properties: map[string]any{
			"include_image": map[string]any{"type": "boolean", "description": "Include base64 PNG image block in MCP response (default true)."},
			"tab":           map[string]any{"type": "string", "enum": captureTabs},
			"width":         map[string]any{"type": "integer", "minimum": 640, "maximum": 3840},
			"height":        map[string]any{"type": "integer", "minimum": 420, "maximum": 2400},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			includeImage := true
			if v, ok := args["include_image"].(bool); ok {
				includeImage = v
			}
			tab := strArg(args, "tab")
			if !hiddenFixture && slices.Contains(fixtureTabs, tab) {
				return nil, errors.New("capture requires a hidden Dev fixture")
			}
			if !photoBeta && tab == "ai_search" {
				return nil, errors.New(photoreview.SearchBetaOnly)
			}
			w, h := 0, 0
			if v, ok := args["width"].(float64); ok && v > 0 {
				w = int(v)
			}
			if v, ok := args["height"].(float64); ok && v > 0 {
				h = int(v)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			capRes, err := r.hub.RequestWindowCapture(ctx, tab, w, h)
			if err != nil {
				return nil, err
			}
			metaBytes, _ := json.Marshal(map[string]any{
				"window": "main",
				"path":   capRes.Path,
				"width":  capRes.Width,
				"height": capRes.Height,
				"bytes":  capRes.Bytes,
			})
			content := []map[string]any{
				{"type": "text", "text": string(metaBytes)},
			}
			if includeImage && capRes.Base64 != "" {
				content = append(content, map[string]any{
					"type":     "image",
					"mimeType": "image/png",
					"data":     capRes.Base64,
				})
			}
			return map[string]any{"content": content}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_cloud_sync",
		Description: "Synchronize family photo ledger snapshots bidirectionally with any S3-compatible cloud bucket (Aliyun OSS, Tencent COS, Cloudflare R2, AWS S3, MinIO) for serverless multi-device sync.",
		Properties: map[string]any{
			"action":            map[string]any{"type": "string", "enum": []string{"push", "pull", "both"}},
			"endpoint":          map[string]any{"type": "string"},
			"region":            map[string]any{"type": "string"},
			"bucket":            map[string]any{"type": "string"},
			"prefix":            map[string]any{"type": "string"},
			"access_key_id":     map[string]any{"type": "string"},
			"secret_access_key": map[string]any{"type": "string"},
			"device_name":       map[string]any{"type": "string"},
			"path_style":        map[string]any{"type": "boolean"},
		},
		Required: []string{"endpoint", "bucket"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			action := strArg(args, "action")
			if action == "" {
				action = "both"
			}
			cfg := connector.CloudSyncConfig{
				Endpoint:        strArg(args, "endpoint"),
				Region:          strArg(args, "region"),
				Bucket:          strArg(args, "bucket"),
				Prefix:          strArg(args, "prefix"),
				AccessKeyID:     strArg(args, "access_key_id"),
				SecretAccessKey: strArg(args, "secret_access_key"),
				DeviceName:      strArg(args, "device_name"),
			}
			if ps, ok := args["path_style"].(bool); ok {
				cfg.PathStyle = ps
			}
			if strings.TrimSpace(cfg.AccessKeyID) == "" && strings.TrimSpace(cfg.SecretAccessKey) == "" {
				if vak, vsk, ok := r.s3Store().ResolveForDestination(cfg); ok {
					cfg.AccessKeyID = vak
					cfg.SecretAccessKey = vsk
				}
			}
			res, err := connector.SyncWithS3Cloud(context.Background(), r.db, action, cfg)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("snapshot_merged", "mcp", map[string]any{
				"bucket":         res.Bucket,
				"action":         res.Action,
				"pulled_devices": res.PulledDevices,
				"merged_assets":  res.MergedAssets,
			})
			return res, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_discover_local",
		Description: "Safely probe common local photo directories (Pictures, Desktop, Downloads, mounted external drives, Takeout, YiKe exports, Apple Photos library) read-only to discover candidate sources.",
		Properties: map[string]any{
			"roots": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Optional explicit root directories to probe instead of default system folders.",
			},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			var roots []string
			if raw, ok := args["roots"].([]any); ok {
				for _, item := range raw {
					if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
						roots = append(roots, s)
					}
				}
			}
			candidates, err := builtin.Discover(context.Background(), scancatalog.Borrow(r.db), roots)
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(candidates), "candidates": candidates}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_rescan_sources",
		Description: "Perform a fast incremental read-only rescan on one connected local source (by source_id) or all connected local/Takeout/YiKe sources, skipping unchanged files.",
		Properties: map[string]any{
			"source_id": map[string]any{"type": "string", "description": "Optional specific source ID to rescan; omit to rescan all local sources."},
		},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			id, valid := args["source_id"].(string)
			if len(args) > 0 && (len(args) != 1 || !valid || strings.TrimSpace(id) != id) {
				return nil, fmt.Errorf("invalid rescan arguments: expected optional source_id string")
			}
			report, err := builtin.RescanLocalSources(context.Background(), scancatalog.Borrow(r.db), id)
			if err != nil {
				return nil, err
			}
			if len(report.Errors) > 0 {
				return report, nil
			}
			r.hub.RecordLedgerMutation("scan_completed", "mcp", map[string]any{
				"sources_rescanned": report.SourcesRescanned,
				"new_assets":        report.NewAssets,
				"skipped_unchanged": report.SkippedUnchanged,
			})
			return report, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_preview_cleanup",
		Description: "Preview exact indexed duplicates (all or exact), burst stacks (bursts), both (everything), or archived sources (post_align). The legacy similar scope always returns an empty plan. Review only move_to_trash items with the user before execution.",
		Properties: map[string]any{
			"asset_id":        map[string]any{"type": "string", "description": "Optional single asset for scope=exact."},
			"scope":           map[string]any{"type": "string", "enum": []string{"all", "exact", "similar", "bursts", "everything", "post_align"}},
			"max_distance":    map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
			"window":          map[string]any{"type": "integer", "minimum": 1, "maximum": 60},
			"target_location": map[string]any{"type": "string"},
			"keep_one_source": map[string]any{"type": "boolean"},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			scope := strArg(args, "scope")
			if scope == "" {
				scope = "all"
			}
			maxDist := 0
			if v, ok := args["max_distance"].(float64); ok && v > 0 {
				maxDist = int(v)
			}
			win := 0
			if v, ok := args["window"].(float64); ok && v > 0 {
				win = int(v)
			}
			var keepOnePtr *bool
			if v, ok := args["keep_one_source"].(bool); ok {
				keepOnePtr = &v
			}
			return planner.BuildCleanupPlanWithOptions(r.db, planner.CleanupPreviewOptions{
				AssetID:        strArg(args, "asset_id"),
				Scope:          scope,
				MaxDistance:    maxDist,
				Window:         win,
				TargetLocation: strArg(args, "target_location"),
				KeepOneSource:  keepOnePtr,
			})
		},
	})

	r.register(Tool{
		Name:        "homeroll_trash_duplicates",
		Description: "After preview and explicit confirmation, move approved local copies to reversible Trash. Exact pairs require both files to match indexed SHA-256 on disk. Bursts require cluster_kind=burst and the current cluster_id. Archive-only cleanup requires a verified keep_archive_path. No visual similarity cleanup.",
		Properties: map[string]any{
			"confirm": map[string]any{"type": "boolean", "description": "Must be true after explicit user confirmation."},
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"cluster_kind":      map[string]any{"type": "string", "enum": []string{"exact", "burst", "post_align"}},
						"cluster_id":        map[string]any{"type": "string", "description": "Pass the preview group ID. Mandatory for bursts."},
						"replica_id":        map[string]any{"type": "string"},
						"keep_replica_id":   map[string]any{"type": "string"},
						"keep_archive_path": map[string]any{"type": "string"},
						"reason":            map[string]any{"type": "string"},
					},
					"required": []string{"replica_id"},
				},
			},
		},
		Required: []string{"confirm", "items"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			confirm, _ := args["confirm"].(bool)
			rawItems, ok := args["items"].([]any)
			if !ok || len(rawItems) == 0 {
				return nil, fmt.Errorf("items array is required")
			}
			items := make([]planner.CleanupActionItem, 0, len(rawItems))
			for _, elem := range rawItems {
				m, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				items = append(items, planner.CleanupActionItem{
					ClusterKind:     strArg(m, "cluster_kind"),
					ClusterID:       strArg(m, "cluster_id"),
					ReplicaID:       strArg(m, "replica_id"),
					KeepReplicaID:   strArg(m, "keep_replica_id"),
					KeepArchivePath: strArg(m, "keep_archive_path"),
					Reason:          strArg(m, "reason"),
				})
			}
			res, err := planner.ExecuteTrashCleanup(r.db, items, confirm)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("cleanup_executed", "mcp", res.EventPayload(r.db))
			return res, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_bursts",
		Description: "List auto-grouped burst photo stacks (iPhone burstIdentifier, rapid camera sequences, and same-scene multi-takes) with the recommended sharpest cover shot.",
		Properties: map[string]any{
			"window_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 60},
			"max_distance":   map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			win := 8
			if v, ok := args["window_seconds"].(float64); ok && v > 0 {
				win = int(v)
			}
			dist := 14
			if v, ok := args["max_distance"].(float64); ok && v > 0 {
				dist = int(v)
			}
			stacks, err := r.db.ListBurstStacks(win, dist)
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(stacks), "stacks": stacks}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_storage_volumes",
		Description: "Detect mounted external hard drives and removable storage volumes with free/total capacity, writability, and suggested RollMori-Archive path (existing HomeRoll-Archive directories are reused).",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			cfg, _ := r.db.GetArchiveConfig()
			vols := connector.DetectStorageVolumes(cfg.TargetLocation)
			return map[string]any{"count": len(vols), "volumes": vols}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_configure_archive_storage",
		Description: "Select local, s3-oss, or both using the cloud connection saved in Archive Sync. target_location is the local folder. Read or persist the screenshot compression policy (compress/original/skip, quality, max_edge), burst archive mode (best_only/all), and post-archive keep_one_source policy. Call with no arguments to read the current enriched configuration.",
		Properties: map[string]any{
			"target_kind":         map[string]any{"type": "string", "enum": []string{"local", "s3-oss", "both"}},
			"target_location":     map[string]any{"type": "string"},
			"volume_name":         map[string]any{"type": "string"},
			"screenshot_mode":     map[string]any{"type": "string", "enum": []string{"compress", "original", "skip"}},
			"screenshot_quality":  map[string]any{"type": "integer", "minimum": 55, "maximum": 95},
			"screenshot_max_edge": map[string]any{"type": "integer", "minimum": 0, "maximum": 8192},
			"burst_mode":          map[string]any{"type": "string", "enum": []string{"best_only", "all"}},
			"keep_one_source":     map[string]any{"type": "boolean"},
		},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			cur, err := r.db.GetArchiveConfig()
			if err != nil {
				return nil, err
			}
			hasWrite := false
			if v, ok := args["target_kind"].(string); ok && v != "" {
				cur.TargetKind = domain.SourceKind(v)
				hasWrite = true
			}
			if v, ok := args["target_location"].(string); ok {
				cur.TargetLocation = v
				hasWrite = true
			}
			if v, ok := args["volume_name"].(string); ok {
				cur.VolumeName = v
				hasWrite = true
			}
			if v, ok := args["screenshot_mode"].(string); ok && v != "" {
				cur.ScreenshotMode = v
				hasWrite = true
			}
			if v, ok := args["screenshot_quality"].(float64); ok && v > 0 {
				cur.ScreenshotQuality = int(v)
				hasWrite = true
			}
			if v, ok := args["screenshot_max_edge"].(float64); ok {
				cur.ScreenshotMaxEdge = int(v)
				hasWrite = true
			}
			if v, ok := args["burst_mode"].(string); ok && v != "" {
				cur.BurstMode = v
				hasWrite = true
			}
			if v, ok := args["keep_one_source"].(bool); ok {
				cur.KeepOneSource = v
				hasWrite = true
			}

			out := cur
			if hasWrite {
				switch cur.TargetKind {
				case domain.SourceS3OSS, domain.ArchiveBoth:
					if cur.Cloud == nil || cur.CloudLocation == "" || (cur.TargetKind == domain.ArchiveBoth && cur.TargetLocation == "") {
						return nil, fmt.Errorf("configure the selected destinations in Archive Sync first")
					}
				case domain.SourceLocal:
				default:
					return nil, fmt.Errorf("unsupported archive destination")
				}
				if cur.TargetLocation != "" && !filepath.IsAbs(cur.TargetLocation) {
					return nil, fmt.Errorf("target_location must be an absolute local directory")
				}
				saved, err := r.db.SaveArchiveConfig(cur)
				if err != nil {
					return nil, err
				}
				out = saved
			}
			if out.TargetLocation != "" {
				out.VolumeOnline, out.FreeBytes, out.TotalBytes = connector.VolumeSpaceForPath(out.TargetLocation)
			}
			if hasWrite {
				r.hub.RecordLedgerMutation("archive_config_updated", "mcp", map[string]any{
					"target_location": out.TargetLocation,
					"volume_name":     out.VolumeName,
					"screenshot_mode": out.ScreenshotMode,
					"burst_mode":      out.BurstMode,
					"keep_one_source": out.KeepOneSource,
				})
			}
			return out, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_list_tags",
		Description: "List aggregated App-Level photo tags (e.g. 证件, 票据账单, 聊天截图, 人像, 美食, 风景, 截图) with asset counts, groups, cover thumbnails, and Vision availability.",
		Properties: map[string]any{
			"exclude_clutter": map[string]any{"type": "boolean", "description": "Exclude screenshot and non_photo assets from tag aggregation (default false)."},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			excludeClutter, _ := args["exclude_clutter"].(bool)
			tags, totalTagged, untaggedLocal, err := r.db.ListTagSummaries(excludeClutter)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"total_tagged_assets":   totalTagged,
				"untagged_local_assets": untaggedLocal,
				"vision_available":      connector.CheckVisionTaggerAvailable(""),
				"tags":                  tags,
			}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_set_asset_tags",
		Description: "Add or remove App-Level tags on a logical photo asset in the SQLite ledger.",
		Properties: map[string]any{
			"asset_id": map[string]any{"type": "string", "description": "Logical asset ID."},
			"add":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags to add to the asset."},
			"remove":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags to remove from the asset."},
			"source":   map[string]any{"type": "string", "enum": []string{"user", "rule", "vision", "ai"}, "description": "Tag source label (default user)."},
		},
		Required: []string{"asset_id"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			assetID := strArg(args, "asset_id")
			addTags := strSliceArg(args, "add")
			removeTags := strSliceArg(args, "remove")
			source := strArg(args, "source")
			if source == "" {
				source = "user"
			}
			tags, err := r.db.SetAssetTags(assetID, addTags, removeTags, source, 1.0)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("asset_tagged", "mcp", map[string]any{
				"asset_id": assetID,
				"tags":     tags,
			})
			return map[string]any{
				"ok":       true,
				"asset_id": assetID,
				"tags":     tags,
			}, nil
		},
	})

	r.register(photoReviewTool(r.db, photoBeta))

	r.register(Tool{
		Name:        "homeroll_search_assets",
		Description: "Search across all deduplicated photos in SQLite by query (matches tags, OCR text, filename, path, and capture date), exact tag, category, media_type, clutter filter, or archive status.",
		Properties: map[string]any{
			"query":            map[string]any{"type": "string", "description": "Case-insensitive substring matching tags, OCR text, filename, path, or capture date."},
			"tag":              map[string]any{"type": "string", "description": "Exact tag filter (e.g. 证件, 票据账单, 人像)."},
			"category":         map[string]any{"type": "string", "enum": []string{"family", "non_photo", "screenshot", "unclassified"}},
			"media_type":       map[string]any{"type": "string", "enum": []string{"photo", "raw", "video", "panorama360"}},
			"exclude_clutter":  map[string]any{"type": "boolean", "description": "When true, exclude screenshot and non_photo assets."},
			"exclude_archived": map[string]any{"type": "boolean", "description": "When true, exclude assets already recorded in the archive index."},
			"only_archived":    map[string]any{"type": "boolean", "description": "When true, return only assets recorded in the archive index."},
			"limit":            map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			limit := 100
			if v, ok := args["limit"].(float64); ok && v > 0 {
				limit = int(v)
			}
			excludeClutter, _ := args["exclude_clutter"].(bool)
			excludeArchived, _ := args["exclude_archived"].(bool)
			onlyArchived, _ := args["only_archived"].(bool)
			assets, err := r.db.SearchAssets(ledger.AssetQuery{
				MediaType:       strArg(args, "media_type"),
				Category:        strArg(args, "category"),
				Tag:             strArg(args, "tag"),
				Query:           strArg(args, "query"),
				ExcludeClutter:  excludeClutter,
				ExcludeArchived: excludeArchived,
				OnlyArchived:    onlyArchived,
				Limit:           limit,
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"count":  len(assets),
				"assets": assets,
			}, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_get_update_state",
		Description: "Inspect the current in-app updater state including installed version/build, channel, feed URL, check phase, download progress, staged artifact path, and user preferences.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			return r.updater.State(), nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_check_updates",
		Description: "Trigger a coalesced in-app update check against the configured release feed and return the updated state.",
		Properties: map[string]any{
			"manual": map[string]any{"type": "boolean", "description": "Whether this check was explicitly triggered by the user (default true)."},
		},
		ReadOnly: true,
		Handler: func(args map[string]any) (any, error) {
			manual := true
			if v, ok := args["manual"].(bool); ok {
				manual = v
			}
			return r.updater.Check(context.Background(), updater.CheckOptions{Manual: manual}), nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_configure_updater",
		Description: "Configure in-app updater preferences and runtime metadata (auto_check, auto_download, feed_url, public_key, channel, installed_version, installed_build, os_version, platform).",
		Properties: map[string]any{
			"auto_check":        map[string]any{"type": "boolean"},
			"auto_download":     map[string]any{"type": "boolean"},
			"feed_url":          map[string]any{"type": "string"},
			"public_key":        map[string]any{"type": "string"},
			"channel":           map[string]any{"type": "string"},
			"installed_version": map[string]any{"type": "string"},
			"installed_build":   map[string]any{"type": "integer", "minimum": 1},
			"os_version":        map[string]any{"type": "string"},
			"platform":          map[string]any{"type": "string"},
		},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			var patch updater.ConfigPatch
			if v, ok := args["auto_check"].(bool); ok {
				patch.AutoCheck = &v
			}
			if v, ok := args["auto_download"].(bool); ok {
				patch.AutoDownload = &v
			}
			if v, ok := args["feed_url"].(string); ok {
				patch.FeedURL = &v
			}
			if v, ok := args["public_key"].(string); ok {
				patch.PublicKey = &v
			}
			if v, ok := args["channel"].(string); ok {
				patch.Channel = &v
			}
			if v, ok := args["installed_version"].(string); ok {
				patch.InstalledVersion = &v
			}
			if v, ok := args["installed_build"].(float64); ok && v > 0 {
				b := int(v)
				patch.InstalledBuild = &b
			}
			if v, ok := args["os_version"].(string); ok {
				patch.OSVersion = &v
			}
			if v, ok := args["platform"].(string); ok {
				patch.Platform = &v
			}
			return r.updater.Configure(patch)
		},
	})

	r.register(Tool{
		Name:        "homeroll_download_update",
		Description: "Download and cryptographically verify (SHA-256 + Ed25519) the currently available update artifact into the staging directory. Requires explicit confirm=true.",
		Properties: map[string]any{
			"confirm": map[string]any{"type": "boolean", "description": "Must be true after explicit user confirmation."},
		},
		Required: []string{"confirm"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			confirm, _ := args["confirm"].(bool)
			if !confirm {
				return nil, fmt.Errorf("explicit confirm=true is required to download an update")
			}
			st, err := r.updater.Download(context.Background())
			if err != nil && st.Phase != updater.PhaseError {
				return nil, err
			}
			return st, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_align_s3_archive",
		Description: "Perform zero-download Aliyun OSS / S3 archive bucket alignment (safe for Archive & ColdArchive storage classes, never downloads or restores objects). When confirm=false (default), runs a strictly read-only preview; when confirm=true, writes matched replicas and archived_records so future archive plans skip already-backed-up assets.",
		Properties: map[string]any{
			"endpoint":                    map[string]any{"type": "string", "description": "S3-compatible endpoint URL, e.g. https://oss-cn-hangzhou.aliyuncs.com"},
			"region":                      map[string]any{"type": "string"},
			"bucket":                      map[string]any{"type": "string"},
			"prefix":                      map[string]any{"type": "string"},
			"access_key_id":               map[string]any{"type": "string"},
			"secret_access_key":           map[string]any{"type": "string"},
			"path_style":                  map[string]any{"type": "boolean"},
			"source_name":                 map[string]any{"type": "string"},
			"include_multipart_name_size": map[string]any{"type": "boolean", "description": "Also apply unique filename+size matches for multipart ETags when confirm=true."},
			"index_cloud_only":            map[string]any{"type": "boolean", "description": "Also index unmatched cloud-only objects as S3/OSS replicas when confirm=true."},
			"confirm":                     map[string]any{"type": "boolean", "description": "When false (default), strictly read-only preview; when true, applies alignment to the ledger."},
		},
		Required: []string{"endpoint", "bucket"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			cfg := connector.S3AlignConfig{
				CloudSyncConfig: connector.CloudSyncConfig{
					Endpoint:        strArg(args, "endpoint"),
					Region:          strArg(args, "region"),
					Bucket:          strArg(args, "bucket"),
					Prefix:          strArg(args, "prefix"),
					AccessKeyID:     strArg(args, "access_key_id"),
					SecretAccessKey: strArg(args, "secret_access_key"),
				},
				SourceName: strArg(args, "source_name"),
			}
			if ps, ok := args["path_style"].(bool); ok {
				cfg.PathStyle = ps
			}
			if strings.TrimSpace(cfg.AccessKeyID) == "" && strings.TrimSpace(cfg.SecretAccessKey) == "" {
				if vak, vsk, ok := r.s3Store().ResolveForDestination(cfg.CloudSyncConfig); ok {
					cfg.AccessKeyID = vak
					cfg.SecretAccessKey = vsk
				}
			}
			confirm, _ := args["confirm"].(bool)
			includeMultipart, _ := args["include_multipart_name_size"].(bool)
			indexCloudOnly, _ := args["index_cloud_only"].(bool)

			report, items, err := connector.PreviewS3ArchiveAlignment(context.Background(), r.db, cfg)
			if err != nil {
				return nil, err
			}
			if !confirm {
				return report, nil
			}
			applied, err := connector.ApplyS3ArchiveAlignment(r.db, cfg, report.TargetLocation, items, includeMultipart, indexCloudOnly)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("s3_archive_aligned", "mcp", map[string]any{
				"bucket":                 applied.Bucket,
				"target_location":        applied.TargetLocation,
				"total_matched":          applied.TotalMatched,
				"archived_records_added": applied.ArchivedRecordsAdded,
				"replicas_indexed":       applied.ReplicasIndexed,
			})
			return applied, nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_google_photos_status",
		Description: "Inspect Google Photos OAuth configuration, read/write connection state, account identity, indexed count, and uploaded count without exposing any credentials or tokens.",
		ReadOnly:    true,
		Handler: func(_ map[string]any) (any, error) {
			return connector.BuildGooglePhotosStatus(r.db, nil, ""), nil
		},
	})

	r.register(Tool{
		Name:        "homeroll_provision_aliyun_oss",
		Description: "Preview or provision a least-privilege Aliyun RAM sub-account and custom no-delete OSS policy for a single bucket using pure-Go Aliyun RAM/STS APIs and local ~/.aliyun/config.json profile discovery (never accepts or outputs raw secrets). When confirm=false (default), runs a read-only permission check and policy preview; when confirm=true, creates the RAM user/policy/AccessKey and stores it in the OS secure vault and/or an AES-256-GCM passphrase-encrypted multi-device bundle.",
		Properties: map[string]any{
			"bucket":              map[string]any{"type": "string", "description": "Target Aliyun OSS bucket name."},
			"endpoint":            map[string]any{"type": "string", "description": "Optional OSS endpoint URL, e.g. https://oss-cn-hangzhou.aliyuncs.com"},
			"region":              map[string]any{"type": "string", "description": "Optional OSS region, e.g. oss-cn-hangzhou."},
			"prefix":              map[string]any{"type": "string", "description": "Optional relative folder prefix inside the bucket."},
			"mode":                map[string]any{"type": "string", "enum": []string{"readonly", "backup_full"}, "description": "Least-privilege permission mode (default readonly; backup_full still explicitly denies DeleteObject/DeleteBucket)."},
			"allow_restore":       map[string]any{"type": "boolean", "description": "backup_full includes oss:RestoreObject by default. Set false to opt out. readonly never permits restore."},
			"device_label":        map[string]any{"type": "string", "description": "Optional device suffix for dedicated per-device RAM user (e.g. mom-win, dad-mac)."},
			"aliyun_profile":      map[string]any{"type": "string", "description": "Optional profile name in ~/.aliyun/config.json; defaults to the active current profile."},
			"save_to_local_vault": map[string]any{"type": "boolean", "description": "Save minted credentials to this device's OS secure vault (defaults to true when export_bundle_path is empty)."},
			"export_bundle_path":  map[string]any{"type": "string", "description": "Optional file path to write an AES-256-GCM encrypted .homeroll-cred bundle for another family device."},
			"bundle_passphrase":   map[string]any{"type": "string", "description": "Passphrase (>= 8 chars) required when export_bundle_path is set."},
			"confirm":             map[string]any{"type": "boolean", "description": "When false (default), strictly read-only preview; when true, applies RAM provisioning."},
		},
		Required: []string{"bucket"},
		ReadOnly: false,
		Handler: func(args map[string]any) (any, error) {
			req := connector.AliyunProvisionRequest{
				Bucket:           strArg(args, "bucket"),
				Endpoint:         strArg(args, "endpoint"),
				Region:           strArg(args, "region"),
				Prefix:           strArg(args, "prefix"),
				Mode:             strArg(args, "mode"),
				DeviceLabel:      strArg(args, "device_label"),
				AliyunProfile:    strArg(args, "aliyun_profile"),
				ExportBundlePath: strArg(args, "export_bundle_path"),
				BundlePassphrase: strArg(args, "bundle_passphrase"),
				AliyunConfigPath: r.aliyunConfigPath,
				RAMBaseURL:       r.aliyunRAMBaseURL,
				STSBaseURL:       r.aliyunSTSBaseURL,
				HTTPClient:       r.aliyunHTTPClient,
			}
			if v, ok := args["allow_restore"].(bool); ok {
				req.AllowRestore = &v
			}
			if v, ok := args["save_to_local_vault"].(bool); ok {
				req.SaveToLocalVault = &v
			}
			if v, ok := args["confirm"].(bool); ok {
				req.Confirm = v
			}
			if !req.Confirm {
				return connector.PreviewAliyunOSSProvision(context.Background(), req)
			}
			res, err := connector.ApplyAliyunOSSProvision(context.Background(), r.db, r.s3Store(), req)
			if err != nil {
				return nil, err
			}
			r.hub.RecordLedgerMutation("aliyun_oss_provisioned", "mcp", map[string]any{
				"bucket":          res.Bucket,
				"ram_user_name":   res.RAMUserName,
				"policy_name":     res.PolicyName,
				"mode":            res.Mode,
				"saved_to_vault":  res.SavedToVault,
				"exported_bundle": res.ExportedBundlePath != "",
			})
			return res, nil
		},
	})
}

func strArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

func strSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, elem := range v {
			if s, ok := elem.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// HandleLine processes a single JSON-RPC 2.0 line. Returns nil for notifications (no id).
func (r *Router) HandleLine(line []byte) []byte {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return encodeRPCError(json.RawMessage("null"), -32700, "Invalid MCP JSON request.")
	}
	if len(req.ID) == 0 {
		// JSON-RPC notification (e.g. notifications/initialized) produces no reply.
		return nil
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		ver := "2025-03-26"
		if supportedProtocolVersions[params.ProtocolVersion] {
			ver = params.ProtocolVersion
		}
		info := map[string]any{"name": "homeroll", "version": version.Version}
		if ver >= "2025-06-18" {
			// Keep the machine name stable for existing clients and tool permissions.
			info["title"] = "RollMori"
		}
		return encodeRPCResult(req.ID, map[string]any{
			"protocolVersion": ver,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      info,
		})

	case "ping":
		return encodeRPCResult(req.ID, map[string]any{})

	case "tools/list":
		defs := make([]map[string]any, 0, len(r.tools))
		for _, t := range r.tools {
			defs = append(defs, t.Definition())
		}
		return encodeRPCResult(req.ID, map[string]any{"tools": defs})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return encodeRPCError(req.ID, -32602, "Invalid tools/call parameters.")
		}
		tool, ok := r.toolByName[params.Name]
		if !ok {
			return encodeRPCError(req.ID, -32602, fmt.Sprintf("Unknown MCP tool: %s", params.Name))
		}
		args := params.Arguments
		if args == nil {
			// Null must not select recent photos or all connected drives.
			if params.Name == reviewToolName || params.Name == "homeroll_rescan_sources" {
				var raw struct {
					Arguments json.RawMessage `json:"arguments"`
				}
				_ = json.Unmarshal(req.Params, &raw)
				if raw.Arguments != nil {
					return encodeRPCError(req.ID, -32602, "Tool arguments must be an object.")
				}
			}
			args = map[string]any{}
		}
		for _, reqKey := range tool.Required {
			if _, exists := args[reqKey]; !exists {
				return encodeRPCError(req.ID, -32602, fmt.Sprintf("Missing required argument: %s", reqKey))
			}
		}
		for k := range args {
			if tool.Properties == nil {
				return encodeRPCError(req.ID, -32602, fmt.Sprintf("Unexpected argument: %s", k))
			}
			if _, allowed := tool.Properties[k]; !allowed {
				if params.Name == reviewToolName {
					return encodeRPCError(req.ID, -32602, "Unexpected photo review argument.")
				}
				return encodeRPCError(req.ID, -32602, fmt.Sprintf("Unexpected argument: %s", k))
			}
		}

		res, err := tool.Handler(args)
		if err != nil {
			return encodeRPCResult(req.ID, map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			})
		}
		if resMap, ok := res.(map[string]any); ok {
			if _, hasContent := resMap["content"]; hasContent {
				return encodeRPCResult(req.ID, resMap)
			}
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return encodeRPCResult(req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(raw)}},
		})

	default:
		return encodeRPCError(req.ID, -32601, fmt.Sprintf("Unknown MCP method: %s", req.Method))
	}
}

func encodeRPCResult(id json.RawMessage, result any) []byte {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	return b
}

func encodeRPCError(id json.RawMessage, code int, message string) []byte {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
	return b
}

// ServeStdio serves JSON-RPC 2.0 MCP messages line-by-line over stdio.
func (r *Router) ServeStdio(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 16*1024*1024)
	writer := bufio.NewWriter(out)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		reply := r.HandleLine(line)
		if reply == nil {
			continue
		}
		if _, err := writer.Write(append(reply, '\n')); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// ServeUnixSocket exposes the MCP router over a same-user 0700/0600 Unix domain socket (DeskLoop convention).
func (r *Router) ServeUnixSocket(socketPath string) (net.Listener, error) {
	dir := filepath.Dir(socketPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create mcp socket dir: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	_ = os.Remove(socketPath)

	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("listen unix socket: %w", err)
	}
	_ = os.Chmod(socketPath, 0o600)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = r.ServeStdio(c, c)
			}(conn)
		}
	}()
	return ln, nil
}

// ForwardOne forwards a single JSON-RPC line to a live DeskLoop Unix domain socket (16 MB buffer).
func ForwardOne(socketPath string, line []byte) ([]byte, error) {
	conn, err := net.DialTimeout("unix", socketPath, 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(bridgeTimeout(line))); err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(append([]byte(nil), line...), '\n')); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), 16*1024*1024)
	if scanner.Scan() && json.Valid(scanner.Bytes()) {
		return append([]byte(nil), scanner.Bytes()...), nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("empty or invalid bridge reply")
}

// ServeSmartStdio tries forwarding each request to a live desktop daemon Unix socket first,
// and seamlessly falls back to the in-process headless Router when the desktop daemon is not running.
func (r *Router) ServeSmartStdio(socketPath string, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 16*1024*1024)
	writer := bufio.NewWriter(out)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(line, &req); err != nil {
			reply := encodeRPCError(json.RawMessage("null"), -32700, "Invalid MCP JSON request.")
			_, _ = writer.Write(append(reply, '\n'))
			_ = writer.Flush()
			continue
		}
		if len(req.ID) == 0 {
			continue
		}

		var reply []byte
		if socketPath != "" {
			if forwarded, err := ForwardOne(socketPath, line); err == nil {
				reply = forwarded
			}
		}
		if reply == nil {
			reply = r.HandleLine(line)
		}
		if reply == nil {
			continue
		}
		if _, err := writer.Write(append(reply, '\n')); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}
