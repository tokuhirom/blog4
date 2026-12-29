// Package testutil provides helpers for tests that run the real router on an in-memory entry repository.
package testutil

import (
	"database/sql"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo/memrepo"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/router"
	"github.com/tokuhirom/blog4/internal/sobs"
)

const (
	AdminUser     = "admin"
	AdminPassword = "test-password"
)

// DB is the application's SQLite database, along with the repository it is a copy of.
type DB struct {
	*sql.DB
	Repo   *memrepo.Repo
	Store  *entrystore.Git
	syncer *entryindex.Syncer
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// NewApp builds the application's router on an empty entry repository.
// configure may be nil; it can change the config before the router is built.
//
// Templates and static files are read relative to the working directory,
// so the test's working directory becomes the repository root.
func NewApp(t *testing.T, configure func(*internal.Config)) (http.Handler, *DB) {
	t.Helper()

	sqlDB, err := entryindex.Open(t.Context(), filepath.Join(t.TempDir(), "entries.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repo := memrepo.New(nil)
	location := time.FixedZone("Asia/Tokyo", 9*60*60)
	syncer := entryindex.NewSyncer(sqlDB, repo, location)
	db := &DB{DB: sqlDB, Repo: repo, Store: entrystore.NewGit(sqlDB, syncer, repo, location), syncer: syncer}
	require.NoError(t, syncer.Load(t.Context()))

	t.Chdir(repoRoot())
	gin.SetMode(gin.TestMode)

	cfg := internal.Config{
		LocalDev:                true,
		AdminUser:               AdminUser,
		AdminPassword:           AdminPassword,
		S3AccessKeyId:           "test",
		S3SecretAccessKey:       "test",
		S3Region:                "us-east-1",
		S3AttachmentsBucketName: "attachments",
		S3Endpoint:              "127.0.0.1:1", // nothing listens here
		S3AttachmentsBaseUrl:    "https://attachments.example.com",
		SiteBaseUrl:             "https://blog.example.com",
		SiteName:                "test blog",
	}
	if configure != nil {
		configure(&cfg)
	}

	sobsClient, err := sobs.NewSobsClient(cfg.S3AccessKeyId, cfg.S3SecretAccessKey, cfg.S3Region,
		cfg.S3AttachmentsBucketName, cfg.S3Endpoint, !cfg.LocalDev)
	require.NoError(t, err)

	handler, err := router.BuildRouter(cfg, db.Store, db.DB, sobsClient)
	require.NoError(t, err)
	return handler, db
}

// Entry is an entry to add with InsertEntry. Zero values get usable defaults.
type Entry struct {
	Path        string
	Title       string
	Body        string
	Image       string
	Public      bool
	PublishedAt time.Time // defaults to an hour ago for public entries
	UpdatedAt   time.Time // defaults to an hour ago
}

// InsertEntry commits the entry to the repository and syncs it.
func InsertEntry(t *testing.T, db *DB, e Entry) {
	t.Helper()

	hourAgo := time.Now().Add(-time.Hour).Truncate(time.Second)
	if e.UpdatedAt.IsZero() {
		e.UpdatedAt = hourAgo
	}
	entry := entryfile.Entry{
		Title:        e.Title,
		Body:         e.Body,
		Image:        e.Image,
		Visibility:   entryfile.VisibilityPrivate,
		Format:       entryfile.FormatMarkdown,
		LastEditedAt: &e.UpdatedAt,
	}
	if e.Public {
		entry.Visibility = entryfile.VisibilityPublic
		if e.PublishedAt.IsZero() {
			e.PublishedAt = hourAgo
		}
	}
	if !e.PublishedAt.IsZero() {
		entry.PublishedAt = &e.PublishedAt
	}
	content, err := entryfile.Marshal(entry)
	require.NoError(t, err)
	name, err := entryfile.FilePath(e.Path)
	require.NoError(t, err)
	db.Repo.Push(name, string(content))
	require.NoError(t, db.syncer.Sync(t.Context()))
}
