package memory

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

type world struct {
	store   *store.Store
	raw     *pgx.Conn
	service *Service
	team    uuid.UUID
	person  uuid.UUID
	other   uuid.UUID
	agent   uuid.UUID
	group   uuid.UUID
	direct  uuid.UUID
	clock   time.Time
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
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })

	w := &world{store: s, raw: raw, clock: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	w.scan(t, &w.team, `INSERT INTO teams (name) VALUES ('ops') RETURNING id`)
	w.scan(t, &w.person, `INSERT INTO users (issuer, subject) VALUES ('dev', 'person') RETURNING id`)
	w.scan(t, &w.other, `INSERT INTO users (issuer, subject) VALUES ('dev', 'other') RETURNING id`)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member'), ($1, $3, 'member')`, w.team, w.person, w.other)
	w.scan(t, &w.agent, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'deployer', 'test/model', 1024, 'react', 5) RETURNING id`, w.team)
	var ch uuid.UUID
	w.scan(t, &ch, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, w.team)
	w.scan(t, &w.group, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'C1', 'group') RETURNING id`, w.team, ch)
	w.scan(t, &w.direct, `INSERT INTO sessions (team_id, kind, user_id) VALUES ($1, 'direct', $2) RETURNING id`, w.team, w.person)
	w.service = New(s).WithClock(func() time.Time { return w.clock })
	return w
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) scan(t *testing.T, dst any, sql string, args ...any) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(dst); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	w.scan(t, &n, sql, args...)
	return n
}

func (w *world) add(t *testing.T, o Owner, d Draft) db.Memory {
	t.Helper()
	m, err := w.service.Add(t.Context(), w.team, o, d, w.person)
	if err != nil {
		t.Fatalf("Add(%+v): %v", d, err)
	}
	return m
}

func (w *world) teamOwner() Owner { return Owner{Scope: Team} }

func wantKind(t *testing.T, err error, k Kind) {
	t.Helper()
	if KindOf(err) != k {
		t.Fatalf("err = %v (kind %d), want kind %d", err, KindOf(err), k)
	}
}

func TestAMemoryIsRefusedForWhatAPersonWouldNotSeeInIt(t *testing.T) {
	w := newWorld(t)
	for name, text := range map[string]string{
		"empty":           "   ",
		"too long":        strings.Repeat("a", 501),
		"zero-width":      "Prod runs\u200b on GCP.",
		"bidi override":   "Deploy to \u202eprod\u202c.",
		"control":         "Prod\x07 runs on GCP.",
		"invalid utf-8":   "Prod \xff runs",
		"byte order mark": "\ufeffProd runs on GCP.",
		"carriage return": "Prod runs\ron GCP.",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := w.service.Add(t.Context(), w.team, w.teamOwner(), Draft{Text: text}, w.person)
			wantKind(t, err, Invalid)
		})
	}
	if n := w.count(t, `SELECT count(*) FROM memories`); n != 0 {
		t.Errorf("refused writes kept %d memories", n)
	}
}

func TestAMemoryKeepsANewlineAndIsTrimmed(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, w.teamOwner(), Draft{Text: "  Prod runs on GCP.\nStaging too.  "})
	if m.Text != "Prod runs on GCP.\nStaging too." {
		t.Errorf("text = %q", m.Text)
	}
}

// A line ending written on Windows is a newline, and a tab is whitespace a
// person sees; neither refuses a memory.
func TestALineEndingFromWindowsAndATabAreKept(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, w.teamOwner(), Draft{Text: "Prod runs on GCP.\r\nStaging:\tGKE."})
	if m.Text != "Prod runs on GCP.\nStaging:\tGKE." {
		t.Errorf("text = %q, want the CRLF a newline and the tab kept", m.Text)
	}
}

func TestAPassedDateIsRefusedAndTodayIsKept(t *testing.T) {
	w := newWorld(t)
	yesterday := w.clock.AddDate(0, 0, -1)
	_, err := w.service.Add(t.Context(), w.team, w.teamOwner(), Draft{Text: "On leave.", ValidUntil: &yesterday}, w.person)
	wantKind(t, err, Invalid)

	today := w.clock
	m := w.add(t, w.teamOwner(), Draft{Text: "On leave.", ValidUntil: &today})
	if !m.ValidUntil.Valid || m.ValidUntil.Time.Format(time.DateOnly) != "2026-12-05" {
		t.Errorf("valid_until = %+v", m.ValidUntil)
	}
}

func TestAnOwnerMustBeTheTeams(t *testing.T) {
	w := newWorld(t)
	var elsewhere, theirAgent uuid.UUID
	w.scan(t, &elsewhere, `INSERT INTO teams (name) VALUES ('other') RETURNING id`)
	w.scan(t, &theirAgent, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'theirs', 'test/model', 1024, 'react', 5) RETURNING id`, elsewhere)
	stranger := uuid.New()

	for name, c := range map[string]struct {
		o    Owner
		kind Kind
	}{
		"another team's agent":     {Owner{Scope: Agent, AgentID: theirAgent}, NotFound},
		"no such conversation":     {Owner{Scope: Conversation, SessionID: uuid.New()}, NotFound},
		"a direct conversation":    {Owner{Scope: Conversation, SessionID: w.direct}, Invalid},
		"a person not in the team": {Owner{Scope: User, UserID: stranger}, NotFound},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := w.service.Add(t.Context(), w.team, c.o, Draft{Text: "x fact"}, w.person)
			wantKind(t, err, c.kind)
		})
	}
	w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "The deploy repo is infra-live."})
	w.add(t, Owner{Scope: Conversation, SessionID: w.group}, Draft{Text: "This thread is about 3.2."})
}

func TestTheAlwaysBlockIsHeldToItsCap(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `INSERT INTO team_settings (team_id, memory_always_bytes) VALUES ($1, 512)`, w.team)
	w.add(t, w.teamOwner(), Draft{Text: strings.Repeat("a", 400), Always: true})

	_, err := w.service.Add(t.Context(), w.team, w.teamOwner(), Draft{Text: strings.Repeat("b", 200), Always: true}, w.person)
	wantKind(t, err, Limit)
	if !strings.Contains(err.Error(), "400 used") {
		t.Errorf("the refusal does not say what is used: %v", err)
	}
	// Searched only, it fits.
	w.add(t, w.teamOwner(), Draft{Text: strings.Repeat("b", 200)})
}

func TestTwoAddsThatFitAloneButNotTogetherLandOnce(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `INSERT INTO team_settings (team_id, memory_always_bytes) VALUES ($1, 512)`, w.team)
	text := strings.Repeat("c", 300)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = w.service.Add(context.WithoutCancel(t.Context()), w.team, w.teamOwner(), Draft{Text: text, Always: true}, w.person)
		}()
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if KindOf(err) == Limit {
			refused++
		} else if err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	if refused != 1 {
		t.Errorf("refused = %d, want exactly one", refused)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE always`); n != 1 {
		t.Errorf("always memories = %d, want 1", n)
	}
}

func TestAnOwnerIsHeldToItsCount(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `INSERT INTO team_settings (team_id, memory_max_per_owner) VALUES ($1, 10)`, w.team)
	for i := range 10 {
		w.add(t, w.teamOwner(), Draft{Text: "fact " + string(rune('a'+i))})
	}
	_, err := w.service.Add(t.Context(), w.team, w.teamOwner(), Draft{Text: "one more"}, w.person)
	wantKind(t, err, Limit)
	// Another owner has its own count.
	w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "one more"})
}

func TestAnEditKeepsTheOldOneAsReplacedAndRestoreTurnsItBack(t *testing.T) {
	w := newWorld(t)
	old := w.add(t, w.teamOwner(), Draft{Text: "Alice is on the billing team.", Always: true})

	edited, err := w.service.Edit(t.Context(), w.team, old.ID, Draft{Text: "Alice moved to payments.", Always: true}, w.other)
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if edited.Replaces == nil || *edited.Replaces != old.ID || edited.Status != Active {
		t.Errorf("edited = %+v, want an active row replacing %s", edited, old.ID)
	}
	var status string
	w.scan(t, &status, `SELECT status FROM memories WHERE id = $1`, old.ID)
	if status != Replaced {
		t.Errorf("old status = %s, want replaced", status)
	}

	if _, err := w.service.Restore(t.Context(), w.team, old.ID, w.person); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE status = 'active'`); n != 1 {
		t.Errorf("active rows of the chain = %d, want 1", n)
	}
	w.scan(t, &status, `SELECT status FROM memories WHERE id = $1`, edited.ID)
	if status != Replaced {
		t.Errorf("the newer row is %s after restoring the older, want replaced", status)
	}

	history, err := w.store.MemoryHistory(t.Context(), db.MemoryHistoryParams{TeamID: w.team, ID: old.ID})
	if err != nil || len(history) != 2 {
		t.Errorf("history = %d rows, %v; want both", len(history), err)
	}
}

// A chain may run through several edits, and branch where an old row was
// restored and edited again; restoring any row of it leaves that row the one
// active.
func TestRestoreLeavesOneActiveRowWhateverTheChainsShape(t *testing.T) {
	w := newWorld(t)
	edit := func(id uuid.UUID, text string) db.Memory {
		t.Helper()
		m, err := w.service.Edit(t.Context(), w.team, id, Draft{Text: text}, w.person)
		if err != nil {
			t.Fatalf("Edit: %v", err)
		}
		return m
	}
	restore := func(id uuid.UUID) {
		t.Helper()
		if _, err := w.service.Restore(t.Context(), w.team, id, w.person); err != nil {
			t.Fatalf("Restore: %v", err)
		}
	}
	active := func() []uuid.UUID {
		t.Helper()
		rows, err := w.raw.Query(t.Context(), `SELECT id FROM memories WHERE team_id = $1 AND status = 'active'`, w.team)
		if err != nil {
			t.Fatal(err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}

	first := w.add(t, w.teamOwner(), Draft{Text: "Billing is Alice."})
	second := edit(first.ID, "Billing is Bob.")
	edit(second.ID, "Billing is Carol.")
	restore(first.ID)
	if got := active(); len(got) != 1 || got[0] != first.ID {
		t.Errorf("after restoring two edits back, active = %v, want only %s", got, first.ID)
	}

	branch := edit(first.ID, "Billing is Dan.")
	restore(second.ID)
	if got := active(); len(got) != 1 || got[0] != second.ID {
		t.Errorf("after restoring across a branch, active = %v, want only %s (not %s)", got, second.ID, branch.ID)
	}
}

// An edit of the newer row and a restore of the older at once take the
// owner's lock in the same order, so neither deadlocks, and the chain ends
// with one active row.
func TestAnEditAndARestoreAtOnceLeaveOneActiveRow(t *testing.T) {
	w := newWorld(t)
	for i := range 20 {
		old := w.add(t, w.teamOwner(), Draft{Text: fmt.Sprintf("Fact %d, first.", i)})
		newer, err := w.service.Edit(t.Context(), w.team, old.ID, Draft{Text: fmt.Sprintf("Fact %d, second.", i)}, w.person)
		if err != nil {
			t.Fatalf("Edit: %v", err)
		}
		// A deadlock fails the round quickly rather than hanging the test.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errs[0] = w.service.Edit(ctx, w.team, newer.ID, Draft{Text: fmt.Sprintf("Fact %d, third.", i)}, w.person)
		}()
		go func() {
			defer wg.Done()
			_, errs[1] = w.service.Restore(ctx, w.team, old.ID, w.person)
		}()
		wg.Wait()
		cancel()
		for _, err := range errs {
			if err != nil && KindOf(err) != Conflict {
				t.Fatalf("round %d: %v", i, err)
			}
		}
		if errs[0] != nil && errs[1] != nil {
			t.Fatalf("round %d: both were refused (%v, %v), want one to land", i, errs[0], errs[1])
		}
		if n := w.count(t, `SELECT count(*) FROM memories WHERE team_id = $1 AND status = 'active'`, w.team); n != i+1 {
			t.Fatalf("round %d: active rows = %d, want one a chain (%d)", i, n, i+1)
		}
	}
}

// A person editing their own memory as they are removed from the team: the
// edit holds their membership, so the removal waits for it and forgets the
// new row too, or the edit finds them gone. No memory of theirs is left.
func TestAnEditOfYourOwnAsYouAreRemovedLeavesNothing(t *testing.T) {
	w := newWorld(t)
	mine := Owner{Scope: User, UserID: w.person}
	for i := range 20 {
		w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, w.team, w.person)
		m := w.add(t, mine, Draft{Text: fmt.Sprintf("Works in IST, %d.", i)})
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
		var wg sync.WaitGroup
		var editErr, removeErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, editErr = w.service.Edit(ctx, w.team, m.ID, Draft{Text: fmt.Sprintf("Works in CET, %d.", i)}, w.person)
		}()
		go func() {
			defer wg.Done()
			removeErr = w.store.RemoveMember(ctx, w.team, w.person)
		}()
		wg.Wait()
		cancel()
		if removeErr != nil {
			t.Fatalf("round %d: RemoveMember: %v", i, removeErr)
		}
		if editErr != nil && KindOf(editErr) != NotFound {
			t.Fatalf("round %d: Edit: %v", i, editErr)
		}
		if n := w.count(t, `SELECT count(*) FROM memories WHERE team_id = $1 AND user_id = $2`, w.team, w.person); n != 0 {
			t.Fatalf("round %d: memories left of a person removed = %d, want 0", i, n)
		}
	}
}

// One deletes what is known of them as an edit of it goes on: the delete waits,
// and finds the line replaced. It never says it is gone while the edit's stays.
func TestADeleteAsALineIsEditedIsNotSaidToBeDone(t *testing.T) {
	w := newWorld(t)
	var person uuid.UUID
	w.scan(t, &person, `WITH c AS (INSERT INTO chats (team_id, channel_id, provider_ref) SELECT team_id, id, 'C1' FROM channels WHERE team_id = $1 RETURNING id, channel_id),
		s AS (INSERT INTO channel_senders (channel_id, sender_ref, user_id) SELECT channel_id, 'U1', $2 FROM c)
		INSERT INTO chat_people (chat_id, sender_ref, name) SELECT id, 'U1', 'Raj' FROM c RETURNING id`, w.team, w.other)
	line := w.add(t, Owner{Scope: About, PersonID: person}, Draft{Text: "approves payouts"})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	deleted := make(chan error, 1)
	var edited db.Memory
	if err := w.store.InTx(ctx, func(q *db.Queries) (err error) {
		if edited, err = w.service.EditIn(ctx, q, w.team, line.ID, Draft{Text: "approves nothing"}, ByHand(w.person)); err != nil {
			return err
		}
		go func() { deleted <- w.service.Delete(ctx, w.team, line.ID, w.other) }()
		for w.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
			select {
			case err := <-deleted:
				return fmt.Errorf("the delete did not wait: %w", err)
			case <-time.After(5 * time.Millisecond):
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; KindOf(err) != NotFound {
		t.Errorf("the delete of a line replaced meanwhile = %v, want not found", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE person_id = $1`, person); n != 2 {
		t.Errorf("%d versions are left, want both", n)
	}
	if err := w.service.Delete(ctx, w.team, edited.ID, w.other); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE person_id = $1`, person); n != 0 {
		t.Errorf("%d versions are left after deleting it, want none", n)
	}
}

// A person's own memory is never kept dropped or replaced, so there is
// nothing of it to restore.
func TestAPersonsOwnMemoryIsNotRestored(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Works in IST."})
	w.exec(t, `UPDATE memories SET status = 'dropped' WHERE id = $1`, m.ID)
	_, err := w.service.Restore(t.Context(), w.team, m.ID, w.person)
	wantKind(t, err, Conflict)
}

func TestOnlyAnActiveMemoryIsEditedOrDropped(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, w.teamOwner(), Draft{Text: "Prod runs on GCP."})
	if err := w.service.Drop(t.Context(), w.team, m.ID, w.person); err != nil {
		t.Fatalf("Drop: %v", err)
	}
	_, err := w.service.Edit(t.Context(), w.team, m.ID, Draft{Text: "Prod runs on AWS."}, w.person)
	wantKind(t, err, Conflict)
	wantKind(t, w.service.Drop(t.Context(), w.team, m.ID, w.person), Conflict)
	if _, err := w.service.Restore(t.Context(), w.team, m.ID, w.person); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	_, err = w.service.Restore(t.Context(), w.team, m.ID, w.person)
	wantKind(t, err, Conflict)
}

func TestAMemoryOfAnotherTeamIsNotFound(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, w.teamOwner(), Draft{Text: "Prod runs on GCP."})
	other := uuid.New()
	_, err := w.service.Edit(t.Context(), other, m.ID, Draft{Text: "changed"}, w.person)
	wantKind(t, err, NotFound)
	wantKind(t, w.service.Drop(t.Context(), other, m.ID, w.person), NotFound)
}

func TestAPersonsOwnMemoryIsDeletedNeverKept(t *testing.T) {
	w := newWorld(t)
	mine := Owner{Scope: User, UserID: w.person}
	m := w.add(t, mine, Draft{Text: "Works in IST."})

	edited, err := w.service.Edit(t.Context(), w.team, m.ID, Draft{Text: "Works in CET."}, w.person)
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE user_id = $1`, w.person); n != 1 {
		t.Errorf("rows after an edit = %d, want only the new one", n)
	}
	if edited.Replaces != nil {
		t.Errorf("a person's edit keeps a chain to %v", edited.Replaces)
	}
	wantKind(t, w.service.Drop(t.Context(), w.team, edited.ID, w.person), Conflict)

	// Another person cannot delete it.
	wantKind(t, w.service.Delete(t.Context(), w.team, edited.ID, w.other), NotFound)
	if err := w.service.Delete(t.Context(), w.team, edited.ID, w.person); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories`); n != 0 {
		t.Errorf("rows after delete = %d", n)
	}
}

func TestForgetDeletesOnlyThePersonsOwn(t *testing.T) {
	w := newWorld(t)
	w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Works in IST."})
	w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Prefers short answers."})
	w.add(t, Owner{Scope: User, UserID: w.other}, Draft{Text: "Works in CET."})
	w.add(t, w.teamOwner(), Draft{Text: "Prod runs on GCP."})

	n, err := w.service.Forget(t.Context(), w.team, w.person)
	if err != nil || n != 2 {
		t.Fatalf("Forget = %d, %v; want 2", n, err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories`); n != 2 {
		t.Errorf("rows left = %d, want the other person's and the team's", n)
	}
}

func TestRemovingAMemberForgetsThemInThatTeamOnly(t *testing.T) {
	w := newWorld(t)
	var second uuid.UUID
	w.scan(t, &second, `INSERT INTO teams (name) VALUES ('second') RETURNING id`)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, second, w.person)
	w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Works in IST."})
	if _, err := w.service.Add(t.Context(), second, Owner{Scope: User, UserID: w.person}, Draft{Text: "Second team fact."}, w.person); err != nil {
		t.Fatalf("Add in the second team: %v", err)
	}

	if err := w.store.RemoveMember(t.Context(), w.team, w.person); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}

	if n := w.count(t, `SELECT count(*) FROM memories WHERE team_id = $1`, w.team); n != 0 {
		t.Errorf("memories left in the team they left = %d", n)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE team_id = $1`, second); n != 1 {
		t.Errorf("memories in their other team = %d, want 1", n)
	}
}

func TestMemoryOffRefusesWritesAndStillDeletes(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Works in IST."})
	w.exec(t, `INSERT INTO team_settings (team_id, memory_user) VALUES ($1, false)`, w.team)

	_, err := w.service.Add(t.Context(), w.team, Owner{Scope: User, UserID: w.person}, Draft{Text: "Another."}, w.person)
	wantKind(t, err, Off)
	w.add(t, w.teamOwner(), Draft{Text: "The team's still writes."})

	w.exec(t, `UPDATE team_settings SET memory = false WHERE team_id = $1`, w.team)
	_, err = w.service.Add(t.Context(), w.team, w.teamOwner(), Draft{Text: "Off now."}, w.person)
	wantKind(t, err, Off)
	if err := w.service.Delete(t.Context(), w.team, m.ID, w.person); err != nil {
		t.Errorf("a person could not delete their own memory with memory off: %v", err)
	}
}

func TestDeletingAnAgentOrAConversationTakesItsMemories(t *testing.T) {
	w := newWorld(t)
	w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "Agent fact."})
	w.add(t, Owner{Scope: Conversation, SessionID: w.group}, Draft{Text: "Conversation fact."})
	w.exec(t, `DELETE FROM agents WHERE id = $1`, w.agent)
	w.exec(t, `DELETE FROM sessions WHERE id = $1`, w.group)
	if n := w.count(t, `SELECT count(*) FROM memories`); n != 0 {
		t.Errorf("memories left = %d", n)
	}
}

func TestTheOwnerCheckRefusesAWrongShape(t *testing.T) {
	w := newWorld(t)
	_, err := w.raw.Exec(t.Context(), `INSERT INTO memories (team_id, scope, agent_id, text, source) VALUES ($1, 'team', $2, 'x', 'person')`, w.team, w.agent)
	if err == nil || !strings.Contains(err.Error(), "memories_owner") {
		t.Errorf("a team memory naming an agent was kept: %v", err)
	}
	_, err = w.raw.Exec(t.Context(), `INSERT INTO memories (team_id, scope, text, source) VALUES ($1, 'user', 'x', 'person')`, w.team)
	if err == nil || !strings.Contains(err.Error(), "memories_owner") {
		t.Errorf("a person's memory naming nobody was kept: %v", err)
	}
}

func TestThePromptReadsOnlyWhatTheRunMayHave(t *testing.T) {
	w := newWorld(t)
	w.add(t, w.teamOwner(), Draft{Text: "Team.", Always: true})
	w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "Agent.", Always: true})
	w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Person.", Always: true})
	w.add(t, Owner{Scope: User, UserID: w.other}, Draft{Text: "Other.", Always: true})
	w.add(t, Owner{Scope: Conversation, SessionID: w.group}, Draft{Text: "Group.", Always: true})
	w.add(t, w.teamOwner(), Draft{Text: "Searched.", Always: false})
	ends := w.clock
	w.add(t, w.teamOwner(), Draft{Text: "Ends today.", Always: true, ValidUntil: &ends})

	read := func(p db.ListPromptMemoriesParams) string {
		p.TeamID = w.team
		rows, err := w.store.ListPromptMemories(t.Context(), p)
		if err != nil {
			t.Fatalf("ListPromptMemories: %v", err)
		}
		var texts []string
		for _, r := range rows {
			texts = append(texts, r.Text)
		}
		return strings.Join(texts, " ")
	}
	today, tomorrow := Today(w.clock), Today(w.clock.AddDate(0, 0, 1))
	if got := read(db.ListPromptMemoriesParams{Today: today, AgentID: &w.agent, UserID: &w.person}); got != "Agent. Team. Ends today. Person." {
		t.Errorf("a direct run reads %q", got)
	}
	if got := read(db.ListPromptMemoriesParams{Today: tomorrow, SessionID: &w.group}); got != "Group. Team." {
		t.Errorf("a group run the next day reads %q", got)
	}
}

func TestWhatMoreARunMaySearchIsByWhoseItIs(t *testing.T) {
	w := newWorld(t)
	read := func(p db.ListSearchScopesParams) string {
		t.Helper()
		p.TeamID = w.team
		scopes, err := w.store.ListSearchScopes(t.Context(), p)
		if err != nil {
			t.Fatalf("ListSearchScopes: %v", err)
		}
		return strings.Join(scopes, " ")
	}
	today := Today(w.clock)
	everyone := db.ListSearchScopesParams{Today: today, AgentID: &w.agent, UserID: &w.person, SessionID: &w.group}

	w.add(t, w.teamOwner(), Draft{Text: "Always.", Always: true})
	w.add(t, Owner{Scope: User, UserID: w.other}, Draft{Text: "Another person's."})
	var agent, group uuid.UUID
	w.scan(t, &agent, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'writer', 'test/model', 1024, 'react', 5) RETURNING id`, w.team)
	w.scan(t, &group, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind)
		SELECT team_id, channel_id, 'C2', 'group' FROM sessions WHERE id = $1 RETURNING id`, w.group)
	w.add(t, Owner{Scope: Agent, AgentID: agent}, Draft{Text: "Another agent's."})
	w.add(t, Owner{Scope: Conversation, SessionID: group}, Draft{Text: "Another conversation's."})
	var team uuid.UUID
	w.scan(t, &team, `INSERT INTO teams (name) VALUES ('sales') RETURNING id`)
	w.exec(t, `INSERT INTO memories (team_id, scope, text, source) VALUES ($1, 'team', 'Another team''s.', 'person')`, team)
	w.exec(t, `INSERT INTO memories (team_id, scope, user_id, text, source) VALUES ($1, 'user', $2, 'Theirs, in another team.', 'person')`, team, w.person)
	dropped := w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "Dropped."})
	w.exec(t, `UPDATE memories SET status = 'dropped' WHERE id = $1`, dropped.ID)
	if got := read(everyone); got != "" {
		t.Errorf("with only always, dropped and what is another's, more = %q, want none", got)
	}

	ends := w.clock
	w.add(t, w.teamOwner(), Draft{Text: "Ends today.", ValidUntil: &ends})
	w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "One."})
	w.add(t, Owner{Scope: Agent, AgentID: w.agent}, Draft{Text: "Two."})
	w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Person."})
	w.add(t, Owner{Scope: Conversation, SessionID: w.group}, Draft{Text: "Group."})
	if got := read(everyone); got != "agent conversation team user" {
		t.Errorf("more = %q, want each scope once", got)
	}
	if got := read(db.ListSearchScopesParams{Today: Today(w.clock.AddDate(0, 0, 1))}); got != "" {
		t.Errorf("for nobody, the day after the team's ended, more = %q, want none", got)
	}
}

func TestUseIsRecordedAtMostOnceADay(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, w.teamOwner(), Draft{Text: "Prod runs on GCP.", Always: true})
	if err := w.store.TouchMemories(t.Context(), []uuid.UUID{m.ID}); err != nil {
		t.Fatalf("TouchMemories: %v", err)
	}
	var first time.Time
	w.scan(t, &first, `SELECT used_at FROM memories WHERE id = $1`, m.ID)
	if err := w.store.TouchMemories(t.Context(), []uuid.UUID{m.ID}); err != nil {
		t.Fatalf("TouchMemories: %v", err)
	}
	var second time.Time
	w.scan(t, &second, `SELECT used_at FROM memories WHERE id = $1`, m.ID)
	if !second.Equal(first) {
		t.Errorf("used_at moved from %v to %v within the day", first, second)
	}
	w.exec(t, `UPDATE memories SET used_at = now() - interval '2 days' WHERE id = $1`, m.ID)
	if err := w.store.TouchMemories(t.Context(), []uuid.UUID{m.ID}); err != nil {
		t.Fatalf("TouchMemories: %v", err)
	}
	var third time.Time
	w.scan(t, &third, `SELECT used_at FROM memories WHERE id = $1`, m.ID)
	if !third.After(first) {
		t.Errorf("used_at %v was not moved on after two days", third)
	}
}

// A memory about someone who is no user is not found, before their
// membership is read: the user is locked first, as every path takes users
// before memberships.
func TestAMemoryAboutNobodyIsNotFound(t *testing.T) {
	w := newWorld(t)
	_, err := w.service.Add(t.Context(), w.team, Owner{Scope: User, UserID: uuid.New()}, Draft{Text: "Works in IST."}, w.person)
	wantKind(t, err, NotFound)
}

// A channel user editing their own memory as they are removed waits in
// turn as a member who logs in does: the edit takes the user before the
// membership, as the removal locks a channel user first.
func TestAChannelUsersEditAsTheyAreRemovedDoesNotDeadlock(t *testing.T) {
	w := newWorld(t)
	for i := range 20 {
		var person uuid.UUID
		w.scan(t, &person, `INSERT INTO users (issuer, subject) VALUES ('openarity:channel', $1) RETURNING id`, fmt.Sprintf("ch:%d", i))
		w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, w.team, person)
		mine := Owner{Scope: User, UserID: person}
		m, err := w.service.Add(t.Context(), w.team, mine, Draft{Text: fmt.Sprintf("Works in IST, %d.", i)}, person)
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		var editErr, removeErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, editErr = w.service.Edit(t.Context(), w.team, m.ID, Draft{Text: fmt.Sprintf("Works in CET, %d.", i)}, person)
		}()
		go func() {
			defer wg.Done()
			<-start
			removeErr = w.store.RemoveMember(t.Context(), w.team, person)
		}()
		close(start)
		wg.Wait()
		if removeErr != nil {
			t.Fatalf("round %d: RemoveMember: %v", i, removeErr)
		}
		if editErr != nil && KindOf(editErr) != NotFound {
			t.Fatalf("round %d: Edit: %v", i, editErr)
		}
	}
}

// The handlers find only the caller's own memory, and the service holds to it
// too.
func TestAPersonsOwnMemoryIsEditedByThemAlone(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, Owner{Scope: User, UserID: w.person}, Draft{Text: "Works in IST."})

	_, err := w.service.Edit(t.Context(), w.team, m.ID, Draft{Text: "Works in CET."}, w.other)
	wantKind(t, err, NotFound)
	if n := w.count(t, `SELECT count(*) FROM memories WHERE id = $1 AND text = 'Works in IST.'`, m.ID); n != 1 {
		t.Errorf("rows left as they were = %d, want 1", n)
	}
}

func TestNothingMoreIsWrittenForSomeoneWhoLeft(t *testing.T) {
	w := newWorld(t)
	if err := w.store.RemoveMember(t.Context(), w.team, w.person); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}

	_, err := w.service.Add(t.Context(), w.team, Owner{Scope: User, UserID: w.person}, Draft{Text: "Works in IST."}, w.person)
	wantKind(t, err, NotFound)
	if err == nil || err.Error() != notAMember {
		t.Errorf("error = %v, want %q", err, notAMember)
	}
}
