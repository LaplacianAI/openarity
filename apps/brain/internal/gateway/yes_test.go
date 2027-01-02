package gateway

import (
	"context"
	"errors"
	"slices"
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
		"to another bot":  {"@other_bot yes 4821", true, 0, 0},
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

// yesTaker takes the yeses that it is given as it is told to.
type yesTaker struct {
	asked []Yes
	taken Taken
	err   error
}

func (y *yesTaker) TakeYes(_ context.Context, _ Queries, yes Yes) (Taken, error) {
	y.asked = append(y.asked, yes)
	return y.taken, y.err
}

// A yes to a schedule or a watcher is taken as it comes. A run at work has no part in it, whoever it works
// for: it is not steered, what it asked stays open, and what it waits for is not given up.
func TestAYesIsTakenAsItComes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		text                            string
		named, direct, atWork, asks, by bool
	}{
		"in a group":                       {text: "yes 4821"},
		"in a group, while one works":      {text: "yes 4821", atWork: true},
		"in a group, while its run asks":   {text: "yes 4821", atWork: true, asks: true},
		"named, while one works":           {text: "@openarity yes 4821", named: true, atWork: true},
		"named, while its run asks":        {text: "@openarity yes 4821", named: true, atWork: true, asks: true},
		"in a direct chat, while it works": {text: "Yes, 4821.", direct: true, atWork: true},
		"and it begins a run":              {text: "yes 4821", by: true},
	} {
		a := newAnswering()
		bot := uuid.New()
		a.ch.BotID = &bot
		a.store.botAgent = map[uuid.UUID]uuid.UUID{bot: *a.ch.AgentID}
		asker, begun := uuid.New(), uuid.New()
		y := &yesTaker{taken: Taken{Run: asker, Says: "“summary” is on."}}
		if c.by {
			y.taken.Begun = []uuid.UUID{begun}
		}
		a.inbox.TakingYeses(y)
		place := func(d Delivery, named bool) Delivery {
			if c.direct {
				return d
			}
			return inGroup(d, named)
		}
		if c.atWork {
			if err := a.deliver(t, place(delivery("m-0", "@openarity release it"), true)); err != nil {
				t.Fatal(err)
			}
		}
		runs, handed := len(a.store.created), len(a.runs.runs)
		if c.asks {
			a.store.sessionQuestion = &db.Question{ID: uuid.New(), RootRunID: a.store.created[0].ID, Status: "pending"}
		}
		a.store.automationQuestion = &db.Question{ID: uuid.New(), RootRunID: uuid.New(), Status: "pending"}
		d := place(delivery("m-1", c.text), c.named)
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(a.store.created) != runs || len(a.store.steers) != 0 || len(a.store.answered) != 0 || len(a.store.superseded) != 0 {
			t.Errorf("%s: %d runs more, steers %v, %d answers, %d given up; want none", name, len(a.store.created)-runs, a.store.steers, len(a.store.answered), len(a.store.superseded))
		}
		if len(y.asked) != 1 {
			t.Fatalf("%s: it was taken %d times", name, len(y.asked))
		}
		if got := y.asked[0]; got.Code != "4821" || got.Team != a.ch.TeamID || got.User != d.UserID || got.Session == uuid.Nil || got.Message == uuid.Nil || got.Bot == nil || *got.Bot != bot {
			t.Errorf("%s: it is taken as %+v", name, got)
		}
		// The platform sends it again where it heard no answer.
		if err := a.deliver(t, d); err != nil || len(y.asked) != 1 {
			t.Errorf("%s: delivered again it is taken %d times, %v", name, len(y.asked), err)
		}
		if n := a.store.notices; len(n) != 1 || n[0].Text != y.taken.Says || n[0].RunID != asker || n[0].MessageID != y.asked[0].Message {
			t.Errorf("%s: the chat is told %+v", name, n)
		}
		if got := a.runs.runs[handed:]; !slices.Equal(got, y.taken.Begun) {
			t.Errorf("%s: handed to the workers are %v, want %v", name, got, y.taken.Begun)
		}
	}
}

// What is not taken goes on as it did: to a run, or nowhere where nobody is asked. A chat that is read live
// is posted nothing, so there its run takes it. What fails is delivered again.
func TestAYesThatIsNotTakenIsAMessage(t *testing.T) {
	t.Parallel()
	waits := Taken{Run: uuid.New(), Says: "on"}
	for name, c := range map[string]struct {
		text                string
		named, live, atWork bool
		taken               Taken
		asked, runs, steers int
	}{
		"nothing waits on it":       {text: "yes 4821", asked: 1},
		"and it names the bot":      {text: "@openarity yes 4821", named: true, asked: 1, runs: 1},
		"no plain yes":              {text: "@openarity yes 4821, but at ten", named: true, taken: waits, runs: 1},
		"a no":                      {text: "@openarity no 4821", named: true, taken: waits, runs: 1},
		"to another bot":            {text: "@other_bot yes 4821", taken: waits},
		"on a page":                 {text: "@openarity yes 4821", named: true, live: true, taken: waits, runs: 1},
		"on a page, while it works": {text: "@openarity yes 4821", named: true, live: true, atWork: true, taken: waits, steers: 1},
	} {
		a := newAnswering()
		y := &yesTaker{taken: c.taken}
		a.inbox.TakingYeses(y)
		if c.atWork {
			if err := a.deliver(t, inGroup(delivery("m-0", "@openarity release it"), true)); err != nil {
				t.Fatal(err)
			}
		}
		runs := len(a.store.created)
		d := inGroup(delivery("m-1", c.text), c.named)
		send := func() error { return a.deliver(t, d) }
		if c.live {
			send = func() error { _, err := a.inbox.DeliverOne(t.Context(), a.ch, d); return err }
		}
		if err := send(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		steers := 0
		for _, s := range a.store.steers {
			steers += len(s)
		}
		if len(y.asked) != c.asked || len(a.store.created)-runs != c.runs || steers != c.steers || len(a.store.notices) != 0 {
			t.Errorf("%s: asked %d times, %d runs, %d steers, told %v; want %d, %d, %d and nothing", name, len(y.asked), len(a.store.created)-runs, steers, a.store.notices, c.asked, c.runs, c.steers)
		}
	}
	// Nobody wrote a notice, and a tap's words are what was chosen.
	for name, set := range map[string]func(*Delivery){
		"a notice": func(d *Delivery) { d.Notice = true },
		"a tap":    func(d *Delivery) { d.Choice = &Choice{Surface: "s"} },
	} {
		a := newAnswering()
		y := &yesTaker{taken: Taken{Run: uuid.New(), Says: "“summary” is on."}}
		d := inGroup(delivery("m-1", "yes 4821"), false)
		set(&d)
		if err := a.inbox.TakingYeses(y).Deliver(t.Context(), a.ch, []Delivery{d}); err != nil || len(y.asked) != 0 {
			t.Errorf("%s was taken for a yes %d times (%v)", name, len(y.asked), err)
		}
	}
	a := newAnswering()
	y := &yesTaker{err: errors.New("the database is down")}
	if err := a.inbox.TakingYeses(y).Deliver(t.Context(), a.ch, []Delivery{inGroup(delivery("m-1", "yes 4821"), false)}); !errors.Is(err, y.err) {
		t.Errorf("a yes that could not be taken came to %v; the provider is not to take it as delivered", err)
	}
}

// Where no brain takes it, it is still the answer to nothing else.
func TestAYesToAScheduleIsNoOtherAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		named, atWork, automation bool
		runs, steers              int
	}{
		"while it is at work":             {atWork: true},
		"while an automation asks":        {automation: true, runs: 1},
		"named, while an automation asks": {named: true, automation: true, runs: 1},
		"named, while it works as well":   {named: true, atWork: true, automation: true, steers: 1},
	} {
		a := newAnswering()
		a.store.yesWaits = true
		if c.atWork {
			if err := a.deliver(t, inGroup(delivery("m-0", "@openarity release it"), true)); err != nil {
				t.Fatal(err)
			}
		}
		before := len(a.store.created)
		if c.automation {
			a.store.automationQuestion = &db.Question{ID: uuid.New(), RootRunID: uuid.New(), Status: "pending"}
		}
		d := inGroup(delivery("m-1", "yes 4821"), c.named)
		if c.named {
			d.Text = "@openarity yes 4821"
		}
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		steers := 0
		for _, s := range a.store.steers {
			steers += len(s)
		}
		if runs := len(a.store.created) - before; runs != c.runs || steers != c.steers || len(a.store.answered) != 0 {
			t.Errorf("%s: %d runs, %d steers, %d answers; want %d, %d and none", name, runs, steers, len(a.store.answered), c.runs, c.steers)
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
