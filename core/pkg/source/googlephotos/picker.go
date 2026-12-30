package googlephotos

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
)

type ImportProgress = connector.PickerImportProgress
type ImportResult = connector.PickerImportResult

type Session = connector.PickerSession
type PollingConfig = connector.PickerPollingConfig
type Item = connector.PickedMediaItem

// Picker uses an OAuth token supplied by the host. Only set BaseURL and Client
// from trusted configuration. The default endpoint is Google's Picker API.
type Picker struct {
	Client      *http.Client `json:"-"`
	BaseURL     string       `json:"-"`
	AccessToken string       `json:"-"`
}

func (p Picker) Create(ctx context.Context) (Session, error) {
	return connector.CreatePickerSession(ctx, p.Client, p.BaseURL, p.AccessToken)
}

func (p Picker) Session(ctx context.Context, id string) (Session, error) {
	return connector.GetPickerSession(ctx, p.Client, p.BaseURL, p.AccessToken, id)
}

func (p Picker) Items(ctx context.Context, id string) ([]Item, error) {
	return connector.ListPickedMediaItems(ctx, p.Client, p.BaseURL, p.AccessToken, id)
}

// Selection refers to a Picker session and its local download destination.
type Selection struct {
	Picker
	SessionID         string `json:"-"`
	DownloadDir, Name string
}

// Import downloads selected files to the approved directory. This write
// operation is deliberately separate from the read-only Scanner interface.
func (s Selection) Import(ctx context.Context, c *source.Catalog, confirm bool, progress func(ImportProgress)) (ImportResult, error) {
	if !confirm {
		return ImportResult{}, errors.New("Google Picker import requires confirmation")
	}
	if strings.TrimSpace(s.SessionID) == "" || strings.TrimSpace(s.DownloadDir) == "" {
		return ImportResult{}, errors.New("Google Picker session and approved directory are required")
	}
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return ImportResult{}, err
	}
	return connector.ImportPickedMediaItems(ctx, db, s.Client, s.BaseURL, s.AccessToken, s.SessionID, s.DownloadDir, s.Name, progress)
}
