package store

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// late is apart with two guests and two admins, where a run is at work that
// people write to too late.
type late struct {
	apart
	channel uuid.UUID
}

func newLate(t *testing.T, s *Store) late {
	t.Helper()
	l := late{apart: newApart(t, s)}
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, l.agent) // kept from guests
	for who, role := range map[string]string{"admin2": "admin", "guest2": "guest"} {
		id := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, who+uuid.NewString())
		exec(t, s, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, l.team, id, role)
		l.people[who] = &id
	}
	l.channel = scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'late') RETURNING id`, l.team)
	return l
}

// writes is who writing to run, a message that asks it and the steer it is.
func (l late) writes(t *testing.T, s *Store, run uuid.UUID, who string) {
	t.Helper()
	message := scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text) VALUES ($1, $2, $3, $4, $4) RETURNING id`,
		l.channel, l.session, l.people[who], who)
	if err := s.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: message, RunID: run}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: run, Text: who, Person: l.people[who]}); err != nil {
		t.Fatal(err)
	}
}

func (l late) becomes(t *testing.T, s *Store, who, role string) {
	t.Helper()
	if role == "" {
		exec(t, s, `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, l.team, l.people[who])
		return
	}
	exec(t, s, `UPDATE team_members SET role = $3 WHERE team_id = $1 AND user_id = $2`, l.team, l.people[who], role)
}

func (l late) finish(t *testing.T, s *Store, run uuid.UUID, status string) uuid.UUID {
	t.Helper()
	_, next, err := s.FinishRunWithEvent(t.Context(), db.FinishRunParams{ID: run, Worker: "w1", Status: status},
		db.AppendRunEventParams{RunID: run, Worker: "w1", Kind: "finished", Payload: []byte(`{}`)})
	if err != nil {
		t.Fatalf("FinishRunWithEvent: %v", err)
	}
	return next
}

// came is what became of what people wrote, a line for each: the runs that
// started, whose, on which transcript and with what words; the words that wait
// for a run, and where; and the run that has each message.
func (l late) came(t *testing.T, s *Store, before ...uuid.UUID) []string {
	t.Helper()
	full := transcriptKey(l.session, l.agent.String())
	name := `(SELECT coalesce(max(p.who), 'nobody') FROM unnest($2::uuid[], $3::text[]) AS p(id, who) WHERE p.id = %)`
	var ids []uuid.UUID
	var names []string
	for who, id := range l.people {
		if id != nil {
			ids, names = append(ids, *id), append(names, who)
		}
	}
	got := scalar[[]string](t, s, `
		SELECT coalesce(array_agg(line), '{}') FROM (
			SELECT 'run of ' || `+strings.ReplaceAll(name, "%", "r.user_id")+` || ' on full' || replace(r.transcript, $1, '') || ': ' || replace(r.input, E'\n', ', ') AS line
			FROM runs r WHERE NOT r.id = ANY ($4::uuid[])
		  UNION ALL
			SELECT 'waits on full' || replace(st.session, $1, '') || ': ' || st.text FROM agent_steers st
		  UNION ALL
			SELECT 'message of ' || m.text || ' on full' || replace(a.transcript, $1, '') || ': ' || CASE WHEN r.id IS NULL THEN 'waits' ELSE 'run of ' || `+strings.ReplaceAll(name, "%", "r.user_id")+` END
			FROM message_asks a JOIN messages m ON m.id = a.message_id LEFT JOIN runs r ON r.id = a.consumed_by
		) came`, full, ids, names, before)
	slices.Sort(got)
	return got
}

// Words that came too late are placed by the access of each who wrote them, as
// the run ends: nobody's start, or reach, work that somebody else's access
// opens. Each message goes with its words, and is taken once.
func TestLateWordsFollowWhoWroteThem(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		asker, wrote string
		become       map[string]string
		at           string // whose run is at work beside it
		want         []string
	}{
		"a guest beside one made an admin": {
			"guest", "guest guest2",
			map[string]string{"guest": "admin"},
			"",
			[]string{
				"message of guest on full: run of guest", "message of guest2 on full:for:everyone: run of guest2",
				"run of guest on full: guest", "run of guest2 on full:for:everyone: guest2",
			},
		},
		"the other way round": {
			"guest", "guest2 guest",
			map[string]string{"guest": "admin"},
			"",
			[]string{
				"message of guest on full: run of guest", "message of guest2 on full:for:everyone: run of guest2",
				"run of guest on full: guest", "run of guest2 on full:for:everyone: guest2",
			},
		},
		"with an admin at work": {
			"guest", "guest guest2",
			map[string]string{"guest": "admin"},
			"admin",
			[]string{
				"message of guest on full: waits", "message of guest2 on full:for:everyone: run of guest2",
				"run of guest2 on full:for:everyone: guest2", "waits on full: guest",
			},
		},
		"an admin made a guest": {
			"admin", "admin2 admin",
			map[string]string{"admin": "guest"},
			"",
			[]string{
				"message of admin on full:for:everyone: run of admin", "message of admin2 on full: run of admin2",
				"run of admin on full:for:everyone: admin", "run of admin2 on full: admin2",
			},
		},
		"with a guest at work": {
			"admin", "admin2 admin",
			map[string]string{"admin": "guest"},
			"guest",
			[]string{
				"message of admin on full:for:everyone: waits", "message of admin2 on full: run of admin2",
				"run of admin2 on full: admin2", "waits on full:for:everyone: admin",
			},
		},
		"all of them elsewhere": {
			"admin", "admin",
			map[string]string{"admin": "guest"},
			"",
			[]string{"message of admin on full:for:everyone: run of admin", "run of admin on full:for:everyone: admin"},
		},
		"one who left the team": {
			"admin", "member admin",
			map[string]string{"member": ""},
			"",
			[]string{"message of admin on full: run of admin", "message of member on full: run of admin", "run of admin on full: admin"},
		},
		"nobody else": {
			"admin", "member",
			map[string]string{"member": ""},
			"",
			[]string{"message of member on full: run of admin"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			l := newLate(t, s)
			r := l.run(t, s, c.asker)
			before := []uuid.UUID{r.ID}
			if c.at != "" {
				before = append(before, l.run(t, s, c.at).ID)
			}
			claim(t, s, r.ID, "w1")
			for _, who := range strings.Fields(c.wrote) {
				l.writes(t, s, r.ID, who)
			}
			for who, role := range c.become {
				l.becomes(t, s, who, role)
			}
			next := l.finish(t, s, r.ID, "succeeded")
			if got := l.came(t, s, before...); !slices.Equal(got, c.want) {
				t.Errorf("came to\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if started := strings.Contains(strings.Join(c.want, "\n"), "\nrun of ") || strings.HasPrefix(c.want[0], "run of "); (next != uuid.Nil) != started {
				t.Errorf("returned %s to hand to the workers, with a run started: %t", next, started)
			}
		})
	}
}

// A run at work that the words of somebody go to reads them as soon as it can:
// one that only waits for its delegates is queued again, and a request it waits
// on stands. They keep when they were written, so what was handed on with them
// goes with them, twice over; and they outlive a run there that is cancelled.
func TestLateWordsReachTheRunTheyGoTo(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		set    string // on the run at work
		status string
		wakes  bool
	}{
		"waiting for delegates": {`UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_for = 'delegates', waiting_since = now() WHERE id = $1`, "queued", true},
		"waiting for a yes":     {`UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_for = 'approval', waiting_since = now() WHERE id = $1`, "waiting", false},
		"running":               {"", "running", false},
		"being cancelled":       {`UPDATE runs SET cancel_requested_at = now() WHERE id = $1`, "running", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			l := newLate(t, s)
			theirs, r := l.run(t, s, "guest"), l.run(t, s, "member")
			claim(t, s, theirs.ID, "w1")
			claim(t, s, r.ID, "w1")
			l.writes(t, s, r.ID, "member")
			written := scalar[time.Time](t, s, `SELECT created_at FROM agent_steers`)
			l.becomes(t, s, "member", "guest")
			if c.set != "" {
				exec(t, s, c.set, theirs.ID)
			}
			if next := l.finish(t, s, r.ID, "succeeded"); next != uuid.Nil {
				t.Fatalf("%s started beside the run at work", next)
			}
			got, err := s.GetRun(t.Context(), theirs.ID)
			if err != nil || got.Status != c.status || (got.Attempt > theirs.Attempt) != c.wakes {
				t.Fatalf("the run at work is %s at attempt %d, %v; want %s", got.Status, got.Attempt, err, c.status)
			}
			cancelled := strings.Contains(c.set, "cancel")
			if at := scalar[time.Time](t, s, `SELECT created_at FROM agent_steers`); at.Equal(written) == cancelled {
				t.Errorf("written %s, kept as of %s", written, at)
			}
			if got.Status != "running" {
				return
			}
			status := "succeeded"
			if cancelled {
				status = "cancelled"
			}
			next := l.finish(t, s, theirs.ID, status)
			if next == uuid.Nil {
				t.Fatal("the words were lost with the run they went to")
			}
			if run, err := s.GetRun(t.Context(), next); err != nil || run.Input != "member" || *run.UserID != *l.people["member"] {
				t.Errorf("then %q for %v, %v", run.Input, run.UserID, err)
			}
		})
	}
}

// What a run was handed and never read is the run's that reads it, where that
// is another person's place too. It goes on for one who left the team, whose own
// words nobody answers: an agent asked for it.
func TestAHandoverGoesWithTheWordsItLeft(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		role string
		next bool
	}{"made a guest": {"guest", false}, "gone": {"", true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			l := newLate(t, s)
			theirs, r := l.run(t, s, "guest"), l.run(t, s, "member")
			if c.next {
				settle(t, s, theirs.ID)
			}
			claim(t, s, r.ID, "w1")
			if _, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: r.ID, Text: "do it", Person: l.people["member"]}); err != nil {
				t.Fatal(err)
			}
			chain, err := s.StartChain(t.Context(), db.StartChainParams{ID: uuid.New(), TeamID: l.team, SessionID: l.session, RootID: r.ID, MaxHandovers: 5, TokenBudget: 1000})
			if err != nil {
				t.Fatal(err)
			}
			exec(t, s, `INSERT INTO handovers (id, chain_id, team_id, session_id, from_run_id, event_seq, from_agent, to_agent_id, hop, text, state, done_at, run_id)
				SELECT gen_random_uuid(), $1, $2, $3, $4, 1, 'a', $5, 1, 'do it', 'steered', created_at, $4 FROM agent_steers`, chain, l.team, l.session, r.ID, l.agent)
			if c.next {
				l.writes(t, s, r.ID, "member")
			}
			l.becomes(t, s, "member", c.role)
			want := theirs.ID
			if next := l.finish(t, s, r.ID, "succeeded"); c.next {
				want = next
				if got, err := s.GetRun(t.Context(), next); err != nil || got.Input != "do it" {
					t.Errorf("what goes on is %q, %v; want the work alone", got.Input, err)
				}
			}
			if got := scalar[uuid.UUID](t, s, `SELECT run_id FROM handovers`); got != want {
				t.Errorf("what was handed is %s's, want the run's that reads it, %s", got, want)
			}
		})
	}
}

// Whoever wrote too late is held before the conversation, as a bind that moves
// them holds them first: a finish that waits for one keeps nothing from it.
func TestAFinishHoldsWhoWroteLateBeforeTheConversation(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	l := newLate(t, s)
	r := l.run(t, s, "admin")
	claim(t, s, r.ID, "w1")
	l.writes(t, s, r.ID, "member")
	bind, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bind.Rollback(t.Context()) }()
	if _, err := bind.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, l.people["member"]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := s.FinishRunWithEvent(t.Context(), db.FinishRunParams{ID: r.ID, Worker: "w1", Status: "succeeded"},
			db.AppendRunEventParams{RunID: r.ID, Worker: "w1", Kind: "finished", Payload: []byte(`{}`)})
		done <- err
	}()
	for by := time.Now().Add(10 * time.Second); !scalar[bool](t, s, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`); {
		if time.Now().After(by) {
			t.Fatal("the finish did not wait for who wrote")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := bind.Exec(t.Context(), `SELECT 1 FROM sessions WHERE id = $1 FOR UPDATE NOWAIT`, l.session); err != nil {
		t.Errorf("the conversation is held while who wrote is waited for: %v", err)
	}
	if err := bind.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("FinishRunWithEvent: %v", err)
	}
}
