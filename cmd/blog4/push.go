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

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

// pushEntries は DB の全記事を GitHub の記事リポジトリに 1 コミットで反映する。
// DB を正本とするので、リポジトリ側だけにある変更や記事はなくなる。DB は読むだけで変更しない。
func pushEntries(args []string) error {
	flags := flag.NewFlagSet("push-entries", flag.ContinueOnError)
	dryRun := flags.Bool("dry-run", false, "変更される件数を表示するだけで、コミットしない")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: blog4 push-entries [-dry-run]")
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

	sqlDB, err := openDB(&cfg)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	files, counts, err := entryfile.Load(ctx, admindb.New(sqlDB))
	if err != nil {
		return err
	}

	client := entryrepo.NewClient(cfg.EntriesGitHubRepo, cfg.EntriesGitHubBranch, cfg.EntriesGitHubToken)
	result, err := client.ReplaceEntries(ctx, files, *dryRun)
	if err != nil {
		return err
	}
	slog.Info("compared entries with the repository",
		slog.Bool("dry_run", *dryRun), slog.String("commit", result.Commit),
		slog.Int("written", result.Written), slog.Int("deleted", result.Deleted),
		slog.Int("public", counts.Public), slog.Int("private", counts.Private))
	return nil
}
