package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os/signal"
	"syscall"

	"github.com/caarlos0/env/v11"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entrylink"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

// restoreEntries は push-entries の逆で、DB の全記事を GitHub の記事リポジトリと同じ内容にする。
// DB だけにある変更や記事はなくなる。GitHub を正本にした後で、DB に切り戻すために使う。
func restoreEntries(args []string) error {
	flags := flag.NewFlagSet("restore-entries", flag.ContinueOnError)
	dryRun := flags.Bool("dry-run", false, "変更される件数を表示するだけで、DB を変更しない")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: blog4 restore-entries [-dry-run]")
	}

	cfg, err := env.ParseAs[internal.Config]()
	if err != nil {
		return fmt.Errorf("failed to parse Config: %w", err)
	}
	if cfg.EntriesGitHubRepo == "" || cfg.EntriesGitHubToken == "" {
		return errors.New("ENTRIES_GITHUB_REPO and ENTRIES_GITHUB_TOKEN are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client := entryrepo.NewClient(cfg.EntriesGitHubRepo, cfg.EntriesGitHubBranch, cfg.EntriesGitHubToken)
	head, err := client.HeadCommit(ctx)
	if err != nil {
		return err
	}
	blobs, err := client.ListEntries(ctx, head)
	if err != nil {
		return err
	}
	files, err := client.ReadEntries(ctx, head, blobs)
	if err != nil {
		return err
	}

	sqlDB, err := openDB(&cfg)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	result, err := entryfile.Restore(ctx, sqlDB, files, *dryRun)
	if err != nil {
		return err
	}
	if !*dryRun {
		if _, err := entrylink.NewUpdater(sqlDB).UpdateAll(ctx); err != nil {
			return fmt.Errorf("entries were restored, but their links were not: %w", err)
		}
	}
	slog.Info("compared the repository with the database",
		slog.Bool("dry_run", *dryRun), slog.String("commit", head),
		slog.Int("written", result.Written), slog.Int("deleted", result.Deleted), slog.Int("total", len(files)))
	return nil
}
