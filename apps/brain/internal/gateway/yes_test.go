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
		{"Yes, four eight two one.", "", "4821"},
		{"yes nine oh zero 7", "", "9007"},
		{"yes 4 8 2 1", "", "4821"},
		{"oa, yes four eight two one", "oa", "4821"},
		{"four eight two one", "", ""},
		{"no, four eight two one", "", ""},
		{"yes, eight two one", "", ""},
		{"yes, four eight two one five", "", ""},
		{"yes, four eight two one, but at ten", "", ""},
		{"yes, the one at four eight two one", "", ""},
	} {
		if got, ok := YesCode(c.text, c.trigger); got != c.want || ok != (c.want != "") {
			t.Errorf("YesCode(%q, %q) = %q, %v; want %q", c.text, c.trigger, got, ok, c.want)
		}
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
// for: it is not steered, what it asked stays open, and what it waits for is not given up. What came of it is
// kept as a run that is over, which a page shows as any answer. Elsewhere it is posted.
func TestAYesIsTakenAsItComes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		text                                  string
		named, direct, live, atWork, asks, by bool
	}{
		"in a group":                       {text: "yes 4821"},
		"in a group, while one works":      {text: "yes 4821", atWork: true},
		"in a group, while its run asks":   {text: "yes 4821", atWork: true, asks: true},
		"named, while one works":           {text: "@openarity yes 4821", named: true, atWork: true},
		"named, while its run asks":        {text: "@openarity yes 4821", named: true, atWork: true, asks: true},
		"in a direct chat, while it works": {text: "Yes, 4821.", direct: true, atWork: true},
		"and it begins a run":              {text: "yes 4821", by: true},
		"on a page":                        {text: "yes 4821", direct: true, live: true},
		"on a page, while it works":        {text: "yes 4821", direct: true, live: true, atWork: true, asks: true},
	} {
		a := newAnswering()
		bot := uuid.New()
		a.ch.BotID = &bot
		a.store.botAgent = map[uuid.UUID]uuid.UUID{bot: *a.ch.AgentID}
		asker := uuid.New()
		y := &yesTaker{taken: Taken{Run: asker, Says: "“summary” is on."}}
		saved := 0
		if c.by {
			y.taken.Begun = []uuid.UUID{uuid.New()}
			y.taken.Saved = func(context.Context) {
				if saved++; a.store.inTx {
					t.Errorf("%s: what waits until it is saved is done before", name)
				}
			}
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
		var got Delivered
		send := func() (err error) {
			if c.live {
				got, err = a.inbox.DeliverOne(t.Context(), a.ch, d)
				return err
			}
			return a.deliver(t, d)
		}
		if err := send(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(a.store.created) != runs || len(a.store.steers) != 0 || len(a.store.answered) != 0 || len(a.store.superseded) != 0 {
			t.Errorf("%s: %d runs more, steers %v, %d answers, %d given up; want none", name, len(a.store.created)-runs, a.store.steers, len(a.store.answered), len(a.store.superseded))
		}
		if len(y.asked) != 1 || len(a.store.over) != 1 {
			t.Fatalf("%s: it was taken %d times, and kept %d times", name, len(y.asked), len(a.store.over))
		}
		said, over := y.asked[0], a.store.over[0]
		if said.Code != "4821" || said.Team != a.ch.TeamID || said.User != d.UserID || said.Session == uuid.Nil || said.Message == uuid.Nil || said.Bot == nil || *said.Bot != bot {
			t.Errorf("%s: it is taken as %+v", name, said)
		}
		if over.AskedBy != asker || over.MessageID != said.Message || over.Output != y.taken.Says {
			t.Errorf("%s: it is kept as %+v", name, over)
		}
		if e, p := a.store.overSaid, a.store.overPost; len(e) != 2 || e[0].RunID != over.ID || e[0].Kind != "started" || string(e[0].Payload) != `{"agent":"triage"}` ||
			e[1].RunID != over.ID || e[1].Kind != "finished" || string(e[1].Payload) != `{"status":"succeeded"}` ||
			len(p) != 1 || p[0] != (db.InsertPostParams{RunID: over.ID, EventSeq: 2, Kind: db.PostAnswer, Text: y.taken.Says}) {
			t.Errorf("%s: its events are %+v, and its posts %+v", name, e, p)
		}
		if n := len(a.store.taken); n != 1 || a.store.taken[0].RunID != over.ID || a.store.taken[0].MessageID != said.Message {
			t.Errorf("%s: the message is taken by %+v", name, a.store.taken)
		}
		if c.live && got.Run != over.ID {
			t.Errorf("%s: the page follows %+v, want run %s", name, got, over.ID)
		}
		if n := a.store.notices; c.live && len(n) != 0 || !c.live && (len(n) != 1 || n[0].Text != y.taken.Says || n[0].RunID != over.ID || n[0].MessageID != said.Message) {
			t.Errorf("%s: the chat is posted %+v", name, n)
		}
		if c.by && saved != 1 {
			t.Errorf("%s: what it left to do once it is saved was done %d times", name, saved)
		}
		if got := a.runs.runs[handed:]; !slices.Equal(got, y.taken.Begun) {
			t.Errorf("%s: handed to the workers are %v, want %v", name, got, y.taken.Begun)
		}
		// It is sent again where no answer was heard.
		if err := send(); err != nil || len(y.asked) != 1 || len(a.store.over) != 1 {
			t.Errorf("%s: delivered again it is taken %d times, %v", name, len(y.asked), err)
		}
	}
}

// What is not taken goes on as any message: to a run, or nowhere where nobody is asked. What fails is
// delivered again.
func TestAYesThatIsNotTakenIsAMessage(t *testing.T) {
	t.Parallel()
	waits := Taken{Run: uuid.New(), Says: "on"}
	us, other := Mention{Token: "@openarity", DisplayName: "Openarity", IsUs: true}, Mention{Token: "@other", DisplayName: "Other"}
	for name, c := range map[string]struct {
		text              string
		mentions          []Mention
		word              string // the bot's own, if it has one
		bot, notice       bool   // whether a bot, or the app itself, says it
		taken             Taken
		asked, over, runs int
	}{
		"nothing waits on it":              {text: "yes 4821", asked: 1},
		"and it names the bot":             {text: "@openarity yes 4821", mentions: []Mention{us}, asked: 1, runs: 1},
		"no plain yes":                     {text: "@openarity yes 4821, but at ten", mentions: []Mention{us}, taken: waits, runs: 1},
		"a no":                             {text: "@openarity no 4821", mentions: []Mention{us}, taken: waits, runs: 1},
		"a no to nobody":                   {text: "no 4821", taken: waits},
		"a sentence":                       {text: "I said yes 4821 already", taken: waits},
		"a request's own code":             {text: "yes 7K2F", taken: waits},
		"to another bot":                   {text: "@other yes 4821", mentions: []Mention{other}, taken: waits},
		"to nobody knows whom":             {text: "@somebody yes 4821", taken: waits},
		"a bot's":                          {text: "yes 4821", bot: true, taken: waits},
		"the app's own":                    {text: "@openarity yes 4821", mentions: []Mention{us}, notice: true, taken: waits, runs: 1},
		"the app's own, to nobody":         {text: "yes 4821", notice: true, taken: waits},
		"a word of its own, to nobody":     {text: "yes 4821", word: "scout", taken: waits, asked: 1, over: 1},
		"a word of its own, and its name":  {text: "@openarity yes 4821", word: "scout", mentions: []Mention{us}, taken: waits, asked: 1, over: 1},
		"a word of its own, and it is so":  {text: "scout, yes 4821", word: "scout", taken: waits, asked: 1, over: 1},
		"a word of its own, and two named": {text: "@openarity @other yes 4821", word: "scout", mentions: []Mention{us, other}, taken: waits},
	} {
		a := newAnswering()
		a.ch.TriggerWord = c.word
		y := &yesTaker{taken: c.taken}
		a.inbox.TakingYeses(y)
		d := inGroup(delivery("m-1", c.text), false)
		d.Mentions, d.Author.IsBot, d.Notice = c.mentions, c.bot, c.notice
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(y.asked) != c.asked || len(a.store.over) != c.over || len(a.store.created) != c.runs {
			t.Errorf("%s: asked %d times, kept %d, %d runs; want %d, %d and %d", name, len(y.asked), len(a.store.over), len(a.store.created), c.asked, c.over, c.runs)
		}
	}
	// Nobody wrote a notice, and a tap's words are what was chosen.
	for name, set := range map[string]func(*Delivery){
		"a notice": func(d *Delivery) { d.Notice = true },
		"a tap":    func(d *Delivery) { d.Choice = &Choice{Surface: "s"} },
		// Somebody has to read what came with it.
		"one with a file":               func(d *Delivery) { d.Files = []Stored{{}} },
		"one with a file that was lost": func(d *Delivery) { d.Missed = []string{"b.png is empty"} },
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
	a = newAnswering()
	a.store.noPosts = true
	waits.Saved = func(context.Context) { t.Error("it was not saved, and what waits for that is done") }
	if err := a.inbox.TakingYeses(&yesTaker{taken: waits}).Deliver(t.Context(), a.ch, []Delivery{inGroup(delivery("m-1", "yes 4821"), false)}); err == nil {
		t.Error("a yes whose answer could not be kept is delivered")
	}
}

// What a yes left to do is done by nobody later, so it is done also where whoever sent it is gone by then.
func TestWhatAYesLeftIsDoneThoughItsSenderIsGone(t *testing.T) {
	t.Parallel()
	a, left := newAnswering(), errors.New("it was not done")
	y := &yesTaker{taken: Taken{Run: uuid.New(), Says: "“releases” is deleted.", Saved: func(ctx context.Context) { left = ctx.Err() }}}
	ctx, gone := context.WithCancel(t.Context())
	gone()
	if err := a.inbox.TakingYeses(y).Deliver(ctx, a.ch, []Delivery{inGroup(delivery("m-1", "yes 4821"), false)}); err != nil || left != nil {
		t.Errorf("it is delivered with %v, and what it left: %v", err, left)
	}
}
