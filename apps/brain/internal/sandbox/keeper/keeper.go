// Package keeper keeps a team's sandbox rooms: it makes the room something
// needs the first time it is needed, finds it again for every call after, and
// replaces it when what it was made from has changed or the provider has lost
// it. It knows nothing of what runs in a room. A command MCP server is the
// first thing that does, and says what it wants in a Want; agent code and
// skill scripts will say theirs the same way.
//
// A room belongs to one Owner, and there is at most one room per owner.
// Everything that makes a room correct lives here, once: the lock that
// makes concurrent callers wait for one cold start, the hash of what the room
// was made from, the wait for it to answer, and the token that guards it.
// Deleting rooms is the reaper's: the keeper tombstones, it does not sweep
// (internal/reaper has the effect that deletes a room and its token).
package keeper

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// StartTimeout is how long a new room has to answer its health check,
	// counted once the room is made and its command started; the provider's
	// making of it comes before. It is the shim's start limit of two and a
	// half minutes (apps/sandbox's startup), for a command that installs as
	// it starts, and 30 seconds more for the shim to listen and a probe to
	// see it. discovery.Budget covers it and the making, a minute more; a
	// test there keeps the two apart.
	StartTimeout = 3 * time.Minute
	// PollEvery is how often a starting room is asked.
	PollEvery = time.Second
	// ExitedEvery is how often the provider is asked whether a starting
	// room's command has exited, while the room does not answer: a call to
	// the provider, so less often than the room is.
	ExitedEvery = 5 * time.Second
	// probeTimeout bounds one health check, of a room being reused or of
	// one starting.
	probeTimeout = 5 * time.Second
	// cleanupTimeout bounds deleting a room that failed to start, or
	// stopping again one refused for its age, on a context the caller's
	// cancelling does not cut short: either is slower than a probe at some
	// providers, and one cut short leaves a room running that nothing else
	// will stop.
	cleanupTimeout = time.Minute

	// TokenKey is the key of a room's token in its secret.
	TokenKey = "token"
	// KeyField is the key of a team's sandbox key in its secret.
	KeyField = "api_key"

	// ImageRepository is the repository the room images are published to; a
	// tag is added to it.
	ImageRepository = "ghcr.io/laplacianai/openarity-sandbox"
	// E2BTemplate is the stem of the template the room image is built as in
	// an E2B team's account (Images.E2BName). Standard's is this stem with
	// "-standard" added.
	E2BTemplate = "openarity-sandbox"
)

// An Owner is what a room is for: a kind of thing, and which one.
type Owner struct {
	Kind string
	ID   uuid.UUID
}

// A Want is what an owner needs of its room. Changing any of it gives the
// owner a new room, but for Unhashed.
type Want struct {
	// Image is what to start from, in the provider's own words. Empty is the
	// brain's room image, which every caller so far wants.
	Image string
	// Argv is the command the room runs, in the background.
	Argv []string
	// Env is the environment of the command; the token is added to it.
	Env map[string]string
	// Secrets are more of the environment, whose values are secrets: they
	// reach the room as Env does, but the stored spec hash holds them only as
	// an HMAC keyed by the room's own token, never as a digest anyone with
	// the database could test a guessed password against.
	Secrets map[string]string `json:"-"`
	// Unhashed is more of the environment that does not make a room another
	// one. It is left out of the hash, so a room made before it was set, or
	// with another value, is still the one wanted: a value reaches only the
	// rooms made after it. It is set over Env and Secrets, and the token over
	// it. Never a secret: it is neither blanked from a room's output nor
	// rotated with the room.
	Unhashed map[string]string `json:"-"`
	Egress   []sandbox.HostPort
	// Network and Workspace are the room's, as sandbox.Spec has them. They
	// are left out of the hash when unset, so a room made before they
	// existed is still the one wanted.
	Network   sandbox.Network `json:",omitempty"`
	Workspace bool            `json:",omitempty"`
	// Size is a workspace's, which the keeper fills from the team's
	// settings; a team that changes it is given new rooms.
	Size *sandbox.Size `json:",omitempty"`
	// Port is the room's port that is served, Path the part of its address
	// that callers use, and HealthPath what answers 200 when it is ready.
	Port       int
	Path       string
	HealthPath string
	// TokenEnv names the environment variable the room reads its bearer
	// token from. Callers send the token, and the room refuses without it.
	TokenEnv string

	// contract is the least sandbox.RoomContract a room must say it speaks
	// before it is used; 0 asks nothing. The keeper sets it for a team's own
	// image, the one image not built at the brain's commit. Unexported, so a
	// caller cannot set it and the hash never holds it: the image's reference,
	// which the hash does hold, is what makes a room another one.
	contract int
}

// Store is the part of the database the keeper uses.
type Store interface {
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	GetSandboxRoom(ctx context.Context, arg db.GetSandboxRoomParams) (db.SandboxRoom, error)
	TouchSandboxRoom(ctx context.Context, id uuid.UUID) error
	TouchSandboxRoomByOwner(ctx context.Context, arg db.TouchSandboxRoomByOwnerParams) error
	MarkSandboxRoomStopped(ctx context.Context, id uuid.UUID) error
	MarkSandboxRoomResumed(ctx context.Context, id uuid.UUID) error
	ReplaceSandboxRoom(ctx context.Context, old *db.SandboxRoom, arg db.CreateSandboxRoomParams) (db.SandboxRoom, error)
	RecordDeletedSecret(ctx context.Context, arg db.RecordDeletedSecretParams) error
	WithRoomLock(ctx context.Context, kind string, owner uuid.UUID, fn func(context.Context) error) error
}

// Secrets is the secret store the keeper reads a team's key from and keeps
// room tokens in.
type Secrets interface {
	secrets.Store
	secrets.Writer
}

// Connect makes the client for one provider, as a team's key opens it.
type Connect func(p sandbox.Provider, url, key string) (sandbox.Rooms, error)

// Images are the room images the brain resolves a team's choice to, for each
// provider. E2B alone may start from a template of the team's own instead.
type Images struct {
	// Override is the operator's own lite image, for sandboxd and Daytona.
	Override string
	// OverrideStandard is the operator's own standard image. An operator who
	// mirrors the images sets both.
	OverrideStandard string
	// Commit is the commit the brain was built from, which names the room
	// images published with it. Empty is not known, and the latest is used.
	Commit string
}

// For is what a room of shape's image starts from at a provider (its size
// is the provider's to apply); template is the team's E2B template, if it
// named one, which is its image whatever the team chose. With no template,
// an E2B room starts from the template the brain builds of the image
// (Templates).
func (i Images) For(p sandbox.Provider, template string, shape sandbox.Shape) string {
	if p == sandbox.E2B {
		if template != "" {
			return template
		}
		// The default template's name: the size is the template's to carry,
		// and a sized one is the keeper's Templates to choose.
		return i.E2BName(sandbox.Shape{Image: shape.Image, OwnRef: shape.OwnRef})
	}

	ref := i.ref(shape.Image, shape.OwnRef)
	if p == sandbox.Daytona {
		// Daytona reads a bare name as a snapshot; this prefix says it is an
		// image to build from.
		return "image:" + ref
	}
	return ref
}

// ref is the room image itself: the team's own, the operator's, or the one
// published with the brain's commit, its tag carrying the image's suffix.
func (i Images) ref(image sandbox.Image, own string) string {
	if image == sandbox.Own {
		return own
	}
	if o := i.override(image); o != "" {
		return o
	}
	tag := "latest"
	if i.Commit != "" {
		tag = "sha-" + i.Commit
	}
	return ImageRepository + ":" + tag + image.Suffix()
}

// base is what a team's own image is built FROM, as the person is told it:
// lite's reference at this brain's commit, standard's beside it.
func (i Images) base() string {
	return i.ref(sandbox.Lite, "") + " (or " + i.ref(sandbox.Standard, "") + ")"
}

func (i Images) override(image sandbox.Image) string {
	if image == sandbox.Standard {
		return i.OverrideStandard
	}
	return i.Override
}

// Keeper keeps rooms.
type Keeper struct {
	store   Store
	secrets Secrets
	connect Connect
	probe   *http.Client
	images  Images
	logger  *slog.Logger
	// templates builds an E2B team's room template; nil starts E2B rooms
	// from the template's name without asking whether it is built.
	templates *Templates

	startTimeout time.Duration
	pollEvery    time.Duration
	exitedEvery  time.Duration

	local keyed
}

// New returns a keeper. probe is the client health checks are made with,
// which decides what a room's address may be: the caller gives it the same
// policy as every other call to an MCP server.
func New(s Store, sec Secrets, connect Connect, probe *http.Client, images Images, logger *slog.Logger) *Keeper {
	if logger == nil {
		panic("keeper: a nil logger")
	}
	return &Keeper{
		store: s, secrets: sec, connect: connect, probe: probe, images: images, logger: logger,
		startTimeout: StartTimeout, pollEvery: PollEvery, exitedEvery: ExitedEvery,
	}
}

// Starting sets how long a new room has to answer, and how often it and its
// provider are asked. It is for tests, which cannot wait StartTimeout.
func (k *Keeper) Starting(timeout, every time.Duration) *Keeper {
	k.startTimeout, k.pollEvery, k.exitedEvery = timeout, every, every
	return k
}

// Building sets the builder of E2B teams' room templates.
func (k *Keeper) Building(t *Templates) *Keeper {
	k.templates = t
	return k
}

// Ensure returns the endpoint of the owner's room, making the room if there is
// none, or replacing it if it was made from something else or no longer
// answers. Callers for one owner wait for each other, in this brain and in
// every other, so one cold start serves all of them.
func (k *Keeper) Ensure(ctx context.Context, o Owner, team uuid.UUID, w Want) (sandbox.Endpoint, error) {
	// Within a brain a caller waits here and not on the database lock below:
	// that one holds a pooled connection for as long as it is held, so a
	// burst of calls to one cold server would otherwise spend the pool on
	// waiting.
	release, err := k.local.lock(ctx, o.Kind+":"+o.ID.String())
	if err != nil {
		return sandbox.Endpoint{}, err
	}
	defer release()

	var ep sandbox.Endpoint
	err = k.store.WithRoomLock(ctx, o.Kind, o.ID, func(ctx context.Context) error {
		var err error
		ep, err = k.ensure(ctx, o, team, w)
		return err
	})
	return ep, err
}

func (k *Keeper) ensure(ctx context.Context, o Owner, team uuid.UUID, w Want) (sandbox.Endpoint, error) {
	cfg, err := k.settings(ctx, team)
	if err != nil {
		return sandbox.Endpoint{}, err
	}
	rooms, err := k.rooms(ctx, team, cfg.provider, cfg.url, cfg.keyID)
	if err != nil {
		return sandbox.Endpoint{}, err
	}

	w.Image, err = k.image(ctx, team, w, cfg)
	if err != nil {
		return sandbox.Endpoint{}, err
	}
	if w.Workspace {
		w.Size = cfg.size
	}
	if cfg.image == sandbox.Own {
		w.contract = sandbox.RoomContract
	}

	old, err := k.store.GetSandboxRoom(ctx, db.GetSandboxRoomParams{OwnerKind: o.Kind, OwnerID: o.ID})
	var row *db.SandboxRoom
	switch {
	case err == nil:
		row = &old
	case !errors.Is(err, pgx.ErrNoRows):
		return sandbox.Endpoint{}, fmt.Errorf("reading the room: %w", err)
	}

	if row != nil {
		if ep, ok, err := k.reuse(ctx, rooms, row, cfg, team, w); err != nil || ok {
			return ep, err
		}
		k.discard(ctx, rooms, row, cfg)
	}
	ep, err := k.start(ctx, rooms, row, o, team, cfg, w)
	if err == nil && row != nil && w.Workspace {
		// A workspace holds files the model wrote; one replaced is said, so
		// the model never works on as if they were there.
		return sandbox.Endpoint{}, sandbox.ErrReplaced
	}
	return ep, err
}

// Find is the endpoint of the owner's room as it runs now, at w's port and
// path, for reading what is in it. It makes, resumes and replaces nothing: a
// room's files go with it, and a fresh one has none. A room it cannot use as
// it is (none, a stopped one, one that does not answer) is ErrNoRoom. One made from another spec is still found,
// as its files are still there; the next Ensure replaces it.
func (k *Keeper) Find(ctx context.Context, o Owner, team uuid.UUID, w Want) (sandbox.Endpoint, error) {
	cfg, err := k.settings(ctx, team)
	if err != nil {
		return sandbox.Endpoint{}, err
	}
	row, err := k.store.GetSandboxRoom(ctx, db.GetSandboxRoomParams{OwnerKind: o.Kind, OwnerID: o.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return sandbox.Endpoint{}, sandbox.ErrNoRoom
	case err != nil:
		return sandbox.Endpoint{}, fmt.Errorf("reading the room: %w", err)
	}
	// A stopped room is not asked of the provider: its files are kept, but
	// only a resume, Ensure's to make, brings them back. A room made at
	// another provider or key is not here to find: changing either deletes
	// the team's rows.
	if row.StoppedAt != nil {
		return sandbox.Endpoint{}, sandbox.ErrNoRoom
	}
	token, err := k.secrets.Get(ctx, secrets.RoomPath(team, row.ID), TokenKey)
	switch {
	case errors.Is(err, secrets.ErrNotFound) || (err == nil && token == ""):
		return sandbox.Endpoint{}, sandbox.ErrNoRoom
	case err != nil:
		return sandbox.Endpoint{}, fmt.Errorf("reading the room's token: %w", err)
	}
	rooms, err := k.rooms(ctx, team, cfg.provider, cfg.url, cfg.keyID)
	if err != nil {
		return sandbox.Endpoint{}, err
	}
	base, err := rooms.URL(ctx, row.RoomID, w.Port)
	switch {
	case errors.Is(err, sandbox.ErrNotFound):
		return sandbox.Endpoint{}, sandbox.ErrNoRoom
	case err != nil:
		return sandbox.Endpoint{}, fmt.Errorf("finding the room: %w", err)
	}
	if err := k.healthy(ctx, base, w, token); err != nil {
		// A caller that gave up is not told the room is gone: it may run
		// the tool that saved the file again.
		if ctx.Err() != nil {
			return sandbox.Endpoint{}, ctx.Err()
		}
		return sandbox.Endpoint{}, fmt.Errorf("%w: %w", sandbox.ErrNoRoom, err)
	}
	if err := k.store.TouchSandboxRoom(ctx, row.ID); err != nil {
		k.logger.WarnContext(ctx, "keeper: a room's use was not recorded",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "error", err)
	}
	return endpointOf(base, w, token), nil
}

// reuse is the owner's room as it is, when it is the one wanted and it
// answers. A room the provider lost, or that does not answer, is not an
// error: the caller makes another. A room that answers but is refused for its
// age (sandbox.ErrRefused) is, and is kept as it is. Any other trouble is an
// error too, because replacing a room on a provider that is only down would
// pile up rooms.
func (k *Keeper) reuse(
	ctx context.Context, rooms sandbox.Rooms, row *db.SandboxRoom, cfg teamSandbox,
	team uuid.UUID, w Want,
) (sandbox.Endpoint, bool, error) {
	if !cfg.owns(row) {
		return sandbox.Endpoint{}, false, nil
	}

	token, err := k.secrets.Get(ctx, secrets.RoomPath(team, row.ID), TokenKey)
	if errors.Is(err, secrets.ErrNotFound) || (err == nil && token == "") {
		return sandbox.Endpoint{}, false, nil
	}
	if err != nil {
		return sandbox.Endpoint{}, false, fmt.Errorf("reading the room's token: %w", err)
	}
	if hash, err := specHash(w, token); err != nil || row.SpecHash != hash {
		return sandbox.Endpoint{}, false, err
	}
	if row.StoppedAt != nil {
		return k.resume(ctx, rooms, row, w, token)
	}

	base, err := rooms.URL(ctx, row.RoomID, w.Port)
	switch {
	case errors.Is(err, sandbox.ErrNotFound):
		return sandbox.Endpoint{}, false, nil
	case err != nil:
		return sandbox.Endpoint{}, false, fmt.Errorf("finding the room: %w", err)
	}

	if err := k.healthy(ctx, base, w, token); err != nil {
		// A room too old for the brain answers; it is not lost. Replacing it
		// would delete a workspace's files for a room refused again, so it is
		// kept, and the person told, until the team's image is rebuilt.
		if errors.Is(err, sandbox.ErrRefused) {
			return sandbox.Endpoint{}, false, err
		}
		k.logger.InfoContext(ctx, "keeper: a room does not answer",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "room", row.RoomID, "error", err)
		if w.Workspace {
			// It may have been stopped without the row hearing of it (the
			// mark failed, the run's end timed out, sandboxd stopped it over
			// its disk): a resume brings it back with its files.
			return k.resume(ctx, rooms, row, w, token)
		}
		return sandbox.Endpoint{}, false, nil
	}

	if err := k.store.TouchSandboxRoom(ctx, row.ID); err != nil {
		k.logger.WarnContext(ctx, "keeper: a room's use was not recorded",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "error", err)
	}
	return endpointOf(base, w, token), true, nil
}

// resume starts a stopped room again and waits for it to answer. A room the
// provider lost, or that does not come back, is replaced, as a lost room is;
// one the provider has no room for now is ErrFull, and stays stopped, its
// files kept, for a later call.
func (k *Keeper) resume(
	ctx context.Context, rooms sandbox.Rooms, row *db.SandboxRoom, w Want, token string,
) (sandbox.Endpoint, bool, error) {
	err := rooms.Resume(ctx, row.RoomID, w.Argv)
	switch {
	case errors.Is(err, sandbox.ErrFull):
		return sandbox.Endpoint{}, false, err
	case errors.Is(err, sandbox.ErrNotFound), errors.Is(err, sandbox.ErrRefused):
		// The provider refusing the resume, not the room refused for its age:
		// that is await's, below, and keeps the room.
		k.logger.InfoContext(ctx, "keeper: a stopped room could not be resumed, replacing it",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "room", row.RoomID, "error", err)
		return sandbox.Endpoint{}, false, nil
	case err != nil:
		return sandbox.Endpoint{}, false, fmt.Errorf("resuming the room: %w", err)
	}
	ep, err := k.await(ctx, rooms, row.RoomID, w, token)
	if err != nil {
		// Refused for its age, as reuse refuses a running one: kept with its
		// files, and stopped again, even for a caller that has gone.
		if errors.Is(err, sandbox.ErrRefused) {
			k.restop(ctx, rooms, row)
			return sandbox.Endpoint{}, false, err
		}
		if ctx.Err() != nil {
			return sandbox.Endpoint{}, false, err
		}
		k.logger.InfoContext(ctx, "keeper: a resumed room does not answer, replacing it",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "room", row.RoomID, "error", err)
		return sandbox.Endpoint{}, false, nil
	}
	if err := k.store.MarkSandboxRoomResumed(ctx, row.ID); err != nil {
		return sandbox.Endpoint{}, false, fmt.Errorf("recording the room resumed: %w", err)
	}
	return ep, true, nil
}

// Stop stops the owner's room, keeping its files, when idle still says so
// once the owner's lock is held: a caller that found the owner idle may have
// been overtaken by one that is about to use the room. A room the brain can
// no longer reach, made with a key the team has since replaced, is left to
// the reaper. No room, or one already stopped, is not an error.
func (k *Keeper) Stop(ctx context.Context, o Owner, team uuid.UUID, idle func(context.Context) (bool, error)) error {
	release, err := k.local.lock(ctx, o.Kind+":"+o.ID.String())
	if err != nil {
		return err
	}
	defer release()
	return k.store.WithRoomLock(ctx, o.Kind, o.ID, func(ctx context.Context) error {
		row, err := k.store.GetSandboxRoom(ctx, db.GetSandboxRoomParams{OwnerKind: o.Kind, OwnerID: o.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the room: %w", err)
		}
		if row.StoppedAt != nil {
			return nil
		}
		if ok, err := idle(ctx); err != nil || !ok {
			return err
		}
		cfg, err := k.settings(ctx, team)
		if errors.Is(err, sandbox.ErrNoProvider) {
			return nil
		}
		if err != nil {
			return err
		}
		if !cfg.owns(&row) {
			return nil
		}
		rooms, err := k.rooms(ctx, team, cfg.provider, cfg.url, cfg.keyID)
		if err != nil {
			return err
		}
		if err := rooms.Stop(ctx, row.RoomID); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
			// Gone already is not an error: the next Ensure makes another.
			return fmt.Errorf("stopping the room: %w", err)
		}
		return k.store.MarkSandboxRoomStopped(ctx, row.ID)
	})
}

// discard deletes a room being replaced, as this brain can when the room is
// at the provider and key the team has now. Otherwise, or when the provider
// refuses, the row's replacement tombstones it and the reaper deletes it with
// the key it was made with.
func (k *Keeper) discard(ctx context.Context, rooms sandbox.Rooms, row *db.SandboxRoom, cfg teamSandbox) {
	if !cfg.owns(row) {
		return
	}
	err := rooms.Delete(ctx, row.RoomID)
	if err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		k.logger.WarnContext(ctx, "keeper: the old room was not deleted, the reaper will",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "error", err)
	}
}

// start makes a room, runs the command in it and waits for it to answer, then
// saves it in place of old. A room that does not get that far is deleted, and
// so is its token: nothing is left behind by a start that failed.
func (k *Keeper) start(
	ctx context.Context, rooms sandbox.Rooms, old *db.SandboxRoom, o Owner, team uuid.UUID,
	cfg teamSandbox, w Want,
) (sandbox.Endpoint, error) {
	id := uuid.New()
	token, err := newToken()
	if err != nil {
		return sandbox.Endpoint{}, err
	}
	hash, err := specHash(w, token)
	if err != nil {
		return sandbox.Endpoint{}, err
	}

	path := secrets.RoomPath(team, id)
	if err := k.secrets.Put(ctx, path, TokenKey, token); err != nil {
		return sandbox.Endpoint{}, fmt.Errorf("keeping the room's token: %w", err)
	}

	roomID, err := k.create(ctx, rooms, o, team, w, token)
	if err != nil {
		k.forget(ctx, team, path)
		return sandbox.Endpoint{}, err
	}

	ep, err := k.await(ctx, rooms, roomID, w, token)
	if err != nil {
		k.remove(ctx, rooms, roomID)
		k.forget(ctx, team, path)
		return sandbox.Endpoint{}, err
	}

	_, err = k.store.ReplaceSandboxRoom(ctx, old, db.CreateSandboxRoomParams{
		ID: id, TeamID: team, OwnerKind: o.Kind, OwnerID: o.ID,
		Provider: string(cfg.provider), ProviderUrl: cfg.urlPtr(), RoomID: roomID, SpecHash: hash,
		SandboxSecretID: cfg.keyID,
	})
	if err != nil {
		k.remove(ctx, rooms, roomID)
		k.forget(ctx, team, path)
		return sandbox.Endpoint{}, fmt.Errorf("saving the room: %w", err)
	}
	return ep, nil
}

func (k *Keeper) create(ctx context.Context, rooms sandbox.Rooms, o Owner, team uuid.UUID, w Want, token string) (string, error) {
	env := make(map[string]string, len(w.Env)+len(w.Secrets)+len(w.Unhashed)+1)
	for name, v := range w.Env {
		env[name] = v
	}
	for name, v := range w.Secrets {
		env[name] = v
	}
	for name, v := range w.Unhashed {
		env[name] = v
	}
	// Set last, so nothing a caller passes can replace it.
	env[w.TokenEnv] = token

	roomID, err := rooms.Create(ctx, sandbox.Spec{
		Image: w.Image, Env: env, Egress: w.Egress,
		Network: w.Network, Workspace: w.Workspace, Size: w.Size,
		Labels: map[string]string{
			"openarity-team":       team.String(),
			"openarity-owner-kind": o.Kind,
			"openarity-owner":      o.ID.String(),
		},
	})
	if err != nil {
		return "", fmt.Errorf("making the room: %w", err)
	}

	if err := rooms.Start(ctx, roomID, w.Argv); err != nil {
		k.remove(ctx, rooms, roomID)
		return "", fmt.Errorf("starting the command in the room: %w", err)
	}
	return roomID, nil
}

// await polls the room until it answers or the start timeout passes. A room
// whose command has exited is said at once, as an ExitError: it will not
// answer however long it is waited on.
func (k *Keeper) await(parent context.Context, rooms sandbox.Rooms, roomID string, w Want, token string) (sandbox.Endpoint, error) {
	ctx, cancel := context.WithTimeout(parent, k.startTimeout)
	defer cancel()

	var last error
	asked := time.Now()
	for {
		base, err := rooms.URL(ctx, roomID, w.Port)
		if err == nil {
			last = k.healthy(ctx, base, w, token)
			if last == nil {
				return endpointOf(base, w, token), nil
			}
			// A room too old for the brain stays too old: waiting longer
			// only spends the start timeout.
			if errors.Is(last, sandbox.ErrRefused) {
				return sandbox.Endpoint{}, last
			}
		} else {
			last = err
		}

		if time.Since(asked) >= k.exitedEvery {
			asked = time.Now()
			if exit := k.exited(ctx, rooms, roomID, w, token); exit != nil {
				return sandbox.Endpoint{}, exit
			}
		}

		select {
		case <-ctx.Done():
			// The caller going away, cancelled or out of its own time, is
			// theirs to hear: only the start timeout, with the caller still
			// there, says the room did not start.
			if gone := parent.Err(); gone != nil {
				return sandbox.Endpoint{}, gone
			}
			return sandbox.Endpoint{}, fmt.Errorf("%w: %w", sandbox.ErrNotReady, last)
		case <-time.After(k.pollEvery):
		}
	}
}

// exited asks the provider whether the room's command has exited, as a
// health probe is asked, within probeTimeout: nil while it runs, when the
// provider cannot tell, and when the asking failed, which is waited on as
// before the provider was asked.
func (k *Keeper) exited(ctx context.Context, rooms sandbox.Rooms, roomID string, w Want, token string) *sandbox.ExitError {
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	e, err := rooms.Exited(pctx, roomID)
	cancel()
	switch {
	case err != nil:
		if ctx.Err() == nil {
			k.logger.InfoContext(ctx, "keeper: could not ask whether a room's command exited",
				"room", roomID, "error", err)
		}
		return nil
	case e == nil:
		return nil
	}
	exit := *e
	exit.Output = told(exit.Output, w, token)
	return &sandbox.ExitError{Exit: exit}
}

// toldBytes is the most of an exited command's output it is told with. The
// provider sends more, so a secret its own cut would split is whole here,
// where it is blanked before this cut.
const toldBytes = 4 << 10

// told is what an exited command printed, as the team may read it: no
// control characters but line breaks and tabs (Postgres refuses a NUL), the
// room's secrets blanked, and at most its last toldBytes, without the line
// the cut lands in unless it is the only one.
func told(out string, w Want, token string) string {
	out = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, out)
	out = strings.TrimSpace(blank(out, w, token))
	if len(out) > toldBytes {
		out = out[len(out)-toldBytes:]
		// The line the cut lands in goes, unless it is the only one: what is
		// left of it is already blanked, and its end is often the reason.
		if i := strings.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return strings.ToValidUTF8(out, "\uFFFD")
}

// minDerived is the shortest secret, or line of one, whose encoded forms are
// blanked too: shorter, they match ordinary text (the base64 of "1" is "MQ").
const minDerived = 6

// blank replaces every secret the room was given in what its command
// printed (its token and the values of w.Secrets) with [secret]: as given,
// and in the forms a program prints one in (JSON-escaped, URL-escaped and
// base64), and each line of one that has several. It is one pass, longest
// first, so a secret that holds another is blanked whole and a [secret]
// already written is not matched again. A secret printed in another form
// still shows.
func blank(out string, w Want, token string) string {
	if out == "" {
		return out
	}
	seen := map[string]bool{}
	var olds []string
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			olds = append(olds, v)
		}
	}
	forms := func(v string) {
		add(v)
		if len(v) < minDerived {
			return
		}
		if q, err := json.Marshal(v); err == nil {
			add(string(q[1 : len(q)-1]))
		}
		add(url.QueryEscape(v))
		add(url.PathEscape(v))
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
			add(enc.EncodeToString([]byte(v)))
		}
	}
	values := make([]string, 0, len(w.Secrets)+1)
	for _, v := range w.Secrets {
		values = append(values, v)
	}
	values = append(values, token)
	for _, v := range values {
		forms(v)
		if strings.Contains(v, "\n") {
			for _, line := range strings.Split(v, "\n") {
				if l := strings.TrimSpace(line); len(l) >= minDerived {
					forms(l)
				}
			}
		}
	}
	if len(olds) == 0 {
		return out
	}
	sort.Slice(olds, func(i, j int) bool { return len(olds[i]) > len(olds[j]) })
	var pairs []string
	for _, o := range olds {
		pairs = append(pairs, o, "[secret]")
	}
	return strings.NewReplacer(pairs...).Replace(out)
}

// healthy asks the room whether it is ready.
func (k *Keeper) healthy(ctx context.Context, base sandbox.Endpoint, w Want, token string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, join(base.URL, w.HealthPath), http.NoBody)
	if err != nil {
		return err
	}
	for name, vs := range endpointOf(base, w, token).Header {
		req.Header[name] = vs
	}

	resp, err := k.probe.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the room answered %d", resp.StatusCode)
	}
	return k.speaks(resp.Header, w)
}

// restop stops again a room resumed only to be refused for its age, on a
// context that outlives the caller's, as remove does: a running room costs
// money, and its row still says stopped, so nothing else would stop it
// before the reaper deletes it.
func (k *Keeper) restop(ctx context.Context, rooms sandbox.Rooms, row *db.SandboxRoom) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if err := rooms.Stop(sctx, row.RoomID); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		k.logger.WarnContext(ctx, "keeper: a room refused for its age was not stopped again",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "room", row.RoomID, "error", err)
	}
}

// remove deletes a room this call made, on a context that survives the call
// being cancelled; the room is useless and costs money.
func (k *Keeper) remove(ctx context.Context, rooms sandbox.Rooms, roomID string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	err := rooms.Delete(dctx, roomID)
	if err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		k.logger.WarnContext(ctx, "keeper: a room that failed to start was not deleted", "error", err)
	}
}

// forget records a token this call wrote and no row names, so the sweep
// deletes it.
func (k *Keeper) forget(ctx context.Context, team uuid.UUID, path string) {
	err := k.store.RecordDeletedSecret(context.WithoutCancel(ctx), db.RecordDeletedSecretParams{Path: path, TeamID: team})
	if err != nil {
		k.logger.ErrorContext(ctx, "keeper: a room's token outlived its failed start", "team_id", team, "error", err)
	}
}

// Touch marks the owner's room used now, so the sweep of idle rooms leaves
// it. A caller that holds an endpoint calls it in place of Ensure on every
// request: Ensure takes the owner's lock and asks the room whether it
// answers, which a request about to be sent is about to find out anyway.
func (k *Keeper) Touch(ctx context.Context, o Owner) error {
	return k.store.TouchSandboxRoomByOwner(ctx, db.TouchSandboxRoomByOwnerParams{OwnerKind: o.Kind, OwnerID: o.ID})
}

// Delete deletes a room at a provider with the key it was made with, for the
// reaper. A room already gone is not an error; a key that is gone is
// secrets.ErrNotFound, and the reaper decides what that means.
func (k *Keeper) Delete(ctx context.Context, team uuid.UUID, provider sandbox.Provider, url string, keyID uuid.UUID, room string) error {
	rooms, err := k.rooms(ctx, team, provider, url, keyID)
	if err != nil {
		return err
	}
	if err := rooms.Delete(ctx, room); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	return nil
}

// teamSandbox is a team's sandbox settings as the keeper uses them.
type teamSandbox struct {
	provider sandbox.Provider
	url      string
	template string
	keyID    uuid.UUID
	// size is the team's workspace size, or nil for the provider's.
	size *sandbox.Size
	// image is the room image the team chose, and own its reference when
	// that is the team's own.
	image sandbox.Image
	own   string
}

func (k *Keeper) settings(ctx context.Context, team uuid.UUID) (teamSandbox, error) {
	s, err := k.store.GetTeamSettings(ctx, team)
	if errors.Is(err, pgx.ErrNoRows) {
		return teamSandbox{}, sandbox.ErrNoProvider
	}
	if err != nil {
		return teamSandbox{}, fmt.Errorf("reading the team's sandbox: %w", err)
	}
	// A team with a provider has a key and one with none has not, which the
	// table holds to (team_settings_sandbox_secret_iff_provider), so the key
	// is what says there is a sandbox.
	if s.SandboxSecretID == nil {
		return teamSandbox{}, sandbox.ErrNoProvider
	}

	cfg := teamSandbox{
		provider: sandbox.Provider(s.SandboxProvider),
		keyID:    *s.SandboxSecretID,
		image:    sandbox.Image(s.SandboxRoomImage),
	}
	if s.SandboxUrl != nil {
		cfg.url = *s.SandboxUrl
	}
	if s.SandboxTemplate != nil {
		cfg.template = *s.SandboxTemplate
	}
	if s.SandboxOwnImage != nil {
		cfg.own = *s.SandboxOwnImage
	}
	// The table holds a size whole or not at all. A team's own E2B template
	// was built at a size of its own, which a room cannot change, so the
	// team's is not used: changing it would replace rooms for nothing.
	ownE2B := cfg.provider == sandbox.E2B && cfg.template != ""
	if !ownE2B && s.SandboxWorkspaceMemoryMb != nil && s.SandboxWorkspaceCpus != nil && s.SandboxWorkspaceDiskMb != nil {
		cfg.size = &sandbox.Size{
			MemoryMB: int(*s.SandboxWorkspaceMemoryMb), CPUs: int(*s.SandboxWorkspaceCpus), DiskMB: int(*s.SandboxWorkspaceDiskMb),
		}
	}
	return cfg, nil
}

func (c teamSandbox) urlPtr() *string {
	if c.url == "" {
		return nil
	}
	return &c.url
}

// owns is whether a room was made at the provider, address and key the team
// has now.
func (c teamSandbox) owns(r *db.SandboxRoom) bool {
	return r.Provider == string(c.provider) && r.SandboxSecretID == c.keyID &&
		(r.ProviderUrl == nil) == (c.url == "") && (r.ProviderUrl == nil || *r.ProviderUrl == c.url)
}

func (k *Keeper) image(ctx context.Context, team uuid.UUID, w Want, cfg teamSandbox) (string, error) {
	if w.Image != "" {
		return w.Image, nil
	}
	if cfg.provider == sandbox.E2B && cfg.template == "" && k.templates != nil {
		// A workspace starts from the template built at the team's size; a
		// command server from the default one.
		var size *sandbox.Size
		if w.Workspace {
			size = cfg.size
		}
		return k.templates.Image(ctx, team, cfg.keyID, sandbox.Shape{Image: cfg.image, OwnRef: cfg.own, Size: size})
	}
	return k.images.For(cfg.provider, cfg.template, sandbox.Shape{Image: cfg.image, OwnRef: cfg.own}), nil
}

// rooms is the client for a provider, with the key a team saved under keyID.
// The key goes to the provider and nowhere else.
func (k *Keeper) rooms(ctx context.Context, team uuid.UUID, p sandbox.Provider, url string, keyID uuid.UUID) (sandbox.Rooms, error) {
	key, err := sandboxKey(ctx, k.secrets, team, keyID)
	if err != nil {
		return nil, err
	}
	return k.connect(p, url, key)
}

// sandboxKey is the team's sandbox key saved under keyID. An empty one is
// secrets.ErrNotFound, as a missing one is.
func sandboxKey(ctx context.Context, s secrets.Store, team, keyID uuid.UUID) (string, error) {
	key, err := s.Get(ctx, secrets.Path(team, secrets.KindSandbox, keyID), KeyField)
	if err != nil {
		return "", fmt.Errorf("reading the team's sandbox key: %w", err)
	}
	if key == "" {
		return "", fmt.Errorf("%w: the team's sandbox key is empty", secrets.ErrNotFound)
	}
	return key, nil
}

// endpointOf is where a room's caller is sent: the provider's address of the
// port with the Path appended, the provider's own headers, and the room's
// token as a bearer.
func endpointOf(base sandbox.Endpoint, w Want, token string) sandbox.Endpoint {
	h := base.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("Authorization", "Bearer "+token)
	return sandbox.Endpoint{URL: join(base.URL, w.Path), Header: h}
}

func join(base, path string) string {
	return strings.TrimRight(base, "/") + path
}

// specHash is a digest of everything a room is made from but its token. It is
// stored, and a room is reused only while it equals what is wanted now. The
// encoding is JSON of a struct, whose maps encoding/json writes in key order,
// so the same Want always gives the same digest.
//
// The secrets are in it as an HMAC keyed by the room's token, which lives in
// the secret store: a rotated secret still replaces the room, and the
// database alone cannot confirm a guess at one.
func specHash(w Want, token string) (string, error) {
	b, err := json.Marshal(w)
	if err != nil {
		return "", fmt.Errorf("hashing what the room is made from: %w", err)
	}
	s, err := json.Marshal(w.Secrets)
	if err != nil {
		return "", fmt.Errorf("hashing what the room is made from: %w", err)
	}
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write(s)

	h := sha256.New()
	h.Write(b)
	h.Write(mac.Sum(nil))
	return hex.EncodeToString(h.Sum(nil)), nil
}

func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("making the room's token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// keyed is a mutex per key, for callers within one process.
type keyed struct {
	mu      sync.Mutex
	entries map[string]*entry
}

type entry struct {
	ch   chan struct{} // holds one token while the lock is free
	refs int
}

// lock waits for key's lock, or for the context. The release function it
// returns must be called once.
func (l *keyed) lock(ctx context.Context, key string) (func(), error) {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = map[string]*entry{}
	}
	e, ok := l.entries[key]
	if !ok {
		e = &entry{ch: make(chan struct{}, 1)}
		e.ch <- struct{}{}
		l.entries[key] = e
	}
	e.refs++
	l.mu.Unlock()

	drop := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if e.refs--; e.refs == 0 {
			delete(l.entries, key)
		}
	}

	select {
	case <-e.ch:
		return func() { e.ch <- struct{}{}; drop() }, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}
