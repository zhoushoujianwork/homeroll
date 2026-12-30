// Package googlephotos indexes extracted Takeout folders including JSON sidecars.
package googlephotos

import (
	"context"
	"errors"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
)

type Takeout struct{ Name, Path string }

func (Takeout) Kind() source.Kind { return source.GooglePhotos }
func (s Takeout) Scan(ctx context.Context, c *source.Catalog, progress func(source.Progress)) (source.Stats, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return source.Stats{}, err
	}
	if strings.TrimSpace(s.Path) == "" {
		return source.Stats{}, errors.New("source directory is required")
	}
	return connector.ScanTakeout(ctx, db, s.Name, s.Path)
}
