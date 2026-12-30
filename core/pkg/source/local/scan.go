// Package local indexes local folders and mounted drives.
package local

import (
	"context"
	"errors"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
)

type Directory struct{ Name, Path string }

func (Directory) Kind() source.Kind { return source.Local }
func (s Directory) Scan(ctx context.Context, c *source.Catalog, progress func(source.Progress)) (source.Stats, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return source.Stats{}, err
	}
	if strings.TrimSpace(s.Path) == "" {
		return source.Stats{}, errors.New("source directory is required")
	}
	return connector.ScanLocalDirectoryWithProgress(ctx, db, s.Name, s.Kind(), s.Path, progress)
}
