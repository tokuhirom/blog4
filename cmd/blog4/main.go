package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/go-sql-driver/mysql"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/amazon"
	"github.com/tokuhirom/blog4/internal/entrylink"
	"github.com/tokuhirom/blog4/internal/router"
	"github.com/tokuhirom/blog4/internal/sobs"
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

	mysqlConfig := mysql.Config{
		User:                 cfg.DBUser,
		Passwd:               cfg.DBPassword,
		Net:                  "tcp",
		Addr:                 net.JoinHostPort(cfg.DBHostname, strconv.Itoa(cfg.DBPort)),
		DBName:               cfg.DBName,
		AllowNativePasswords: true,
		ParseTime:            true,
		Loc:                  time.FixedZone("Asia/Tokyo", cfg.TimeZoneOffset), // Set time zone to JST
	}
	// TiDB CR is only reachable over TLS. The local development MariaDB does not
	// serve TLS, so keep it disabled there (same switch as the S3 client below).
	if !cfg.LocalDev {
		mysqlConfig.TLSConfig = "true"
	}
	sqlDB, err := sql.Open("mysql", mysqlConfig.FormatDSN())
	if err != nil {
		return fmt.Errorf("failed to open DB connection: %w", err)
	}
	if err := sqlDB.Ping(); err != nil {
		return fmt.Errorf("failed to ping DB: %w", err)
	}

	// Use SSL for S3 connections unless in local development mode
	useSSL := !cfg.LocalDev
	sobsClient, err := sobs.NewSobsClient(cfg.S3AccessKeyId, cfg.S3SecretAccessKey, cfg.S3Region, cfg.S3AttachmentsBucketName, cfg.S3BackupBucketName, cfg.S3Endpoint, useSSL)
	if err != nil {
		return fmt.Errorf("failed to create SobsClient: %w", err)
	}

	r, err := router.BuildRouter(cfg, sqlDB, sobsClient)
	if err != nil {
		return fmt.Errorf("failed to build router: %w", err)
	}

	go (func() {
		slog.Info("Starting backup process")
		internal.StartBackup(&cfg, sobsClient)
	})()

	startAmazonWorker(&cfg, sqlDB)
	// entry_link を本文に合わせ直す。更新処理が抜けていた期間に保存された記事もここで直る
	go func() {
		updated, err := entrylink.NewUpdater(sqlDB).UpdateAll(context.Background())
		if err != nil {
			slog.Error("failed to update entry links", slog.Int("updated", updated), slog.Any("error", err))
			return
		}
		slog.Info("entry links are up to date", slog.Int("updated", updated))
	}()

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
