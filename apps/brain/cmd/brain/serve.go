package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/channels"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/server"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/worker"
)

const runQueueShutdown = 5 * time.Second

func newGuard(
	ctx context.Context, logger *slog.Logger,
	dbStore *store.Store, authorizer *authz.Authorizer,
) (*api.Guard, error) {
	rows, err := dbStore.ListRoutePermissions(ctx)
	if err != nil {
		return nil, fmt.Errorf("read route permissions: %w", err)
	}
	if len(rows) == 0 {
		return nil, errors.New("no route permissions in the database — run `brain migrate up`")
	}

	routes := authz.NewRoutes()
	for _, row := range rows {
		if err := routes.Add(row.Method, row.Path, row.Scope, row.Permission); err != nil {
			return nil, err
		}
	}

	return api.NewGuard(routes, authorizer, dbStore, logger), nil
}

func serve(ctx context.Context, cfg *config.Config, logger *slog.Logger, dbStore *store.Store) error {
	logger.Info("Starting brain service",
		"environment", cfg.Environment,
		"log_level", cfg.LogLevel,
	)

	verifier, err := newVerifier(ctx, cfg)
	if err != nil {
		return err
	}

	secretStore := openSecretStore(cfg, logger)
	if err := checkSecretStore(ctx, secretStore); err != nil {
		return err
	}

	secretWriter, ok := secretStore.(secrets.Writer)
	if !ok {
		return fmt.Errorf("the secret store (%T) cannot write, so channels could never be created", secretStore)
	}

	registry, err := newRegistry()
	if err != nil {
		return err
	}

	attachments, err := newAttachmentStore(cfg, secretStore, logger)
	if err != nil {
		return err
	}

	graphs, closeGraphs := newGraphViewer(ctx, cfg, logger)
	defer closeGraphs()

	runQueue, err := dbos.NewClient(ctx, dbos.ClientConfig{
		DatabaseURL: cfg.PostgresDSN, AppName: worker.AppName, Logger: logger,
	})
	if err != nil {
		return fmt.Errorf("connect to the run queue: %w", err)
	}
	defer func() { _ = dbos.Shutdown(runQueue, runQueueShutdown) }()

	authorizer := authz.New(dbStore, cfg.SuperAdmins)
	enqueuer := runtime.NewEnqueuer(runQueue, dbStore, logger)
	notices := gateway.NewNoticeKicker(runQueue)
	discoverer := newDiscoverer(cfg, secretStore, dbStore)
	runCommandsInRooms(discoverer, cfg, logger, dbStore, secretStore)
	routers, err := newRouters(cfg, logger, routerDeps{
		dbStore: dbStore, authorizer: authorizer, secretStore: secretStore, secretWriter: secretWriter, registry: registry,
		attachments: attachments, importer: newImporter(cfg), discoverer: discoverer, graphs: graphs, starter: enqueuer,
		notices: notices, oauth: discoverer, reach: discoverer,
	})
	if err != nil {
		return err
	}
	// A provider's files are fetched with the reply client: the same public
	// addresses only, and no redirect followed somewhere unchecked.
	downloads := replyClient(reachable(cfg.MCPPrivateNetworks))
	webhookRouters := newWebhookRouters(logger, dbStore, secretStore, secretWriter, registry, attachments, enqueuer, notices, downloads)
	// Every channel a provider is told where to post is pointed at itself
	// again, with what the provider asks for today: a Telegram bot connected
	// before approvals in the chat would never hear a tap on a prompt.
	go func() {
		n, err := channels.Reconnect(ctx, logger, dbStore, channelSecrets{secretStore, secretWriter}, registry,
			registry.Names(), cfg.WebhookPublicURL, downloads)
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Warn("channels not pointed again", "error", err)
		case err == nil:
			logger.Info("channels pointed again", "count", n)
		}
		// Each bot connected before the brain kept who it is is asked once.
		n, err = channels.Identify(ctx, logger, dbStore, channelSecrets{secretStore, secretWriter}, registry,
			registry.Names(), downloads)
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Warn("bots not named", "error", err)
		case err == nil && n > 0:
			logger.Info("bots named", "count", n)
		}
	}()

	guard, err := newGuard(ctx, logger, dbStore, authorizer)
	if err != nil {
		return err
	}

	checks := []server.Check{{Name: "postgres", Pinger: dbStore}}
	if p, ok := secretStore.(secrets.Prober); ok {
		checks = append(checks, server.Check{Name: "openbao", Pinger: p})
	}

	warnIfIssuerIsNew(ctx, cfg, logger, dbStore)
	warnIfInstallIsUnowned(ctx, cfg, logger, dbStore)

	srv := server.New(
		cfg,
		logger,
		server.Deps{
			Checks:         checks,
			Verifier:       verifier,
			Resolver:       dbStore,
			Guard:          guard,
			WebhookRouters: webhookRouters,
		},
		routers...,
	)

	if unused := guard.Unused(); len(unused) > 0 {
		return fmt.Errorf("rbac.json maps routes this server does not serve: %s",
			strings.Join(unused, ", "))
	}

	return srv.Run(ctx)
}
