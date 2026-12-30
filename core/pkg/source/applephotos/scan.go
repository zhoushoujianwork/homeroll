// Package applephotos indexes PhotoKit metadata via a macOS helper or supplied records.
package applephotos

import (
	"context"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
)

type Library struct {
	Name, Helper string
	Limit        int
}

func (Library) Kind() source.Kind { return source.ApplePhotos }
func (s Library) Scan(ctx context.Context, c *source.Catalog, progress func(source.Progress)) (source.Stats, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return source.Stats{}, err
	}
	return connector.ScanApplePhotosViaHelper(ctx, db, s.Name, s.Helper, s.Limit)
}

type Record = connector.ApplePhotoRecord
type Records struct {
	Name  string
	Items []Record
}

func (Records) Kind() source.Kind { return source.ApplePhotos }
func (s Records) Scan(ctx context.Context, c *source.Catalog, progress func(source.Progress)) (source.Stats, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return source.Stats{}, err
	}
	return connector.IngestAppleRecords(ctx, db, s.Name, s.Items)
}

// Status describes the platform and Photos authorization.
type Status = connector.ApplePhotosStatus

// CheckStatus inspects PhotoKit authorization without requesting access.
func (s Library) CheckStatus(ctx context.Context) (Status, error) {
	return connector.CheckApplePhotosStatus(ctx, connector.ResolveApplePhotosHelper(s.Helper))
}
