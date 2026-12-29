package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/admin"
	"github.com/tokuhirom/blog4/internal/amazon"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo"
	"github.com/tokuhirom/blog4/internal/entryrepo/memrepo"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/router"
	"github.com/tokuhirom/blog4/internal/sobs"
	"github.com/tokuhirom/blog4/internal/websub"
)

func main() {
	if err := DoMain(); err != nil {
		slog.Error("failed to start server", slog.Any("error", err))
		os.Exit(1)
	}
	os.Exit(0)
}

func DoMain() error {
	cfg, err := env.ParseAs[internal.Config]()
	if err != nil {
		return fmt.Errorf("failed to parse Config: %w", err)
	}

	// Use SSL for S3 connections unless in local development mode
	useSSL := !cfg.LocalDev
	sobsClient, err := sobs.NewSobsClient(cfg.S3AccessKeyId, cfg.S3SecretAccessKey, cfg.S3Region, cfg.S3AttachmentsBucketName, cfg.S3Endpoint, useSSL)
	if err != nil {
		return fmt.Errorf("failed to create SobsClient: %w", err)
	}

	ctx := context.Background()
	store, db, err := setUpStore(ctx, &cfg, sobsClient)
	if err != nil {
		return err
	}

	r, err := router.BuildRouter(cfg, store, db, sobsClient)
	if err != nil {
		return fmt.Errorf("failed to build router: %w", err)
	}

	// Start the server
	slog.Info("Starting server", slog.String("url", "http://localhost:8181/"))
	err = http.ListenAndServe(":8181", r)
	if err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}
	return nil
}

// startAmazonWorker starts fetching Amazon product details in the background.
// Without credentials the blog still works: product links have no title or image.
func startAmazonWorker(cfg *internal.Config, sqlDB *sql.DB) {
	if cfg.AmazonCreatorsCredentialID == "" && cfg.AmazonCreatorsCredentialSecret == "" {
		slog.Warn("Amazon Creators API credentials are not set, product details are not fetched")
		return
	}
	client, err := amazon.NewClient(cfg.AmazonCreatorsCredentialID, cfg.AmazonCreatorsCredentialSecret, cfg.AmazonCreatorsCredentialVersion)
	if err != nil {
		slog.Error("failed to set up the Amazon Creators API client", slog.Any("error", err))
		return
	}
	go amazon.NewWorker(admindb.New(sqlDB), client).Run(context.Background())
}

// repository is the source of the entries: entryrepo.Client, or memrepo.Repo in local development.
type repository interface {
	entryindex.Source
	entrystore.Repository
	ReadAmazonProducts(ctx context.Context) ([]entryrepo.AmazonProduct, error)
}

func openRepository(cfg *internal.Config) (repository, error) {
	if cfg.EntriesDir != "" {
		if !cfg.LocalDev {
			return nil, errors.New("ENTRIES_DIR loses all edits on restart, so it is only for LOCAL_DEV")
		}
		return memrepo.Load(cfg.EntriesDir)
	}
	if cfg.EntriesGitHubRepo == "" || cfg.EntriesGitHubToken == "" {
		return nil, errors.New("ENTRIES_GITHUB_REPO and ENTRIES_GITHUB_TOKEN are required")
	}
	return entryrepo.NewClient(cfg.EntriesGitHubRepo, cfg.EntriesGitHubBranch, cfg.EntriesGitHubToken), nil
}

// setUpStore loads the entry repository into SQLite and starts syncing the two.
func setUpStore(ctx context.Context, cfg *internal.Config, sobsClient *sobs.SobsClient) (*entrystore.Git, *sql.DB, error) {
	if cfg.EntriesDBPath == "" {
		return nil, nil, errors.New("ENTRIES_DB_PATH is required")
	}
	repo, err := openRepository(cfg)
	if err != nil {
		return nil, nil, err
	}
	db, err := entryindex.Open(ctx, cfg.EntriesDBPath)
	if err != nil {
		return nil, nil, err
	}
	// Without them product links have no title or image, but the blog still works
	products, err := repo.ReadAmazonProducts(ctx)
	if err == nil {
		err = entryindex.AddAmazonProducts(ctx, db, products)
	}
	if err != nil {
		slog.Error("failed to load Amazon products", slog.Any("error", err))
	}

	location := time.FixedZone("Asia/Tokyo", cfg.TimeZoneOffset)
	syncer := entryindex.NewSyncer(db, repo, location)
	store := entrystore.NewGit(db, syncer, repo, location)
	if err := syncer.Load(ctx); err != nil {
		_ = db.Close()
		return nil, nil, err
	}

	ogImages := admin.NewOGImageService(*cfg, sobsClient, store)
	notifier := websub.NewNotifier(cfg.GetHubUrls(), cfg.GetFeedUrl())
	store.OnPublish = func(ctx context.Context, path string) {
		if ogImages != nil {
			if err := ogImages.EnsureOGImage(ctx, path); err != nil {
				slog.Error("failed to ensure OG image", slog.String("path", path), slog.Any("error", err))
			}
		}
		if err := notifier.Notify(ctx); err != nil {
			slog.Error("failed to notify WebSub hubs", slog.String("path", path), slog.Any("error", err))
		}
	}
	go store.Run(ctx)
	startAmazonWorker(cfg, db)
	return store, db, nil
}
