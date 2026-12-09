package keeper_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/keeper"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/sandboxtest"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets/static"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

const (
	tokenEnv = "ROOM_TOKEN"
	apiKey   = "the-teams-provider-key"
)

type secretsBoth struct {
	secrets.Store
	secrets.Writer
}

// world is a team with a sandbox, the owner of a room, and a provider whose
// rooms are real HTTP servers.
type world struct {
	t       *testing.T
	store   *store.Store
	secrets secretsBoth
	rooms   *sandboxtest.Rooms
	team    uuid.UUID
	keyID   uuid.UUID
	owner   keeper.Owner
	// connected is what the provider's client was opened with.
	mu        sync.Mutex
	connected []string
}

func newWorld(t *testing.T) *world {
	t.Helper()

	dsn := storetest.Migrated(t, func(ctx context.Context, dsn string) error {
		s, err := store.New(ctx, dsn)
		if err != nil {
			return err
		}
		defer s.Close()
		_, err = s.Migrate(ctx)
		return err
	})
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(s.Close)

	team, err := s.CreateTeam(t.Context(), "rooms")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	st := static.New()
	writer, ok := st.(secrets.Writer)
	if !ok {
		t.Fatal("the static store cannot write")
	}
	w := &world{
		t: t, store: s, secrets: secretsBoth{st, writer},
		rooms: sandboxtest.New(t, tokenEnv), team: team.ID, keyID: uuid.New(),
	}
	w.useSandbox("sandboxd", "https://sbx.example")

	srv, err := s.CreateMCPServer(t.Context(), db.CreateMCPServerParams{
		TeamID: team.ID, Name: "mail", Command: []string{"npx", "mail-mcp"}, Env: []byte(`{}`),
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}
	w.owner = keeper.Owner{Kind: "mcp_server", ID: srv.ID}
	return w
}

// useSandbox saves the team's sandbox, with a key it has just made.
func (w *world) useSandbox(provider, url string) {
	w.t.Helper()
	w.keyID = uuid.New()
	if err := w.secrets.Put(w.t.Context(), secrets.Path(w.team, secrets.KindSandbox, w.keyID), keeper.KeyField, apiKey); err != nil {
		w.t.Fatal(err)
	}
	p := db.UpsertTeamSettingsParams{
		TeamID: w.team, SearchProvider: "none", CompactionMessages: 100, CompactionTokensMin: 50_000, CompactionTokensMax: 60_000,
		SandboxProvider: provider, BrowserProvider: "none", SandboxSecretID: &w.keyID,
	}
	if url != "" {
		p.SandboxUrl = &url
	}
	if _, err := w.store.UpsertTeamSettings(w.t.Context(), p); err != nil {
		w.t.Fatalf("UpsertTeamSettings: %v", err)
	}
}

func (w *world) keeper() *keeper.Keeper {
	connect := func(_ sandbox.Provider, _, key string) (sandbox.Rooms, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.connected = append(w.connected, key)
		return w.rooms, nil
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return keeper.New(w.store, w.secrets, connect, testhttp.IsolatedClient(w.t), keeper.Images{}, logger).
		Starting(2*time.Second, 10*time.Millisecond)
}

func want() keeper.Want {
	return keeper.Want{
		Argv:   []string{"sandbox", "shim", "--", "npx", "mail-mcp"},
		Env:    map[string]string{"IMAP_HOST": "imap.example"},
		Egress: []sandbox.HostPort{{Host: "imap.example", Port: 993}},
		Port:   sandbox.ShimPort, Path: "/mcp", HealthPath: "/healthz", TokenEnv: tokenEnv,
	}
}

func (w *world) ensure(k *keeper.Keeper, want keeper.Want) sandbox.Endpoint {
	w.t.Helper()
	ep, err := k.Ensure(w.t.Context(), w.owner, w.team, want)
	if err != nil {
		w.t.Fatalf("Ensure: %v", err)
	}
	return ep
}

// call is a request to the room's endpoint as a client would make it.
func call(t *testing.T, ep sandbox.Endpoint) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ep.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	for name, vs := range ep.Header {
		req.Header[name] = vs
	}
	resp, err := testhttp.IsolatedClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func rowOf(t *testing.T, w *world) db.SandboxRoom {
	t.Helper()
	row, err := w.store.GetSandboxRoom(t.Context(), db.GetSandboxRoomParams{OwnerKind: w.owner.Kind, OwnerID: w.owner.ID})
	if err != nil {
		t.Fatalf("GetSandboxRoom: %v", err)
	}
	return row
}

func countRows(t *testing.T, w *world, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.store.Pool().QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// The first call makes a room, runs the command in it, waits for it to
// answer and returns an endpoint that the room accepts: its address at /mcp,
// the provider's header, and the room's own token as a bearer.
func TestAColdStartMakesARoomAndReturnsAnEndpointItAccepts(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()

	ep := w.ensure(k, want())

	if !strings.HasSuffix(ep.URL, "/mcp") {
		t.Errorf("URL = %q, want it to end at /mcp", ep.URL)
	}
	if ep.Header.Get(sandboxtest.ProviderHeader) != "1" {
		t.Errorf("the provider's header is not on the endpoint: %v", ep.Header)
	}
	if got := call(t, ep); got != http.StatusOK {
		t.Errorf("the room answered %d to its own endpoint", got)
	}
	if got := w.rooms.Starts(); len(got) != 1 || strings.Join(got[0], " ") != "sandbox shim -- npx mail-mcp" {
		t.Errorf("starts = %v, want the shim command once", got)
	}

	row := rowOf(t, w)
	if row.Provider != "sandboxd" || row.SandboxSecretID != w.keyID || row.TeamID != w.team {
		t.Errorf("row = %+v, want the team's provider and the key the room was made with", row)
	}
	token, err := w.secrets.Get(t.Context(), secrets.RoomPath(w.team, row.ID), keeper.TokenKey)
	if err != nil || len(token) != 64 {
		t.Errorf("token = %q, %v, want 32 random bytes in hex at the room's path", token, err)
	}
	if ep.Header.Get("Authorization") != "Bearer "+token {
		t.Errorf("Authorization = %q, want the stored token", ep.Header.Get("Authorization"))
	}
}

// The provider's key goes to the provider and into nothing the command can
// read; the token is the room's, and a caller cannot replace it by naming it.
func TestTheProvidersKeyNeverReachesTheRoom(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()

	hostile := want()
	hostile.Env[tokenEnv] = "chosen-by-the-server"
	w.ensure(k, hostile)

	spec := w.rooms.Created()[0]
	for name, v := range spec.Env {
		if strings.Contains(v, apiKey) {
			t.Errorf("env %s holds the provider's key", name)
		}
	}
	if spec.Env[tokenEnv] == "chosen-by-the-server" || len(spec.Env[tokenEnv]) != 64 {
		t.Errorf("%s = %q, want the room's own token", tokenEnv, spec.Env[tokenEnv])
	}
	if spec.Env["IMAP_HOST"] != "imap.example" {
		t.Errorf("the server's own settings are missing: %v", spec.Env)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.connected) == 0 || w.connected[0] != apiKey {
		t.Errorf("the provider was opened with %v, want the team's key", w.connected)
	}
}

// A room that matches and answers is the room: no second one is made, and its
// use is recorded for the sweep of idle rooms.
func TestARoomThatMatchesAndAnswersIsReused(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	first := w.ensure(k, want())
	before := rowOf(t, w)
	time.Sleep(20 * time.Millisecond) // later than the row's last use, by the clock's own tick

	second := w.ensure(k, want())

	if first.URL != second.URL {
		t.Errorf("URLs differ: %q then %q", first.URL, second.URL)
	}
	if n := len(w.rooms.Created()); n != 1 {
		t.Errorf("%d rooms were made, want 1", n)
	}
	if after := rowOf(t, w); !after.LastUsedAt.After(before.LastUsedAt) {
		t.Errorf("last_used_at = %v, want it after %v", after.LastUsedAt, before.LastUsedAt)
	}
}

// What the room was made from decides whether it is the room: a changed
// command, setting, egress or image gives the owner a new one, and the old is
// deleted, not left running.
func TestAChangedSpecReplacesTheRoom(t *testing.T) {
	t.Parallel()

	changes := map[string]func(*keeper.Want){
		"argv":   func(w *keeper.Want) { w.Argv = append(w.Argv, "--verbose") },
		"env":    func(w *keeper.Want) { w.Env = map[string]string{"IMAP_HOST": "other.example"} },
		"secret": func(w *keeper.Want) { w.Secrets = map[string]string{"EMAIL_PASS": "rotated"} },
		"egress": func(w *keeper.Want) { w.Egress = nil },
		"image":  func(w *keeper.Want) { w.Image = "registry.example/other:1" },
		"port":   func(w *keeper.Want) { w.Port = 9999 },
		"network": func(w *keeper.Want) {
			w.Network, w.Egress = sandbox.NetworkPublic, nil
		},
		"workspace": func(w *keeper.Want) { w.Workspace = true },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			k := w.keeper()
			w.ensure(k, want())
			old := rowOf(t, w)

			changed := want()
			change(&changed)
			if changed.Workspace {
				// A workspace replaced is said once, then used.
				if _, err := k.Ensure(t.Context(), w.owner, w.team, changed); !errors.Is(err, sandbox.ErrReplaced) {
					t.Fatalf("Ensure = %v, want ErrReplaced", err)
				}
			}
			ep := w.ensure(k, changed)

			if call(t, ep) != http.StatusOK {
				t.Error("the new room does not accept its endpoint")
			}
			if w.rooms.Has(old.RoomID) {
				t.Errorf("the old room %s is still there", old.RoomID)
			}
			if now := rowOf(t, w); now.RoomID == old.RoomID || now.ID == old.ID || now.SpecHash == old.SpecHash {
				t.Errorf("row = %+v, want a new room, row and hash", now)
			}
			// Its token went with it: a fresh one, and the old tombstoned.
			if _, err := w.secrets.Get(t.Context(), secrets.RoomPath(w.team, rowOf(t, w).ID), keeper.TokenKey); err != nil {
				t.Errorf("the new room's token: %v", err)
			}
			if n := countRows(t, w, `SELECT count(*) FROM deleted_secrets WHERE path = $1`, secrets.RoomPath(w.team, old.ID)); n != 1 {
				t.Errorf("the old token has %d tombstones, want 1", n)
			}
		})
	}
}

// A secret reaches the room's environment beside the settings, and the token
// is still the room's own.
func TestASecretReachesTheRoom(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	ws := want()
	ws.Secrets = map[string]string{"EMAIL_PASS": "hunter2", tokenEnv: "forged"}
	w.ensure(k, ws)

	created := w.rooms.Created()
	if len(created) != 1 {
		t.Fatalf("created %d rooms, want 1", len(created))
	}
	env := created[0].Env
	if env["EMAIL_PASS"] != "hunter2" || env["IMAP_HOST"] != "imap.example" {
		t.Errorf("env = %v, want the secret beside the settings", env)
	}
	if env[tokenEnv] == "forged" {
		t.Error("a secret named like the token replaced it")
	}
}

// Unhashed reaches the room's environment over the settings and secrets of
// the same name, and a room already made is kept when it is first set.
func TestUnhashedReachesTheRoomAndKeepsTheRoomsMadeBefore(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	before := want()
	before.Env["EXIT_FILE"] = "/server/own"
	w.ensure(k, before)

	ws := want()
	ws.Env["EXIT_FILE"] = "/server/own"
	ws.Unhashed = map[string]string{"EXIT_FILE": "/brain/own", tokenEnv: "forged"}
	w.ensure(k, ws)
	if n := len(w.rooms.Created()); n != 1 {
		t.Fatalf("created %d rooms, want the first kept", n)
	}

	// A room made with it has it, over the server's own, and the token is
	// still the room's.
	w2 := newWorld(t)
	w2.ensure(w2.keeper(), ws)
	env := w2.rooms.Created()[0].Env
	if env["EXIT_FILE"] != "/brain/own" || env[tokenEnv] == "forged" {
		t.Errorf("env = %v, want Unhashed over the settings and the token the room's", env)
	}
}

// The stored hash holds the secrets keyed by each room's own token, so two
// rooms made from the same settings and password store different hashes, and
// the database cannot be used to test a guess at the password.
func TestTheStoredHashIsKeyedByTheRoom(t *testing.T) {
	t.Parallel()

	ws := want()
	ws.Secrets = map[string]string{"EMAIL_PASS": "hunter2"}
	a, b := newWorld(t), newWorld(t)
	a.ensure(a.keeper(), ws)
	b.ensure(b.keeper(), ws)

	if rowOf(t, a).SpecHash == rowOf(t, b).SpecHash {
		t.Error("two rooms with the same secret stored the same hash")
	}
}

// A room the provider lost is not an error: the next call makes another.
func TestARoomTheProviderLostIsRecreated(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	w.ensure(k, want())
	lost := rowOf(t, w)
	w.rooms.Lose(lost.RoomID)

	ep := w.ensure(k, want())

	if call(t, ep) != http.StatusOK {
		t.Error("the new room does not accept its endpoint")
	}
	if now := rowOf(t, w); now.RoomID == lost.RoomID {
		t.Error("the row still names the lost room")
	}
	if n := len(w.rooms.Created()); n != 2 {
		t.Errorf("%d rooms were made, want 2", n)
	}
}

// A room that is there and does not answer, because its command exited, is
// replaced and the broken one deleted.
func TestARoomThatStoppedAnsweringIsReplaced(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	w.ensure(k, want())
	broken := rowOf(t, w)
	w.rooms.Break(broken.RoomID)

	ep := w.ensure(k, want())

	if call(t, ep) != http.StatusOK {
		t.Error("the new room does not accept its endpoint")
	}
	if w.rooms.Has(broken.RoomID) {
		t.Error("the broken room was left running")
	}
}

// A room whose token the secret store lost cannot be called, and is replaced.
func TestARoomWhoseTokenIsGoneIsReplaced(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	w.ensure(k, want())
	old := rowOf(t, w)
	if err := w.secrets.Delete(t.Context(), secrets.RoomPath(w.team, old.ID)); err != nil {
		t.Fatal(err)
	}

	ep := w.ensure(k, want())

	if call(t, ep) != http.StatusOK {
		t.Error("the new room does not accept its endpoint")
	}
	if rowOf(t, w).ID == old.ID {
		t.Error("the row was kept")
	}
}

// Two brains, as two keepers on one database, ask at once for a server that
// has no room. The first to hold the lock makes it; the other waits for it and
// finds it. Creation is held long enough that both are inside Ensure together.
func TestTwoBrainsMakeOneRoom(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.CreateDelay = 300 * time.Millisecond
	a, b := w.keeper(), w.keeper()

	urls := make([]string, 2)
	var wg sync.WaitGroup
	for i, k := range []*keeper.Keeper{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ep, err := k.Ensure(t.Context(), w.owner, w.team, want())
			if err != nil {
				t.Errorf("Ensure: %v", err)
				return
			}
			urls[i] = ep.URL
		}()
	}
	wg.Wait()

	if n := len(w.rooms.Created()); n != 1 {
		t.Errorf("%d rooms were made, want 1", n)
	}
	if urls[0] == "" || urls[0] != urls[1] {
		t.Errorf("urls = %v, want the same room", urls)
	}
}

// Callers in one brain wait for each other in the process, not at the
// database, where each would hold a pooled connection while it waited.
type countingStore struct {
	*store.Store
	in, peak atomic.Int64
}

func (c *countingStore) WithRoomLock(ctx context.Context, kind string, owner uuid.UUID, fn func(context.Context) error) error {
	n := c.in.Add(1)
	for {
		p := c.peak.Load()
		if n <= p || c.peak.CompareAndSwap(p, n) {
			break
		}
	}
	defer c.in.Add(-1)
	return c.Store.WithRoomLock(ctx, kind, owner, fn)
}

func TestCallersInOneBrainWaitInTheProcess(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.CreateDelay = 100 * time.Millisecond
	cs := &countingStore{Store: w.store}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	k := keeper.New(cs, w.secrets, func(sandbox.Provider, string, string) (sandbox.Rooms, error) { return w.rooms, nil },
		testhttp.IsolatedClient(t), keeper.Images{}, logger).Starting(2*time.Second, 10*time.Millisecond)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := k.Ensure(t.Context(), w.owner, w.team, want()); err != nil {
				t.Errorf("Ensure: %v", err)
			}
		}()
	}
	wg.Wait()

	if n := len(w.rooms.Created()); n != 1 {
		t.Errorf("%d rooms were made, want 1", n)
	}
	if p := cs.peak.Load(); p != 1 {
		t.Errorf("%d callers held a database lock connection at once, want 1", p)
	}
}

// A caller that gives up while it waits for another's cold start returns its
// own context's error and leaves the room being made alone.
func TestACallerThatGivesUpWhileWaitingReturnsItsContextError(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.CreateDelay = 500 * time.Millisecond
	k := w.keeper()

	done := make(chan error, 1)
	go func() {
		_, err := k.Ensure(t.Context(), w.owner, w.team, want())
		done <- err
	}()
	// Wait until the first caller is inside Create.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		if w.rooms.CreateDelay > 0 && countRows(t, w, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'`) > 0 {
			break
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := k.Ensure(ctx, w.owner, w.team, want())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the caller's own deadline", err)
	}
	if err := <-done; err != nil {
		t.Errorf("the first caller: %v", err)
	}
	if n := len(w.rooms.Created()); n != 1 {
		t.Errorf("%d rooms were made, want 1", n)
	}
}

// A room that never answers is deleted when the start times out, with its
// token, and nothing is saved: a failed start leaves nothing behind.
func TestARoomThatNeverAnswersIsDeletedAndTheCallFails(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.NeverHealthy = true
	k := w.keeper().Starting(200*time.Millisecond, 10*time.Millisecond)

	_, err := k.Ensure(t.Context(), w.owner, w.team, want())

	if !errors.Is(err, sandbox.ErrNotReady) {
		t.Fatalf("err = %v, want ErrNotReady", err)
	}
	if w.rooms.Live() != 0 {
		t.Errorf("%d rooms are still there, want the one that failed deleted", w.rooms.Live())
	}
	if n := countRows(t, w, `SELECT count(*) FROM sandbox_rooms`); n != 0 {
		t.Errorf("%d rows were saved, want none", n)
	}
	// The token it wrote is tombstoned for the sweep.
	if n := countRows(t, w, `SELECT count(*) FROM deleted_secrets WHERE path LIKE $1`, "teams/"+w.team.String()+"/sandbox/rooms/%"); n != 1 {
		t.Errorf("%d tombstoned tokens, want 1", n)
	}
}

// A caller whose own time ends while the room starts hears its own
// deadline, not a room that did not start: nothing is known of the room,
// and a discovery that reported ErrNotReady would record it against a
// server that was never at fault. Only the start timeout, with the caller
// still waiting, is ErrNotReady. Either way the room is deleted.
func TestACallersDeadlineDuringAStartIsNotARoomThatDidNotStart(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		start, caller time.Duration
		notReady      bool
	}{
		{"the caller's deadline first", 5 * time.Second, 300 * time.Millisecond, false},
		{"the start timeout first", 200 * time.Millisecond, 5 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			w.rooms.NeverHealthy = true
			k := w.keeper().Starting(tc.start, 10*time.Millisecond)
			ctx, cancel := context.WithTimeout(t.Context(), tc.caller)
			defer cancel()

			_, err := k.Ensure(ctx, w.owner, w.team, want())

			if got := errors.Is(err, sandbox.ErrNotReady); got != tc.notReady {
				t.Fatalf("err = %v: ErrNotReady %v, want %v", err, got, tc.notReady)
			}
			if !tc.notReady && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want the caller's own deadline", err)
			}
			if w.rooms.Live() != 0 {
				t.Errorf("%d rooms are still there, want the one that failed deleted", w.rooms.Live())
			}
		})
	}
}

// A start the provider refuses, or a command it cannot start, leaves nothing.
func TestAFailedStartLeavesNothingBehind(t *testing.T) {
	t.Parallel()

	t.Run("create refused", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.rooms.CreateErr = sandbox.ErrRefused
		_, err := w.keeper().Ensure(t.Context(), w.owner, w.team, want())
		if !errors.Is(err, sandbox.ErrRefused) {
			t.Errorf("err = %v, want ErrRefused", err)
		}
		if n := countRows(t, w, `SELECT count(*) FROM deleted_secrets`); n != 1 {
			t.Errorf("%d tombstoned tokens, want the one it wrote", n)
		}
	})
	t.Run("start fails", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.rooms.StartErr = errors.New("no such command")
		if _, err := w.keeper().Ensure(t.Context(), w.owner, w.team, want()); err == nil {
			t.Fatal("no error")
		}
		if w.rooms.Live() != 0 {
			t.Errorf("%d rooms left running", w.rooms.Live())
		}
	})
}

// A team with no sandbox is told so, and nothing is made.
func TestATeamWithNoSandboxIsToldToChooseOne(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	if _, err := w.store.UpsertTeamSettings(t.Context(), db.UpsertTeamSettingsParams{
		TeamID: w.team, SearchProvider: "none", CompactionMessages: 100, CompactionTokensMin: 50_000, CompactionTokensMax: 60_000, SandboxProvider: "none", BrowserProvider: "none",
	}); err != nil {
		t.Fatal(err)
	}

	_, err := w.keeper().Ensure(t.Context(), w.owner, w.team, want())

	if !errors.Is(err, sandbox.ErrNoProvider) {
		t.Errorf("err = %v, want ErrNoProvider", err)
	}
	if len(w.rooms.Created()) != 0 {
		t.Error("a room was made")
	}
}

// A team that never saved settings has no sandbox either.
func TestATeamWithNoSettingsHasNoSandbox(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	other, err := w.store.CreateTeam(t.Context(), "unsaved")
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.keeper().Ensure(t.Context(), w.owner, other.ID, want())

	if !errors.Is(err, sandbox.ErrNoProvider) {
		t.Errorf("err = %v, want ErrNoProvider", err)
	}
}

// The room is made at the team's current provider and key: a team that moved to
// another is not handed the room at the first.
func TestARoomAtAnotherProviderIsNotReused(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	w.ensure(k, want())
	old := rowOf(t, w)
	// Writing the row back as the old provider's, as another brain that
	// still had the old settings would have: the settings trigger cannot be
	// what catches this.
	w.useSandbox("sandboxd", "https://other.example")
	var stale uuid.UUID
	if err := w.store.Pool().QueryRow(t.Context(),
		`INSERT INTO sandbox_rooms (team_id, owner_kind, owner_id, provider, provider_url, room_id, spec_hash, sandbox_secret_id)
		 VALUES ($1, 'mcp_server', $2, 'sandboxd', 'https://sbx.example', $3, $4, $5)
		 ON CONFLICT (owner_kind, owner_id) DO UPDATE SET provider = 'sandboxd', room_id = EXCLUDED.room_id,
		   spec_hash = EXCLUDED.spec_hash, sandbox_secret_id = EXCLUDED.sandbox_secret_id
		 RETURNING id`,
		w.team, w.owner.ID, old.RoomID, old.SpecHash, old.SandboxSecretID).Scan(&stale); err != nil {
		t.Fatal(err)
	}
	// A room whose token is there and which answers: only its provider and
	// key say it is the wrong one.
	if err := w.secrets.Put(t.Context(), secrets.RoomPath(w.team, stale), keeper.TokenKey, "t"); err != nil {
		t.Fatal(err)
	}

	w.ensure(k, want())

	if n := len(w.rooms.Created()); n != 2 {
		t.Errorf("%d rooms were made, want a new one at the new provider", n)
	}
}

// Images: the brain resolves the team's choice for its provider, and a team
// names one of its own only to E2B.
func TestTheBrainChoosesTheRoomImage(t *testing.T) {
	t.Parallel()

	commit := keeper.Images{Commit: "abc1234"}
	latest := keeper.Images{}
	override := keeper.Images{Override: "registry.example/room:7", Commit: "abc1234"}
	both := keeper.Images{Override: "registry.example/room:7", OverrideStandard: "registry.example/room:7-standard", Commit: "abc1234"}
	lite, standard, own := sandbox.Lite, sandbox.Standard, sandbox.Own

	for name, tc := range map[string]struct {
		images   keeper.Images
		provider sandbox.Provider
		template string
		image    sandbox.Image
		want     string
	}{
		"sandboxd, built from a commit": {commit, sandbox.Sandboxd, "", lite, "ghcr.io/laplacianai/openarity-sandbox:sha-abc1234"},
		"sandboxd, no commit":           {latest, sandbox.Sandboxd, "", lite, "ghcr.io/laplacianai/openarity-sandbox:latest"},
		"daytona says it is an image":   {commit, sandbox.Daytona, "", lite, "image:ghcr.io/laplacianai/openarity-sandbox:sha-abc1234"},
		"the operator's override":       {override, sandbox.Sandboxd, "", lite, "registry.example/room:7"},
		"the override on daytona":       {override, sandbox.Daytona, "", lite, "image:registry.example/room:7"},
		"e2b's built template":          {commit, sandbox.E2B, "", lite, "openarity-sandbox-abc1234"},
		"e2b's template cut to 12":      {keeper.Images{Commit: "0123456789abcdef"}, sandbox.E2B, "", lite, "openarity-sandbox-0123456789ab"},
		"e2b, no commit":                {latest, sandbox.E2B, "", lite, "openarity-sandbox-latest"},
		"e2b's own template":            {commit, sandbox.E2B, "ours", lite, "ours"},
		"e2b built from the override":   {override, sandbox.E2B, "", lite, "openarity-sandbox-dcca0994017d"},

		"standard on sandboxd":             {commit, sandbox.Sandboxd, "", standard, "ghcr.io/laplacianai/openarity-sandbox:sha-abc1234-standard"},
		"standard, no commit":              {latest, sandbox.Sandboxd, "", standard, "ghcr.io/laplacianai/openarity-sandbox:latest-standard"},
		"standard on daytona":              {commit, sandbox.Daytona, "", standard, "image:ghcr.io/laplacianai/openarity-sandbox:sha-abc1234-standard"},
		"standard ignores lite's override": {override, sandbox.Sandboxd, "", standard, "ghcr.io/laplacianai/openarity-sandbox:sha-abc1234-standard"},
		"standard's own override":          {both, sandbox.Sandboxd, "", standard, "registry.example/room:7-standard"},
		"standard's e2b template":          {commit, sandbox.E2B, "", standard, "openarity-sandbox-standard-abc1234"},
		"standard's e2b, no commit":        {latest, sandbox.E2B, "", standard, "openarity-sandbox-standard-latest"},
		"e2b's own template still wins":    {commit, sandbox.E2B, "ours", standard, "ours"},

		"own on sandboxd is its reference":    {commit, sandbox.Sandboxd, "", own, ownRef},
		"own ignores the operator's override": {both, sandbox.Sandboxd, "", own, ownRef},
		"own on daytona says it is an image":  {commit, sandbox.Daytona, "", own, "image:" + ownRef},
		"own's e2b template is its hash":      {commit, sandbox.E2B, "", own, "openarity-sandbox-own-f747beaa6f33"},
		"own's e2b, any commit":               {latest, sandbox.E2B, "", own, "openarity-sandbox-own-f747beaa6f33"},
	} {
		shape := sandbox.Shape{Image: tc.image}
		if tc.image == own {
			shape.OwnRef = ownRef
		}
		if got := tc.images.For(tc.provider, tc.template, shape); got != tc.want {
			t.Errorf("%s: image = %q, want %q", name, got, tc.want)
		}
	}
}

// The room starts from the image the brain chose for the team's provider.
func TestARoomStartsFromTheChosenImage(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	k := keeper.New(w.store, w.secrets, func(sandbox.Provider, string, string) (sandbox.Rooms, error) { return w.rooms, nil },
		testhttp.IsolatedClient(t), keeper.Images{Commit: "abc1234"}, logger)

	w.ensure(k, want())

	if got := w.rooms.Created()[0].Image; got != "ghcr.io/laplacianai/openarity-sandbox:sha-abc1234" {
		t.Errorf("image = %q", got)
	}
}

// A team that chooses standard has its rooms start from the standard image,
// a room made from lite is replaced on its next use, and going back to lite
// replaces it again. The room is a command server's, which is given no size.
func TestATeamsRoomImageIsWhatItsRoomsStartFrom(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	k := keeper.New(w.store, w.secrets, func(sandbox.Provider, string, string) (sandbox.Rooms, error) { return w.rooms, nil },
		testhttp.IsolatedClient(t), keeper.Images{Commit: "abc1234"}, logger)

	w.ensure(k, want())
	if _, err := w.store.Pool().Exec(t.Context(),
		`UPDATE team_settings SET sandbox_room_image = 'standard' WHERE team_id = $1`, w.team); err != nil {
		t.Fatal(err)
	}
	w.ensure(k, want())

	made := w.rooms.Created()
	if len(made) != 2 {
		t.Fatalf("%d rooms made, want the lite one replaced", len(made))
	}
	if got := made[1].Image; got != "ghcr.io/laplacianai/openarity-sandbox:sha-abc1234-standard" {
		t.Errorf("image = %q, want the standard one", got)
	}

	// And back: lite again is another new room, from lite.
	if _, err := w.store.Pool().Exec(t.Context(),
		`UPDATE team_settings SET sandbox_room_image = 'lite' WHERE team_id = $1`, w.team); err != nil {
		t.Fatal(err)
	}
	w.ensure(k, want())
	if made = w.rooms.Created(); len(made) != 3 || made[2].Image != "ghcr.io/laplacianai/openarity-sandbox:sha-abc1234" {
		t.Fatalf("%d rooms made, the last from %q; want a third, from lite", len(made), made[len(made)-1].Image)
	}
}

// ownRef is a team's own image, as tests name it.
const ownRef = "ghcr.io/acme/room:1"

// useOwnImage puts the team on its own image, ref.
func (w *world) useOwnImage(ref string) {
	w.t.Helper()
	if _, err := w.store.Pool().Exec(w.t.Context(),
		`UPDATE team_settings SET sandbox_room_image = 'own', sandbox_own_image = $2 WHERE team_id = $1`, w.team, ref); err != nil {
		w.t.Fatal(err)
	}
}

// A team on its own image gets rooms of it, once they say they speak the
// brain's contract; a new reference is a new room.
func TestAnOwnImagesRoomStartsFromItsReference(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract)
	k := w.keeper()
	w.useOwnImage(ownRef)

	if got := call(t, w.ensure(k, want())); got != http.StatusOK {
		t.Fatalf("the own image's room answered %d", got)
	}
	if made := w.rooms.Created(); len(made) != 1 || made[0].Image != ownRef {
		t.Fatalf("rooms made = %+v, want one from %s", made, ownRef)
	}

	w.ensure(k, want())
	if n := len(w.rooms.Created()); n != 1 {
		t.Fatalf("%d rooms made: the own image's room was not reused", n)
	}

	w.useOwnImage("ghcr.io/acme/room:2")
	w.ensure(k, want())
	if made := w.rooms.Created(); len(made) != 2 || made[1].Image != "ghcr.io/acme/room:2" {
		t.Fatalf("rooms made = %+v, want the new reference's room", made)
	}
}

// An own image built FROM a tag older than the brain's contract is refused
// as soon as its room answers, not after the start timeout, and leaves
// neither a room nor a row: rebuilding the image is the only way on.
func TestAnOwnImageOlderThanTheContractIsRefusedAtOnce(t *testing.T) {
	t.Parallel()

	for name, said := range map[string]string{
		"says nothing":        "",
		"says less":           strconv.Itoa(sandbox.RoomContract - 1),
		"says no number":      "one",
		"says too much":       "99999999999999999999",
		"says a sign":         "+1",
		"says past 16 bits":   "70000",
		"says less than none": "-1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.rooms.Contract = said
			w.useOwnImage(ownRef)

			// A start timeout far past any slow CI: a refusal that waited it
			// out is told from one at the first answer.
			k := w.keeper().Starting(time.Minute, 10*time.Millisecond)
			began := time.Now()
			_, err := k.Ensure(t.Context(), w.owner, w.team, want())
			if !errors.Is(err, sandbox.ErrRefused) || !strings.Contains(err.Error(), "rebuild the image FROM") ||
				!strings.Contains(err.Error(), "under a new tag or digest") {
				t.Fatalf("Ensure = %v, want ErrRefused saying to rebuild under a new tag", err)
			}
			if took := time.Since(began); took > 30*time.Second {
				t.Errorf("refused after %s: the start timeout was waited out", took)
			}
			if w.rooms.Live() != 0 || len(w.rooms.Deleted()) != 1 {
				t.Errorf("%d rooms live, %d deleted; want the room deleted", w.rooms.Live(), len(w.rooms.Deleted()))
			}
			if n := countRows(t, w, `SELECT count(*) FROM sandbox_rooms WHERE team_id = $1`, w.team); n != 0 {
				t.Errorf("%d rooms recorded", n)
			}
		})
	}
}

// A running own-image workspace whose image a contract bump leaves behind is
// refused, never replaced: replacing it would delete the files the model
// wrote, for a room refused again. Once the image speaks the contract, the
// same room is used.
func TestARefusedRunningRoomKeepsItsFiles(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract)
	w.useOwnImage(ownRef)
	k := w.keeper()
	w.ensure(k, workspace())
	room := rowOf(t, w).RoomID

	w.rooms.SetContract(strconv.Itoa(sandbox.RoomContract - 1))
	if _, err := k.Ensure(t.Context(), w.owner, w.team, workspace()); !errors.Is(err, sandbox.ErrRefused) || errors.Is(err, sandbox.ErrReplaced) {
		t.Fatalf("Ensure = %v, want ErrRefused and no replacement", err)
	}
	if len(w.rooms.Created()) != 1 || len(w.rooms.Deleted()) != 0 || len(w.rooms.Stops()) != 0 || len(w.rooms.Resumes()) != 0 {
		t.Fatalf("created %d, deleted %v, stops %v, resumes %v; want the room left as it was",
			len(w.rooms.Created()), w.rooms.Deleted(), w.rooms.Stops(), w.rooms.Resumes())
	}
	if row := rowOf(t, w); row.RoomID != room || row.StoppedAt != nil {
		t.Fatalf("row = %+v, want the same running room", row)
	}

	w.rooms.SetContract(strconv.Itoa(sandbox.RoomContract))
	w.ensure(k, workspace())
	if len(w.rooms.Created()) != 1 || rowOf(t, w).RoomID != room {
		t.Fatal("the room was not used again once it spoke the contract")
	}
}

// A command server's own-image room is kept when refused, as a workspace is:
// replacing it would make a room refused again.
func TestARefusedServerRoomIsKept(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract)
	w.useOwnImage(ownRef)
	k := w.keeper()
	w.ensure(k, want())

	w.rooms.SetContract("")
	if _, err := k.Ensure(t.Context(), w.owner, w.team, want()); !errors.Is(err, sandbox.ErrRefused) {
		t.Fatalf("Ensure = %v, want ErrRefused", err)
	}
	if len(w.rooms.Created()) != 1 || len(w.rooms.Deleted()) != 0 || len(w.rooms.Stops()) != 0 || len(w.rooms.Resumes()) != 0 {
		t.Fatalf("created %d, deleted %v, stops %v, resumes %v; want the room left as it was",
			len(w.rooms.Created()), w.rooms.Deleted(), w.rooms.Stops(), w.rooms.Resumes())
	}
}

// The provider refusing to resume a room is another refusal: that room is
// replaced, as before, own image or not.
func TestAResumeTheProviderRefusesIsReplaced(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract)
	w.useOwnImage(ownRef)
	k := w.keeper()
	w.ensure(k, want())
	if err := k.Stop(t.Context(), w.owner, w.team, idle); err != nil {
		t.Fatal(err)
	}

	old := rowOf(t, w).RoomID

	w.rooms.ResumeErr = sandbox.ErrRefused
	w.ensure(k, want())
	if len(w.rooms.Created()) != 2 || rowOf(t, w).RoomID == old {
		t.Fatalf("%d rooms made, want the refused resume replaced", len(w.rooms.Created()))
	}
	if d := w.rooms.Deleted(); len(d) != 1 || d[0] != old {
		t.Fatalf("deleted %v, want the old room %s", d, old)
	}
}

// A stopped own-image workspace is resumed to be asked, and refused, kept
// with its files and stopped again: its row still says stopped, so nothing
// else would stop it.
func TestARefusedStoppedRoomIsStoppedAgain(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract)
	w.useOwnImage(ownRef)
	k := w.keeper()
	w.ensure(k, workspace())
	room := rowOf(t, w).RoomID
	if err := k.Stop(t.Context(), w.owner, w.team, idle); err != nil {
		t.Fatal(err)
	}

	w.rooms.SetContract("")
	if _, err := k.Ensure(t.Context(), w.owner, w.team, workspace()); !errors.Is(err, sandbox.ErrRefused) {
		t.Fatalf("Ensure = %v, want ErrRefused", err)
	}
	if len(w.rooms.Resumes()) != 1 || len(w.rooms.Stops()) != 2 || !w.rooms.IsStopped(room) {
		t.Fatalf("resumes %v, stops %v, stopped %v; want resumed once and stopped again",
			w.rooms.Resumes(), w.rooms.Stops(), w.rooms.IsStopped(room))
	}
	if len(w.rooms.Created()) != 1 || len(w.rooms.Deleted()) != 0 || rowOf(t, w).StoppedAt == nil {
		t.Fatal("the stopped room was replaced, deleted or marked running")
	}

	w.rooms.SetContract(strconv.Itoa(sandbox.RoomContract))
	w.ensure(k, workspace())
	if len(w.rooms.Created()) != 1 || rowOf(t, w).StoppedAt != nil {
		t.Fatal("the room was not resumed once it spoke the contract")
	}
}

// A caller that gives up while a resumed room is being refused is still told
// the refusal, and the room is still stopped again and kept: the refusal is
// checked before the caller's context, and the stop outlives it.
func TestARefusalOutlivesACallerThatGaveUp(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract)
	w.useOwnImage(ownRef)
	w.ensure(w.keeper(), workspace())
	room := rowOf(t, w).RoomID
	if err := w.keeper().Stop(t.Context(), w.owner, w.team, idle); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The room answers its health check speaking no contract, and the
	// caller gives up as it does.
	gives := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		cancel()
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	connect := func(sandbox.Provider, string, string) (sandbox.Rooms, error) { return w.rooms, nil }
	k := keeper.New(w.store, w.secrets, connect, gives, keeper.Images{}, logger).Starting(2*time.Second, 10*time.Millisecond)

	if _, err := k.Ensure(ctx, w.owner, w.team, workspace()); !errors.Is(err, sandbox.ErrRefused) {
		t.Fatalf("Ensure = %v, want ErrRefused", err)
	}
	if len(w.rooms.Stops()) != 2 || !w.rooms.IsStopped(room) {
		t.Fatalf("stops %v, stopped %v; want the room stopped again", w.rooms.Stops(), w.rooms.IsStopped(room))
	}
	if len(w.rooms.Created()) != 1 || len(w.rooms.Deleted()) != 0 || rowOf(t, w).RoomID != room {
		t.Fatal("the refused room was replaced or deleted")
	}
	asked := w.rooms.Asked()
	outlives(t, asked[len(asked)-1], "stop")
}

// A room whose start the caller gives up on is deleted all the same: it is
// useless and costs money, so the delete does not end with the caller.
func TestAStartGivenUpOnStillDeletesItsRoom(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gives := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, r.Context().Err()
	})}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	connect := func(sandbox.Provider, string, string) (sandbox.Rooms, error) { return w.rooms, nil }
	k := keeper.New(w.store, w.secrets, connect, gives, keeper.Images{}, logger).Starting(2*time.Second, 10*time.Millisecond)

	if _, err := k.Ensure(ctx, w.owner, w.team, want()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ensure = %v, want context.Canceled", err)
	}
	if len(w.rooms.Created()) != 1 || len(w.rooms.Deleted()) != 1 {
		t.Fatalf("created %d, deleted %v; want the room deleted", len(w.rooms.Created()), w.rooms.Deleted())
	}
	asked := w.rooms.Asked()
	outlives(t, asked[len(asked)-1], "delete")
}

// outlives holds a cleanup to running on a live context of its own, bounded
// by a deadline no later than the keeper's minute.
func outlives(t *testing.T, a sandboxtest.Ask, op string) {
	t.Helper()
	if a.Op != op || a.Done != nil || a.Left <= 0 || a.Left > time.Minute {
		t.Fatalf("%s asked as %+v, want a live context with at most a minute left", op, a)
	}
}

// A room of a newer image than the brain, speaking more of the contract,
// is used: the brain asks for at least its own version.
func TestAnOwnImageNewerThanTheBrainIsUsed(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = strconv.Itoa(sandbox.RoomContract + 1)
	w.useOwnImage(ownRef)
	if got := call(t, w.ensure(w.keeper(), want())); got != http.StatusOK {
		t.Fatalf("a newer own image's room answered %d", got)
	}
}

// The contract is asked only of an own image's rooms: the brain's images are
// built at its commit, and an operator's mirror of one may say nothing.
func TestTheBrainsImagesAreNotAskedTheContract(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Contract = ""
	if got := call(t, w.ensure(w.keeper(), want())); got != http.StatusOK {
		t.Fatalf("a lite room that says no contract answered %d", got)
	}
}

// The labels find a room again at a provider that keeps them.
func TestARoomIsLabelledWithItsOwner(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.ensure(w.keeper(), want())

	labels := w.rooms.Created()[0].Labels
	if labels["openarity-team"] != w.team.String() || labels["openarity-owner"] != w.owner.ID.String() || labels["openarity-owner-kind"] != "mcp_server" {
		t.Errorf("labels = %v", labels)
	}
}

func TestARoomIsMadeWithItsNetworkAndAsAWorkspace(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	wanted := want()
	wanted.Network, wanted.Egress, wanted.Workspace = sandbox.NetworkPublic, nil, true
	w.ensure(w.keeper(), wanted)

	if got := w.rooms.Created()[0]; got.Network != sandbox.NetworkPublic || !got.Workspace {
		t.Errorf("spec = %+v, want a public workspace", got)
	}
}

// Find reads the room as it runs: the running room's endpoint, at the path
// asked for, with its token, and nothing made.
func TestFindIsTheRunningRoomAndMakesNone(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	ran := w.ensure(k, want())
	files := want()
	files.Path = "/file"

	ep, err := k.Find(t.Context(), w.owner, w.team, files)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if want := strings.TrimSuffix(ran.URL, "/mcp") + "/file"; ep.URL != want {
		t.Errorf("Find = %q, want %q", ep.URL, want)
	}
	if ep.Header.Get("Authorization") != ran.Header.Get("Authorization") {
		t.Error("Find's endpoint does not carry the room's token")
	}
	if n := len(w.rooms.Created()); n != 1 {
		t.Errorf("%d rooms were made, want the one already there", n)
	}
}

// A room changed since is still the room its files are in: Find returns it,
// where Ensure would replace it.
func TestFindReadsARoomMadeFromAnotherSpec(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	k := w.keeper()
	w.ensure(k, want())
	changed := want()
	changed.Env = map[string]string{"IMAP_HOST": "imap2.example"}

	if _, err := k.Find(t.Context(), w.owner, w.team, changed); err != nil {
		t.Fatalf("Find: %v", err)
	}
	if n := len(w.rooms.Created()); n != 1 {
		t.Errorf("%d rooms were made, want 1", n)
	}
}

// Whatever leaves no room to read is ErrNoRoom, and nothing is made for it:
// a fresh room holds none of what the old one had. A room it can tell is
// unusable from its row (stopped, made at another provider) is not asked
// of any provider: another provider is never sent this one's room.
func TestFindStartsNoRoomWhenThereIsNone(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		set   func(w *world, k *keeper.Keeper)
		asked bool // whether a provider is asked
	}{
		"none was ever made": {func(*world, *keeper.Keeper) {}, false},
		"the provider lost it": {func(w *world, k *keeper.Keeper) {
			w.ensure(k, want())
			w.rooms.Lose(rowOf(t, w).RoomID)
		}, true},
		"it does not answer": {func(w *world, k *keeper.Keeper) {
			w.ensure(k, want())
			w.rooms.Break(rowOf(t, w).RoomID)
		}, true},
		"its token is gone": {func(w *world, k *keeper.Keeper) {
			w.ensure(k, want())
			if err := w.secrets.Delete(t.Context(), secrets.RoomPath(w.team, rowOf(t, w).ID)); err != nil {
				t.Fatal(err)
			}
		}, false},
		"it was stopped": {func(w *world, k *keeper.Keeper) {
			w.ensure(k, want())
			if err := k.Stop(t.Context(), w.owner, w.team, func(context.Context) (bool, error) { return true, nil }); err != nil {
				t.Fatal(err)
			}
		}, false},
		"it is at another provider": {func(w *world, k *keeper.Keeper) {
			w.ensure(k, want())
			w.useSandbox("sandboxd", "https://other.example")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			k := w.keeper()
			tc.set(w, k)
			made := len(w.rooms.Created())
			w.mu.Lock()
			before := len(w.connected)
			w.mu.Unlock()

			_, err := k.Find(t.Context(), w.owner, w.team, want())
			if !errors.Is(err, sandbox.ErrNoRoom) {
				t.Fatalf("Find = %v, want ErrNoRoom", err)
			}
			if n := len(w.rooms.Created()); n != made {
				t.Errorf("Find made %d rooms", n-made)
			}
			w.mu.Lock()
			asked := len(w.connected) > before
			w.mu.Unlock()
			if asked != tc.asked {
				t.Errorf("a provider was asked: %v, want %v", asked, tc.asked)
			}
		})
	}
}

// A caller that gave up is told so, never that the room is gone: told that,
// a model may run the tool that saved its file again.
func TestFindGivenUpOnIsNotARoomGone(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.ensure(w.keeper(), want())
	ctx, cancel := context.WithCancel(t.Context())
	// The caller gives up while the room's health is asked, after the rows
	// and the provider are read.
	quits := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	connect := func(sandbox.Provider, string, string) (sandbox.Rooms, error) { return w.rooms, nil }
	k := keeper.New(w.store, w.secrets, connect, quits, keeper.Images{}, logger)

	_, err := k.Find(ctx, w.owner, w.team, want())
	if !errors.Is(err, context.Canceled) || errors.Is(err, sandbox.ErrNoRoom) {
		t.Fatalf("Find = %v, want context.Canceled and not ErrNoRoom", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A room whose command exits as it starts is said at once, with how it
// ended and its secrets blanked, not after the start timeout; it is deleted
// as one that did not start is.
func TestARoomWhoseCommandExitsIsSaidAtOnce(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.Exit = &sandbox.Exit{Code: 1, Output: "LINKEDIN_COOKIE=li_at-secret is not valid"}
	k := w.keeper().Starting(5*time.Second, 10*time.Millisecond)
	wt := want()
	wt.Secrets = map[string]string{"LINKEDIN_COOKIE": "li_at-secret"}

	began := time.Now()
	_, err := k.Ensure(t.Context(), w.owner, w.team, wt)

	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("it took %v, want well inside the 5s start timeout", took)
	}
	var e *sandbox.ExitError
	if !errors.As(err, &e) || e.Code != 1 || e.Output != "LINKEDIN_COOKIE=[secret] is not valid" {
		t.Fatalf("err = %v, want an ExitError with code 1 and the cookie blanked", err)
	}
	if w.rooms.Live() != 0 {
		t.Errorf("%d rooms are still there, want the one that exited deleted", w.rooms.Live())
	}
	if n := countRows(t, w, `SELECT count(*) FROM sandbox_rooms`); n != 0 {
		t.Errorf("%d rows were saved, want none", n)
	}
}

// A provider that cannot tell is asked, and the room waited on as before.
func TestARoomWhoseProviderCannotTellIsWaitedOn(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.rooms.NeverHealthy = true
	k := w.keeper().Starting(200*time.Millisecond, 10*time.Millisecond)

	_, err := k.Ensure(t.Context(), w.owner, w.team, want())

	if !errors.Is(err, sandbox.ErrNotReady) || errors.Is(err, sandbox.ErrExited) {
		t.Fatalf("err = %v, want ErrNotReady", err)
	}
	if w.rooms.ExitedAsks() == 0 {
		t.Error("the provider was never asked whether the command exited")
	}
}
