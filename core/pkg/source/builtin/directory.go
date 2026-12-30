// Package builtin dispatches directory scans and incremental rescans by source kind.
package builtin

import (
	"context"
	"fmt"

	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/googlephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/local"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/yike"
)

// ScanDirectory accepts only filesystem sources. An empty kind means local.
func ScanDirectory(ctx context.Context, c *source.Catalog, name string, kind source.Kind, path string, progress func(source.Progress)) (source.Stats, error) {
	scanner := directory(name, kind, path)
	if scanner == nil {
		return source.Stats{}, fmt.Errorf("unsupported directory source %q", kind)
	}
	return scanner.Scan(ctx, c, progress)
}

func directory(name string, kind source.Kind, path string) source.Scanner {
	switch kind {
	case "", source.Local:
		return local.Directory{Name: name, Path: path}
	case source.YiKeImport:
		return yike.Directory{Name: name, Path: path}
	case source.GooglePhotos:
		return googlephotos.Takeout{Name: name, Path: path}
	default:
		return nil
	}
}
