package connector

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	_ "modernc.org/sqlite"
)

var (
	familyIDPart = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	familyDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
	familyToken  = regexp.MustCompile(`^[a-zA-Z0-9_-]{32,256}$`)
	familyMedia  = regexp.MustCompile(`^[0-9]{4}/(0[1-9]|1[0-2])/([0-9a-f]{64})_([^/]+)$`)
)

// FamilyGateway is a single-family, single-destination HTTPS reverse proxy
// backend. No client can choose a storage endpoint or supply storage headers.
type FamilyGateway struct {
	cfg                                   CloudSyncConfig
	family, location, adminHash, stateDir string
	db                                    *sql.DB
	uploads                               chan struct{}
	locks                                 [256]sync.Mutex
}

func NewFamilyGateway(cfg CloudSyncConfig, family, admin, stateDir string) (*FamilyGateway, error) {
	location, err := ArchiveS3Location(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || !familyIDPart.MatchString(family) || !familyToken.MatchString(admin) || !filepath.IsAbs(stateDir) {
		return nil, errors.New("missing gateway configuration or invalid family, admin token or absolute state directory")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(stateDir); err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, errors.New("gateway state directory must be private (0700)")
	}
	dbPath := filepath.ToSlash(filepath.Join(stateDir, "grants.db"))
	if runtime.GOOS == "windows" {
		dbPath = "/" + dbPath
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: dbPath}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// Pin the database to this deployment so changing buckets cannot
	// accidentally grant old phones access to a new destination.
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS deployment (id INTEGER PRIMARY KEY, scope TEXT NOT NULL);
	CREATE TABLE IF NOT EXISTS grants (device TEXT PRIMARY KEY, member TEXT NOT NULL, writable INTEGER NOT NULL, digest TEXT UNIQUE NOT NULL)`)
	scope := sha256Hex(family + "\n" + location + "\n" + cfg.Region)
	if err == nil {
		_, err = db.Exec("INSERT OR IGNORE INTO deployment VALUES (1,?)", scope)
	}
	var current string
	if err == nil {
		err = db.QueryRow("SELECT scope FROM deployment WHERE id=1").Scan(&current)
	}
	if err != nil || current != scope {
		db.Close()
		return nil, errors.New("cannot initialize gateway state or deployment mismatch")
	}
	client := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if cfg.HTTPClient != nil {
		client.Transport = cfg.HTTPClient.Transport
	}
	cfg.HTTPClient = client
	cfg.Prefix = strings.TrimSuffix(cfg.Prefix, "/")
	return &FamilyGateway{cfg: cfg, family: family, location: location, adminHash: sha256Hex(admin), stateDir: stateDir, db: db, uploads: make(chan struct{}, 4)}, nil
}

func (g *FamilyGateway) Close() error { return g.db.Close() }

type familyGrant struct {
	Family    string `json:"family_id"`
	Member    string `json:"member_id"`
	Device    string `json:"device_id"`
	Writable  bool   `json:"can_upload"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	PathStyle bool   `json:"path_style"`
	Digest    string `json:"token_hash"`
}

func (g *FamilyGateway) manage(r *http.Request) int {
	body := json.NewDecoder(r.Body)
	body.DisallowUnknownFields()
	var grant familyGrant
	if body.Decode(&grant) != nil || body.Decode(new(any)) != io.EOF || !familyIDPart.MatchString(grant.Device) {
		return 400
	}
	var err error
	if r.URL.Path == "/v1/revoke" {
		_, err = g.db.ExecContext(r.Context(), "DELETE FROM grants WHERE device=?", grant.Device)
	} else {
		loc, locErr := ArchiveS3Location(CloudSyncConfig{Endpoint: grant.Endpoint, Region: grant.Region, Bucket: grant.Bucket, Prefix: grant.Prefix, PathStyle: grant.PathStyle})
		if locErr != nil || loc != g.location || grant.Region != g.cfg.Region || grant.Family != g.family || !familyIDPart.MatchString(grant.Member) || !familyDigest.MatchString(grant.Digest) || grant.Digest == g.adminHash {
			return 400
		}
		_, err = g.db.ExecContext(r.Context(), `INSERT INTO grants(device,member,writable,digest) VALUES(?,?,?,?)
			ON CONFLICT(device) DO UPDATE SET member=excluded.member,writable=excluded.writable,digest=excluded.digest`, grant.Device, grant.Member, grant.Writable, grant.Digest)
	}
	if err != nil {
		return 503
	}
	return 204
}

func (g *FamilyGateway) lookup(ctx context.Context, digest string) (familyGrant, bool) {
	gr := familyGrant{Digest: digest}
	err := g.db.QueryRowContext(ctx, "SELECT device,member,writable FROM grants WHERE digest=?", digest).Scan(&gr.Device, &gr.Member, &gr.Writable)
	return gr, err == nil
}

func (g *FamilyGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	auth := r.Header.Values("Authorization")
	if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") || !familyToken.MatchString(auth[0][7:]) {
		w.WriteHeader(401)
		return
	}
	digest := sha256Hex(auth[0][7:])
	if r.URL.RawPath != "" || r.URL.IsAbs() {
		w.WriteHeader(400)
		return
	}
	switch r.URL.Path {
	case "/v1/revoke", "/v1/grant":
		if r.Method != "POST" || r.URL.RawQuery != "" {
			w.WriteHeader(405)
			return
		}
		if subtle.ConstantTimeCompare([]byte(digest), []byte(g.adminHash)) != 1 {
			w.WriteHeader(403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		w.WriteHeader(g.manage(r))
		return
	case "/v1/list", "/v1/object":
	default:
		w.WriteHeader(404)
		return
	}
	gr, ok := g.lookup(r.Context(), digest)
	if !ok {
		w.WriteHeader(401)
		return
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	for _, values := range params {
		if len(values) != 1 {
			w.WriteHeader(400)
			return
		}
	}
	scope := g.scope(gr)
	if r.URL.Path == "/v1/list" {
		if r.Method != "GET" || !scope.listable(params) {
			w.WriteHeader(403)
			return
		}
		g.read(w, r, "", params)
		return
	}
	key := params.Get("key")
	if len(params) != 1 || key == "." || !fs.ValidPath(key) || strings.Contains(key, "\\") || strings.IndexFunc(key, unicode.IsControl) >= 0 || len(key) > 1024 {
		w.WriteHeader(400)
		return
	}
	switch r.Method {
	case "GET", "HEAD":
		if !scope.readable(key) {
			w.WriteHeader(403)
			return
		}
		g.read(w, r, key, nil)
	case "PUT":
		hash := r.Header.Get("X-Content-SHA256")
		if !gr.Writable || !familyDigest.MatchString(hash) {
			w.WriteHeader(403)
			return
		}
		receipt := scope.receipt(key)
		if !receipt {
			if status := scope.mediaStatus(key, hash); status != 200 {
				w.WriteHeader(status)
				return
			}
		}
		w.WriteHeader(g.write(w, r, gr, key, hash, receipt))
	default:
		w.WriteHeader(405)
	}
}

type familyScope struct{ archive, thumbs, inbox, receipts, index string }

func (g *FamilyGateway) scope(gr familyGrant) familyScope {
	shared := path.Join(g.cfg.Prefix, ".homeroll/sync-v1", sha256Hex(g.family))
	return familyScope{
		archive: ArchivePrefix(g.cfg) + "/", thumbs: ThumbPrefix(g.cfg) + "/",
		inbox:    path.Join(g.cfg.Prefix, "mobile-inbox", gr.Member, gr.Device) + "/",
		receipts: path.Join(shared, "receipts", gr.Member, gr.Device) + "/",
		index:    shared + "/desktop.json",
	}
}

func (s familyScope) listable(q url.Values) bool {
	for key := range q {
		switch key {
		case "list-type", "prefix", "max-keys", "continuation-token":
		default:
			return false
		}
	}
	if q.Get("list-type") != "2" || len(q.Get("continuation-token")) > 8192 {
		return false
	}
	if q.Has("max-keys") {
		n, err := strconv.Atoi(q.Get("max-keys"))
		if err != nil || n < 1 || n > 1000 {
			return false
		}
	}
	p := q.Get("prefix")
	return p == s.archive || p == s.thumbs || p == s.inbox
}

func (s familyScope) receipt(key string) bool {
	return strings.HasPrefix(key, s.receipts) && strings.HasSuffix(key, ".json") && familyDigest.MatchString(strings.TrimSuffix(strings.TrimPrefix(key, s.receipts), ".json"))
}
func (s familyScope) readable(key string) bool {
	return key == s.index || s.receipt(key) || strings.HasPrefix(key, s.archive) || strings.HasPrefix(key, s.thumbs) || strings.HasPrefix(key, s.inbox)
}

// Only accept names the desktop can actually import into the archive.
func (s familyScope) mediaStatus(key, hash string) int {
	if !strings.HasPrefix(key, s.inbox) {
		return 403
	}
	m := familyMedia.FindStringSubmatch(strings.TrimPrefix(key, s.inbox))
	if m == nil {
		return 403
	}
	if m[2] != hash {
		return 409
	}
	if _, ok := media.ClassifyMedia(m[3]); !ok {
		return 415
	}
	return 200
}
