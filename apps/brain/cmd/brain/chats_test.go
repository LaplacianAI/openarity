package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// inChat puts someone in the conversation's group, written there or listed,
// and lets them in when letIn.
func (w *handWorld) inChat(t *testing.T, chat, ref, name, title string, bot, letIn bool) {
	t.Helper()
	w.exec(t, `INSERT INTO chats (team_id, channel_id, provider_ref) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, w.team, w.channel.ID, chat)
	w.exec(t, `INSERT INTO chat_people (chat_id, sender_ref, name, title, is_bot)
		SELECT id, $3, $4, $5, $6 FROM chats WHERE channel_id = $1 AND provider_ref = $2`, w.channel.ID, chat, ref, name, title, bot)
	if letIn {
		var user uuid.UUID
		if err := w.raw.QueryRow(t.Context(), `INSERT INTO users (issuer, subject, name) VALUES ('test', $1, $2) RETURNING id`,
			uuid.NewString(), "Account of "+name).Scan(&user); err != nil {
			t.Fatal(err)
		}
		w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, $2, $3)`, w.channel.ID, ref, user)
	}
}

func (w *handWorld) number(t *testing.T, sql string, args ...any) (n int) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func who(t gateway.Takers) []string {
	var out []string
	for _, p := range t.People {
		out = append(out, p.Name)
	}
	return out
}

// The list names who is in this chat and no other: those let in first, then
// those something is known of, then by name. A name that is only a number is a phone's, so it is
// no name; the channel's own bots are its agents; and one who left is gone.
func TestTheListNamesThePeopleOfThisChatAlone(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.inChat(t, "g-1", "1", "tom", "", false, false)
	w.inChat(t, "g-1", "2", "Raj", "Finance lead", false, true)
	w.inChat(t, "g-1", "3", "Asha", "", false, true)
	w.inChat(t, "g-1", "4", "+91 98765-43210", "", false, false)
	w.inChat(t, "g-1", "41", "+91 ••••• ••210", "", false, false)
	w.inChat(t, "g-1", "42", "Raj 9876543210", "", false, false)
	w.inChat(t, "g-1", "43", "919876543210", "", false, true)
	w.exec(t, `UPDATE users SET name = 'Nila' WHERE name = 'Account of 919876543210'`)
	w.inChat(t, "g-1", "5", "", "Nameless", false, false)
	w.inChat(t, "g-1", "10", "Aaron", "The boss", false, false)
	w.inChat(t, "g-1", "20", "தமிழ் 42", "", false, false)
	w.inChat(t, "g-1", "6", "Ledger the bot", "", true, false)
	w.exec(t, `UPDATE chat_people SET mention_ref = 'Acme_Ledger_Bot' WHERE sender_ref = '6'`)
	w.inChat(t, "g-1", "7", "Auditor", "", true, false)
	w.inChat(t, "g-1", "8", "Left", "Was here", false, false)
	w.exec(t, `UPDATE chat_people SET left_at = now() WHERE sender_ref = '8'`)
	w.inChat(t, "g-2", "9", "Elsewhere", "Another group's", false, true)

	got := w.takers(t, w.run, 10)
	if want := []string{"Raj", "Asha", "Nila", "Aaron", "Auditor", "tom", "தமிழ் 42"}; !slices.Equal(who(got), want) || got.PeopleTotal != 7 {
		t.Fatalf("people = %v of %d, want %v", who(got), got.PeopleTotal, want)
	}
	if got.People[0].Title != "Finance lead" || got.People[0].Bot || !got.People[4].Bot || got.People[0].Wrote {
		t.Errorf("people = %+v", got.People)
	}
	if !slices.Equal(names(got), []string{"ledger"}) {
		t.Errorf("agents = %v, want them as before", names(got))
	}
	two, err := w.decider.Takers(t.Context(), w.run, 10, 2)
	if err != nil || len(two.People) != 2 || two.PeopleTotal != 7 {
		t.Errorf("at most 2 = %+v, %v; want 2 of 7", two, err)
	}
	// The built-in orchestrator's run has no agent, and is told of none.
	w.exec(t, `UPDATE runs SET agent_id = NULL WHERE id = $1`, w.run)
	alone := w.takers(t, w.run, 10)
	if len(alone.Agents) != 0 || alone.Total != 0 || alone.Anyone || !slices.Equal(who(alone), who(got)) {
		t.Errorf("the orchestrator is told of %+v; want the same people and no agent", alone)
	}
	if ids, err := w.decider.TakerIDs(t.Context(), w.run); err != nil || len(ids) != 0 {
		t.Errorf("graph finds %v, %v that can take the orchestrator's work, want none", ids, err)
	}
	if h := w.post(t, w.run, 9, "@Raj ok?", "Raj"); !notified(h.Outcomes[0]) {
		t.Errorf("Raj, called on by the orchestrator = %+v, want notified", h.Outcomes)
	}
	if raj, why, err := w.decider.WhoIs(t.Context(), w.run, "Raj"); err != nil || why != "" || raj.ID == uuid.Nil {
		t.Errorf("Raj, to the orchestrator = %+v, %q, %v", raj, why, err)
	}
	if n := w.number(t, `SELECT count(*) FROM chats WHERE wanted AND provider_ref = 'g-1' AND bot_id = $1`, w.scoutBot); n != 1 {
		t.Error("the chat is not to be read again")
	}
}

// People are named where nothing is handed over, as mentioning one is no
// hand-over; but not in a direct chat, a custom webhook or to a delegate.
func TestWhereThePeopleOfAChatAreNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		sql  string
		want int
	}{
		"hand-overs off":   {`INSERT INTO team_settings (team_id, handovers) SELECT team_id, false FROM runs WHERE id = $1`, 1},
		"a direct chat":    {`UPDATE sessions SET kind = 'direct', user_id = r.user_id FROM runs r WHERE r.session_id = sessions.id AND r.id = $1`, 0},
		"a custom webhook": {`UPDATE channels SET provider = 'custom', default_agent_id = r.agent_id FROM runs r WHERE r.team_id = channels.team_id AND channels.provider = 'telegram' AND r.id = $1`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			w.inChat(t, "g-1", "2", "Raj", "", false, true)
			if tc.want == 0 && len(w.takers(t, w.run, 10).People) != 1 {
				t.Fatal("Raj was not there before")
			}
			w.exec(t, tc.sql, w.run)
			if got := w.takers(t, w.run, 10); len(got.People) != tc.want || len(got.Agents) != 0 {
				t.Errorf("takers = %+v, want %d people and no agents", got, tc.want)
			}
		})
	}
	w := newHandWorld(t, "group", true)
	w.inChat(t, "g-1", "2", "Raj", "", false, true)
	child := uuid.New()
	w.exec(t, `INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id, agent_name, input)
		VALUES ($1, $2, $3, $4, $4, 'c1', 1, $5, 'scout', 'look')`, child, w.team, w.session, w.run, w.scout)
	if got := w.takers(t, child, 10); len(got.People) != 0 {
		t.Errorf("a delegate is told of %v", who(got))
	}
}

func notified(o gateway.HandoverOutcome) bool { return o.State == gateway.OutcomeNotified && o.Person }

// A person named in hand_to is mentioned as the platform mentions them, and
// the agent told what becomes of it. It starts nothing.
func TestAPersonInHandToIsNotified(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.inChat(t, "g-1", "11", "Raj Kumar", "", false, true)
	w.inChat(t, "g-1", "12", "Tom", "", false, false)
	w.inChat(t, "g-1", "13", "Sam", "", false, true)
	w.inChat(t, "g-1", "14", "sam", "", false, true)
	w.inChat(t, "g-1", "15", "Ledger", "", false, true)
	w.inChat(t, "g-1", "16", "Auditor", "", true, false)
	w.exec(t, `UPDATE chat_people SET mention_ref = 'audit_bot' WHERE sender_ref = '16'`)
	w.inChat(t, "g-1", "17", "Mute", "", true, false)
	w.inChat(t, "g-2", "18", "Elsewhere", "", false, false)
	const raj, tom = "[Raj Kumar](tg://user?id=11)", "[Tom](tg://user?id=12)"
	const calls = "scout hears only"
	for i, tc := range []struct {
		text, name string
		notified   bool
		reason     string
		sent       string
	}{
		{"@Raj Kumar 7,200 €, ok?", "Raj Kumar", true, calls, raj + " 7,200 €, ok?"},
		{"7,200 €, ok?", "Raj Kumar", true, calls, raj + "\n\n7,200 €, ok?"},
		{"@raj kumar ok?", "@raj  kumar (person)", true, calls, "[raj  kumar](tg://user?id=11)\n\n@raj kumar ok?"},
		{"@Raj Kumar (person) ok?", "Raj Kumar (person)", true, calls, raj + " ok?"},
		{"ok?", "Account of Raj Kumar", true, calls, "[Account of Raj Kumar](tg://user?id=11)\n\nok?"},
		{"@Tom ok?", "Tom", true, "let them in first, and " + calls, tom + " ok?"},
		{"@Auditor ok?", "Auditor", true, "not read yet", "@audit_bot ok?"},
		{"@Mute ok?", "Mute", false, "only their name is written", "@Mute ok?"},
		{"@Sam ok?", "Sam", false, "two people are called", "@Sam ok?"},
		{"@Elsewhere ok?", "Elsewhere", false, "nor someone known to be in this chat", "@Elsewhere ok?"},
		// Marked, a name is the person's and never the agent's, in the text too.
		{"@Ledger ok?", "Ledger (person)", true, calls, "[Ledger](tg://user?id=15) ok?"},
		{"ok?", "Ledger (bot)", false, "no one known to be in this chat is called", "ok?"},
		{"ok?", "scout (person)", false, "no one known to be in this chat is called", "ok?"},
	} {
		h := w.post(t, w.run, int32(i+10), tc.text, tc.name) //nolint:gosec // a handful
		o := h.Outcomes[0]
		if o.State == gateway.OutcomePending || notified(o) != tc.notified || !strings.Contains(o.Reason, tc.reason) {
			t.Errorf("%q: outcome = %+v, want notified %t, %q", tc.name, o, tc.notified, tc.reason)
		}
		if h.Text != tc.sent {
			t.Errorf("%q: sent %q, want %q", tc.name, h.Text, tc.sent)
		}
	}
	if n := w.number(t, `SELECT (SELECT count(*) FROM handovers) + (SELECT count(*) FROM chains) + (SELECT count(*) FROM asked_people)`); n != 0 {
		t.Errorf("%d rows of hand-overs, chains and asks, want none", n)
	}
	// An agent wins over a person of its name, each person counts once, and a
	// chain that takes no more still lets a person be told.
	if h := w.post(t, w.run, 40, "@ledger take it", "ledger", "Raj Kumar", "Account of Raj Kumar"); len(h.Outcomes) != 2 ||
		h.Outcomes[0].State != gateway.OutcomePending || !notified(h.Outcomes[1]) {
		t.Errorf("handed = %+v, want ledger the agent, and Raj once", h.Outcomes)
	}
	// An agent named with a mark, before none could be, is still called on.
	w.exec(t, `UPDATE agents SET name = 'Old (bot)' WHERE id = $1`, w.agent)
	if h := w.post(t, w.run, 44, "@Old (bot) ok?", "Old (Bot)"); h.Outcomes[0].State != gateway.OutcomePending || h.Outcomes[0].To != "Old (bot)" || strings.Contains(h.Text, "@Old") {
		t.Errorf("handed = %+v, %q; want the agent so named", h.Outcomes, h.Text)
	}
	// One whose name only shows as a person's is not taken for them.
	w.exec(t, "UPDATE agents SET name = E'Ledger (person)\\u200b' WHERE id = $1", w.agent)
	if h := w.post(t, w.run, 45, "@Ledger ok?", "Ledger (person)"); !notified(h.Outcomes[0]) {
		t.Errorf("handed = %+v, want the person told", h.Outcomes)
	}
	w.exec(t, `UPDATE agents SET name = 'ledger' WHERE id = $1`, w.agent)
	// The agent and the person of one name, each marked as it is: the text's
	// name is the agent's, and the person is told all the same.
	if h := w.post(t, w.run, 43, "@ledger ok?", "ledger", "Ledger (person)"); len(h.Outcomes) != 2 || h.Outcomes[0].Person ||
		!notified(h.Outcomes[1]) || !strings.HasPrefix(h.Text, "[Ledger](tg://user?id=15)\n\n") {
		t.Errorf("handed = %+v, %q", h.Outcomes, h.Text)
	}
	w.exec(t, `UPDATE chains SET stopped_at = now()`)
	if h := w.post(t, w.run, 41, "@Raj Kumar ok?", "Raj Kumar"); !notified(h.Outcomes[0]) {
		t.Errorf("handed = %+v, want Raj told though the chain is over", h.Outcomes)
	}
	w.exec(t, `INSERT INTO team_settings (team_id, handovers) VALUES ($1, false)`, w.team)
	if h := w.post(t, w.run, 42, "@Raj Kumar @ledger ok?", "Raj Kumar", "ledger"); !notified(h.Outcomes[0]) || !strings.Contains(h.Outcomes[1].Reason, "off for this team") {
		t.Errorf("handed = %+v, want Raj told, and nothing handed to ledger, with hand-overs off", h.Outcomes)
	}
}

// Someone with an account on the channel who is not known to be in the chat
// may be: they are mentioned, but not said to be told. Once everyone in it is
// known, they are not there.
func TestAPersonNotSeenInTheChatIsMentionedAndNotSaidToBeTold(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `UPDATE users SET name = 'Priya' WHERE id = $1`, w.user)
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '555', $2)`, w.channel.ID, w.user)
	h := w.post(t, w.run, 2, "ok?", "Priya")
	if o := h.Outcomes[0]; o.State != gateway.OutcomeMentioned || !o.Person || !strings.Contains(o.Reason, "may not be notified, and scout hears only") || h.Text != "[Priya](tg://user?id=555)\n\nok?" {
		t.Errorf("handed = %+v, %q; want her mentioned, and nothing promised", o, h.Text)
	}
	w.inChat(t, "g-1", "2", "Raj", "", false, true)
	w.exec(t, `UPDATE chats SET read_all = true`)
	h = w.post(t, w.run, 3, "@Priya ok?", "Priya")
	if o := h.Outcomes[0]; o.State != gateway.OutcomeMentioned || !o.Person || o.Reason != "they are not in this chat" {
		t.Errorf("handed = %+v, want it said she is not there", o)
	}
	if h.Text != "[Priya](tg://user?id=555) ok?" {
		t.Errorf("sent %q, want her name written as her mention", h.Text)
	}
	// A stranger there who goes by her name may have taken it: neither is told.
	w.inChat(t, "g-1", "556", "Priya", "", false, false)
	if h = w.post(t, w.run, 4, "@Priya ok?", "Priya"); !strings.Contains(h.Outcomes[0].Reason, "two people are called") || h.Text != "@Priya ok?" {
		t.Errorf("handed = %+v, %q; want neither Priya", h.Outcomes, h.Text)
	}
	// Another of her name who is there and let in is the one meant.
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) SELECT $1, '556', user_id FROM channel_senders WHERE sender_ref = '2'`, w.channel.ID)
	if h = w.post(t, w.run, 5, "@Priya ok?", "Priya"); !notified(h.Outcomes[0]) || h.Text != "[Priya](tg://user?id=556) ok?" {
		t.Errorf("handed = %+v, %q; want the Priya in the chat", h.Outcomes, h.Text)
	}
	// Two of one name, neither there, are not said to be.
	w.exec(t, `UPDATE chat_people SET left_at = now()`)
	w.exec(t, `UPDATE users SET name = 'priya' WHERE id = (SELECT user_id FROM channel_senders WHERE sender_ref = '2')`)
	if h = w.post(t, w.run, 6, "@Priya ok?", "Priya"); h.Outcomes[0].Reason != `two people are called "Priya", so neither was told` {
		t.Errorf("handed = %+v, want neither Priya, and neither said to be here", h.Outcomes)
	}
}

// One who takes the name of someone's account gets no mention of theirs, and
// neither does the account, seen in the chat or not, however it is spelled.
func TestTakingSomeonesNameRedirectsNothing(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, "UPDATE users SET name = E'Priya\\u200b  Shah' WHERE id = $1", w.user)
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '555', $2)`, w.channel.ID, w.user)
	w.inChat(t, "g-1", "2", "Raj", "", false, true)
	for i, name := range []string{"Priya Shah", "Account of Raj"} {
		w.inChat(t, "g-1", "66"+strconv.Itoa(i), name, "", false, false)
		h := w.post(t, w.run, int32(i+2), "@"+name+" ok?", name) //nolint:gosec // two
		if o := h.Outcomes[0]; o.State != gateway.OutcomeMentioned || !strings.Contains(o.Reason, "two people are called") || h.Text != "@"+name+" ok?" {
			t.Errorf("%s: handed = %+v, %q; want neither of the two called", name, o, h.Text)
		}
	}
}

// What a stop tells the chat names its person as a message's writer is named:
// by the name the stop gives or their account's, and only where it is a name.
func TestAStopIsNeverByAnEmailOrANumber(t *testing.T) {
	w := newHandWorld(t, "group", true)
	for _, tc := range []struct{ account, given, want string }{
		{"Priya", "", "Priya"},
		{"Priya", "Pri", "Pri"},
		{"Priya", "priya@acme.example", "Priya"},
		{"Priya", "+91 98765 43210", "Priya"},
		{"priya@acme.example", "", "someone in the team"},
		{"+91 98765 43210", "919876543210", "someone in the team"},
		{"", "sign-in-id", "someone in the team"},
		{"", "Priya\nShah", "Priya Shah"},
	} {
		w.exec(t, `UPDATE users SET name = nullif($2, ''), subject = 'sign-in-id', email = 'priya@acme.example' WHERE id = $1`, w.user, tc.account)
		w.exec(t, `UPDATE runs SET status = 'cancelled', finished_at = now()`)
		run := w.scoutRun(t)
		w.post(t, run, 2, "@ledger take it", "ledger")
		if _, err := w.store.StopRunChain(t.Context(), run, &w.user, tc.given); err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		var line string
		if err := w.raw.QueryRow(t.Context(), `DELETE FROM replies WHERE kind = 'chain' RETURNING text`).Scan(&line); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(line, "Stopped by "+tc.want+": ") {
			t.Errorf("%+v: the chat is told %q", tc, line)
		}
	}
}

// Names of hand_to that name nobody are one refusal however each is spelled,
// and past the most looked up the rest are refused unread.
func TestManyNamesOfNobodyAreRefusedOnceAndNotAllLookedUp(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		SELECT $1, n, 'test/model', 1024, 'react', 5 FROM unnest(ARRAY[E'Twin\u200b', E'Twin\u200c']) n`, w.team)
	h := w.post(t, w.run, 2, "ok?", "Twin", "tw\u200bin", "nobody", "NO\u200bBODY", "ledger")
	if len(h.Outcomes) != 3 || !strings.Contains(h.Outcomes[0].Reason, "more than one agent") || h.Outcomes[2].State != gateway.OutcomePending {
		t.Errorf("handed = %+v, want one refusal a name, and ledger handed to", h.Outcomes)
	}
	w.inChat(t, "g-1", "2", "Raj", "", false, true)
	names := make([]string, 0, gateway.MaxMentionNames+1)
	for i := range gateway.MaxMentionNames {
		names = append(names, "nobody"+strconv.Itoa(i))
	}
	h = w.post(t, w.run, 3, "ok? @Raj", append(names, "Raj")...)
	if len(h.Outcomes) != len(names)+1 || !strings.Contains(h.Outcomes[len(names)].Reason, "20 names looked up at most") || h.Outcomes[len(names)].Person {
		t.Errorf("handed = %+v, want every name answered, and Raj not looked up", h.Outcomes)
	}
	if strings.Contains(h.Text, "tg://") {
		t.Errorf("text = %q, want a name past the most looked up left as written there too", h.Text)
	}

	// An agent after as many spellings of nobody is told the same, not that it
	// is no agent, nor that a post calls on three.
	spelled := make([]string, 0, gateway.MaxMentionNames+1)
	for i := range gateway.MaxMentionNames {
		spelled = append(spelled, "no"+strings.Repeat("\u200b", i)+"body")
	}
	h = w.post(t, w.run, 4, "ok?", append(spelled, "ledger")...)
	if len(h.Outcomes) != 2 || h.Outcomes[1].To != "ledger" || !strings.Contains(h.Outcomes[1].Reason, "came after them") {
		t.Errorf("handed = %+v, want one refusal of nobody, and ledger said not to be looked up", h.Outcomes)
	}
}

// slackSays is one message in the thread slackOpens began, as Slack sends it
// to both apps, Ledger's first.
func (w *newThreadWorld) slackSays(t *testing.T, user, text string, at time.Time) {
	t.Helper()
	ts := fmt.Sprintf("%d.%06d", at.Unix(), at.Nanosecond()/1000)
	extra := `"ts":"` + ts + `","thread_ts":"1797964172.104279","user_profile":{"display_name":"Raj"}`
	w.hook(t, w.bot, "ledger", slackEvent("U0LEDGER1", user, text, extra))
	w.hook(t, w.scoutBot, "scout", slackEvent("U0SCOUT01", user, text, extra))
}

// The person an agent asked in a Slack thread answers it without naming it:
// that agent alone, once, with the next message after it, within a day.
func TestAnAskedPersonAnswersInTheThreadWithoutNamingTheAgent(t *testing.T) {
	const raj = "U0RAJ0001"
	ask := func(t *testing.T) (*newThreadWorld, func() int) {
		w := newNewThreadWorld(t, "slack")
		w.platform.body = inTheChannel
		w.slackOpens(t, true)
		w.inChat(t, "C0FINANCE", raj, "Raj", "", false, true)
		w.exec(t, `INSERT INTO team_members (team_id, user_id, role) SELECT $1, user_id, 'member' FROM channel_senders WHERE sender_ref = $2`, w.team, raj)
		run := w.theRun(t)
		h := w.post(t, run, 3, "@Raj 7,200 €, ok?", "Raj")
		w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, event_seq, status, sent_at)
			SELECT r.team_id, r.id, r.session_id, s.channel_id, 'event', 'ok?', 3, 'sent', now() FROM runs r JOIN sessions s ON s.id = r.session_id WHERE r.id = $1`, run)
		if !notified(h.Outcomes[0]) || h.Outcomes[0].Reason != "" || h.Text != "<@"+raj+"> 7,200 €, ok?" {
			t.Fatalf("handed = %+v, %q", h.Outcomes, h.Text)
		}
		// Scout's run ends, so an answer starts another.
		w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now()`)
		return w, func() int { return w.number(t, `SELECT count(*) FROM runs WHERE agent_id = $1`, w.scout) - 1 }
	}
	soon := func(after time.Duration) time.Time { return time.Now().Add(time.Second + after) }

	w, answered := ask(t)
	w.slackSays(t, "U0OTHER01", "hello", soon(0))
	if answered() != 0 {
		t.Fatal("someone else's message was an answer")
	}
	w.slackSays(t, raj, "yes, go ahead", soon(0))
	if answered() != 1 || w.number(t, `SELECT count(*) FROM runs WHERE agent_id = $1`, w.agent) != 0 {
		t.Fatalf("Raj's yes started %d of Scout's runs, want one, and none of Ledger's", answered())
	}
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now()`)
	w.slackSays(t, raj, "and lunch?", soon(time.Second))
	if answered() != 1 {
		t.Error("Raj's second message was an answer too")
	}

	for name, say := range map[string]func(w *newThreadWorld){
		"written before the ask": func(w *newThreadWorld) { w.slackSays(t, raj, "hi", time.Now().Add(-time.Minute)) },
		"over a day later":       func(w *newThreadWorld) { w.slackSays(t, raj, "yes", soon(24*time.Hour)) },
		"to someone else": func(w *newThreadWorld) {
			w.slackSays(t, raj, "<@U0PRIYA01> can you check?", soon(0))
			w.slackSays(t, raj, "yes", soon(time.Second))
		},
		"not sent yet": func(w *newThreadWorld) {
			w.exec(t, `UPDATE replies SET status = 'pending', sent_at = NULL WHERE event_seq = 3`)
			w.slackSays(t, raj, "hi", soon(0))
		},
		"never sent": func(w *newThreadWorld) {
			w.exec(t, `UPDATE replies SET status = 'failed', sent_at = NULL, last_error = 'x' WHERE event_seq = 3`)
			w.slackSays(t, raj, "hi", soon(0))
		},
		"never queued": func(w *newThreadWorld) {
			w.exec(t, `DELETE FROM replies WHERE event_seq = 3`)
			w.slackSays(t, raj, "hi", soon(0))
		},
		"to another agent": func(w *newThreadWorld) { w.slackSays(t, raj, "<@U0LEDGER1> is this right?", soon(0)) },
	} {
		w, answered := ask(t)
		say(w)
		if answered() != 0 {
			t.Errorf("%s: it was Scout's answer", name)
		}
		if name == "written before the ask" {
			w.slackSays(t, raj, "yes", soon(0))
			if answered() != 1 {
				t.Errorf("%s: it spent the ask", name)
			}
		}
	}

	// A question part of which was sent was read; and one asked again that
	// never went out takes nothing from the first.
	w, answered = ask(t)
	w.exec(t, `UPDATE replies SET status = 'failed', sent_at = NULL, last_error = 'x', parts_sent = 1 WHERE event_seq = 3`)
	w.exec(t, `INSERT INTO asked_people (session_id, bot_id, sender_ref, run_id, event_seq) SELECT session_id, bot_id, sender_ref, run_id, 9 FROM asked_people`)
	w.slackSays(t, raj, "yes", soon(0))
	if answered() != 1 {
		t.Errorf("their answer to what was sent started %d runs, want one", answered())
	}

	// One nobody let in is asked too: they wait to be, rather than vanish, and
	// answer once they are.
	w, answered = ask(t)
	user := uuid.UUID{}
	if err := w.raw.QueryRow(t.Context(), `DELETE FROM channel_senders WHERE sender_ref = $1 RETURNING user_id`, raj).Scan(&user); err != nil {
		t.Fatal(err)
	}
	w.slackSays(t, raj, "yes", soon(0))
	if n := w.number(t, `SELECT count(*) FROM pending_senders WHERE sender_ref = $1`, raj); n != 1 {
		t.Error("the stranger asked is not waiting to be let in")
	}
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, $2, $3)`, w.channel.ID, raj, user)
	w.slackSays(t, raj, "yes, again", soon(time.Second))
	if answered() != 1 {
		t.Errorf("let in, their answer started %d runs, want one", answered())
	}
}

// Whoever writes in a chat is in it, once, whichever thread they write in;
// back when they had left; and no one new past the most kept.
func TestWhoeverWritesIsKeptOfTheirChat(t *testing.T) {
	w := newHandWorld(t, "group", true)
	see := func(ref, name string, most int32) {
		t.Helper()
		if err := w.store.SeeChatPerson(t.Context(), db.SeeChatPersonParams{
			TeamID: w.team, ChannelID: w.channel.ID, Chat: "g-1", SenderRef: ref, Name: name, MaxPeople: most,
		}); err != nil {
			t.Fatal(err)
		}
	}
	see("1", "Raj", 2)
	see("1", "", 2)
	see("2", "Tom", 2)
	see("3", "Third", 2)
	w.exec(t, `UPDATE chat_people SET left_at = now() WHERE sender_ref = '1'`)
	see("1", "Raj K", 2)
	if got := w.takers(t, w.run, 10); !slices.Equal(who(got), []string{"Raj K", "Tom"}) || !got.People[0].Wrote {
		t.Errorf("people = %+v, want Raj K back, and nobody past the most", got.People)
	}
	before := w.number(t, `SELECT xmin::text::bigint::int FROM chat_people WHERE sender_ref = '2'`)
	see("2", "Tom", 2)
	if after := w.number(t, `SELECT xmin::text::bigint::int FROM chat_people WHERE sender_ref = '2'`); after != before {
		t.Error("a message that says nothing new of its writer wrote their row again")
	}
}

// A chat is read when an agent works there, by one reader, again a day after;
// and what a list says is kept beside what is known.
func TestAChatsReadIsTakenOnceAndKept(t *testing.T) {
	w := newHandWorld(t, "group", true)
	q := w.store
	claim := func(providers ...string) (db.ClaimChatReadRow, bool) {
		t.Helper()
		c, err := q.ClaimChatRead(t.Context(), db.ClaimChatReadParams{Providers: providers})
		return c, err == nil
	}
	if _, ok := claim("telegram"); ok {
		t.Fatal("a chat no agent works in was read")
	}
	w.takers(t, w.run, 10)
	if _, ok := claim("slack"); ok {
		t.Error("read by a reader of another platform")
	}
	if c, err := q.ClaimChatRead(t.Context(), db.ClaimChatReadParams{Providers: []string{"telegram"}, Channels: []uuid.UUID{}}); err == nil {
		t.Errorf("a reader that holds nothing took %+v", c)
	}
	w.exec(t, `UPDATE teams SET deleted_at = now() WHERE id = $1`, w.team)
	if _, ok := claim("telegram"); ok {
		t.Error("a deleted team's chat was read")
	}
	w.exec(t, `UPDATE teams SET deleted_at = NULL WHERE id = $1`, w.team)
	c, ok := claim("telegram")
	if !ok || c.ProviderRef != "g-1" || c.BotID == nil || *c.BotID != w.scoutBot || c.Provider != "telegram" {
		t.Fatalf("claimed %+v, %t", c, ok)
	}
	if _, ok := claim("telegram"); ok {
		t.Error("two readers took one chat")
	}

	save := func(everyone bool, people ...gateway.ChatPerson) {
		t.Helper()
		arg := db.SaveChatMembersParams{ChatID: c.ID, Everyone: everyone}
		for _, p := range people {
			arg.Refs, arg.MentionRefs, arg.Names = append(arg.Refs, p.Ref), append(arg.MentionRefs, p.MentionRef), append(arg.Names, p.Name)
			arg.Titles, arg.Bots, arg.Named = append(arg.Titles, p.Title), append(arg.Bots, p.Bot), append(arg.Named, p.Named)
		}
		if err := q.SaveChatMembers(t.Context(), arg); err != nil {
			t.Fatal(err)
		}
	}
	list := func() []string { t.Helper(); return who(w.takers(t, w.run, 10)) }
	save(true, gateway.ChatPerson{Ref: "1", Name: "Raj", Title: "Lead", Named: true}, gateway.ChatPerson{Ref: "2", Name: "Tom", Named: true})
	save(false, gateway.ChatPerson{Ref: "1"}, gateway.ChatPerson{Ref: "3"})
	if got := list(); !slices.Equal(got, []string{"Raj", "Tom"}) {
		t.Errorf("people = %v, want a list of some to have nobody leave, and to unname nobody", got)
	}
	if raj := w.takers(t, w.run, 10).People[0]; raj.Title != "Lead" {
		t.Errorf("Raj = %+v, want a list that names nobody to leave their title", raj)
	}
	if refs, err := q.ChatPeopleToName(t.Context(), db.ChatPeopleToNameParams{ChatID: c.ID, MaxRows: 5}); err != nil || !slices.Equal(refs, []string{"3"}) {
		t.Errorf("to name = %v, %v; want the one with no name", refs, err)
	}
	if err := q.NameChatPerson(t.Context(), db.NameChatPersonParams{ChatID: c.ID, SenderRef: "3", Name: "Una", IsBot: true}); err != nil {
		t.Fatal(err)
	}
	save(true, gateway.ChatPerson{Ref: "1"}, gateway.ChatPerson{Ref: "3"})
	if got := list(); !slices.Equal(got, []string{"Raj", "Una"}) {
		t.Errorf("people = %v, want Tom to have left", got)
	}

	// One the platform would not name is left for a day; and an account no
	// longer in use stays gone though a list still has it, until it writes.
	save(false, gateway.ChatPerson{Ref: "4"})
	toName := func() []string {
		t.Helper()
		refs, err := q.ChatPeopleToName(t.Context(), db.ChatPeopleToNameParams{ChatID: c.ID, MaxRows: 5})
		if err != nil {
			t.Fatal(err)
		}
		return refs
	}
	if err := q.LeaveChatPersonUnnamed(t.Context(), db.LeaveChatPersonUnnamedParams{ChatID: c.ID, SenderRef: "4"}); err != nil {
		t.Fatal(err)
	}
	if refs := toName(); len(refs) != 0 {
		t.Errorf("to name = %v, want the one refused left for a day", refs)
	}
	w.exec(t, `UPDATE chat_people SET unnamed_at = now() - interval '25 hours' WHERE sender_ref = '4'`)
	if refs := toName(); !slices.Equal(refs, []string{"4"}) {
		t.Errorf("to name = %v, want the one refused a day ago", refs)
	}
	if err := q.NameChatPerson(t.Context(), db.NameChatPersonParams{ChatID: c.ID, SenderRef: "4", Name: "Zoe", Gone: true}); err != nil {
		t.Fatal(err)
	}
	save(true, gateway.ChatPerson{Ref: "1"}, gateway.ChatPerson{Ref: "3"}, gateway.ChatPerson{Ref: "4"})
	if got := list(); !slices.Equal(got, []string{"Raj", "Una"}) {
		t.Errorf("people = %v, want a deactivated account to stay gone", got)
	}
	if err := q.SeeChatPerson(t.Context(), db.SeeChatPersonParams{TeamID: w.team, ChannelID: w.channel.ID, Chat: "g-1", SenderRef: "4", MaxPeople: 9}); err != nil {
		t.Fatal(err)
	}
	// In use again, they come and go with the list as anyone does.
	save(true, gateway.ChatPerson{Ref: "1"}, gateway.ChatPerson{Ref: "3"})
	save(true, gateway.ChatPerson{Ref: "1"}, gateway.ChatPerson{Ref: "3"}, gateway.ChatPerson{Ref: "4"})
	if got := list(); !slices.Equal(got, []string{"Raj", "Una", "Zoe"}) {
		t.Errorf("people = %v, want the one who wrote back", got)
	}

	// What the chat is called, and what its app lacks, are as the last read
	// that learned them left them.
	kept := func() (out string) {
		t.Helper()
		if err := w.raw.QueryRow(t.Context(), `SELECT name || ' ' || missing_scopes::text FROM chats WHERE id = $1`, c.ID).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	finish := func(name *string, missing []string) {
		t.Helper()
		if err := q.FinishChatRead(t.Context(), db.FinishChatReadParams{
			ID: c.ID, WaitSeconds: 86400, Everyone: pgtype.Bool{Bool: true, Valid: true}, Name: name, MissingScopes: missing,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if !c.NameDue {
		t.Error("the name of a chat never read is not asked")
	}
	for _, step := range []struct {
		name    *string
		missing []string
		want    string
	}{
		{nil, []string{"users:read"}, " {users:read}"},
		{new("Finance"), nil, "Finance {users:read}"},
		{nil, []string{}, "Finance {}"},
	} {
		if finish(step.name, step.missing); kept() != step.want {
			t.Errorf("after %v, %v the chat is %q, want %q", step.name, step.missing, kept(), step.want)
		}
	}
	// What one read finds the app lacks is so of its bot's other chats that
	// were refused, and of no other bot's.
	w.exec(t, `INSERT INTO chats (team_id, channel_id, provider_ref, bot_id, missing_scopes)
		SELECT $1, $2, 'other-' || n, CASE WHEN n < 3 THEN $3::uuid END, CASE WHEN n > 1 THEN '{groups:read,users:read}'::text[] ELSE '{}' END FROM generate_series(1, 3) n`, w.team, w.channel.ID, w.scoutBot)
	lacks := func(scopes []string, want string) {
		t.Helper()
		if err := q.ScopesMissing(t.Context(), db.ScopesMissingParams{BotID: w.scoutBot, MissingScopes: scopes}); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := w.raw.QueryRow(t.Context(), `SELECT string_agg(missing_scopes::text, ' ' ORDER BY provider_ref) FROM chats WHERE provider_ref LIKE 'other-%'`).Scan(&got); err != nil || got != want {
			t.Errorf("after %v the others lack %s, %v; want %s", scopes, got, err, want)
		}
	}
	lacks([]string{"groups:read"}, "{} {groups:read} {groups:read,users:read}")
	bots, err := q.ListChannelBots(t.Context(), db.ListChannelBotsParams{ChannelID: w.channel.ID, TeamID: w.team, PageSize: 9})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bots {
		if want := map[bool][]string{true: {"groups:read"}, false: {}}[b.Bot.ID == w.scoutBot]; !slices.Equal(b.MissingScopes, want) {
			t.Errorf("%s lacks %v, want %v", b.Bot.Name, b.MissingScopes, want)
		}
	}
	// One it could read is no word on them: its own that were refused are read
	// again, and say so themselves.
	if err := q.WantRefusedChats(t.Context(), w.scoutBot); err != nil {
		t.Fatal(err)
	}
	var again string
	if err := w.raw.QueryRow(t.Context(), `SELECT string_agg(provider_ref || missing_scopes::text, ' ') FROM chats WHERE wanted AND provider_ref LIKE 'other-%'`).Scan(&again); err != nil || again != "other-2{groups:read}" {
		t.Errorf("read again: %q, %v; want the bot's one refused chat, still lacking", again, err)
	}
	w.exec(t, `DELETE FROM chats WHERE provider_ref LIKE 'other-%'`)
	if w.number(t, `SELECT count(*) FROM chats WHERE name_read_at IS NOT NULL`) != 1 {
		t.Error("when the name was read is not kept")
	}
	list()
	if _, ok := claim("telegram"); ok || w.number(t, `SELECT count(*) FROM chats WHERE wanted OR NOT read_all OR read_at IS NULL`) != 0 {
		t.Error("a chat read today is to be read again")
	}
	w.exec(t, `UPDATE chats SET next_read = now()`)
	list()
	if c, ok := claim("telegram"); !ok || c.NameDue {
		t.Errorf("claimed %+v, %t; want a chat due, its name just read", c, ok)
	}
	w.exec(t, `UPDATE chats SET name_read_at = now() - interval '1 day'`)
	finish(nil, nil) // Read again, but not what it is called.
	w.exec(t, `UPDATE chats SET next_read = now()`)
	list()
	if c, ok := claim("telegram"); !ok || !c.NameDue {
		t.Errorf("claimed %+v, %t; want the name asked again until it is read", c, ok)
	}

	w.exec(t, `UPDATE chat_people SET left_at = now() - interval '89 days' WHERE sender_ref = '2'`)
	w.exec(t, `UPDATE chat_people SET left_at = now() - interval '91 days' WHERE sender_ref = '3'`)
	if n, err := q.ForgetLeftPeople(t.Context()); err != nil || n != 1 {
		t.Errorf("forgot %d, %v; want the one who left 90 days ago", n, err)
	}
	w.exec(t, `INSERT INTO asked_people (session_id, bot_id, sender_ref, run_id, event_seq, asked_at)
		SELECT $1, b.id, '2', $2, d, now() - make_interval(days => d, hours => 1) FROM bots b, generate_series(1, 8) d WHERE b.id = $3`, w.session, w.run, w.scoutBot)
	if n, err := q.ForgetAsks(t.Context()); err != nil || n != 2 {
		t.Errorf("forgot %d asks, %v; want those over 7 days old", n, err)
	}
	w.exec(t, `DELETE FROM channels WHERE id = $1`, w.channel.ID)
	if n := w.number(t, `SELECT (SELECT count(*) FROM chats) + (SELECT count(*) FROM chat_people)`); n != 0 {
		t.Errorf("%s rows outlive their channel", strconv.Itoa(n))
	}
}

// Slack names nobody in what it sends. Whoever wrote is known as the list of
// who is here has them, so an agent can call on them by it: by the name this
// chat has, no other chat's, else their account's.
func TestASlackMessageSaysWhoWroteIt(t *testing.T) {
	const raj, priya = "U0RAJ0001", "U0PRIYA01"
	w := newNewThreadWorld(t, "slack")
	w.platform.body = inTheChannel
	w.inChat(t, "C0FINANCE", raj, "", "", false, true)
	w.exec(t, `UPDATE users SET name = 'Raj Kumar' WHERE name = 'Account of '`)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) SELECT $1, user_id, 'member' FROM channel_senders WHERE sender_ref = $2`, w.team, raj)
	w.inChat(t, "C0OTHER", priya, "Another chat's name", "", false, false)
	at := time.Now()
	say := func(text string) (input, speaker string) {
		t.Helper()
		at = at.Add(time.Second)
		extra := fmt.Sprintf(`"ts":"%d.%06d"`, at.Unix(), at.Nanosecond()/1000)
		w.hook(t, w.scoutBot, "scout", slackEvent("U0SCOUT01", raj, text, extra))
		var run uuid.UUID
		if err := w.raw.QueryRow(t.Context(), `SELECT id, input FROM runs ORDER BY created_at DESC, id LIMIT 1`).Scan(&run, &input); err != nil {
			t.Fatal(err)
		}
		var message uuid.UUID
		if err := w.raw.QueryRow(t.Context(), `SELECT message_id FROM runs WHERE id = $1`, run).Scan(&message); err != nil {
			t.Fatal(err)
		}
		from, err := w.store.MessageSpeaker(t.Context(), message)
		if err != nil {
			t.Fatal(err)
		}
		speaker = from.Speaker()
		// Scout is always mentioned, and knows the name is its own; Ledger's
		// bot only when it is.
		if got := mention.Called(from.Mentions, w.scoutBot); got != "@scout" {
			t.Errorf("%q calls scout %q, want @scout", text, got)
		}
		if got, want := mention.Called(from.Mentions, w.bot) != "", strings.Contains(text, "U0LEDGER1"); got != want {
			t.Errorf("%q calls ledger: %v, want %v", text, got, want)
		}
		if n := w.number(t, `SELECT count(*) FROM messages m JOIN runs r ON r.message_id = m.id WHERE r.id = $1 AND m.sender_name = $2`, run, from.Name); n != 1 {
			t.Errorf("the message is not kept with the name %q", speaker)
		}
		if h := w.post(t, run, 3, "ok?", speaker); from.Name != "" && (!notified(h.Outcomes[0]) || h.Text != "<@"+raj+">\n\nok?") {
			t.Errorf("%q called on = %+v, %q; want whoever wrote told", speaker, h.Outcomes, h.Text)
		}
		return input, speaker
	}
	if input, who := say("<@U0SCOUT01> ask <@U0PRIYA01> with <@U0LEDGER1>"); who != "Raj Kumar" || input != "@scout ask someone with @ledger" {
		t.Errorf("read %q from %q, want Raj by their account, and no name from another chat", input, who)
	}
	w.exec(t, `UPDATE chat_people SET name = 'Raj' WHERE sender_ref = $1`, raj)
	w.inChat(t, "C0FINANCE", priya, "Priya", "", false, false)
	if input, who := say("<@U0SCOUT01> ask <@U0PRIYA01>"); who != "Raj" || input != "@scout ask @Priya" {
		t.Errorf("read %q from %q, want both by this chat's names", input, who)
	}
	w.exec(t, `UPDATE chat_people SET name = 'Ledger' WHERE sender_ref = $1`, priya)
	if input, _ := say("<@U0SCOUT01> ask <@U0PRIYA01>, not <@U0LEDGER1>"); input != "@scout ask @Ledger (person), not @ledger" {
		t.Errorf("read %q, want the person told apart from the agent", input)
	}
	w.exec(t, `UPDATE chat_people SET name = 'Priya' WHERE sender_ref = $1`, priya)
	w.exec(t, `UPDATE chat_people SET name = 'ledger' WHERE sender_ref = $1`, raj)
	if _, who := say("<@U0SCOUT01> it was me"); who != "ledger (person)" {
		t.Errorf("one with an agent's name is %q, want them told apart from it", who)
	}
	w.exec(t, `UPDATE chat_people SET name = 'Raj' WHERE sender_ref = $1`, raj)
	w.exec(t, `UPDATE chat_people SET name = '' WHERE sender_ref = $1`, raj)
	w.exec(t, `UPDATE users SET name = $1, issuer = 'openarity:channel', subject = $2 WHERE name = 'Raj Kumar'`, raj, w.channel.ID.String()+":"+raj)
	if _, who := say("<@U0SCOUT01> and me?"); who != "someone" {
		t.Errorf("a guest with no name is %q, want someone, not their Slack id", who)
	}
	w.exec(t, `UPDATE chat_people SET name = 'Raj' WHERE sender_ref = $1`, raj)
	if got := who(w.takers(t, w.runs.ids[len(w.runs.ids)-1], 10)); !slices.Contains(got, "Raj") {
		t.Errorf("the list has %v, want Raj by the same name", got)
	}
}

// knows keeps text of someone in a chat, as learning does.
func (w *handWorld) knows(t *testing.T, chat, ref, text string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `INSERT INTO memories (team_id, scope, person_id, text, source)
		SELECT $1, 'about', p.id, $4, 'run' FROM chat_people p JOIN chats c ON c.id = p.chat_id
		WHERE c.provider_ref = $2 AND p.sender_ref = $3 RETURNING id`, w.team, chat, ref, text).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// What was learned of someone is beside them in the list of the chat it was
// said in, and of no other; not once it ended or was dropped, nor with memory
// off. It goes with them.
func TestWhatWasLearnedIsInItsOwnChatsList(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.inChat(t, "g-1", "1", "Zoe", "", false, false)
	w.inChat(t, "g-1", "2", "Asha", "", false, false)
	w.inChat(t, "g-2", "2", "Asha", "", false, false)
	w.knows(t, "g-1", "1", "keeps the books")
	w.exec(t, `UPDATE memories SET created_at = now() - interval '1 hour'`)
	w.knows(t, "g-1", "1", "works mornings")
	w.knows(t, "g-2", "2", "a secret of another group")
	w.exec(t, `UPDATE memories SET valid_until = '2020-01-01' WHERE id = $1`, w.knows(t, "g-1", "1", "was on leave"))
	w.exec(t, `UPDATE memories SET status = 'dropped' WHERE id = $1`, w.knows(t, "g-1", "1", "was wrong"))

	got := w.takers(t, w.run, 10).People
	if len(got) != 2 || got[0].Name != "Zoe" || !slices.Equal(got[0].Known, []gateway.Known{{Text: "works mornings"}, {Text: "keeps the books"}}) || len(got[1].Known) != 0 {
		t.Errorf("people = %+v, want Zoe first with what is known, the newest first, and nothing of Asha", got)
	}
	// What they said of themselves is theirs, and no one else's.
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '1', $2)`, w.channel.ID, w.user)
	w.exec(t, `UPDATE memories SET said_of_self = true WHERE text = 'keeps the books'`)
	if got := w.takers(t, w.run, 10).People[0].Known; !slices.Equal(got, []gateway.Known{{Text: "works mornings"}, {Text: "keeps the books", Own: true}}) {
		t.Errorf("known = %+v, want what they said marked", got)
	}
	w.exec(t, `DELETE FROM channel_senders WHERE sender_ref = '1'`)
	w.exec(t, `INSERT INTO team_settings (team_id, memory) VALUES ($1, false)`, w.team)
	off := w.takers(t, w.run, 10).People
	if len(off) != 2 || off[0].Name != "Asha" || len(off[0].Known)+len(off[1].Known) != 0 {
		t.Errorf("with memory off the list is %+v, want nothing known, nor whom something is known of put first", off)
	}
	w.exec(t, `UPDATE chat_people SET left_at = now() - interval '91 days' WHERE sender_ref = '1'`)
	if _, err := w.store.ForgetLeftPeople(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := w.number(t, `SELECT count(*) FROM memories WHERE scope = 'about'`); n != 1 {
		t.Errorf("%d memories left, want only the other chat's", n)
	}
}

// A name in about is read as one in hand_to: one person or other bot known to
// be in this chat, and of anyone else it is said why.
func TestWhoANameInAboutIs(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.inChat(t, "g-1", "11", "Raj Kumar", "", false, true)
	w.inChat(t, "g-1", "12", "Tom", "", false, false)
	w.inChat(t, "g-1", "13", "Sam", "", false, true)
	w.inChat(t, "g-1", "14", "sam", "", false, true)
	w.inChat(t, "g-1", "15", "Ledger", "", false, true)
	w.inChat(t, "g-1", "16", "Auditor", "", true, false)
	w.inChat(t, "g-2", "17", "Elsewhere", "", false, false)
	w.exec(t, `UPDATE users SET name = 'Priya' WHERE id = $1`, w.user)
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '555', $2)`, w.channel.ID, w.user)
	for name, want := range map[string]struct {
		ref   string
		letIn bool
		why   string
	}{
		"@raj kumar": {"11", true, ""}, "Tom (person)": {"12", false, ""}, "Auditor": {"16", false, ""}, "Ledger (person)": {"15", true, ""},
		"Sam": {why: "two people are called"}, "ledger": {why: "an agent of this team"}, "Elsewhere": {why: "no one known to be in this chat"},
		"Priya": {why: "no one known to be in this chat"}, " @ ": {why: "names no one"},
	} {
		who, why, err := w.decider.WhoIs(t.Context(), w.run, name)
		if err != nil {
			t.Fatal(err)
		}
		if want.why != "" {
			if !strings.Contains(why, want.why) || who.ID != uuid.Nil {
				t.Errorf("%q = %+v, %q; want nobody: %s", name, who, why, want.why)
			}
			continue
		}
		var id uuid.UUID
		if err := w.raw.QueryRow(t.Context(), `SELECT id FROM chat_people WHERE sender_ref = $1`, want.ref).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if why != "" || who.ID != id || (who.UserID != nil) != want.letIn {
			t.Errorf("%q = %+v, %q; want %s, let in %t", name, who, why, want.ref, want.letIn)
		}
	}
	if channel, chat, err := w.decider.ChatOf(t.Context(), w.run); err != nil || chat != "g-1" || channel != w.channel.ID {
		t.Errorf("the run's chat = %s %q, %v", channel, chat, err)
	}
	w.exec(t, `UPDATE sessions SET kind = 'direct', user_id = $1`, w.user)
	if _, why, err := w.decider.WhoIs(t.Context(), w.run, "Tom"); err != nil || !strings.Contains(why, "no group chat") {
		t.Errorf("in a direct chat = %q, %v", why, err)
	}
	if _, chat, err := w.decider.ChatOf(t.Context(), w.run); err != nil || chat != "" {
		t.Errorf("a direct chat's = %q, %v; want none", chat, err)
	}
}
