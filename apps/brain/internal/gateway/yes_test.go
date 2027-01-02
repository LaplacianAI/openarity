package gateway

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Only a message that is a yes and nothing else is taken for one without its agent: "no 4821" and
// "do not do 4821 yet" carry the code as well.
func TestAYesCodeIsAWholeYes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ text, trigger, want string }{
		{"yes 4821", "", "4821"},
		{"Y 0010.", "", "0010"},
		{"@quill_bot yes 4821", "", "4821"},
		{"oa, yes 4821!", "oa", "4821"},
		{"oa, yes 4821", "", ""},
		{"no 4821", "", ""},
		{"yes", "", ""},
		{"yes 482", "", ""},
		{"yes 48211", "", ""},
		{"yes 7K2F", "", ""},
		{"yes ٤٨٢١", "", ""},
		{"yes 4821 but at ten", "", ""},
		{"4821", "", ""},
		{"do not do 4821 yet", "", ""},
	} {
		if got, ok := YesCode(c.text, c.trigger); got != c.want || ok != (c.want != "") {
			t.Errorf("YesCode(%q, %q) = %q, %v; want %q", c.text, c.trigger, got, ok, c.want)
		}
	}
}

// Told "reply yes 4821" in a group, its person does just that and names nobody. It went to no agent,
// and nothing said so. It is for the bot that asked for it, and for no other there.
func TestAYesInAGroupGoesToTheBotThatAskedForIt(t *testing.T) {
	t.Parallel()
	bot := uuid.New()
	for name, c := range map[string]struct {
		text  string
		waits bool
		asked int // how often it is looked up
		runs  int
	}{
		"its own":         {"yes 4821", true, 1, 1},
		"another bot's":   {"yes 4821", false, 1, 0},
		"no yes":          {"no 4821", true, 0, 0},
		"a sentence":      {"I said yes 4821 already", true, 0, 0},
		"ordinary words":  {"lunch?", true, 0, 0},
		"a request's own": {"yes 7K2F", true, 0, 0},
		"to another bot":  {"@other_bot yes 4821", true, 1, 0},
	} {
		a := newAnswering()
		a.ch.BotID = &bot
		a.store.yesWaits = c.waits
		d := inGroup(delivery("m-1", c.text), false)
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(a.store.created) != c.runs || len(a.store.yesAsked) != c.asked {
			t.Errorf("%s: started %d runs after %d lookups, want %d after %d", name, len(a.store.created), len(a.store.yesAsked), c.runs, c.asked)
		}
		if c.asked == 0 || len(a.store.yesAsked) == 0 {
			continue
		}
		if got := a.store.yesAsked[0]; got.Code != "4821" || got.Maker != d.UserID || got.TeamID != a.ch.TeamID || got.BotID == nil || *got.BotID != bot || got.SessionID == uuid.Nil {
			t.Errorf("%s: it asked for %+v", name, got)
		}
	}

	a := newAnswering()
	a.store.yesErr = errors.New("the database is down")
	if err := a.deliver(t, inGroup(delivery("m-1", "yes 4821"), false)); !errors.Is(err, a.store.yesErr) {
		t.Errorf("a lookup that failed came to %v; the provider is not to take it as delivered", err)
	}
	a = newAnswering()
	a.store.yesWaits = true
	d := inGroup(delivery("m-1", "yes 4821"), false)
	d.Author.IsBot = true
	if err := a.deliver(t, d); err != nil || len(a.store.created) != 0 {
		t.Errorf("a bot's own yes started %d runs (%v)", len(a.store.created), err)
	}
}

// Such a yes starts a run and does nothing else. The run at work may be somebody else's, and what it
// waits for is not what the yes is to. Nor does it answer what an automation asked. Its writer is told to
// send it again, and where the chat cannot be sent that, the agent at work has it, to say so.
func TestAYesToAScheduleIsNoOtherAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		named, atWork, asks, automation, live bool
		runs, steers, told, answers           int
	}{
		"while it is at work":             {atWork: true, told: 1},
		"while its run asks something":    {atWork: true, asks: true, told: 1},
		"while an automation asks":        {automation: true, runs: 1},
		"on a page, naming nobody":        {atWork: true, live: true, told: 1}, // the query posts none there
		"named, while it is at work":      {named: true, atWork: true, told: 1},
		"named, while its run asks":       {named: true, atWork: true, asks: true, told: 1},
		"named, while an automation asks": {named: true, automation: true, runs: 1},
		"named, on a page":                {named: true, atWork: true, automation: true, live: true, steers: 1},
		"named, on a page that asks":      {named: true, atWork: true, asks: true, live: true, answers: 1},
	} {
		a := newAnswering()
		a.store.yesWaits = true
		root := uuid.New()
		if c.atWork {
			if err := a.deliver(t, inGroup(delivery("m-0", "@openarity release it"), true)); err != nil {
				t.Fatal(err)
			}
			root = a.store.created[0].ID
		}
		before := len(a.store.created)
		asked := &db.Question{ID: uuid.New(), RootRunID: root, Status: "pending"}
		if c.asks {
			a.store.sessionQuestion = asked
		}
		if c.automation {
			a.store.automationQuestion = asked
		}
		d := inGroup(delivery("m-1", "yes 4821"), c.named)
		if c.named {
			d.Text = "@openarity yes 4821"
		}
		send := func() error { return a.deliver(t, d) }
		if c.live {
			send = func() error { _, err := a.inbox.DeliverOne(t.Context(), a.ch, d); return err }
		}
		if err := send(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		runs, steers := len(a.store.created)-before, len(a.store.steers[root])
		if runs != c.runs || steers != c.steers || len(a.store.answered) != c.answers || len(a.store.superseded) != c.steers {
			t.Errorf("%s: %d runs, %d steers, %d answers and %d given up; want %d, %d, %d and %d",
				name, runs, steers, len(a.store.answered), len(a.store.superseded), c.runs, c.steers, c.answers, c.steers)
		}
		if got := a.store.notices; len(got) != c.told || c.told == 1 && (!strings.Contains(got[0].Text, "“yes 4821” again") || got[0].RunID != root) {
			t.Errorf("%s: the chat is told %+v, want %d words", name, got, c.told)
		}
	}
}

// A bot with a word of its own is not asked by its name, and a yes that answers its message, or names it, is
// its all the same. One that names another is not, whoever else it names.
func TestAYesMayNameTheBotThatAskedForIt(t *testing.T) {
	t.Parallel()
	us, other := Mention{Token: "@openarity", DisplayName: "Openarity", IsUs: true}, Mention{Token: "@other", DisplayName: "Other"}
	for name, c := range map[string]struct {
		text     string
		mentions []Mention
		runs     int
	}{
		"this bot":          {"@openarity yes 4821", []Mention{us}, 1},
		"a reply to it":     {"yes 4821", []Mention{us}, 1},
		"another":           {"@other yes 4821", []Mention{other}, 0},
		"both":              {"@openarity @other yes 4821", []Mention{us, other}, 0},
		"nobody knows whom": {"@somebody yes 4821", nil, 0},
		"nobody":            {"yes 4821", nil, 1},
		"this bot, no yes":  {"@openarity lunch?", []Mention{us}, 0},
	} {
		a := newAnswering()
		a.ch.TriggerWord = "scout"
		a.store.yesWaits = true
		d := inGroup(delivery("m-1", c.text), false)
		d.Mentions = c.mentions
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := len(a.store.created); got != c.runs {
			t.Errorf("%s: it started %d runs, want %d", name, got, c.runs)
		}
	}
}
