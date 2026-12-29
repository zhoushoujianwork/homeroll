package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

// IndexLiveExports is best effort. Missing files, inaccessible volumes and
// unsupported platforms leave the gallery's independent resources intact.
func IndexLiveExports(parent context.Context, db *ledger.DB, source string) {
	if runtime.GOOS != "darwin" {
		return
	}
	pairs, err := db.LiveExports(parent, source)
	if err != nil || len(pairs) == 0 {
		return
	}
	helper := ResolveApplePhotosHelper("")
	for len(pairs) > 0 && parent.Err() == nil {
		n := min(128, len(pairs))
		batch := pairs[:n]
		pairs = pairs[n:]
		var paths [][2]string
		var candidates []ledger.LiveExport
		for _, p := range batch {
			x, e := os.Lstat(p.StillPath)
			if e != nil || !x.Mode().IsRegular() {
				continue
			}
			y, e := os.Lstat(p.MoviePath)
			if e != nil || !y.Mode().IsRegular() {
				continue
			}
			paths = append(paths, [2]string{p.StillPath, p.MoviePath})
			candidates = append(candidates, p)
		}
		if len(paths) == 0 {
			continue
		}
		data, _ := json.Marshal(paths)
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		cmd := exec.CommandContext(ctx, helper, "verify-live")
		cmd.Stdin = bytes.NewReader(data)
		out, e := cmd.Output()
		cancel()
		var verified []int
		if e != nil || json.Unmarshal(out, &verified) != nil {
			return
		}
		for _, i := range verified {
			if i >= 0 && i < len(candidates) {
				_ = db.RecordLiveExport(parent, candidates[i])
			}
		}
	}
}
