package device

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/approvals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// chatting is the fake with a chat begun, and what a run writes in it.
func chatting() *fake {
	f := newFake()
	f.chat = &db.DeviceChatRow{ID: uuid.New(), EventSeq: 44}
	f.log = []stream.Envelope{
		{Seq: 40, RunID: "old", Event: stream.RunFinished{Status: "succeeded", Output: "before"}},
		{Seq: 41, Event: stream.Message{ID: "m"}},
		{Seq: 42, RunID: "r", Event: stream.RunStarted{Agent: "helper"}},
		{Seq: 43, RunID: "r", Event: stream.TextMessageChunk{Delta: "Nothing "}},
		{Seq: 44, RunID: "r", Event: stream.RunFinished{Status: "succeeded", Output: "Nothing today."}},
	}
	return f
}

// frames are a stream's events as an app reads them: their number and kind.
func frames(t *testing.T, body string) (seqs []int64, kinds []string, first json.RawMessage) {
	t.Helper()
	r := stream.NewReader(strings.NewReader(body))
	for {
		env, err := r.Next()
		if errors.Is(err, io.EOF) {
			return seqs, kinds, first
		}
		if err != nil {
			t.Fatalf("reading the stream: %v\n%s", err, body)
		}
		seqs = append(seqs, env.Seq)
		kind := string(env.Event.Kind())
		if c, ok := env.Event.(stream.Custom); ok {
			kind = c.Name
			if first == nil {
				first = c.Value
			}
		}
		kinds = append(kinds, kind)
	}
}

// What is said goes where a name sends it, as the device's person, in their
// one chat, and never as anyone the request names.
func TestWhatIsSaidIsDeliveredAsItsPersonToWhomItCalls(t *testing.T) {
	t.Parallel()

	names := map[string]string{"helper": "helper", "coder": "Coder"} // what each is called by
	for said, want := range map[string][]string{
		"What is on today?":            {"helper"},
		"Coder, why is the build red?": {"coder"},
		"We hired a coder yesterday":   {"helper"},
		"Helper and Coder, stop":       {"helper", "coder"},
	} {
		f := chatting()
		got := f.call(t, "POST", "/device/say", `{"key":"k-1","text":"`+said+`"}`)
		if got.status != 200 || got.header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("%q: %d %s %s", said, got.status, got.header.Get("Content-Type"), got.body)
		}
		if len(f.said) != len(want) {
			t.Fatalf("%q reached %d agents, want %v", said, len(f.said), want)
		}
		d, called := f.row.Device, make([]string, len(want))
		for i, w := range want {
			called[i] = names[w]
		}
		for i, s := range f.said {
			b := f.bots[0]
			if want[i] == "coder" {
				b = f.bots[1]
			}
			if !slices.Equal(s.m.Called, called) {
				t.Errorf("%q reached %s with the names %q, want %q", said, want[i], s.m.Called, called)
			}
			if s.ch.ID != d.ChannelID || s.ch.TeamID != d.TeamID || *s.ch.BotID != b.Bot.ID || *s.ch.AgentID != *b.Bot.AgentID {
				t.Errorf("%q went to %+v, want %s's bot on the device's channel", said, s.ch, want[i])
			}
			if s.m.UserID != d.UserID || s.m.Device == nil || *s.m.Device != d.ID || s.m.Text != said ||
				s.m.ExternalID != d.UserID.String()+":k-1" || s.m.Author.DisplayName != "Sam" ||
				s.m.Session.Ref != d.UserID.String() || s.m.Session.Kind != gateway.SessionDirect {
				t.Errorf("%q was delivered as %+v", said, s.m)
			}
		}
	}
}

func TestTheAppMayNameTheBotItself(t *testing.T) {
	t.Parallel()

	f := chatting()
	coder := f.bots[1].Bot.ID
	f.call(t, "POST", "/device/say", `{"key":"k","text":"and the tests?","bot_id":"`+coder.String()+`"}`)
	if len(f.said) != 1 || *f.said[0].ch.BotID != coder {
		t.Errorf("said %+v, want it sent to the bot named, whatever the words call", f.said)
	}
}

// Whether agents may work a computer is its person's to say, with each thing
// they say on it: only then is the run they start given it, with the window in
// front where one was sent.
func TestAnAgentMayWorkAComputerOnlyWhereItsPersonLetsIt(t *testing.T) {
	t.Parallel()

	full := strings.Repeat("a", 64<<10)
	largest := aPicture(t, 1120, 1092, maxPicture)
	for name, c := range map[string]struct {
		field string
		want  *gateway.Computer
	}{
		"nothing said of it":      {``, nil},
		"not allowed":             {`,"computer":null`, nil},
		"allowed":                 {`,"computer":{}`, &gateway.Computer{}},
		"allowed, and shown":      {`,"computer":{"screen":"App: Mail."}`, &gateway.Computer{Screen: "App: Mail."}},
		"as much as there may be": {`,"computer":{"screen":"` + full + `","picture":"` + base64.StdEncoding.EncodeToString(largest) + `"}`, &gateway.Computer{Screen: full, Picture: largest}},
	} {
		f := chatting()
		if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"answer Dana"`+c.field+`}`); got.status != 200 || len(f.said) != 1 {
			t.Fatalf("%s: %d %.80s, %d delivered", name, got.status, got.body, len(f.said))
		}
		switch got := f.said[0].m.Computer; {
		case (got == nil) != (c.want == nil):
			t.Errorf("%s: delivered with the computer %+v, want %+v", name, got, c.want)
		case got != nil && !reflect.DeepEqual(got, c.want):
			t.Errorf("%s: %d bytes of its window, want %d", name, len(got.Screen), len(c.want.Screen))
		}
	}
}

// "To staging or to production?" is answered with no name. It goes to whoever
// asked, and the same words sent again go to whoever had them, whomever the
// person talks with by now: anyone else would hear them as something new. Words
// that nobody could take the first time go to whom they talk with, as new ones
// do.
func TestWhatCallsNobodyGoesToWhomTheyTalkWith(t *testing.T) {
	t.Parallel()

	f := chatting()
	helper, coder := f.bots[0].Bot, f.bots[1].Bot
	f.with = *coder.AgentID
	say := func(body, want string, bot uuid.UUID) {
		t.Helper()
		if got := f.call(t, "POST", "/device/say", body); got.status != 200 || *f.said[len(f.said)-1].ch.BotID != bot {
			t.Errorf("%s: %d, to %v; want %s", body, got.status, f.said[len(f.said)-1].ch.BotID, want)
		}
	}
	say(`{"key":"k-1","text":"to staging"}`, "coder", coder.ID)
	say(`{"key":"k-1","text":"to staging"}`, "coder, when nobody could take it", coder.ID)
	m, err := f.GetMessageByExternalID(t.Context(), db.GetMessageByExternalIDParams{ChannelID: f.row.Device.ChannelID, ExternalID: f.row.Device.UserID.String() + ":k-1"})
	if err != nil {
		t.Fatal(err)
	}
	f.had, f.with = map[uuid.UUID]uuid.UUID{m.ID: *coder.AgentID}, *helper.AgentID
	say(`{"key":"k-1","text":"to staging"}`, "coder, who had it", coder.ID)
	say(`{"key":"k-1","text":"to staging","with":"`+helper.ID.String()+`"}`, "coder, who had it, whoever is named now", coder.ID)
	say(`{"key":"k-2","text":"thanks"}`, "helper", helper.ID)
	// The app knows whose question they said it to.
	say(`{"key":"k-6","text":"make it Saturday","with":"`+coder.ID.String()+`"}`, "coder, whose question it was", coder.ID)
	say(`{"key":"k-7","text":"make it Saturday","with":"`+uuid.NewString()+`"}`, "helper, as that bot is gone", helper.ID)
	f.with = uuid.Nil
	say(`{"key":"k-3","text":"What is on today?"}`, "whoever hears the rest", helper.ID)
	chat := f.chat
	f.chat = nil
	say(`{"key":"k-4","text":"Good morning"}`, "the same, before there is a chat", helper.ID)

	f.chat, f.withErr = chat, errors.New("no database")
	if got := f.call(t, "POST", "/device/say", `{"key":"k-5","text":"and now?"}`); got.status != 500 || strings.Contains(got.body, "no database") {
		t.Errorf("whom they talk with cannot be read: %d %s", got.status, got.body)
	}
}

func TestWhatCannotBeSaidReachesNobody(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		body string
		want int
		says string
	}{
		"no words":           {`{"key":"k","text":" \n"}`, 400, "text"},
		"too many":           {`{"key":"k","text":"` + strings.Repeat("a", 100<<10+1) + `"}`, 400, "100 KiB"},
		"a NUL":              {`{"key":"k","text":"a\u0000b"}`, 400, "NUL"},
		"no key":             {`{"text":"hello"}`, 400, "key"},
		"a key with a colon": {`{"key":"a:b","text":"hello"}`, 400, "key"},
		"another's name":     {`{"key":"k","text":"hello","user_id":"x"}`, 400, ""},
		"not JSON":           {`hello`, 400, ""},
		"a bot not here":     {`{"key":"k","text":"hello","bot_id":"` + uuid.NewString() + `"}`, 422, "nobody"},
		"too much window":    {`{"key":"k","text":"hello","computer":{"screen":"` + strings.Repeat("a", 64<<10+1) + `"}}`, 400, "64 KiB"},
		"a NUL in a window":  {`{"key":"k","text":"hello","computer":{"screen":"a\u0000b"}}`, 400, "NUL"},
	} {
		f := chatting()
		got := f.call(t, "POST", "/device/say", c.body)
		if got.status != c.want || !strings.Contains(got.body, c.says) || len(f.said) != 0 {
			t.Errorf("%s: %d %.80q, %d delivered; want %d saying %q and none", name, got.status, got.body, len(f.said), c.want, c.says)
		}
	}
	f := chatting()
	nila := "Nila"
	f.bots[0].Bot.TriggerWord = &nila
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 422 || len(f.said) != 0 {
		t.Errorf("nobody called where everyone has a name: %d %q, want 422", got.status, got.body)
	}
}

// The stream opens with who has the words, holds nothing from before them,
// and ends by itself once the answer is all in it. It says that it is over: one
// that breaks off ends no differently, and an app has to tell the two apart.
func TestAnAnswerIsStreamedFromItsMessageToItsEnd(t *testing.T) {
	t.Parallel()

	f := chatting()
	run := uuid.New()
	f.deliver = func(_ int, d *gateway.Delivered) error { d.Run = run; return nil }
	f.answering = func(n int) bool { return n < 3 }
	got := f.call(t, "POST", "/device/say", `{"key":"k","text":"What is on today?"}`)
	seqs, kinds, first := frames(t, got.body)
	if want := []string{"delivered", "run_started", "text_message_chunk", "run_finished", "over"}; strings.Join(kinds, " ") != strings.Join(want, " ") {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
	// Numbered as its message, so an app that resumes from it misses nothing.
	if len(seqs) == 0 || seqs[0] != 41 {
		t.Errorf("numbers = %v, want the first the message's", seqs)
	}
	var open struct {
		MessageID uuid.UUID        `json:"message_id"`
		To        []map[string]any `json:"to"`
	}
	if err := json.Unmarshal(first, &open); err != nil {
		t.Fatalf("%s: %v", first, err)
	}
	m := f.stored[f.row.Device.UserID.String()+":k"]
	if open.MessageID != m.ID || len(open.To) != 1 || len(open.To[0]) != 3 || open.To[0]["agent"] != "helper" ||
		open.To[0]["run_id"] != run.String() || open.To[0]["bot_id"] != f.bots[0].Bot.ID.String() {
		t.Errorf("opened with %s, want the message and helper's new run", first)
	}
	if len(f.asked) != 3 {
		t.Errorf("asked %d times whether it is still written, want until it is not", len(f.asked))
	}
	for _, a := range f.asked {
		if a.MessageID == nil || *a.MessageID != m.ID || a.RunID != nil {
			t.Errorf("asked about %+v, want the message", a)
		}
	}
}

// An answer is read twenty times a second, so that each line of it is heard as
// it is written. Whether it is over, and whether the device is still linked, is
// asked twice a second at most, and once more when a run ends.
func TestAnAnswerIsReadOftenAndAskedAboutSeldom(t *testing.T) {
	t.Parallel()

	f := chatting()
	f.check = time.Hour
	all := f.log
	f.log = all[:len(all)-1]
	f.onRead = func(n int) {
		if n == 20 {
			f.log = all
		}
	}
	f.answering = func(n int) bool { return n < 2 }
	got := f.call(t, "POST", "/device/say", `{"key":"k","text":"What is on today?"}`)
	if _, kinds, _ := frames(t, got.body); kinds[len(kinds)-1] != "over" {
		t.Errorf("kinds = %v, want it to its end", kinds)
	}
	// Its key is read to let it in, and then as the answer is asked about.
	if f.logReads < 20 || len(f.asked) != 2 || f.keyReads != 3 {
		t.Errorf("read %d times, asked %d times whether it is still written, the key read %d times; want 20 or more, 2 and 3", f.logReads, len(f.asked), f.keyReads)
	}
}

func TestTheOpeningSaysWhatEachAgentDoesWithTheWords(t *testing.T) {
	t.Parallel()

	f := chatting()
	at := uuid.New()
	f.deliver = func(n int, d *gateway.Delivered) error {
		if n == 1 {
			d.Steered = at
		} else {
			d.Unanswered = "the sender's member may not start runs"
		}
		return nil
	}
	nila := "Nila"
	f.bots[0].Bot.TriggerWord = &nila
	_, _, first := frames(t, f.call(t, "POST", "/device/say", `{"key":"k","text":"Nila and Coder, stop"}`).body)
	var open struct {
		To []map[string]any `json:"to"`
	}
	if err := json.Unmarshal(first, &open); err != nil || len(open.To) != 2 {
		t.Fatalf("%s: %v", first, err)
	}
	if open.To[0]["steered"] != true || open.To[0]["run_id"] != at.String() {
		t.Errorf("the first = %v, want steered into the run at work", open.To[0])
	}
	if _, has := open.To[1]["run_id"]; has || open.To[1]["unanswered"] == nil {
		t.Errorf("the second = %v, want no run, and why", open.To[1])
	}
}

// Words that answer what a run asked are told as an answer: they do not interrupt
// it.
func TestTheOpeningSaysWhatAnswersAQuestion(t *testing.T) {
	t.Parallel()

	for _, answers := range []bool{true, false} {
		f := chatting()
		f.deliver = func(_ int, d *gateway.Delivered) error {
			d.Steered, d.Answers = uuid.New(), answers
			return nil
		}
		_, _, first := frames(t, f.call(t, "POST", "/device/say", `{"key":"k","text":"Dana"}`).body)
		var open struct {
			To []map[string]any `json:"to"`
		}
		if err := json.Unmarshal(first, &open); err != nil || len(open.To) != 1 {
			t.Fatalf("%s: %v", first, err)
		}
		if got, said := open.To[0]["answers"]; said != answers || said && got != true {
			t.Errorf("answers is %v (%v), want %v", got, said, answers)
		}
	}
}

// An app hears the chat on more than one stream. Each begins where it is in the
// chat, before the words or after them, so that nothing falls between two. A place
// that is none is refused before anything is said.
func TestAnAnswerBeginsWhereItsAppIsInTheChat(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		query, kinds string
		from         int64
	}{
		"before the words": {"?after=39", "delivered run_finished message run_started text_message_chunk run_finished over", 39},
		"after them":       {"?after=42", "delivered text_message_chunk run_finished over", 42},
		"at the end of it": {"?after=44", "delivered over", 44},
		"nowhere yet":      {"", "delivered run_started text_message_chunk run_finished over", 41},
	} {
		f := chatting()
		got := f.call(t, "POST", "/device/say"+c.query, `{"key":"k","text":"What is on today?"}`)
		seqs, kinds, _ := frames(t, got.body)
		if strings.Join(kinds, " ") != c.kinds || len(seqs) == 0 || seqs[0] != c.from {
			t.Errorf("%s: %v from %v, want %q from %d", name, kinds, seqs, c.kinds, c.from)
		}
	}

	f := chatting()
	if got := f.call(t, "POST", "/device/say?after=soon", `{"key":"k","text":"What is on today?"}`); got.status != 400 || len(f.said) != 0 {
		t.Errorf("a place that is none: %d, %d delivered; want 400 and nothing said", got.status, len(f.said))
	}
}

// What the app tells an agent by itself says so to the inbox, and whom it is for: it
// is never left to whom somebody talks with.
func TestTheAppTellsAnAgentSomething(t *testing.T) {
	t.Parallel()

	f := chatting()
	coder := f.bots[1].Bot
	if got := f.call(t, "POST", "/device/say", `{"key":"k-1","text":"[From this computer] No.","notice":true,"bot_id":"`+coder.ID.String()+`"}`); got.status != 200 ||
		len(f.said) != 1 || !f.said[0].m.Notice || *f.said[0].ch.BotID != coder.ID {
		t.Errorf("%d %s: %+v, want a notice to coder", got.status, got.body, f.said)
	}
	if f.said[0].m.OnlyAtWork {
		t.Error("it is for a run at work alone, and nobody said so")
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-4","text":"[From this computer] No.","only_at_work":true}`); got.status != 400 || !strings.Contains(got.body, "only_at_work") || len(f.said) != 1 {
		t.Errorf("%d %s: what a person says is for a run at work alone", got.status, got.body)
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-2","text":"Hello."}`); got.status != 200 || f.said[1].m.Notice {
		t.Errorf("%d: %+v, want their own words", got.status, f.said[1])
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-3","text":"[From this computer] No.","notice":true}`); got.status != 400 || !strings.Contains(got.body, "bot_id") || len(f.said) != 2 {
		t.Errorf("for nobody in particular: %d %s, %d said", got.status, got.body, len(f.said))
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-5","text":"[From this computer] New.","notice":true,"only_at_work":true,"bot_id":"`+coder.ID.String()+`"}`); got.status != 200 || len(f.said) != 3 || !f.said[2].m.OnlyAtWork {
		t.Errorf("%d %s: %+v, want a notice for a run at work alone", got.status, got.body, f.said)
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-6","text":"[From this computer] Go on.","unasked":true}`); got.status != 400 || !strings.Contains(got.body, "unasked") || len(f.said) != 3 {
		t.Errorf("%d %s: what a person says is asked for by nobody", got.status, got.body)
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-7","text":"[From this computer] Go on.","notice":true,"unasked":true,"bot_id":"`+coder.ID.String()+`"}`); got.status != 200 || len(f.said) != 4 || !f.said[3].m.Unasked || f.said[2].m.Unasked {
		t.Errorf("%d %s: %+v, want a notice that has work go on which nobody asked for", got.status, got.body, f.said)
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k-8","text":"[From this computer] Go on.","notice":true,"unasked":true,"only_at_work":true,"bot_id":"`+coder.ID.String()+`"}`); got.status != 400 || !strings.Contains(got.body, "only_at_work") || len(f.said) != 4 {
		t.Errorf("%d %s: it has work go on, and begins none", got.status, got.body)
	}
}

// An app that lost its connection says it again: one message, and the answer
// from its start.
func TestTheSameWordsUnderTheSameKeyAreOneMessage(t *testing.T) {
	t.Parallel()

	f := chatting()
	body := `{"key":"k","text":"What is on today?"}`
	one, two := f.call(t, "POST", "/device/say", body), f.call(t, "POST", "/device/say", body)
	_, a, first := frames(t, one.body)
	_, b, second := frames(t, two.body)
	if strings.Join(a, " ") != strings.Join(b, " ") || len(a) != 5 {
		t.Errorf("the second time %v, want what the first said: %v", b, a)
	}
	var x, y delivered
	if err := errors.Join(json.Unmarshal(first, &x), json.Unmarshal(second, &y)); err != nil || x.MessageID != y.MessageID {
		t.Errorf("messages %s and %s, %v; want one", x.MessageID, y.MessageID, err)
	}
}

// A key is for one thing said. Under a key used before, other words would
// reach some agents as the first ones did and others as new.
func TestOtherWordsUnderAKeyUsedBeforeAreRefused(t *testing.T) {
	t.Parallel()

	f := chatting()
	f.call(t, "POST", "/device/say", `{"key":"k","text":"What is on today?"}`)
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"Coder, ship it"}`); got.status != 409 || len(f.said) != 1 {
		t.Errorf("%d %s after %d deliveries, want 409 and nothing more said", got.status, got.body, len(f.said))
	}
}

// Nor does a key used before make work that was asked for of work that was not, or the other way round.
func TestUnderAKeyUsedBeforeItStaysAskedForOrNot(t *testing.T) {
	t.Parallel()

	for first, second := range map[string]string{"true": "false", "false": "true"} {
		f := chatting()
		body := func(unasked string) string {
			return `{"key":"k","text":"Go on.","notice":true,"bot_id":"` + f.bots[1].Bot.ID.String() + `","unasked":` + unasked + `}`
		}
		f.call(t, "POST", "/device/say", body(first))
		if got := f.call(t, "POST", "/device/say", body(second)); got.status != 409 || len(f.said) != 1 {
			t.Errorf("unasked %s, then %s: %d %s after %d deliveries, want 409 and nothing more said", first, second, got.status, got.body, len(f.said))
		}
		if got := f.call(t, "POST", "/device/say", body(first)); got.status != 200 {
			t.Errorf("unasked %s, said again: %d %s, want the rest of it", first, got.status, got.body)
		}
	}
}

// One agent may have two names there. Called by both, it is asked once.
func TestAnAgentCalledByTwoNamesIsAskedOnce(t *testing.T) {
	t.Parallel()

	f := chatting()
	alias := f.bot("coder", "Dev")
	alias.Bot.AgentID = f.bots[1].Bot.AgentID
	f.bots = append(f.bots, alias)
	_, _, first := frames(t, f.call(t, "POST", "/device/say", `{"key":"k","text":"Coder, Dev, ship it"}`).body)
	var open struct {
		To []taken `json:"to"`
	}
	if err := json.Unmarshal(first, &open); err != nil || len(open.To) != 1 || len(f.said) != 1 {
		t.Errorf("it was asked %d times, and told of as %+v (%v); want once", len(f.said), open.To, err)
	}
}

// Each stream reads the store as long as it is open, so a device has only so
// many. One too many is refused before anything is said, or the words would
// be at work and look unsaid.
func TestADeviceHasOnlySoManyStreamsOpen(t *testing.T) {
	t.Parallel()

	f, approval := asking()
	f.answering = func(int) bool { return true } // none ends by itself
	srv := f.serve(t)
	ctx, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	opened, client := make(chan int, maxStreams), testhttp.IsolatedClient(t)
	for range maxStreams {
		go func() {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/device/events", nil)
			req.Header.Set("Authorization", "Bearer "+f.key)
			resp, err := client.Do(req)
			if err != nil {
				opened <- 0
				return
			}
			opened <- resp.StatusCode
			<-ctx.Done()
			_ = resp.Body.Close()
		}()
	}
	for range maxStreams {
		if got := <-opened; got != 200 {
			t.Fatalf("one of the first %d: %d, want 200", maxStreams, got)
		}
	}
	if got := call(t, srv, "Bearer "+f.key, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 429 || len(f.said) != 0 {
		t.Errorf("one more: %d after %d deliveries, want 429 and nothing said", got.status, len(f.said))
	}
	if got := call(t, srv, "Bearer "+f.key, "POST", approval, `{"approve":true}`); got.status != 429 || len(f.decided) != 0 {
		t.Errorf("a yes: %d after %d decisions, want 429 and nothing decided", got.status, len(f.decided))
	}
	if got := call(t, srv, "Bearer "+f.key, "GET", "/device", ""); got.status != 200 {
		t.Errorf("what is no stream: %d, want 200", got.status)
	}
	hangUp()
	f.mu.Lock()
	f.answering = nil // from here an answer ends as it should
	f.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := call(t, srv, "Bearer "+f.key, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status == 200 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the streams that ended count still")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Signed out in the middle, a stream must stop: a stolen Mac may hold one
// open, reading.
func TestAStreamEndsWhenItsDeviceIsSignedOut(t *testing.T) {
	t.Parallel()

	for _, route := range []string{"POST /device/say", "GET /device/events"} {
		f := chatting()
		f.log = f.log[:2]
		f.answering = func(int) bool { return true } // it would never end by itself
		srv := f.serve(t)
		f.onceRead = func() {
			f.signedOut = &db.SignedOutDeviceRow{}
			f.log = append(f.log, stream.Envelope{Seq: 99, RunID: "r", Event: stream.TextMessageChunk{Delta: "secret"}})
		}
		method, path, _ := strings.Cut(route, " ")
		got := call(t, srv, "Bearer "+f.key, method, path, keyed[route])
		if got.status != 200 || strings.Contains(got.body, "secret") {
			t.Errorf("%s: %d %s; want it to end with nothing written after", route, got.status, got.body)
		}
	}
}

// A sign-out may go between a device's key being read and its words being
// stored, and cannot see what they begin. So it is looked for again once they
// are: a stolen Mac's last order must not go on. One that cannot be stopped is
// an error, and said again it is stopped then.
func TestWordsStoredAsTheirDeviceIsSignedOutAreStopped(t *testing.T) {
	t.Parallel()

	f := chatting()
	f.bots = append(f.bots, f.bot("ops", "Ops"))
	f.answering = func(int) bool { return true } // it would never end by itself
	f.deliver = func(int, *gateway.Delivered) error {
		f.signedOut = &db.SignedOutDeviceRow{}
		return nil
	}
	got := f.call(t, "POST", "/device/say", `{"key":"k","text":"Coder, Ops, ship it"}`)
	if got.status != 200 || strings.Contains(got.body, "event:") {
		t.Errorf("%d %s, want a stream that ends with nothing in it", got.status, got.body)
	}
	if !slices.Equal(f.stops, []int{2}) {
		t.Errorf("stopped after %v deliveries, want once, after both", f.stops)
	}

	// The first agent began something, and the second could not be reached.
	f = chatting()
	f.bots = append(f.bots, f.bot("ops", "Ops"))
	f.deliver = func(n int, _ *gateway.Delivered) error {
		if n == 2 {
			return errDown
		}
		return nil
	}
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"Coder, Ops, ship it"}`); got.status != 500 || !slices.Equal(f.stops, []int{2}) {
		t.Errorf("%d, stopped after %v deliveries; want 500 and what the first began looked for", got.status, f.stops)
	}

	f = chatting()
	f.stopErr = errDown
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 500 {
		t.Errorf("what it began could not be stopped: %d, want 500", got.status)
	}
}

func TestATeamOrAPersonGoneMeanwhileIsADeviceNotLinked(t *testing.T) {
	t.Parallel()

	for _, err := range []error{gateway.ErrTeamDeleted, gateway.ErrSenderGone} {
		f := chatting()
		f.deliver = func(int, *gateway.Delivered) error { return err }
		if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 401 {
			t.Errorf("%v: %d %q, want 401", err, got.status, got.body)
		}
	}
	for name, set := range map[string]func(*fake){
		"who answers cannot be read":   func(f *fake) { f.botsErr = errDown },
		"it cannot be delivered":       func(f *fake) { f.deliver = func(int, *gateway.Delivered) error { return errDown } },
		"what was said cannot be read": func(f *fake) { f.storedErr = errDown },
	} {
		f := chatting()
		set(f)
		if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 500 || strings.Contains(got.body, errDown.Error()) {
			t.Errorf("%s: %d %q, want 500 and no detail", name, got.status, got.body)
		}
	}
}

// asking is the fake with a request an agent made of the device's person.
func asking() (f *fake, path string) {
	f = chatting()
	f.maySelf = true
	root := uuid.New()
	f.approval = &db.DeviceApprovalRow{
		Approval:  db.Approval{ID: uuid.New(), TeamID: f.row.Device.TeamID, RootRunID: root, RequestedFor: &f.row.Device.UserID},
		SessionID: f.chat.ID, EventSeq: 42,
	}
	f.decide = func(a approvals.Answer) (db.Approval, error) { return f.approval.Approval, nil }
	return f, "/device/approvals/" + f.approval.Approval.ID.String()
}

func TestAYesFromADeviceIsItsPersonsAndTheAnswerGoesOn(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]approvals.Answer{
		`{"approve":true}`: {Approve: true},
		`{"approve":false,"reason":"not on a Friday"}`: {Reason: "not on a Friday"},
	} {
		f, path := asking()
		f.answering = func(n int) bool { return n < 2 }
		got := f.call(t, "POST", path, body)
		if got.status != 200 || len(f.decided) != 1 {
			t.Fatalf("%s: %d %s, %d decided", body, got.status, got.body, len(f.decided))
		}
		// The rest of who may answer: their own, by their role, and never the
		// team's, though an admin's role would let them on the dashboard.
		want.ApprovalID, want.TeamID, want.By = f.approval.Approval.ID, f.row.Device.TeamID, f.row.Device.UserID
		want.Via, want.MaySelf = "channel", true
		if f.decided[0] != want {
			t.Errorf("%s: decided %+v, want %+v", body, f.decided[0], want)
		}
		seqs, kinds, first := frames(t, got.body)
		if strings.Join(kinds, " ") != "decided text_message_chunk run_finished over" || seqs[0] != 42 {
			t.Errorf("%s: %v from %v, want what came after the request was read", body, kinds, seqs)
		}
		var d decided
		if err := json.Unmarshal(first, &d); err != nil || d.ApprovalID != want.ApprovalID || d.Approved != want.Approve {
			t.Errorf("%s: opened with %s, %v", body, first, err)
		}
		for _, a := range f.asked {
			if a.RunID == nil || *a.RunID != f.approval.Approval.RootRunID || a.MessageID != nil {
				t.Errorf("%s: asked about %+v, want the run that asked", body, a)
			}
		}
	}
}

func TestAPersonAnswersFromADeviceOnlyWhatIsTheirsToAnswer(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		err  error
		want int
		says string
	}{
		"not theirs":              {approvals.ErrNotAllowed, 403, "approver"},
		"answered already":        {approvals.ErrNotPending, 409, "answered already"},
		"too late":                {approvals.ErrExpired, 409, "expired"},
		"its run went meanwhile":  {pgx.ErrNoRows, 404, "not found"},
		"the person deleted":      {approvals.ErrAnswererGone, 401, ""},
		"it could not be written": {errDown, 500, ""},
	} {
		f, path := asking()
		f.maySelf = false
		f.decide = func(a approvals.Answer) (db.Approval, error) {
			if a.MaySelf || a.MayDecide {
				t.Errorf("%s: asked as someone who may, whose role does not", name)
			}
			return db.Approval{}, errors.Join(c.err, errors.New("the reason"))
		}
		got := f.call(t, "POST", path, `{"approve":true}`)
		if got.status != c.want || !strings.Contains(got.body, c.says) || strings.Contains(got.body, "the reason") {
			t.Errorf("%s: %d %q, want %d saying %q", name, got.status, got.body, c.want, c.says)
		}
	}

	f, path := asking()
	for name, c := range map[string]struct {
		path, body string
		want       int
	}{
		"one of another chat": {"/device/approvals/" + uuid.NewString(), `{"approve":true}`, 404},
		"an id that is none":  {"/device/approvals/soon", `{"approve":true}`, 400},
		"neither yes nor no":  {path, `{}`, 400},
		"not JSON":            {path, `yes`, 400},
		"a scope of its own":  {path, `{"approve":true,"scope":"run"}`, 400},
	} {
		if got := f.call(t, "POST", c.path, c.body); got.status != c.want || len(f.decided) != 0 {
			t.Errorf("%s: %d %q, %d decided; want %d and none", name, got.status, got.body, len(f.decided), c.want)
		}
	}
	f.mayErr = errDown
	if got := f.call(t, "POST", path, `{"approve":true}`); got.status != 500 || len(f.decided) != 0 {
		t.Errorf("the role cannot be read: %d, %d decided; want 500 and none: not known is not allowed", got.status, len(f.decided))
	}
}

// Answered, and only handing the run back failed: the sweep will, so the
// person's yes stands and they read on.
func TestAnAnswerRecordedIsFollowedThoughTheRunWasNotHandedBack(t *testing.T) {
	t.Parallel()

	f, path := asking()
	f.decide = func(approvals.Answer) (db.Approval, error) { return f.approval.Approval, errDown }
	got := f.call(t, "POST", path, `{"approve":true}`)
	if _, kinds, _ := frames(t, got.body); got.status != 200 || len(kinds) == 0 || kinds[0] != "decided" {
		t.Errorf("%d %s, want it decided and followed", got.status, got.body)
	}
}

// The connection may go right after a yes, and nothing told the app whether it
// was heard. It gives the same answer again, after the last event it saw, and
// hears the rest. Another answer, or anyone else's, is no answer any more.
func TestTheSameAnswerAgainIsHeardAgain(t *testing.T) {
	t.Parallel()

	by, someone := uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		status string
		by     *uuid.UUID
		body   string
		want   int
	}{
		"the same yes":           {"approved", &by, `{"approve":true}`, 200},
		"the same no":            {"denied", &by, `{"approve":false}`, 200},
		"a no after a yes":       {"approved", &by, `{"approve":false}`, 409},
		"a yes after a no":       {"denied", &by, `{"approve":true}`, 409},
		"someone else's yes":     {"approved", &someone, `{"approve":true}`, 409},
		"one that was cancelled": {"cancelled", nil, `{"approve":true}`, 409},
	} {
		f, path := asking()
		f.row.Device.UserID, f.approval.Approval.RequestedFor = by, &by
		f.decide = func(approvals.Answer) (db.Approval, error) {
			a := f.approval.Approval
			a.Status, a.DecidedBy = c.status, c.by
			return a, approvals.ErrNotPending
		}
		got := f.call(t, "POST", path+"?after=42", c.body)
		if got.status != c.want {
			t.Errorf("%s: %d %q, want %d", name, got.status, got.body, c.want)
		}
		if c.want != 200 {
			continue
		}
		if seqs, kinds, _ := frames(t, got.body); strings.Join(kinds, " ") != "decided text_message_chunk run_finished over" || seqs[0] != 42 {
			t.Errorf("%s: %v from %v, want what came after the last event the app saw", name, kinds, seqs)
		}
	}

	f, path := asking()
	if got := f.call(t, "POST", path+"?after=soon", `{"approve":true}`); got.status != 400 || len(f.decided) != 0 {
		t.Errorf("a place that is none: %d, %d decided; want 400 and none", got.status, len(f.decided))
	}
}

// A stream may begin in the middle of a run, whose first event said whose it
// is. So it opens with who is at work, once, on every route.
func TestAStreamSaysWhoWasAtWorkWhenItBegan(t *testing.T) {
	t.Parallel()

	coder, part := uuid.New(), uuid.New()
	for route, after := range map[string]int64{"POST /device/say": 41, "GET /device/events": 44, "POST approvals": 42} {
		f, path := asking()
		f.underWay = []db.ListRunsUnderWayRow{{ID: coder, AgentName: "coder"}, {ID: part, AgentName: "research", ParentRunID: &coder}}
		f.answering = func(n int) bool { return n < 4 }
		method, to, _ := strings.Cut(route, " ")
		if to == "approvals" {
			to = path
		}
		var envs []stream.Envelope
		if to == "/device/events" {
			time.AfterFunc(30*time.Millisecond, func() { f.write(45) })
			envs = f.reads(t, "", "", 2)
		} else {
			r := stream.NewReader(strings.NewReader(f.call(t, method, to, cmp.Or(keyed[route], `{"approve":true}`)).body))
			for env, err := r.Next(); err == nil; env, err = r.Next() {
				envs = append(envs, env)
			}
			envs = envs[1:] // what became of the request
		}
		said := 0
		for _, env := range envs {
			if c, ok := env.Event.(stream.Custom); ok && c.Name == "at_work" {
				said++
			}
		}
		first, _ := envs[0].Event.(stream.Custom)
		want := `{"runs":[{"run_id":"` + coder.String() + `","agent":"coder"},{"run_id":"` + part.String() + `","agent":"research","parent_run_id":"` + coder.String() + `"}]}`
		if first.Name != "at_work" || string(first.Value) != want || envs[0].Seq != after || said != 1 || len(f.wayAfter) != 1 || f.wayAfter[0] != after {
			t.Errorf("%s: %d times, first %s %s at %d, asked after %v; want it once, first, at %d", route, said, first.Name, first.Value, envs[0].Seq, f.wayAfter, after)
		}
	}

	f := chatting()
	f.wayErr = errDown
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 200 || strings.Contains(got.body, errDown.Error()) || strings.Contains(got.body, "run_started") {
		t.Errorf("who is at work cannot be read: %d %s, want the stream ended", got.status, got.body)
	}
}

// Every step and look for a computer says whether anybody asked for it, on every
// route, and is else as its run wrote it. One of which that is not known is not
// sent, as it would be done without asking.
func TestAStepSaysWhetherAnybodyAskedForIt(t *testing.T) {
	t.Parallel()

	fired, theirs := uuid.New(), uuid.New()
	step := func(seq int64, run uuid.UUID, is string) stream.Envelope {
		return stream.Envelope{Seq: seq, RunID: run.String(), Event: stream.Custom{Name: "device", Value: json.RawMessage(is)}}
	}
	for route := range map[string]bool{"POST /device/say": true, "GET /device/events": true, "POST approvals": true} {
		f, path := asking()
		f.unasked = map[uuid.UUID]bool{fired: true, theirs: false}
		f.log = append(f.log,
			step(45, fired, `{"device_id":"d","do":"press \"Send\""}`), step(46, theirs, `{"device_id":"d","do":"press 2"}`),
			step(47, fired, `{"device_id":"d","look":"l","at":["22:08:21"]}`), stream.Envelope{Seq: 48, RunID: fired.String(), Event: stream.Custom{Name: "other", Value: json.RawMessage(`{"do":"x"}`)}})
		f.answering = func(n int) bool { return n < 4 }
		method, to, _ := strings.Cut(route, " ")
		if to == "approvals" {
			to = path
		}
		var envs []stream.Envelope
		if to == "/device/events" {
			envs = f.reads(t, "", "44", 5)
		} else {
			r := stream.NewReader(strings.NewReader(f.call(t, method, to, cmp.Or(keyed[route], `{"approve":true}`)).body))
			for env, err := r.Next(); err == nil; env, err = r.Next() {
				envs = append(envs, env)
			}
		}
		got := map[int64]string{}
		for _, env := range envs {
			if is, ok := env.Event.(stream.Custom); ok && env.Seq >= 45 && env.RunID != "" {
				got[env.Seq] = string(is.Value)
			}
		}
		want := map[int64]string{
			45: `{"device_id":"d","do":"press \"Send\"","unasked":true}`, 46: `{"device_id":"d","do":"press 2","unasked":false}`,
			47: `{"at":["22:08:21"],"device_id":"d","look":"l","unasked":true}`, 48: `{"do":"x"}`,
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: %v, want %v", route, got, want)
		}
		if len(f.unaskedFor) != 2 {
			t.Errorf("%s: asked about %v, want each run once", route, f.unaskedFor)
		}
	}

	f := chatting()
	f.log = append(f.log, step(45, fired, `{"device_id":"d","do":"press \"Send\""}`))
	f.answering = func(n int) bool { return n < 4 }
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); strings.Contains(got.body, "Send") || strings.Contains(got.body, errDown.Error()) {
		t.Errorf("it is not known whether anybody asked for it, and it is sent: %s", got.body)
	}

	f = chatting()
	f.unasked = map[uuid.UUID]bool{fired: true}
	f.log = append(f.log, step(45, fired, `null`))
	f.answering = func(n int) bool { return n < 4 }
	if got := f.call(t, "POST", "/device/say", `{"key":"k","text":"hello"}`); got.status != 200 || strings.Contains(got.body, `"device"`) {
		t.Errorf("an event that asks nothing: %d %s, want the stream ended", got.status, got.body)
	}
}

// events are the numbers of what reads gives.
func (f *fake) events(t *testing.T, query, last string, n int) []int64 {
	t.Helper()
	var seqs []int64
	for _, env := range f.reads(t, query, last, n) {
		seqs = append(seqs, env.Seq)
	}
	return seqs
}

// reads is a stream that never ends by itself, until n events came.
func (f *fake) reads(t *testing.T, query, last string, n int) []stream.Envelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", f.serve(t).URL+"/device/events"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.key)
	if last != "" {
		req.Header.Set("Last-Event-ID", last)
	}
	res, err := testhttp.IsolatedClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("%d %s", res.StatusCode, b)
	}
	var envs []stream.Envelope
	r := stream.NewReader(res.Body)
	for len(envs) < n {
		env, err := r.Next()
		if err != nil {
			t.Fatalf("after %v: %v", envs, err)
		}
		envs = append(envs, env)
	}
	return envs
}

func (f *fake) write(seq int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, stream.Envelope{Seq: seq, RunID: "r2", Event: stream.RunStarted{Agent: "helper"}})
}

// A Mac that slept gets what it missed; one that never listened starts with
// what comes next, rather than with a chat of months.
func TestEventsGoOnFromTheLastOneTheDeviceSaw(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		query, last string
		want        []int64
	}{
		// Each opens with where it begins, which is what an app goes on from
		// when it loses its connection before anything comes.
		"by its header":      {"", "42", []int64{42, 43, 44, 45}},
		"by the address":     {"?after=43", "", []int64{43, 44, 45}},
		"from the beginning": {"?after=0", "", []int64{0, 40, 41, 42, 43, 44, 45}},
		"having seen none":   {"", "", []int64{44, 45}},
	} {
		f := chatting()
		time.AfterFunc(30*time.Millisecond, func() { f.write(45) })
		got := f.events(t, c.query, c.last, len(c.want))
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("%s: %v, want %v", name, got, c.want)
				break
			}
		}
		if len(f.asked) != 0 {
			t.Errorf("%s: a stream of no answer asked whether one is written", name)
		}
	}
}

func TestEventsWaitForAChatThatHasNotBegun(t *testing.T) {
	t.Parallel()

	f := newFake()
	f.begins = &db.DeviceChatRow{ID: uuid.New(), EventSeq: 1}
	f.write(1)
	f.write(2)
	if got := f.events(t, "", "", 3); got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Errorf("events %v, want all of the chat once it begins, after where that is", got)
	}

	// Before it does, the stream says from where it begins: an app that lost it
	// meanwhile would else start with the next event, and miss the first ones.
	first := newFake().reads(t, "", "", 1)[0]
	if at, _ := first.Event.(stream.Custom); at.Name != "at_work" || string(at.Value) != `{"runs":[]}` || first.Seq != 0 {
		t.Errorf("it opens with %s %s at %d, want at_work of nobody at 0", at.Name, at.Value, first.Seq)
	}
}

func TestEventsThatCannotBeFollowedAreRefusedBeforeTheyBegin(t *testing.T) {
	t.Parallel()

	f := chatting()
	if got := f.call(t, "GET", "/device/events?after=soon", ""); got.status != 400 {
		t.Errorf("a place that is none: %d %q, want 400", got.status, got.body)
	}
	f.chatErr = errDown
	if got := f.call(t, "GET", "/device/events", ""); got.status != 500 || strings.Contains(got.body, errDown.Error()) {
		t.Errorf("the chat cannot be read: %d %q, want 500", got.status, got.body)
	}
	f.chatErr = nil
	f.logErr = errDown
	// Begun already, a stream can only end: the app comes back for the rest.
	if got := f.call(t, "GET", "/device/events", ""); got.status != 200 || strings.Contains(got.body, errDown.Error()) {
		t.Errorf("the events cannot be read: %d %q, want the stream ended", got.status, got.body)
	}
}

// A run's last words are written in the same moment it ends. Whether it has
// ended is asked first and the chat read after, so they are in what is read:
// the other way round, a run that ends in between loses them.
func TestTheLastWordsOfAnAnswerAreNotLostToItsEnd(t *testing.T) {
	t.Parallel()

	f := chatting()
	last := f.log[len(f.log)-1]
	f.log = f.log[:len(f.log)-1]
	f.answering = func(int) bool {
		f.log = append(f.log, last) // it ends just as this is asked
		return false
	}
	_, kinds, _ := frames(t, f.call(t, "POST", "/device/say", `{"key":"k","text":"What is on today?"}`).body)
	if len(kinds) < 2 || kinds[len(kinds)-2] != "run_finished" || kinds[len(kinds)-1] != "over" {
		t.Errorf("the stream ended after %v, want its last event in it", kinds)
	}
}

// An answer longer than a page is sent whole: "over" asked before the last
// page is read must not end it there.
func TestALongAnswerIsSentToItsEnd(t *testing.T) {
	t.Parallel()

	f := chatting()
	f.log = nil
	for i := range 350 {
		f.log = append(f.log, stream.Envelope{Seq: int64(42 + i), RunID: "r", Event: stream.TextMessageChunk{Delta: "word "}})
	}
	seqs, kinds, _ := frames(t, f.call(t, "POST", "/device/say", `{"key":"k","text":"tell me everything"}`).body)
	if len(seqs) != 352 || seqs[350] != 391 || seqs[351] != 391 || slices.Index(kinds, "over") != 351 {
		t.Errorf("%d events, the last %d; want all 350 after the opening, and that it is over", len(seqs), seqs[len(seqs)-1])
	}
}
