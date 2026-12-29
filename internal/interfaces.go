package internal

import (
	"context"
	"database/sql"
)

// EntryImageStore defines the operations needed by EntryImageService
//
//go:generate go run go.uber.org/mock/mockgen -source=interfaces.go -destination=mocks/mock_interfaces.go -package=mocks
type EntryImageStore interface {
	GetAmazonImageUrlByAsin(ctx context.Context, asin string) (sql.NullString, error)
	SetEntryImage(ctx context.Context, path, url string) error
}
