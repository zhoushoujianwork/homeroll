package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const libraryQueueKey = "library.restores.v1"

var errLibraryProbe = errors.New("云端暂时不可用，稍后重试")

type libraryState struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	Path    string `json:"path,omitempty"`
}

// Persist only the identity of the approved object. Resolve credentials anew
// for each probe; neither credentials nor a provider response enter the queue.
type libraryTask struct {
	libraryState
	ReplicaID, Identity, Digest string
	Deadline                    time.Time
	next                        time.Time
	cancel                      context.CancelFunc
	publishing                  bool
}

type libraryWorker struct {
	mu    sync.Mutex
	tasks map[string]*libraryTask
	wake  chan struct{}
}

func libraryIdentity(rep domain.Replica, cfg connector.CloudSyncConfig, root string) (string, error) {
	location, err := connector.ArchiveS3Location(cfg)
	bucket, _, ok := parseS3URI(rep.URI)
	if err != nil || !ok || bucket != cfg.Bucket || rep.ID == "" || rep.AssetID == "" || rep.Status != "active" || rep.SizeBytes <= 0 || !filepath.IsAbs(root) {
		return "", connector.ErrPeerChanged
	}
	raw, _ := json.Marshal([]any{root, location, rep.AssetID, rep.SourceID, rep.ID, rep.URI, rep.OriginalName, rep.SizeBytes, rep.SHA256, rep.MD5})
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

// All access to the queue is serialized. Network I/O and content verification
// do not hold this mutex, so a large video never blocks status or cancellation.
func (s *Server) loadLibraryLocked() error {
	w := &s.library
	if w.tasks != nil {
		return nil
	}
	data, ok, err := s.db.GetSetting(libraryQueueKey)
	if err != nil {
		return err
	}
	tasks := make(map[string]*libraryTask)
	if ok && (json.Unmarshal([]byte(data), &tasks) != nil || tasks == nil) {
		return errors.New("原片取回队列不可读")
	}
	for _, t := range tasks {
		if t == nil {
			return errors.New("原片取回记录无效")
		}
		if t.Status == "downloading" {
			// GET may already have been billed. Never replay it following a crash.
			t.libraryState = libraryState{Status: "failed", Message: "取回已中断，请检查本机原片后重新确认"}
		}
	}
	w.tasks = tasks
	return nil
}

func (s *Server) saveLibraryLocked() error {
	b, err := json.Marshal(s.library.tasks)
	if err != nil {
		return err
	}
	return s.db.SetSetting(libraryQueueKey, string(b))
}

func (s *Server) queueLibrary(rep domain.Replica, cfg connector.CloudSyncConfig) error {
	root, err := s.db.LibraryRoot()
	if err != nil {
		return err
	}
	identity, err := libraryIdentity(rep, cfg, root)
	if err != nil {
		return err
	}
	w := &s.library
	w.mu.Lock()
	defer w.mu.Unlock()
	if err = s.loadLibraryLocked(); err != nil {
		return err
	}
	old := w.tasks[rep.AssetID]
	t := &libraryTask{ReplicaID: rep.ID, Identity: identity, Deadline: time.Now().Add(7 * 24 * time.Hour), libraryState: libraryState{Status: "waiting"}}
	if old != nil {
		if old.Status == "waiting" || old.Status == "downloading" {
			if old.Identity != identity {
				return errors.New("已有其他版本在取回，请先取消")
			}
			return nil
		}
		if old.Identity == identity {
			if old.Status == "saved" && libraryPresent(old, root, rep.SizeBytes) {
				return nil
			}
			t.Digest = old.Digest // retry registration after a successful download
		}
	}
	w.tasks[rep.AssetID] = t
	if err = s.saveLibraryLocked(); err != nil {
		if old == nil {
			delete(w.tasks, rep.AssetID)
		} else {
			w.tasks[rep.AssetID] = old
		}
		return err
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return nil
}

func libraryPresent(t *libraryTask, root string, size int64) bool {
	if filepath.Dir(t.Path) != root {
		return false
	}
	st, err := os.Lstat(t.Path)
	return err == nil && st.Mode().IsRegular() && (size == 0 || st.Size() == size)
}

func (s *Server) libraryStatus(assetID string) libraryState {
	w := &s.library
	w.mu.Lock()
	defer w.mu.Unlock()
	if s.loadLibraryLocked() != nil {
		return libraryState{Status: "failed", Message: "无法读取取回队列"}
	}
	t := w.tasks[assetID]
	if t == nil {
		return libraryState{Status: "none"}
	}
	if t.Status == "saved" {
		root, err := s.db.LibraryRoot()
		if err != nil || !libraryPresent(t, root, 0) {
			return libraryState{Status: "failed", Message: "本机原片已移动或不可用"}
		}
	}
	return t.libraryState
}

func (s *Server) cancelLibrary(assetID string) error {
	w := &s.library
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := s.loadLibraryLocked(); err != nil {
		return err
	}
	t := w.tasks[assetID]
	if t == nil || t.publishing || (t.Status != "waiting" && t.Status != "downloading") {
		return errors.New("没有可取消的取回任务")
	}
	prev := t.libraryState
	t.libraryState = libraryState{Status: "cancelled"}
	if err := s.saveLibraryLocked(); err != nil {
		t.libraryState = prev
		return err
	}
	if t.cancel != nil {
		t.cancel()
	}
	return nil
}

func (s *Server) StartLibraryWorker(ctx context.Context) {
	w := &s.library
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wake != nil {
		return
	}
	wake := make(chan struct{}, 1)
	w.wake = wake
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		defer func() { w.mu.Lock(); w.wake = nil; w.mu.Unlock() }()
		for ctx.Err() == nil {
			s.runLibraryQueue(ctx)
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-ticker.C:
			}
		}
	}()
}

func (s *Server) runLibraryQueue(ctx context.Context) {
	w := &s.library
	w.mu.Lock()
	var ids []string
	if s.loadLibraryLocked() == nil {
		for id, t := range w.tasks {
			if t.Status == "waiting" && time.Now().After(t.next) {
				ids = append(ids, id)
			}
		}
	}
	w.mu.Unlock()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		w.mu.Lock()
		t := w.tasks[id]
		if t.Status != "waiting" || t.cancel != nil {
			w.mu.Unlock()
			continue
		}
		active, cancel := context.WithCancel(ctx)
		t.cancel = cancel
		w.mu.Unlock()
		path, err := s.runLibraryTask(active, id, t)
		cancel()
		w.mu.Lock()
		t.cancel = nil
		t.publishing = false
		if t.Status == "cancelled" {
			w.mu.Unlock()
			continue
		}
		switch {
		case ctx.Err() != nil && t.Status == "waiting":
			w.mu.Unlock()
			continue
		case t.Status == "waiting" && (errors.Is(err, connector.ErrPeerWaiting) || errors.Is(err, errLibraryProbe)):
			now := time.Now()
			t.next = now.Add(5 * time.Minute)
			t.Message = now.Format("2006-01-02 15:04:05 ") + "已查询云端，等待解冻完成"
			if errors.Is(err, errLibraryProbe) {
				t.Message = now.Format("2006-01-02 15:04:05 ") + err.Error()
			}
		case err == nil:
			t.libraryState = libraryState{Status: "saved", Path: path}
		default:
			t.libraryState = libraryState{Status: "failed", Message: err.Error()}
		}
		if s.saveLibraryLocked() != nil {
			t.libraryState = libraryState{Status: "failed", Message: "保存取回状态失败，请检查本机空间"}
		}
		w.mu.Unlock()
		if err == nil {
			s.hub.RecordLedgerMutation("library_saved", "core", map[string]any{"asset_id": id})
		}
	}
}

func libraryFileName(name, identity string) string {
	// A fixed prefix avoids reserved device names. Keep the original extension.
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	for len(name) > 200 {
		_, width := utf8.DecodeRuneInString(name)
		name = name[width:]
	}
	return identity[:20] + "_" + name
}

type libraryTransport func(*http.Request) (*http.Response, error)

func (f libraryTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func (s *Server) runLibraryTask(ctx context.Context, id string, t *libraryTask) (string, error) {
	if !time.Now().Before(t.Deadline) {
		return "", errors.New("等待解冻超过 7 天，请重新确认")
	}
	rep, err := s.db.GetReplicaByID(t.ReplicaID)
	if err != nil || rep.AssetID != id {
		return "", connector.ErrPeerChanged
	}
	cfg, err := s.libraryConfig(rep)
	if err != nil {
		return "", errors.New("请检查云端来源与已保存的凭据")
	}
	root, err := s.db.LibraryRoot()
	if err != nil {
		return "", errors.New("无法访问 RollMori 原片库")
	}
	identity, err := libraryIdentity(rep, cfg, root)
	if err != nil || identity != t.Identity {
		return "", connector.ErrPeerChanged
	}
	name := libraryFileName(rep.OriginalName, identity)
	dest := filepath.Join(root, name)
	w := &s.library
	publish := func(digest string) (string, error) {
		w.mu.Lock()
		if ctx.Err() != nil {
			w.mu.Unlock()
			return "", ctx.Err()
		}
		t.publishing = true
		w.mu.Unlock()
		if s.db.RegisterLibraryOriginal(rep, dest, digest) != nil {
			return "", errors.New("本机文件校验或登记失败，请检查原片库")
		}
		return dest, nil
	}
	if st, e := os.Lstat(root); e == nil {
		if !st.IsDir() {
			return "", errors.New("原片库目录不可用")
		}
		if _, e := os.Lstat(dest); e == nil {
			if t.Digest == "" {
				return "", errors.New("同名目标已存在，未覆盖")
			}
			return publish(t.Digest)
		} else if !errors.Is(e, os.ErrNotExist) {
			return "", errors.New("无法检查原片库文件")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return "", errors.New("无法检查原片库")
	}

	// The connector first checks readiness and remote version with HEAD. Commit
	// the non-replayable state and create a private staging file only before GET.
	var dir *os.Root
	var file *os.File
	var stage string
	defer func() {
		if file != nil {
			file.Close()
			dir.Remove(stage)
		}
		if dir != nil {
			dir.Close()
		}
	}()
	client := http.Client{Timeout: 2 * time.Hour}
	if cfg.HTTPClient != nil {
		client = *cfg.HTTPClient
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	var prepareErr error
	prepare := func() error {
		if file != nil {
			return errors.New("拒绝重复取回")
		}
		if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
			return errors.New("无法创建原片库")
		}
		fi, err := os.Lstat(root)
		if err != nil || !fi.IsDir() {
			return errors.New("原片库目录不可用")
		}
		dir, err = os.OpenRoot(root)
		if err != nil {
			return errors.New("无法打开原片库")
		}
		current, err := dir.Stat(".")
		if err != nil || !os.SameFile(fi, current) {
			return errors.New("原片库目录已变化")
		}
		if online, free, _ := connector.VolumeSpaceForPath(root); !online || free < rep.SizeBytes {
			return errors.New("原片库所在磁盘空间不足或不可用")
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return err
		}
		stage = ".restore-" + hex.EncodeToString(nonce[:]) + ".part"
		file, err = dir.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errors.New("无法创建原片临时文件")
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.libraryState = libraryState{Status: "downloading"}
		if err = s.saveLibraryLocked(); err != nil {
			return errors.New("无法保存取回队列")
		}
		return nil
	}
	var temporaryProbe bool
	client.Transport = libraryTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			if prepareErr = prepare(); prepareErr != nil {
				return nil, prepareErr
			}
		}
		res, err := base.RoundTrip(r)
		if r.Method == http.MethodHead {
			temporaryProbe = err != nil || res == nil || res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500
		}
		return res, err
	})
	cfg.HTTPClient = &client
	_, key, _ := parseS3URI(rep.URI)
	obj := connector.PeerObject{Key: key, SHA256: rep.SHA256, MD5: rep.MD5, Size: rep.SizeBytes}
	digest, err := connector.FetchRestoredPeer(ctx, cfg, obj, libraryWriter{&file})
	if temporaryProbe && err != nil && !errors.Is(err, connector.ErrPeerDownload) {
		return "", errLibraryProbe
	}
	if prepareErr != nil {
		return "", prepareErr
	}
	if err != nil {
		return "", err
	}
	if file == nil || file.Sync() != nil {
		return "", errors.New("写入原片失败，请检查本机空间")
	}
	st, err := file.Stat()
	if err != nil || file.Close() != nil {
		return "", errors.New("无法完成原片写入")
	}
	disk, err := dir.Lstat(stage)
	if err != nil || !os.SameFile(st, disk) || !disk.Mode().IsRegular() || disk.Size() != rep.SizeBytes {
		return "", errors.New("临时文件已变化")
	}
	w.mu.Lock()
	if ctx.Err() != nil {
		w.mu.Unlock()
		return "", ctx.Err()
	}
	t.Digest = digest
	t.publishing = true
	err = s.saveLibraryLocked()
	w.mu.Unlock()
	if err != nil {
		return "", errors.New("无法保存原片校验记录")
	}
	if err = dir.Link(stage, name); err != nil {
		return "", errors.New("无法安全保存原片，未覆盖已有文件")
	}
	return publish(digest)
}

type libraryWriter struct{ file **os.File }

func (w libraryWriter) Write(b []byte) (int, error) {
	if *w.file == nil {
		return 0, errors.New("原片临时文件未就绪")
	}
	return (*w.file).Write(b)
}
