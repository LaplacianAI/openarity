package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	// Schedules read IANA zones; the binary carries them, so a brain on an
	// image with no zone files still knows them.
	_ "time/tzdata"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
)

func main() {
	// A code sandbox child is dispatched before anything else: it has no
	// environment, so it loads no config, opens no store and holds no secret.
	if len(os.Args) > 1 && os.Args[1] == codebox.Role {
		os.Exit(codebox.Main(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if err := run(context.Background(), os.Stdout, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "brain:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer, args []string) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd, err := parse(args)
	if err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := newLogger(cfg, out)
	logger.Info("brain starting",
		"command", cmd.name,
		"environment", cfg.Environment,
	)

	// Every command shares one store, so migrate and reap carry the option
	// too. Neither resolves a principal, so neither can promote anybody — the
	// policy only has an effect on the path that authenticates a request.
	db, err := store.New(ctx, cfg.PostgresDSN,
		store.WithFirstUserBootstrap(firstUserBootstrap(cfg)),
	)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("failed to ping database: %w", err)
	}
	logger.Info("Database connection established")

	return execute(ctx, cfg, logger, db, cmd)
}

func execute(ctx context.Context, cfg *config.Config, logger *slog.Logger, dbStore *store.Store, cmd command) error {
	switch cmd.name {
	case commandServe:
		return serve(ctx, cfg, logger, dbStore)
	case commandMigrate:
		return migrate(ctx, logger, dbStore, cfg.PostgresDSN, cmd.direction)
	case commandReap:
		return reap(ctx, cfg, logger, dbStore)
	case commandWorker:
		return runWorker(ctx, cfg, logger, dbStore)
	case commandWhatsApp:
		return runWhatsApp(ctx, cfg, logger, dbStore)
	case commandGraph:
		return rebuildGraph(ctx, cfg, logger, dbStore, cmd.team)
	case commandBackfill:
		return backfillSessionSeq(ctx, logger, dbStore)
	default:
		return fmt.Errorf("unhandled command %q", cmd.name)
	}
}
