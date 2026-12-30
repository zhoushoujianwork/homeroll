// Package scancatalog bridges the Core's existing ledger and the public read-only
// source API. Only packages inside Core can borrow or unwrap a ledger.
package scancatalog

import (
	"context"
	"errors"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

type Catalog struct {
	db    *ledger.DB
	owned bool
}

func Open(path string) (*Catalog, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("catalog path is required")
	}
	db, err := ledger.Open(path)
	if err != nil {
		return nil, err
	}
	return &Catalog{db: db, owned: true}, nil
}

func Borrow(db *ledger.DB) *Catalog { return &Catalog{db: db} }

func DB(ctx context.Context, c *Catalog) (*ledger.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil || c.db == nil {
		return nil, errors.New("source catalog is not open")
	}
	return c.db, nil
}

func (c *Catalog) Close() error {
	if c == nil || !c.owned {
		return nil
	}
	return c.db.Close()
}

func (c *Catalog) Sources() ([]domain.Source, error) {
	db, err := DB(context.Background(), c)
	if err != nil {
		return nil, err
	}
	return db.ListSources()
}

func (c *Catalog) Assets(limit int) ([]domain.Asset, error) {
	db, err := DB(context.Background(), c)
	if err != nil {
		return nil, err
	}
	return db.ListAssets(limit)
}
