package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// answers is who may answer what root asks, of the people of a: with root the
// run at work for them, and with none at work for them.
func (a apart) answers(t *testing.T, s *Store, root *uuid.UUID, theirsOnly bool) string {
	t.Helper()
	var who []string
	for _, role := range []string{"admin", "member", "guest"} {
		if _, err := s.PendingSessionQuestion(t.Context(), db.PendingSessionQuestionParams{
			SessionID: a.session, UserID: *a.people[role], RootRunID: root, AgentID: &a.agent, TheirsOnly: theirsOnly,
		}); err == nil {
			who = append(who, role)
		}
	}
	return strings.Join(who, " ")
}

func (a apart) openTo(t *testing.T, s *Store, root uuid.UUID) db.WhoAnswersRow {
	t.Helper()
	got, err := s.WhoAnswers(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Whoever may reach the work that asks may answer it, and those who can are
// said; the person asked always may, and a tap or a stop is no one else's.
func TestWhoMayAnswerWhatAnAgentAsks(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		holds, asker, open, who string
	}{
		"nothing limited":        {"", "admin", "everyone", "admin member guest"},
		"the sandbox":            {`UPDATE agents SET workspace = true WHERE id = $1`, "admin", "members", "admin member"},
		"a server for admins":    {`INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) SELECT $1, team_id, id FROM mcp_servers WHERE name = 'mail'`, "admin", "admins", "admin"},
		"that, for a member":     {`INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) SELECT $1, team_id, id FROM mcp_servers WHERE name = 'mail'`, "member", "members", "admin member"},
		"that, asked of a guest": {`INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) SELECT $1, team_id, id FROM mcp_servers WHERE name = 'mail'`, "guest", "everyone", "admin member guest"},
	} {
		s := queryStore(t)
		a := newApart(t, s)
		if c.holds != "" {
			exec(t, s, c.holds, a.agent)
		}
		r := a.run(t, s, c.asker)
		claim(t, s, r.ID, "w1")
		ask(t, s, r.ID, "c1", "Which tag?")
		if got := a.openTo(t, s, r.ID); got.OpenTo != c.open || !got.Shared || got.Fired {
			t.Errorf("%s: %+v, want it open to %s in a group", name, got, c.open)
		}
		for which, root := range map[string]*uuid.UUID{"at work for them": &r.ID, "with none at work": nil} {
			if got := a.answers(t, s, root, false); got != c.who {
				t.Errorf("%s, %s: answered by %q, want %q", name, which, got, c.who)
			}
		}
		if got := a.answers(t, s, &r.ID, true); got != c.asker {
			t.Errorf("%s: a tap is taken from %q", name, got)
		}
		if got, err := s.PendingSessionQuestion(t.Context(), db.PendingSessionQuestionParams{SessionID: a.session, UserID: *a.people["admin"], AgentID: new(uuid.New())}); err == nil {
			t.Errorf("%s: another agent's message answers %q", name, got.Question)
		}
	}
}

// The person asked may answer though their access changed since; what a
// schedule asks in a chat is its owner's alone, and no stop ends it.
func TestTheOneAskedAnswersAndAScheduleAsksItsOwner(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	r := a.run(t, s, "member")
	claim(t, s, r.ID, "w1")
	ask(t, s, r.ID, "c1", "Which tag?")
	exec(t, s, `UPDATE team_members SET role = 'guest' WHERE team_id = $1 AND user_id = $2`, a.team, a.people["member"])
	if got := a.answers(t, s, &r.ID, false); got != "admin member" {
		t.Errorf("answered by %q, want the one asked though a guest now", got)
	}
	firedSchedule(t, s, conversation{team: a.team, user: *a.people["member"]}, r.ID)
	exec(t, s, `UPDATE users SET name = 'Ben' WHERE id = $1`, a.people["member"])
	if got := a.answers(t, s, &r.ID, false); got != "member" || !a.openTo(t, s, r.ID).Fired || a.openTo(t, s, r.ID).AskedOf != "Ben" {
		t.Errorf("what a schedule asks is answered by %q, of %+v", got, a.openTo(t, s, r.ID))
	}
	if got, err := s.StopTreeQuestions(t.Context(), db.StopTreeQuestionsParams{RootRunID: r.ID, UserID: *a.people["admin"]}); err != nil || len(got) != 0 {
		t.Errorf("a stop ended %v of a schedule's, %v", got, err)
	}
	if got, err := s.StopTreeQuestions(t.Context(), db.StopTreeQuestionsParams{RootRunID: r.ID, UserID: *a.people["member"]}); err != nil || len(got) != 1 {
		t.Errorf("its owner's stop ended %v, %v", got, err)
	}
}

// A stop ends all that a run asks, whoever says it, the one asked included,
// with no answer, and nothing that other work asks. The run is told so, and
// each counts as asked.
func TestAStopEndsAllThatARunAsks(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	r, guests := a.run(t, s, "admin"), a.run(t, s, "guest")
	claim(t, s, r.ID, "w1")
	claim(t, s, guests.ID, "w2")
	ask(t, s, r.ID, "c1", "Which tag?")
	ask(t, s, guests.ID, "c2", "Which colour?")
	stop := func(who string) []uuid.UUID {
		t.Helper()
		got, err := s.StopTreeQuestions(t.Context(), db.StopTreeQuestionsParams{RootRunID: r.ID, UserID: *a.people[who]})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := stop("guest"); len(got) != 1 {
		t.Errorf("a guest ended %v, want the admin's question", got)
	}
	ask(t, s, r.ID, "c3", "Which branch?")
	ask(t, s, r.ID, "c4", "Which day?")
	if got := stop("admin"); len(got) != 2 {
		t.Errorf("the one asked ended %v, want both", got)
	}
	told, err := s.ListUntoldQuestions(t.Context(), r.ID)
	if err != nil || len(told) != 3 || told[0].Question.Status != "cancelled" || told[0].Question.Answer != nil || told[0].ByOther {
		t.Errorf("told %+v, %v", told, err)
	}
	if n, err := s.CountRunQuestions(t.Context(), db.CountRunQuestionsParams{RunID: r.ID, CallID: "z"}); err != nil || n != 3 {
		t.Errorf("%d counted, %v", n, err)
	}
}

// Work that an admin's server was used in is open to admins once the server
// is gone too, and its chat is told the word its bot is called by.
func TestWhatWorkWasWrittenWithSaysWhoAnswers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) VALUES ($1, $2, $3)`, a.agent, a.team, a.mail)
	r := a.run(t, s, "admin")
	if err := s.NoteHeldLevels(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	claim(t, s, r.ID, "w1")
	ask(t, s, r.ID, "c1", "Which tag?")
	exec(t, s, `DELETE FROM agent_mcp_servers`)
	if got := a.answers(t, s, nil, false); got != "admin" || a.openTo(t, s, r.ID).OpenTo != "admins" {
		t.Errorf("answered by %q, open to %+v", got, a.openTo(t, s, r.ID))
	}
	if got := a.openTo(t, s, r.ID).TriggerWord; got != "" {
		t.Errorf("called by %q with no bot", got)
	}
	exec(t, s, `WITH c AS (INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'chat') RETURNING id),
		b AS (INSERT INTO bots (team_id, channel_id, agent_id, name, trigger_word) SELECT $1, id, $3, 'bill', 'bill!' FROM c RETURNING id)
		UPDATE runs SET bot_id = (SELECT id FROM b) WHERE id = $2`, a.team, r.ID, a.agent)
	if got := a.openTo(t, s, r.ID).TriggerWord; got != "bill!" {
		t.Errorf("called by %q, want bill!", got)
	}
	// A run that names no bot answers through its channel's first, whose id is
	// the channel's.
	exec(t, s, `WITH c AS (INSERT INTO channels (id, team_id, provider, name) VALUES ($3, $1, 'telegram', 'first') RETURNING id),
		b AS (INSERT INTO bots (id, team_id, channel_id, agent_id, name, trigger_word) SELECT id, $1, id, $2, 'ann', 'ann!' FROM c),
		u AS (UPDATE runs SET bot_id = NULL WHERE id = $4)
		UPDATE sessions SET channel_id = $3, provider_ref = '42' WHERE id = $5`, a.team, a.agent, uuid.New(), r.ID, a.session)
	if got := a.openTo(t, s, r.ID).TriggerWord; got != "ann!" {
		t.Errorf("called by %q where the run names no bot, want ann!", got)
	}
}

// What a teammate wrote may be no answer, so asking again after it is not
// counted; the run is told who answered, and whom it had asked.
func TestATeammatesAnswerIsNamedAndNotCounted(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE users SET name = 'Ben' WHERE id = $1`, a.people["member"])
	exec(t, s, `UPDATE users SET name = 'Maya' WHERE id = $1`, a.people["admin"])
	r := a.run(t, s, "admin")
	claim(t, s, r.ID, "w1")
	for i, by := range []string{"member", "member", "admin", "admin"} {
		call := string(rune('a' + i))
		q := ask(t, s, r.ID, call, "Which tag?")
		if _, err := s.AnswerQuestion(t.Context(), db.AnswerQuestionParams{ID: q.ID, Answer: "any news?", AnsweredBy: a.people[by]}); err != nil {
			t.Fatal(err)
		}
	}
	told, err := s.ListUntoldQuestions(t.Context(), r.ID)
	if err != nil || len(told) != 4 {
		t.Fatalf("told %d, %v", len(told), err)
	}
	if b := told[0]; !b.ByOther || b.Answerer != "Ben" || b.AskedOf != "Maya" || told[2].ByOther {
		t.Errorf("told %+v and %+v, want Ben's and Maya's", b, told[2])
	}
	if n, err := s.CountRunQuestions(t.Context(), db.CountRunQuestionsParams{RunID: r.ID, CallID: "z"}); err != nil || n != 2 {
		t.Errorf("%d counted, %v; want the two that Maya answered", n, err)
	}
}

// A run begun by someone's message is told of the question its agent waits on
// there that they may not answer; nobody else's run is.
func TestARunIsToldOfAQuestionItsPersonMayNotAnswer(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE users SET name = 'Maya' WHERE id = $1`, a.people["admin"])
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	r := a.run(t, s, "admin")
	claim(t, s, r.ID, "w1")
	ask(t, s, r.ID, "c1", "Which tag?")
	told := func(run uuid.UUID) string {
		q, err := s.QuestionNotTheirs(t.Context(), run)
		if err != nil {
			return ""
		}
		return q.Question + " of " + q.AskedOf + ", " + q.OpenTo
	}
	guests := a.run(t, s, "guest")
	if got := told(guests.ID); got != "" {
		t.Errorf("a run nobody's message began is told %q", got)
	}
	wrote := func(run uuid.UUID) {
		exec(t, s, `WITH c AS (INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', $4) RETURNING id),
			m AS (INSERT INTO messages (channel_id, session_id, user_id, external_id, text) SELECT id, $2, (SELECT user_id FROM runs WHERE id = $3), 'm', 'v1' FROM c RETURNING id)
			UPDATE runs SET message_id = (SELECT id FROM m) WHERE id = $3`, a.team, a.session, run, uuid.NewString())
	}
	wrote(guests.ID)
	if got := told(guests.ID); got != "Which tag? of Maya, members" {
		t.Errorf("the guest's run is told %q", got)
	}
	settle(t, s, guests.ID)
	exec(t, s, `UPDATE team_members SET role = 'member' WHERE team_id = $1 AND user_id = $2`, a.team, a.people["guest"])
	if got := told(guests.ID); got != "" {
		t.Errorf("one who may answer is told %q", got)
	}
}
