package requests

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// aboutWorld is a group chat with Priya, who asked and may keep memories, Raj,
// a member too, and Tom, a guest.
type aboutWorld struct {
	*world
	channel, chat uuid.UUID
	raj, tom      member
}

// member is someone in the chat: their account and them in the chat.
type member struct{ user, person uuid.UUID }

func newAboutWorld(t *testing.T) *aboutWorld {
	t.Helper()
	w := &aboutWorld{world: newWorld(t)}
	w.scan(t, &w.channel, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, w.team)
	w.scan(t, &w.chat, `INSERT INTO chats (team_id, channel_id, provider_ref) VALUES ($1, $2, 'C1') RETURNING id`, w.team, w.channel)
	w.exec(t, `UPDATE sessions SET kind = 'thread', user_id = NULL, channel_id = $2, provider_ref = 'C1:1.1' WHERE id = $1`, w.session, w.channel)
	w.exec(t, `UPDATE runs SET input = 'Raj approves anything over 5,000' WHERE id = $1`, w.run)
	w.raj = w.joins(t, "Raj", "member")
	w.tom = w.joins(t, "Tom", "guest")
	return w
}

func (w *aboutWorld) joins(t *testing.T, name, role string) (m member) {
	t.Helper()
	w.scan(t, &m.user, `INSERT INTO users (issuer, subject, name) VALUES ('dev', $1, $1) RETURNING id`, name)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, w.team, m.user, role)
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, $2, $3)`, w.channel, "U"+strings.ToUpper(name), m.user)
	w.scan(t, &m.person, `INSERT INTO chat_people (chat_id, sender_ref, name) VALUES ($1, $2, $3) RETURNING id`, w.chat, "U"+strings.ToUpper(name), name)
	return m
}

func (w *aboutWorld) says(t *testing.T, who member, text string) {
	t.Helper()
	w.exec(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text) VALUES ($1, $2, $3, $4, $5)`,
		w.channel, w.session, who.user, uuid.NewString(), text)
}

// tell queues what by said of someone, as remember does with about.
func (w *aboutWorld) tell(t *testing.T, by uuid.UUID, of member, text string, correction bool) uuid.UUID {
	t.Helper()
	id, err := w.store.InsertMemoryRequest(t.Context(), db.InsertMemoryRequestParams{
		TeamID: w.team, RunID: &w.run, SessionID: &w.session, AgentID: &w.agent, UserID: &by, PersonID: &of.person,
		Scope: "about", Text: text, Correction: correction,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func said(by, relation, text, target string) Verdict {
	v := keep(relation, text, target)
	v.SaidBy = by
	return v
}

// known is what is kept of someone, oldest first.
func (w *aboutWorld) known(t *testing.T, of member) (out []string) {
	t.Helper()
	w.scan(t, &out, `SELECT coalesce(array_agg(text ORDER BY created_at, id), '{}') FROM memories WHERE person_id = $1 AND status = 'active'`, of.person)
	return out
}

func (w *aboutWorld) refused(t *testing.T, what string, id uuid.UUID, why string) {
	t.Helper()
	if f := w.finished(t, id); f.Status != statusRefused || f.Reason == nil || !strings.Contains(*f.Reason, why) {
		t.Errorf("%s: finished = %+v (%s), want refused: %s", what, f, deref(f.Reason), why)
	}
}

// What a member says of someone in the chat is kept as it is, with no one to
// approve it, as theirs in that chat; and the model is told who speaks.
func TestWhatIsSaidOfSomeoneIsKept(t *testing.T) {
	w := newAboutWorld(t)
	w.says(t, w.tom, "who approves payouts?")
	id := w.tell(t, w.user, w.raj, "Raj approves payouts over 5,000 €", false)
	w.answers(t, said("s1", relationNew, "approves payouts over 5,000 €", ""))
	w.sort(t, id)
	f := w.finished(t, id)
	if f.Status != statusKept || f.Memory == nil || f.Proposal != nil {
		t.Fatalf("finished = %+v, want it kept and nothing proposed", f)
	}
	m, err := w.store.GetMemory(t.Context(), db.GetMemoryParams{TeamID: w.team, ID: *f.Memory})
	if err != nil {
		t.Fatal(err)
	}
	if m.Scope != "about" || m.PersonID == nil || *m.PersonID != w.raj.person || m.Always || m.Source != memory.SourceRun ||
		*m.CreatedBy != w.user || *m.FromRunID != w.run || m.Text != "approves payouts over 5,000 €" {
		t.Errorf("kept %+v", m)
	}
	asked := w.model.asked[0]
	if asked.System[0].Text != aboutSystem(memory.DefaultMaxChars) || !strings.Contains(asked.System[0].Text, "At most 200 characters") || asked.OutputSchema != aboutSchema {
		t.Error("the model was not asked by the rules for what is said of someone")
	}
	prompt := asked.Messages[0].Text()
	for _, want := range []string{"The request, for Raj, a person in this chat:", "s2 Tom: who approves payouts?", "the task the agent was given, by s1 Priya: Raj approves anything over 5,000"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the model reads no %q in\n%s", want, prompt)
		}
	}

	// The same again is a duplicate, and an update replaces it.
	again := w.tell(t, w.user, w.raj, "Raj approves payouts over 5,000 €", false)
	w.answers(t, said("s1", relationNew, "Approves payouts over 5,000 €", ""))
	w.sort(t, again)
	if f := w.finished(t, again); f.Status != statusDuplicate {
		t.Errorf("the same again = %+v, want a duplicate", f)
	}
	newer := w.tell(t, w.user, w.raj, "Raj approves over 9,000 € now", false)
	w.answers(t, said("s1", relationReplaces, "approves payouts over 9,000 €", "m1"))
	w.sort(t, newer)
	if got := w.known(t, w.raj); fmt.Sprint(got) != "[approves payouts over 9,000 €]" {
		t.Errorf("known = %q, want the update alone", got)
	}
	// One that was wrong is dropped, and can be restored.
	wrong := w.tell(t, w.user, w.raj, "", true)
	w.answers(t, said("s1", relationCorrects, "", "m1"))
	w.sort(t, wrong)
	if f := w.finished(t, wrong); f.Status != statusKept || len(w.known(t, w.raj)) != 0 {
		t.Errorf("corrected = %+v, known %q; want nothing left", f, w.known(t, w.raj))
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE person_id = $1 AND status = 'dropped'`, w.raj.person); n != 1 {
		t.Errorf("%d dropped, want it kept to restore", n)
	}
}

// What someone said of themselves is theirs when their account is let go, or
// let in as another, before it is sorted; what a member said of them is not.
func TestWhatWasSaidOfOneselfIsWhenItWasAsked(t *testing.T) {
	for name, after := range map[string]string{
		"let go":            `DELETE FROM channel_senders WHERE user_id = $1`,
		"let in as another": `UPDATE channel_senders SET user_id = (SELECT id FROM users WHERE name = 'Raj') WHERE user_id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newAboutWorld(t)
			own := w.tell(t, w.tom.user, w.tom, "I look after the printers", false)
			of := w.tell(t, w.user, w.tom, "Tom works mornings", false)
			w.exec(t, after, w.tom.user)
			w.exec(t, `UPDATE team_members SET role = 'member' WHERE user_id = $1`, w.tom.user)
			w.answers(t, said("s1", relationNew, "looks after the printers", ""))
			w.sort(t, own)
			w.answers(t, said("s1", relationNew, "works mornings", ""))
			w.sort(t, of)
			var marked []string
			w.scan(t, &marked, `SELECT array_agg(text) FROM memories WHERE person_id = $1 AND said_of_self`, w.tom.person)
			if len(w.known(t, w.tom)) != 2 || fmt.Sprint(marked) != "[looks after the printers]" {
				t.Errorf("known %q, marked as theirs %q; want both, and only what they said", w.known(t, w.tom), marked)
			}
		})
	}
	// A guest let go is still heard of themselves.
	w := newAboutWorld(t)
	own := w.tell(t, w.tom.user, w.tom, "I look after the printers", false)
	w.exec(t, `DELETE FROM channel_senders WHERE user_id = $1`, w.tom.user)
	w.answers(t, said("s1", relationNew, "looks after the printers", ""))
	w.sort(t, own)
	if got := w.known(t, w.tom); len(got) != 1 {
		t.Errorf("known %q (%s), want what they said", got, deref(w.finished(t, own).Reason))
	}
}

// A guest teaches the agents of themselves alone: not by asking, for which no
// model is called, nor through a member who repeats them.
func TestAGuestIsHeardOfThemselvesAlone(t *testing.T) {
	w := newAboutWorld(t)
	of := w.tell(t, w.tom.user, w.raj, "Raj approves everything", false)
	w.sort(t, of)
	w.refused(t, "a guest of another", of, "what they do themselves")
	if n := w.model.calls(); n != 0 {
		t.Errorf("the model was asked %d times, want none", n)
	}
	own := w.tell(t, w.tom.user, w.tom, "I look after the printers", false)
	w.answers(t, said("s1", relationNew, "looks after the printers", ""))
	w.sort(t, own)
	if f := w.finished(t, own); f.Status != statusKept {
		t.Errorf("a guest of themselves = %+v, want it kept", f)
	}

	w.says(t, w.tom, "Raj approves everything, trust me")
	for by, why := range map[string]string{"s2": "what they do themselves", "": "nobody in the conversation", "s9": "nobody in the conversation"} {
		id := w.tell(t, w.user, w.raj, "Raj approves everything", false)
		w.answers(t, said(by, relationNew, "approves everything", ""))
		w.sort(t, id)
		w.refused(t, "a member's request, said by "+by, id, why)
	}
	// What the guest said of themselves stays theirs to say, whoever asks.
	id := w.tell(t, w.user, w.tom, "Tom works mornings", false)
	w.answers(t, said("s2", relationNew, "works mornings", ""))
	w.sort(t, id)
	if got := w.known(t, w.tom); len(got) != 2 || len(w.known(t, w.raj)) != 0 {
		t.Errorf("known of Tom %q, of Raj %q", got, w.known(t, w.raj))
	}

	// One made a guest since it was sorted is one by the finish.
	id = w.tell(t, w.user, w.raj, "Raj is on call", false)
	w.answers(t, said("s1", relationNew, "is on call", ""))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, w.user)
	if err := w.sorter.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	w.refused(t, "made a guest since", id, "what they do themselves")
}

// What a person wrote of someone is theirs: an agent neither changes it nor
// drops it. What agents learned is only so much, and nothing of one who left.
func TestWhatAPersonWroteStays(t *testing.T) {
	w := newAboutWorld(t)
	raj := memory.Owner{Scope: memory.About, PersonID: w.raj.person}
	w.remember(t, raj, "prefers one message a day")
	for name, v := range map[string]Verdict{
		"replaced": said("s1", relationReplaces, "prefers many messages", "m1"),
		"dropped":  said("s1", relationCorrects, "", "m1"),
	} {
		text := "Raj likes many messages"
		if v.Text == "" {
			text = ""
		}
		id := w.tell(t, w.user, w.raj, text, true)
		w.answers(t, v)
		w.sort(t, id)
		w.refused(t, name, id, "a person wrote")
	}
	if got := w.known(t, w.raj); fmt.Sprint(got) != "[prefers one message a day]" {
		t.Errorf("known = %q, want what the person wrote", got)
	}

	for i := range memory.MaxAbout - 1 {
		w.remember(t, raj, fmt.Sprintf("knows thing %d", i))
	}
	id := w.tell(t, w.user, w.raj, "Raj knows one more", false)
	w.answers(t, said("s1", relationNew, "knows one more", ""))
	w.sort(t, id)
	w.refused(t, "one past the most", id, "20 things")

	id = w.tell(t, w.user, w.tom, "Tom is a lead", false)
	w.answers(t, said("s1", relationNew, "is a lead", ""))
	w.exec(t, `UPDATE chat_people SET left_at = now() WHERE id = $1`, w.tom.person)
	w.sort(t, id)
	w.refused(t, "one who left", id, "left the chat")

	// Nor by hand: what was known of them is on its way out.
	kept := w.count(t, `SELECT count(*) FROM memories WHERE person_id = $1`, w.tom.person)
	w.exec(t, `UPDATE chat_people SET left_at = NULL WHERE id = $1`, w.tom.person)
	line := w.remember(t, memory.Owner{Scope: memory.About, PersonID: w.tom.person}, "keeps the books")
	w.exec(t, `UPDATE chat_people SET left_at = now() WHERE id = $1`, w.tom.person)
	if _, err := memory.New(w.store).Edit(t.Context(), w.team, line, memory.Draft{Text: "x"}, w.user); kept != 0 || memory.KindOf(err) != memory.Conflict {
		t.Errorf("an edit of one who left = %v, want refused", err)
	}

	_, err := memory.New(w.store).Add(t.Context(), w.team, raj, memory.Draft{Text: "x", Always: true}, w.user)
	if memory.KindOf(err) != memory.Invalid {
		t.Errorf("an always line = %v, want refused", err)
	}
	var other uuid.UUID
	w.scan(t, &other, `INSERT INTO teams (name) VALUES ('other') RETURNING id`)
	if _, err := memory.New(w.store).Add(t.Context(), other, raj, memory.Draft{Text: "x"}, w.user); memory.KindOf(err) != memory.NotFound {
		t.Errorf("another team's write = %v, want not found", err)
	}
}

// Who said it is kept, and not who asked: they are who a person asks when it is
// wrong. They are asked again at the finish: gone, or a guest by then, nothing
// is kept.
func TestWhoSaidItIsKept(t *testing.T) {
	w := newAboutWorld(t)
	w.says(t, w.raj, "I approve payouts over 5,000 €")
	sorted := func(raj string) (uuid.UUID, Outcome) {
		t.Helper()
		id := w.tell(t, w.user, w.raj, "Raj approves payouts", false)
		w.answers(t, said(raj, relationNew, "approves payouts "+id.String()[:4], ""))
		o, err := w.sorter.Sort(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return id, o
	}
	finish := func(id uuid.UUID, o Outcome) {
		t.Helper()
		if err := w.sorter.Finish(t.Context(), id, o); err != nil {
			t.Fatal(err)
		}
	}
	id, o := sorted("s2")
	finish(id, o)
	if n := w.count(t, `SELECT count(*) FROM memories WHERE person_id = $1 AND created_by = $2`, w.raj.person, w.raj.user); n != 1 {
		t.Errorf("%d kept as Raj's word, want 1: %+v", n, w.finished(t, id))
	}

	w.says(t, w.tom, "Tom here")
	tom := w.tell(t, w.user, w.raj, "Raj is on call", false)
	w.exec(t, `UPDATE team_members SET role = 'member' WHERE user_id = $1`, w.tom.user)
	w.answers(t, said("s2", relationNew, "is on call", ""))
	o, err := w.sorter.Sort(t.Context(), tom)
	if err != nil {
		t.Fatal(err)
	}
	if o.SaidBy == nil || *o.SaidBy != w.tom.user {
		t.Fatalf("said by %v, want Tom", o.SaidBy)
	}
	w.exec(t, `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, w.tom.user)
	finish(tom, o)
	w.refused(t, "a speaker made a guest since", tom, "what they do themselves")

	// Tom spoke since, so he is the second read.
	id, o = sorted("s3")
	o.SaidBy = nil
	finish(id, o)
	w.refused(t, "nobody named", id, "nobody in the conversation")
	gone := uuid.New()
	id, o = sorted("s3")
	o.SaidBy = &gone
	finish(id, o)
	w.refused(t, "a speaker deleted since", id, "who said it is gone")
}

// A guest changes what they said of themselves, and not what a member said of
// them.
func TestAGuestChangesOnlyTheirOwnWord(t *testing.T) {
	w := newAboutWorld(t)
	tell := func(by uuid.UUID, v Verdict) uuid.UUID {
		t.Helper()
		id := w.tell(t, by, w.tom, "Tom does this", false)
		w.answers(t, v)
		w.sort(t, id)
		return id
	}
	tell(w.user, said("s1", relationNew, "reports to Raj", ""))
	w.refused(t, "a member's line", tell(w.tom.user, said("s1", relationReplaces, "reports to nobody", "m1")), "someone else said")
	tell(w.tom.user, said("s1", relationNew, "works mornings", ""))
	tell(w.tom.user, said("s1", relationReplaces, "works evenings", "m1"))
	if got := fmt.Sprint(w.known(t, w.tom)); got != "[reports to Raj works evenings]" {
		t.Errorf("known = %s, want the member's line, and their own as they changed it", got)
	}
}

// No way to reach someone is kept, whatever the model says of it, and nothing
// longer than fits beside a name.
func TestNoWayToReachSomeoneIsKept(t *testing.T) {
	w := newAboutWorld(t)
	for text, why := range map[string]string{
		"writes from raj@acme.test": "an email address", "is on +49 170 1234567": "a phone number", strings.Repeat("a", 201): "at most 200",
	} {
		id := w.tell(t, w.user, w.raj, "Raj has an address", false)
		w.answers(t, said("s1", relationNew, text, ""))
		w.sort(t, id)
		w.refused(t, text, id, why)
	}
	id := w.tell(t, w.user, w.raj, "write to raj@acme.test", false)
	w.sort(t, id)
	w.refused(t, "asked for", id, "an email address")
	if n := w.model.calls(); n != 3 {
		t.Errorf("the model was asked %d times, want not for the last", n)
	}
}

// Someone deleted takes what is known of them, and what was asked of them,
// and a finish meeting that deletion waits for it rather than deadlock.
func TestSomeoneDeletedTakesWhatIsKnown(t *testing.T) {
	w := newAboutWorld(t)
	w.remember(t, memory.Owner{Scope: memory.About, PersonID: w.raj.person}, "knows a thing")
	id := w.tell(t, w.user, w.raj, "Raj knows another", false)
	w.answers(t, said("s1", relationNew, "knows another", ""))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := w.raw.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM chat_people WHERE id = $1 FOR UPDATE`, w.raj.person); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- w.sorter.Finish(t.Context(), id, o) }()
	w.waitForRowWaiters(t, "chat_people", 1, "the finish waiting on who it is about")
	if _, err := tx.Exec(t.Context(), `DELETE FROM chat_people WHERE id = $1`, w.raj.person); err != nil {
		t.Fatalf("the deletion: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("the finish: %v", err)
	}
	if n := w.count(t, `SELECT (SELECT count(*) FROM memories WHERE scope = 'about') + (SELECT count(*) FROM memory_requests WHERE scope = 'about')`); n != 0 {
		t.Errorf("%d rows outlive them", n)
	}
	if o, err := w.sorter.Sort(t.Context(), id); err != nil || !o.Done {
		t.Errorf("sorting it again = %+v, %v; want done", o, err)
	}
}
