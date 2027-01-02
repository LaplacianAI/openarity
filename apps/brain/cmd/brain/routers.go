package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/agents"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/approvals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/appsproxy"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/authconfig"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/blueprints"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/channels"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/device"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/docs"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/improvements"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/loops"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/mcpoauth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/mcpservers"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/memories"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/people"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/runs"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/schedules"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/sessions"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/skills"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/teamgraph"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/teams"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/teamsettings"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/teamsummary"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/ui"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/users"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/whoami"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory/requests"
	"github.com/LaplacianAI/openarity/apps/brain/internal/objects"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/server"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// channelSecrets reads as well as writes: deleting a Telegram channel reads
// its token to tell Telegram to stop posting.
type channelSecrets struct {
	secrets.Store
	secrets.Writer
}

// routerDeps is what the API's routers are built from, by name: a test
// names the few it needs and leaves the rest nil.
type routerDeps struct {
	dbStore      *store.Store
	authorizer   *authz.Authorizer
	secretStore  secrets.Store
	secretWriter secrets.Writer
	registry     gateway.Registry
	attachments  *objects.Encrypted
	importer     skills.Importer
	discoverer   mcpservers.Discoverer
	graphs       teamgraph.Viewer
	starter      runs.Starter
	notices      gateway.Kicker
	oauth        oauthFlows
	reach        runtime.MCPClients
}

func newRouters(cfg *config.Config, logger *slog.Logger, d routerDeps) ([]server.Router, error) {
	// What a team keeps to its admins, held by every route that changes a server.
	kept := access.NewGuard(logger, d.dbStore, d.authorizer)
	start, callback := mcpoauth.New(logger, d.dbStore, d.oauth, channelSecrets{d.secretStore, d.secretWriter},
		mcpservers.NewRefresher(logger, d.discoverer, mcpStore{d.dbStore}), cfg.PublicURL, kept)
	// What a person says through the API, on the dashboard or a device of
	// theirs, and their yes or no to what an agent asks.
	said := gateway.NewInbox(inbox{d.dbStore}, d.starter, logger).StoppingChains(d.dbStore).
		TakingYeses(yeses{destroying(triggers.NewService(d.dbStore, d.starter, logger), d.secretStore)})
	decide := decider{store: d.dbStore, resumer: d.starter}
	changes := proposals.NewDecider(d.dbStore, d.attachments, runtime.Loops())
	// A schedule's place is looked up on its platform with the channel's own
	// credentials, through the same reach as replies.
	times := triggers.NewService(d.dbStore, d.starter, logger).
		WithChats(gateway.NewChats(d.secretStore, d.registry, gateway.HTTPPoster(replyClient(reachable(cfg.MCPPrivateNetworks))))).
		WithSecrets(channelSecrets{d.secretStore, d.secretWriter})
	routers := []server.Router{
		start,
		callback,
		whoami.New(logger, d.dbStore),
		teams.New(logger, teamStore{d.dbStore}, d.authorizer, cfg.TeamPurgeAfter),
		channels.New(logger, d.dbStore, d.authorizer, channelSecrets{d.secretStore, d.secretWriter}, d.registry, cfg.WebhookPublicURL,
			reachable(cfg.MCPPrivateNetworks), replyClient(reachable(cfg.MCPPrivateNetworks)), d.notices, d.dbStore, newModels(cfg)),
		skills.New(logger, skillStore{d.dbStore}, d.attachments, d.importer),
		mcpservers.New(logger, mcpStore{d.dbStore}, d.discoverer, d.secretWriter, mcpservers.Ending{Secrets: d.secretStore, Revoker: d.oauth}, kept),
		access.New(logger, d.dbStore),
		agents.New(logger, agentStore{d.dbStore}, runtime.Loops(), d.authorizer),
		blueprints.New(logger, blueprintStore{d.dbStore}, d.authorizer, d.attachments,
			mcpservers.NewRefresher(logger, d.discoverer, mcpStore{d.dbStore}), runtime.Loops()),
		loops.New(logger, runtime.Loops()),
		runs.New(logger, runStore{d.dbStore}, d.authorizer, d.starter),
		approvals.New(logger, d.dbStore, d.authorizer, decide),
		schedules.New(logger, d.dbStore, d.authorizer, times, cfg.WebhookPublicURL),
		improvements.New(logger, d.dbStore, d.authorizer, changes),
		memories.New(logger, d.dbStore, d.authorizer, memory.New(d.dbStore), requests.NewAnswers(d.dbStore), changes),
		teamgraph.New(logger, d.graphs),
		teamsummary.New(logger, d.dbStore, d.authorizer),
		teamsettings.New(logger, d.dbStore, d.secretWriter, reachable(cfg.MCPPrivateNetworks), settingsTemplates(cfg, logger, d.dbStore, d.secretStore)),
		users.New(logger, d.dbStore),
		people.New(logger, d.dbStore, d.authorizer),
		sessions.New(logger, d.dbStore, d.authorizer, d.attachments, said,
			// The dashboard's files arrive in the request: nothing to download.
			gateway.NewIngest(d.attachments, d.dbStore, nil, logger),
			// An app's calls are the conversation's person's, made through
			// the brain on a connection of their own.
			appCalls{runtime.NewAppCaller(d.dbStore, d.reach, logger)}),
		authconfig.New(logger, cfg),
		device.New(logger, d.dbStore, said, decide, func(session uuid.UUID) stream.Log { return sessions.LogOf(d.dbStore, session) }, times),
		device.NewChannels(logger, d.dbStore),
		ui.New(logger),
	}

	if cfg.Environment == config.EnvironmentDevelopment {
		routers = append(routers, docs.New(logger))
	}

	// The apps host: a name of its own, which the API is never served on.
	if cfg.AppsOrigin != "" {
		apps, err := appsproxy.New(cfg.AppsOrigin, cfg.PublicURL)
		if err != nil {
			return nil, err
		}
		routers = append(routers, apps)
	}

	return routers, nil
}

func newWebhookRouters(
	logger *slog.Logger,
	dbStore *store.Store,
	secretStore secrets.Store,
	secretWriter secrets.Writer,
	registry gateway.Registry,
	attachments gateway.Objects,
	runs gateway.Enqueuer,
	notices gateway.Kicker,
	downloads *http.Client,
) []server.Router {
	// A person's "stop" in a chat stops the chain of hand-overs at work there.
	// A yes to a schedule or a watcher is taken as it comes, whatever is at work there.
	sink := gateway.NewInbox(inbox{dbStore}, runs, logger).StoppingChains(dbStore).
		TakingYeses(yeses{destroying(triggers.NewService(dbStore, runs, logger), secretStore)})
	// An answer given in the chat is told at once, as a stranger's notice is.
	if k, ok := notices.(interface {
		KickNoticeReply(ctx context.Context, messageID uuid.UUID) error
	}); ok {
		sink.KickingNotices(k.KickNoticeReply)
	}
	ingest := gateway.NewIngest(attachments, dbStore, downloads, logger)

	return []server.Router{
		gateway.New(logger, dbStore, secretStore, registry, sink, ingest, notices),
		// A webhook watcher's delivery is checked against its secret here and
		// started as any watcher's run is.
		schedules.NewHooks(logger, triggers.NewService(dbStore, runs, logger).
			WithSecrets(channelSecrets{secretStore, secretWriter})),
	}
}

// destroying has a schedule service destroy the secret of a webhook watcher that is deleted
// through it, where the secret store can write. Each that may delete one needs it.
func destroying(s *triggers.Service, secretStore secrets.Store) *triggers.Service {
	if w, ok := secretStore.(secrets.Writer); ok {
		s.WithSecrets(channelSecrets{secretStore, w})
	}
	return s
}

// yeses takes a yes in the delivery's own transaction.
type yeses struct{ *triggers.Service }

func (y yeses) TakeYes(ctx context.Context, q gateway.Queries, yes gateway.Yes) (gateway.Taken, error) {
	in, ok := q.(*db.Queries)
	if !ok {
		return gateway.Taken{}, fmt.Errorf("a yes is taken in a transaction of the store, and not in %T", q)
	}
	return y.TakeMessage(ctx, in, yes)
}

type inbox struct{ *store.Store }

func (i inbox) InTx(ctx context.Context, fn func(gateway.Queries) error) error {
	return i.Store.InTx(ctx, func(q *db.Queries) error { return fn(q) })
}

type skillStore struct{ *store.Store }

func (s skillStore) InTx(ctx context.Context, fn func(harness.SkillQueries) error) error {
	return s.Store.InTx(ctx, func(q *db.Queries) error { return fn(q) })
}

// oauthFlows is signing in to a server and signing out of it: the discoverer,
// as far as the API's flows reach it.
type oauthFlows interface {
	mcpoauth.Discoverer
	mcpservers.Revoker
}

type mcpStore struct{ *store.Store }

func (s mcpStore) InTx(ctx context.Context, fn func(mcpservers.Queries) error) error {
	return s.Store.InTx(ctx, func(q *db.Queries) error { return fn(q) })
}

type agentStore struct{ *store.Store }

func (s agentStore) InTx(ctx context.Context, fn func(harness.AgentQueries) error) error {
	return s.Store.InTx(ctx, func(q *db.Queries) error { return fn(q) })
}

type blueprintStore struct{ *store.Store }

func (s blueprintStore) InTx(ctx context.Context, fn func(blueprints.Queries) error) error {
	return s.Store.InTx(ctx, func(q *db.Queries) error { return fn(q) })
}

type teamStore struct{ *store.Store }

// UpdateMember changes a member's role or a channel user's name. The team's
// row is locked first, so two demotions cannot each count the other as the
// admin who remains; then the user's, by the rename, then the membership's,
// in the order of store/members.go.
func (s teamStore) UpdateMember(ctx context.Context, teamID, userID uuid.UUID, c teams.MemberChange) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockTeamMembership(ctx, teamID); err != nil {
			return fmt.Errorf("locking the team's membership: %w", err)
		}
		m, err := q.FindTeamMemberUser(ctx, db.FindTeamMemberUserParams{TeamID: teamID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return teams.ErrNotMember
		}
		if err != nil {
			return fmt.Errorf("reading the member: %w", err)
		}
		if c.Name != nil && !m.ChannelUser {
			return teams.ErrNotChannelUser
		}
		if c.Name != nil {
			if _, err := q.SetChannelUserName(ctx, db.SetChannelUserNameParams{ID: userID, Name: c.Name}); err != nil {
				return fmt.Errorf("renaming the channel user: %w", err)
			}
		}
		if c.Role != nil && *c.Role != m.Role {
			if m.Role == "admin" {
				admins, err := q.CountTeamAdmins(ctx, teamID)
				if err != nil {
					return fmt.Errorf("counting the team's admins: %w", err)
				}
				if admins <= 1 {
					return teams.ErrLastAdmin
				}
			}
			if err := q.SetTeamMemberRole(ctx, db.SetTeamMemberRoleParams{TeamID: teamID, UserID: userID, Role: *c.Role}); err != nil {
				return err
			}
		}
		return nil
	})
}

type runStore struct{ *store.Store }

// agentOf is the agent a run start names, or nil for the team's hub, as
// ActiveAgentRun takes it. arg is StartRun's own copy, so the pointer is to
// that and lives as long as the call.
func agentOf(arg runs.StartArgs) *uuid.UUID {
	if arg.Hub {
		return nil
	}
	return &arg.AgentID
}

func (s runStore) StartRun(ctx context.Context, arg runs.StartArgs) (db.Run, error) {
	var run db.Run
	err := s.InTx(ctx, func(q *db.Queries) error {
		// Before the first write, so a delete waits for this run or refuses it.
		if _, err := q.LockLiveTeam(ctx, arg.TeamID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return runs.ErrTeamDeleted
			}
			return err
		}
		sessionID := arg.SessionID
		if sessionID == nil {
			created, err := q.CreateDirectSession(ctx, db.CreateDirectSessionParams{TeamID: arg.TeamID, UserID: arg.UserID})
			if err != nil {
				return err
			}
			sessionID = &created.ID
		} else {
			// Each agent keeps a transcript of its own in a conversation, so one
			// run of that agent works in it at a time; another agent's may work
			// beside it. The lock orders this against delivery and a run's
			// finish.
			s, err := q.LockSession(ctx, *sessionID)
			if err != nil {
				return err
			}
			if session, err := q.GetSession(ctx, s); err != nil {
				return err
			} else if session.ChannelID != nil {
				return runs.ErrChannelSession
			}
			active, err := q.ActiveAgentRun(ctx, db.ActiveAgentRunParams{
				SessionID: *sessionID, AgentID: agentOf(arg), TeamID: arg.TeamID, Person: &arg.UserID,
			})
			switch {
			case err == nil:
				if err := gateway.SteerTree(ctx, q, active, arg.Input, &arg.UserID); err != nil {
					return err
				}
				// Queued again if this gave up what it waited for them
				// to approve; the handler hands it back to the workers.
				if _, err := gateway.Supersede(ctx, q, active, arg.UserID, "cli"); err != nil {
					return err
				}
				run, err = q.GetRun(ctx, active)
				return err
			case !errors.Is(err, pgx.ErrNoRows):
				return err
			}
		}

		var err error
		if arg.Hub {
			run, err = q.CreateHubRun(ctx, db.CreateHubRunParams{
				ID: arg.ID, SessionID: *sessionID, UserID: &arg.UserID, Input: arg.Input, TeamID: arg.TeamID,
			})
			return err
		}
		run, err = q.CreateRun(ctx, db.CreateRunParams{
			ID: arg.ID, SessionID: *sessionID, UserID: &arg.UserID,
			Input: arg.Input, AgentID: arg.AgentID, TeamID: arg.TeamID,
		})
		return err
	})
	if oneWriterRefused(err) {
		return run, runs.ErrAgentBusy
	}
	return run, err
}

// oneWriterRefused is the database refusing a second working run on a
// transcript (runs_one_writer). The check before the insert names the agent
// as it stood then; the insert reads the hub again, so a hub changed between
// the two can land on a transcript whose run is working.
func oneWriterRefused(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "runs_one_writer"
}
