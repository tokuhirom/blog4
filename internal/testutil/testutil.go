// Package testutil provides helpers for tests that run the real router against a real database.
package testutil

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/router"
	"github.com/tokuhirom/blog4/internal/sobs"
)

const (
	AdminUser     = "admin"
	AdminPassword = "test-password"

	dsnEnv = "TEST_DATABASE_DSN"
)

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// ChdirToRepoRoot lets the test read templates and static files, whose paths are relative.
func ChdirToRepoRoot(t *testing.T) {
	t.Helper()
	t.Chdir(repoRoot())
}

// NewDB creates an empty database with the production schema, and drops it when the test ends.
//
// The server is given by TEST_DATABASE_DSN, whose user must be allowed to create databases.
// Without it the test is skipped, except in CI, where a skip would hide a broken setup.
func NewDB(t *testing.T) *sql.DB {
	t.Helper()

	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s must be set in CI", dsnEnv)
		}
		t.Skipf("%s is not set (run `make test-db` to run the tests that need a database)", dsnEnv)
	}

	cfg, err := mysql.ParseDSN(dsn)
	require.NoError(t, err)
	// Same settings as cmd/blog4/main.go.
	cfg.ParseTime = true
	cfg.Loc = time.FixedZone("Asia/Tokyo", 9*60*60)

	suffix := make([]byte, 8)
	_, err = rand.Read(suffix)
	require.NoError(t, err)
	name := "blog4_test_" + hex.EncodeToString(suffix)

	server, err := sql.Open("mysql", cfg.FormatDSN())
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close() })
	_, err = server.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		if _, err := server.Exec("DROP DATABASE " + name); err != nil {
			t.Errorf("failed to drop %s: %v", name, err)
		}
	})

	cfg.DBName = name
	loadSchema(t, *cfg)

	db, err := sql.Open("mysql", cfg.FormatDSN())
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func loadSchema(t *testing.T, cfg mysql.Config) {
	t.Helper()

	schema, err := os.ReadFile(filepath.Join(repoRoot(), "db", "init", "01-schema.sql"))
	require.NoError(t, err)

	cfg.MultiStatements = true
	db, err := sql.Open("mysql", cfg.FormatDSN())
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.Exec(string(schema))
	require.NoError(t, err)
}

// NewApp builds the application's router on a fresh database.
// configure may be nil; it can change the config before the router is built.
//
// Templates and static files are read relative to the working directory,
// so the test's working directory becomes the repository root.
func NewApp(t *testing.T, configure func(*internal.Config)) (http.Handler, *sql.DB) {
	t.Helper()

	db := NewDB(t)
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
		S3BackupBucketName:      "backup",
		S3Endpoint:              "127.0.0.1:1", // nothing listens here
		S3AttachmentsBaseUrl:    "https://attachments.example.com",
		SiteBaseUrl:             "https://blog.example.com",
		SiteName:                "test blog",
	}
	if configure != nil {
		configure(&cfg)
	}

	sobsClient, err := sobs.NewSobsClient(cfg.S3AccessKeyId, cfg.S3SecretAccessKey, cfg.S3Region,
		cfg.S3AttachmentsBucketName, cfg.S3BackupBucketName, cfg.S3Endpoint, !cfg.LocalDev)
	require.NoError(t, err)

	handler, err := router.BuildRouter(cfg, entrystore.NewDatabase(db), db, sobsClient)
	require.NoError(t, err)
	return handler, db
}

// Entry is a row to insert with InsertEntry. Zero values get usable defaults.
type Entry struct {
	Path        string
	Title       string
	Body        string
	Public      bool
	PublishedAt time.Time // defaults to an hour ago for public entries
	UpdatedAt   time.Time // defaults to an hour ago
}

func InsertEntry(t *testing.T, db *sql.DB, e Entry) {
	t.Helper()

	hourAgo := time.Now().Add(-time.Hour).Truncate(time.Second)
	if e.UpdatedAt.IsZero() {
		e.UpdatedAt = hourAgo
	}
	visibility := "private"
	if e.Public {
		visibility = "public"
		if e.PublishedAt.IsZero() {
			e.PublishedAt = hourAgo
		}
	}
	publishedAt := sql.NullTime{Time: e.PublishedAt, Valid: !e.PublishedAt.IsZero()}

	_, err := db.Exec(`INSERT INTO entry (path, title, body, visibility, published_at, last_edited_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.Path, e.Title, e.Body, visibility, publishedAt, e.UpdatedAt, e.UpdatedAt)
	require.NoError(t, err)
}
