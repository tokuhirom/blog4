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
	"github.com/tokuhirom/blog4/internal/entrylink"
	"github.com/tokuhirom/blog4/internal/entryrepo"
	"github.com/tokuhirom/blog4/internal/entrystore"
	"github.com/tokuhirom/blog4/internal/router"
	"github.com/tokuhirom/blog4/internal/sobs"
	"github.com/tokuhirom/blog4/internal/websub"
)

func main() {
	if len(os.Args) > 1 {
		if err := runCommand(os.Args[1], os.Args[2:]); err != nil {
			slog.Error("command failed", slog.String("command", os.Args[1]), slog.Any("error", err))
			os.Exit(1)
		}
		return
	}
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
	sobsClient, err := sobs.NewSobsClient(cfg.S3AccessKeyId, cfg.S3SecretAccessKey, cfg.S3Region, cfg.S3AttachmentsBucketName, cfg.S3BackupBucketName, cfg.S3Endpoint, useSSL)
	if err != nil {
		return fmt.Errorf("failed to create SobsClient: %w", err)
	}

	ctx := context.Background()
	var store entrystore.Store
	var publicDB *sql.DB
	switch cfg.EntriesSource {
	case "database":
		store, publicDB, err = setUpDatabase(ctx, &cfg, sobsClient)
	case "github":
		store, publicDB, err = setUpGitHub(ctx, &cfg, sobsClient)
	default:
		err = fmt.Errorf("unknown ENTRIES_SOURCE %q (use database or github)", cfg.EntriesSource)
	}
	if err != nil {
		return err
	}

	r, err := router.BuildRouter(cfg, store, publicDB, sobsClient)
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

// setUpDatabase uses MySQL as the source of the entries.
func setUpDatabase(ctx context.Context, cfg *internal.Config, sobsClient *sobs.SobsClient) (entrystore.Store, *sql.DB, error) {
	sqlDB, err := openDB(cfg)
	if err != nil {
		return nil, nil, err
	}
	publicDB := sqlDB
	if cfg.EntriesDBPath != "" {
		indexDB, syncer, _, err := openEntryIndex(ctx, cfg)
		if err != nil {
			return nil, nil, err
		}
		if err := syncer.Start(ctx); err != nil {
			_ = indexDB.Close()
			return nil, nil, err
		}
		publicDB = indexDB
		startAmazonWorker(cfg, publicDB)
	}

	go func() {
		slog.Info("Starting backup process")
		internal.StartBackup(cfg, sobsClient)
	}()
	startAmazonWorker(cfg, sqlDB)
	// entry_link を本文に合わせ直す。更新処理が抜けていた期間に保存された記事もここで直る
	go func() {
		updated, err := entrylink.NewUpdater(sqlDB).UpdateAll(ctx)
		if err != nil {
			slog.Error("failed to update entry links", slog.Int("updated", updated), slog.Any("error", err))
			return
		}
		slog.Info("entry links are up to date", slog.Int("updated", updated))
	}()
	return entrystore.NewDatabase(sqlDB), publicDB, nil
}

// setUpGitHub uses the entry repository as the source of the entries. MySQL is not needed.
func setUpGitHub(ctx context.Context, cfg *internal.Config, sobsClient *sobs.SobsClient) (entrystore.Store, *sql.DB, error) {
	indexDB, syncer, client, err := openEntryIndex(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	store := entrystore.NewGit(indexDB, syncer, client, location(cfg))
	if err := syncer.Load(ctx); err != nil {
		_ = indexDB.Close()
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
	startAmazonWorker(cfg, indexDB)
	return store, indexDB, nil
}

func location(cfg *internal.Config) *time.Location {
	return time.FixedZone("Asia/Tokyo", cfg.TimeZoneOffset)
}

// openEntryIndex opens the SQLite copy of the entry repository. The caller starts syncing it.
func openEntryIndex(ctx context.Context, cfg *internal.Config) (*sql.DB, *entryindex.Syncer, *entryrepo.Client, error) {
	if cfg.EntriesDBPath == "" || cfg.EntriesGitHubRepo == "" || cfg.EntriesGitHubToken == "" {
		return nil, nil, nil, errors.New("ENTRIES_DB_PATH, ENTRIES_GITHUB_REPO and ENTRIES_GITHUB_TOKEN are required to show the entries on GitHub")
	}
	indexDB, err := entryindex.Open(ctx, cfg.EntriesDBPath)
	if err != nil {
		return nil, nil, nil, err
	}
	client := entryrepo.NewClient(cfg.EntriesGitHubRepo, cfg.EntriesGitHubBranch, cfg.EntriesGitHubToken)
	// Without them product links have no title or image, but the blog still works
	products, err := client.ReadAmazonProducts(ctx)
	if err == nil {
		err = entryindex.AddAmazonProducts(ctx, indexDB, products)
	}
	if err != nil {
		slog.Error("failed to load Amazon products", slog.Any("error", err))
	}
	return indexDB, entryindex.NewSyncer(indexDB, client, location(cfg)), client, nil
}
