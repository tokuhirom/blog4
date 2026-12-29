package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"

	"github.com/caarlos0/env/v11"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/entryfile"
)

func runCommand(name string, args []string) error {
	switch name {
	case "export-entries":
		return exportEntries(args)
	case "push-entries":
		return pushEntries(args)
	case "restore-entries":
		return restoreEntries(args)
	default:
		return fmt.Errorf("unknown command %q (available: export-entries, push-entries, restore-entries)", name)
	}
}

// exportEntries は DB の全記事を記事リポジトリの形式で書き出す。DB は読むだけで変更しない。
func exportEntries(args []string) error {
	flags := flag.NewFlagSet("export-entries", flag.ContinueOnError)
	replace := flags.Bool("replace", false, "書き出し先にある entries/ を消してから書き出す")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("usage: blog4 export-entries [-replace] DIR")
	}

	cfg, err := env.ParseAs[internal.Config]()
	if err != nil {
		return fmt.Errorf("failed to parse Config: %w", err)
	}
	sqlDB, err := openDB(&cfg)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()

	counts, err := entryfile.Export(context.Background(), admindb.New(sqlDB), flags.Arg(0), *replace)
	if err != nil {
		return err
	}
	slog.Info("exported and verified all entries",
		slog.Int("total", counts.Public+counts.Private),
		slog.Int("public", counts.Public), slog.Int("private", counts.Private))
	return nil
}
