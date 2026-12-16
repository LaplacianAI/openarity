package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

func (f *inboxStore) GetShownReply(_ context.Context, arg db.GetShownReplyParams) (db.GetShownReplyRow, error) {
	key := arg.RunID.String() + ":" + strconv.Itoa(int(arg.EventSeq)) + "/" + arg.SessionID.String()
	if row, ok := f.shown[key]; ok {
		return row, nil
	}
	return db.GetShownReplyRow{}, pgx.ErrNoRows
}

func (f *inboxStore) GetShownEvent(_ context.Context, arg db.GetShownEventParams) ([]byte, error) {
	key := arg.RunID.String() + ":" + strconv.Itoa(int(arg.Seq)) + "/" + arg.SessionID.String()
	if spec, ok := f.events[key]; ok {
		return spec, nil
	}
	return nil, pgx.ErrNoRows
}

func (f *inboxStore) GetSurfaceChoice(_ context.Context, arg db.GetSurfaceChoiceParams) (string, error) {
	for _, m := range f.stored {
		if m.SessionID == arg.SessionID && choiceSurface(m.Choice) == arg.Surface {
			return m.Text, nil
		}
	}
	return "", pgx.ErrNoRows
}

func choiceSurface(record []byte) string {
	var c struct {
		Surface string `json:"surface"`
	}
	if json.Unmarshal(record, &c) != nil {
		return ""
	}
	return c.Surface
}

const pauseDigest = `{"components":[{"id":"root","component":"Column","children":["t","pick"]},
  {"id":"t","component":"Text","text":"Digest spent 41k this week."},
  {"id":"pick","component":"ChoicePicker","label":"Pause Digest?","variant":"VARIANT",
   "options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"},{"label":"Later","value":"l"}]}]}`

// show has a run show a surface in the conversation d is in, as show's
// reply stores it, and says how a tap names it.
func (a *answering) show(t *testing.T, d Delivery, multi bool) (run uuid.UUID, ref string) {
	t.Helper()
	variant := "mutuallyExclusive"
	if multi {
		variant = "multipleSelection"
	}
	return a.showSurface(t, d, strings.Replace(pauseDigest, "VARIANT", variant, 1))
}

// showSurface has a run show these components in the conversation d is in,
// stored as show's reply stores them, and says how a tap names them.
func (a *answering) showSurface(t *testing.T, d Delivery, components string) (run uuid.UUID, ref string) {
	t.Helper()
	s, err := surface.Parse([]byte(components), nil)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.store.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: a.ch.TeamID, ChannelID: a.ch.ID, ProviderRef: d.Session.Ref, Kind: string(d.Session.Kind),
	})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := json.Marshal(surface.Detail{Surface: msg})
	if err != nil {
		t.Fatal(err)
	}
	run = uuid.New()
	ref = run.String() + ":7"
	if a.store.shown == nil {
		a.store.shown = map[string]db.GetShownReplyRow{}
	}
	a.store.shown[ref+"/"+session.ID.String()] = db.GetShownReplyRow{RunID: run, Text: s.Plain(), Detail: detail}
	return run, ref
}

// showStreamed has a run show a surface in the conversation d is in, as a
// conversation read on its stream has it: by its ui event, with no reply.
func (a *answering) showStreamed(t *testing.T, d Delivery) (run uuid.UUID, ref string) {
	t.Helper()
	s, err := surface.Parse([]byte(strings.Replace(pauseDigest, "VARIANT", "mutuallyExclusive", 1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.store.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: a.ch.TeamID, ChannelID: a.ch.ID, ProviderRef: d.Session.Ref, Kind: string(d.Session.Kind),
	})
	if err != nil {
		t.Fatal(err)
	}
	run = uuid.New()
	ref = run.String() + ":7"
	if a.store.events == nil {
		a.store.events = map[string][]byte{}
	}
	a.store.events[ref+"/"+session.ID.String()] = msg
	return run, ref
}

// A tap on a surface only the stream showed, the dashboard's, is matched by
// the run's ui event: stored as the words chosen with its choice, and the
// run started. Nothing is posted to settle it; the stream shows it.
func TestATapOnASurfaceTheStreamShowedIsMatchedByItsEvent(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("dash-1", "")
	_, ref := a.showStreamed(t, d)
	got := a.deliverOne(t, tapOn(d, ref, "", 1))
	m := a.store.stored[a.ch.ID.String()+"/dash-1"]
	if m.Text != "Pause Digest? → No" || !strings.Contains(string(m.Choice), `"surface":"`+ref+`"`) || !strings.Contains(string(m.Choice), `"values":["n"]`) {
		t.Fatalf("stored %q with choice %s; want the words chosen and the choice", m.Text, m.Choice)
	}
	if got.Run == uuid.Nil || got.Unanswered != "" {
		t.Errorf("delivered %+v; want a run started", got)
	}
	if len(a.store.notices) != 0 {
		t.Errorf("notices %+v; want none: the stream shows the surface settled", a.store.notices)
	}

	// A second tap from the dashboard is told by its answer, and nothing is
	// posted where nothing reads it.
	d2 := delivery("dash-2", "")
	d2.UserID = d.UserID
	again := a.deliverOne(t, tapOn(d2, ref, "", 0))
	if again.Unanswered != "a choice on a surface already answered" {
		t.Errorf("the second tap: %+v; want it told the surface was answered", again)
	}
	if len(a.store.notices) != 0 {
		t.Errorf("notices %+v; want none for the dashboard's second tap", a.store.notices)
	}
}

// A tap naming a surface another conversation's run showed is refused: its
// event is found only in its own session.
func TestATapOnAnotherConversationsStreamedSurfaceIsRefused(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	other := delivery("x", "")
	other.Session.Ref = "c-other"
	_, ref := a.showStreamed(t, other)
	got := a.deliverOne(t, tapOn(delivery("dash-3", ""), ref, "", 0))
	if got.Unanswered != "a choice on nothing shown in this conversation" {
		t.Errorf("delivered %+v; want it refused", got)
	}
	if _, ok := a.store.stored[a.ch.ID.String()+"/dash-3"]; ok {
		t.Error("the tap was stored")
	}
}

// A tap on a surface that is shown, naming options it does not offer, is
// told so, not that nothing was shown: one it lacks, or two on a choice of
// one. Nothing is stored, so the surface stays open.
func TestATapOnOptionsTheSurfaceDoesNotOfferSaysSo(t *testing.T) {
	t.Parallel()

	for name, at := range map[string][]int{"an option it lacks": {5}, "two on a choice of one": {0, 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			d := delivery("dash-1", "")
			_, ref := a.showStreamed(t, d)
			got := a.deliverOne(t, tapOn(d, ref, "", at...))
			if got.Unanswered != notOffered || got.Message != uuid.Nil {
				t.Errorf("delivered %+v; want it refused as %q", got, notOffered)
			}
			if _, ok := a.store.stored[a.ch.ID.String()+"/dash-1"]; ok {
				t.Error("the tap was stored")
			}
		})
	}
}

// A channel's tap names a surface its reply posted: one only the stream
// showed is nothing shown on the channel, refused before it is stored, while
// the dashboard's tap on the same surface still answers it.
func TestAChannelTapOnASurfaceOnlyTheStreamShowedIsRefused(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-1", "")
	_, ref := a.showStreamed(t, d)
	if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 1)); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.store.stored[a.ch.ID.String()+"/tap-1"]; ok {
		t.Error("the channel's tap was stored")
	}
	if len(a.store.created) != 0 || len(a.store.notices) != 0 {
		t.Errorf("created %d runs and %d notices; want none", len(a.store.created), len(a.store.notices))
	}

	d2 := delivery("dash-1", "")
	d2.UserID = d.UserID
	if got := a.deliverOne(t, tapOn(d2, ref, "", 1)); got.Run == uuid.Nil {
		t.Errorf("the dashboard's tap: %+v; want a run started", got)
	}
}

func tapOn(d Delivery, ref, handle string, at ...int) Delivery {
	d.Text = "whatever the platform says was pressed"
	d.Choice = &Choice{Surface: ref, Options: at}
	if handle != "" {
		d.Choice.Handle = json.RawMessage(handle)
	}
	return d
}

// voteOn is a poll's vote on the surface ref names: the hash of each option
// named, as WhatsApp sends it, and no handle.
func voteOn(d Delivery, ref string, options ...string) Delivery {
	d.Text = ""
	d.Choice = &Choice{Surface: ref}
	for _, o := range options {
		sum := sha256.Sum256([]byte(o))
		d.Choice.Hashes = append(d.Choice.Hashes, sum[:])
	}
	return d
}

// A poll's vote is a tap by hash: matched against the options as the poll
// drew them, stored as the words chosen, the first answering. The poll shows
// the vote, so the first is told nothing; a later one is told in the chat.
func TestAVoteIsATapByItsOptionsHash(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("vote-1", "")
	_, ref := a.show(t, d, false)
	if err := a.deliver(t, voteOn(d, ref, "No")); err != nil {
		t.Fatal(err)
	}
	if m := a.store.stored[a.ch.ID.String()+"/vote-1"]; m.Text != "Pause Digest? → No" || !strings.Contains(string(m.Choice), `"values":["n"]`) {
		t.Errorf("stored %q %s, want the question and the label, with the value", m.Text, m.Choice)
	}
	if len(a.store.created) != 1 || len(a.store.notices) != 0 {
		t.Fatalf("started %d, noticed %+v; want a run and no notice", len(a.store.created), a.store.notices)
	}
	if err := a.deliver(t, voteOn(delivery("vote-2", ""), ref, "Yes")); err != nil {
		t.Fatal(err)
	}
	if len(a.store.notices) != 1 || a.store.notices[0].Text != "Already answered: Pause Digest? → No" {
		t.Errorf("the later vote was told %+v", a.store.notices)
	}
}

// A poll's options are each their own: a repeated label is numbered, one
// longer than an option holds cut, so every hash names one option.
func TestChoicePollOptionsAreEachTheirOwn(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("é", 120)
	for name, tc := range map[string]struct{ labels, want []string }{
		"distinct labels as they are": {[]string{"Yes", "No"}, []string{"Yes", "No"}},
		"a repeat numbered":           {[]string{"Yes", "Yes", "Yes"}, []string{"Yes", "Yes (2)", "Yes (3)"}},
		"a number taken already":      {[]string{"Yes", "Yes", "Yes (2)"}, []string{"Yes", "Yes (2)", "Yes (2) (2)"}},
		"exactly 100 kept":            {[]string{strings.Repeat("a", 100), "b"}, []string{strings.Repeat("a", 100), "b"}},
		"a long label cut":            {[]string{long}, []string{strings.Repeat("é", 99) + "…"}},
		"two cut alike, numbered":     {[]string{long, long + "x"}, []string{strings.Repeat("é", 99) + "…", strings.Repeat("é", 95) + "… (2)"}},
		"an approval's option":        {[]string{"Approve 7K2F", "Decline 7K2F"}, []string{"Approve 7K2F (2)", "Decline 7K2F (2)"}},
		"approving more words":        {[]string{"Approve the plan", "Approve"}, []string{"Approve the plan", "Approve"}},
		"one word that is no code":    {[]string{"Approve all", "Decline offer"}, []string{"Approve all", "Decline offer"}},
		"a code's shape, not its letters": {
			[]string{"Approve 7k2f", "Approve 7K2O", "Approve 7K2FX", "Approve  7K2F"},
			[]string{"Approve 7k2f", "Approve 7K2O", "Approve 7K2FX", "Approve  7K2F"},
		},
		"another word before a code": {[]string{"Allow 7K2F"}, []string{"Allow 7K2F"}},
		"a numbered one, then the approval's": {
			[]string{"Approve 7K2F (2)", "Approve 7K2F"},
			[]string{"Approve 7K2F (2)", "Approve 7K2F (3)"},
		},
		"the approval's, then a numbered one": {
			[]string{"Approve 7K2F", "Approve 7K2F (2)"},
			[]string{"Approve 7K2F (2)", "Approve 7K2F (2) (2)"},
		},
		"the approval's twice": {[]string{"Approve 7K2F", "Approve 7K2F"}, []string{"Approve 7K2F (2)", "Approve 7K2F (3)"}},
		"no code, twice":       {[]string{"Approve all", "Approve all"}, []string{"Approve all", "Approve all (2)"}},
	} {
		t.Run(name, func(t *testing.T) {
			var c surface.Choice
			for _, l := range tc.labels {
				c.Options = append(c.Options, surface.Option{Label: l})
			}
			if got := drawnWithin(t, c); !slices.Equal(got, tc.want) {
				t.Errorf("options = %q, want %q", got, tc.want)
			}
		})
	}
}

// drawnWithin is ChoicePollOptions, failed rather than waited on when it
// does not end in 5 seconds: its numbering loops until a name is free, and a
// broken guard would loop forever under the package's 20 minute timeout.
// A loop that never ends is left spinning in its goroutine until the test
// binary exits; it fails the test either way.
func drawnWithin(t *testing.T, c surface.Choice) []string {
	t.Helper()
	done := make(chan []string, 1)
	go func() { done <- ChoicePollOptions(c) }()
	select {
	case got := <-done:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("ChoicePollOptions did not end")
		return nil
	}
}

// A vote on a choice labelled as an approval's option, its poll's record
// gone, is matched by hash against the requests waiting: it must answer none.
func TestAChoiceLabelledAsAnApprovalAnswersNoRequest(t *testing.T) {
	t.Parallel()

	c := surface.Choice{Options: []surface.Option{{Label: "Approve 7K2F"}, {Label: "Decline 7K2F"}}}
	for _, o := range ChoicePollOptions(c) {
		sum := sha256.Sum256([]byte(o))
		if d, ok := pollChoice("7K2F", [][]byte{sum[:]}); ok {
			t.Errorf("a vote for %q decides request 7K2F: %s", o, d)
		}
	}
}

// A tap is the person's answer in words: stored as the question and what was
// chosen, with the choice kept, and read as a typed message is, here starting
// the run. In a group it asks with no mention, as a tap on the bot's prompt
// does. Where it was tapped, the controls settle to say who chose what.
func TestATapIsStoredAsTheWordsOfWhatWasChosen(t *testing.T) {
	t.Parallel()

	for name, group := range map[string]bool{"direct": false, "a group, no mention": true} {
		t.Run(name, func(t *testing.T) {
			a := newAnswering()
			d := delivery("tap-1", "")
			if group {
				d = inGroup(d, false)
			}
			run, ref := a.show(t, d, false)
			if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 1)); err != nil {
				t.Fatal(err)
			}
			m := a.store.stored[a.ch.ID.String()+"/tap-1"]
			if m.Text != "Pause Digest? → No" || m.Answer {
				t.Errorf("stored %q (answer %v), want the question and the label, in the conversation", m.Text, m.Answer)
			}
			if choiceSurface(m.Choice) != ref || !strings.Contains(string(m.Choice), `"values":["n"]`) {
				t.Errorf("choice = %s, want the surface and the value", m.Choice)
			}
			if len(a.store.created) != 1 || a.store.created[0].Input != "Pause Digest? → No" {
				t.Fatalf("created %+v, want one run reading the choice", a.store.created)
			}
			if len(a.store.notices) != 1 {
				t.Fatalf("notices = %+v, want the settling one", a.store.notices)
			}
			n := a.store.notices[0]
			var rn ReplyNotice
			if err := json.Unmarshal(n.Detail, &rn); err != nil {
				t.Fatal(err)
			}
			if n.RunID != run || n.Text != "Asha chose No for “Pause Digest?”." || !rn.Settled || rn.Private || string(rn.Handle) != `{"h":1}` {
				t.Errorf("notice = %+v %+v, want the run's, settled, saying who chose what", n, rn)
			}
			// The reply that showed it, as stored, for the platform to redraw.
			shown := a.store.shown[ref+"/"+choiceSession(t, a)]
			if o := rn.Original; o == nil || o.Kind != "event" || o.Text != shown.Text || string(o.Detail) != string(shown.Detail) {
				t.Errorf("original = %+v, want the shown reply", rn.Original)
			}
		})
	}
}

// Several chosen read in the options' order, whatever order they came in.
func TestSeveralChosenReadInTheOptionsOrder(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-1", "")
	_, ref := a.show(t, d, true)
	if err := a.deliver(t, tapOn(d, ref, "", 2, 0)); err != nil {
		t.Fatal(err)
	}
	if got := a.store.stored[a.ch.ID.String()+"/tap-1"].Text; got != "Pause Digest? → Yes, Later" {
		t.Errorf("stored %q", got)
	}
	// No handle: the message is the answer, and nothing else is said.
	if len(a.store.notices) != 0 {
		t.Errorf("notices = %+v, want none for a platform that gave no handle", a.store.notices)
	}
}

// The first tap answers. A later one, from anyone, is kept out of the
// conversation, starts nothing, and is told privately what was chosen.
func TestOnlyTheFirstTapAnswers(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-1", "")
	_, ref := a.show(t, d, false)
	if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 0)); err != nil {
		t.Fatal(err)
	}
	second := tapOn(delivery("tap-2", ""), ref, `{"h":2}`, 1)
	if err := a.deliver(t, second); err != nil {
		t.Fatal(err)
	}
	m := a.store.stored[a.ch.ID.String()+"/tap-2"]
	if !m.Answer || m.Choice != nil {
		t.Errorf("the later tap was stored as %+v; want it kept out of reads, with no choice", m)
	}
	if len(a.store.created) != 1 {
		t.Fatalf("started %d runs, want the first tap's alone", len(a.store.created))
	}
	if steers := a.store.steers[a.store.created[0].ID]; len(steers) != 0 {
		t.Errorf("the later tap steered the run: %q", steers)
	}
	if len(a.store.notices) != 2 {
		t.Fatalf("notices = %+v", a.store.notices)
	}
	var rn ReplyNotice
	if err := json.Unmarshal(a.store.notices[1].Detail, &rn); err != nil {
		t.Fatal(err)
	}
	if a.store.notices[1].Text != "Already answered: Pause Digest? → Yes" || !rn.Private || rn.Settled || string(rn.Handle) != `{"h":2}` {
		t.Errorf("the later tap was told %q %+v", a.store.notices[1].Text, rn)
	}
}

// A tap naming nothing a person could have tapped here is refused before it
// is stored: nothing in the conversation, no run, no notice, and the surface
// still open.
func TestATapNamingNothingShownHereIsRefused(t *testing.T) {
	t.Parallel()

	cases := map[string]func(a *answering, ref string) Delivery{
		"another conversation's surface": func(_ *answering, ref string) Delivery {
			d := delivery("tap-1", "")
			d.Session.Ref = "c-other"
			return tapOn(d, ref, "", 0)
		},
		"a position past the last option": func(_ *answering, ref string) Delivery {
			return tapOn(delivery("tap-1", ""), ref, "", 3)
		},
		"two values where one may be chosen": func(_ *answering, ref string) Delivery {
			return tapOn(delivery("tap-1", ""), ref, "", 0, 1)
		},
		"a negative position": func(_ *answering, ref string) Delivery {
			return tapOn(delivery("tap-1", ""), ref, "", -1)
		},
		"a ref with a padded sequence": func(_ *answering, ref string) Delivery {
			return tapOn(delivery("tap-1", ""), strings.Replace(ref, ":7", ":07", 1), "", 0)
		},
		"a vote for an option the poll does not have": func(_ *answering, ref string) Delivery {
			return voteOn(delivery("tap-1", ""), ref, "Maybe")
		},
		"two votes where one may be chosen": func(_ *answering, ref string) Delivery {
			return voteOn(delivery("tap-1", ""), ref, "Yes", "No")
		},
		"a vote from another conversation": func(_ *answering, ref string) Delivery {
			d := delivery("tap-1", "")
			d.Session.Ref = "c-other"
			return voteOn(d, ref, "Yes")
		},
		"a vote from a sender who may not start runs": func(a *answering, ref string) Delivery {
			a.store.mayNot = true
			return voteOn(delivery("tap-1", ""), ref, "Yes")
		},
		"a hash cut short": func(_ *answering, ref string) Delivery {
			d := voteOn(delivery("tap-1", ""), ref, "Yes")
			d.Choice.Hashes[0] = d.Choice.Hashes[0][:31]
			return d
		},
		"a sender who may not start runs": func(a *answering, ref string) Delivery {
			a.store.mayNot = true
			return tapOn(delivery("tap-1", ""), ref, "", 0)
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			a := newAnswering()
			_, ref := a.show(t, delivery("x", ""), false)
			d := build(a, ref)
			if err := a.deliver(t, d); err != nil {
				t.Fatal(err)
			}
			if len(a.store.stored) != 0 || len(a.store.created) != 0 || len(a.store.notices) != 0 {
				t.Errorf("stored %d, started %d, noticed %d; want nothing", len(a.store.stored), len(a.store.created), len(a.store.notices))
			}
			if !strings.Contains(a.log.String(), "message not answered") {
				t.Errorf("the refusal was not logged: %s", a.log.String())
			}
		})
	}
}

// A tap's words are what was chosen, never a typed yes: an option labelled
// "Yes" on a surface with no question decides no approval waiting.
func TestATapIsNeverATypedAnswer(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-1", "")
	// A choice with no question, so its words are the label alone.
	run, ref := a.showSurface(t, d, `{"components":[{"id":"root","component":"ChoicePicker","options":[{"label":"yes","value":"y"},{"label":"no","value":"n"}]}]}`)
	a.store.pending = []db.Approval{{ID: uuid.New(), Code: "7K2F", RequestedFor: &d.UserID, RootRunID: run, Status: "pending"}}
	if err := a.deliver(t, tapOn(d, ref, "", 0)); err != nil {
		t.Fatal(err)
	}
	if got := a.store.stored[a.ch.ID.String()+"/tap-1"].Text; got != "yes" {
		t.Errorf("stored %q", got)
	}
	if len(a.store.decided) != 0 || len(a.store.notices) != 0 {
		t.Errorf("a tap was read as a typed yes: decided %v, notices %+v", a.store.decided, a.store.notices)
	}
}

func TestSurfaceRefIsARunAndASequence(t *testing.T) {
	t.Parallel()

	run := uuid.New()
	for ref, ok := range map[string]bool{
		run.String() + ":7":                  true,
		run.String() + ":0":                  true,
		run.String():                         false,
		run.String() + ":":                   false,
		run.String() + ":-1":                 false,
		run.String() + ":+7":                 false,
		run.String() + ":07":                 false,
		strings.ToUpper(run.String()) + ":7": false,
		run.String() + ":99999999999":        false,
		"not-a-uuid:7":                       false,
		run.String() + ":7:extra":            false,
		"{" + run.String() + "}:7":           false,
	} {
		t.Run(ref, func(t *testing.T) {
			if _, _, got := surfaceRef(ref); got != ok {
				t.Errorf("surfaceRef(%q) = %v, want %v", ref, got, ok)
			}
		})
	}
}

// A step's detail is drawn when it is a surface that still reads, and sent
// as its text otherwise: words, a detail that is not one, or a surface
// changed since it was stored.
func TestAStepCarriesItsSurfaceOnlyWhenItReads(t *testing.T) {
	t.Parallel()

	s, err := surface.Parse([]byte(strings.Replace(pauseDigest, "VARIANT", "mutuallyExclusive", 1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := s.Message("call-1")
	good, _ := json.Marshal(map[string]any{"surface": msg, "by": "researcher"})
	tampered := strings.Replace(string(good), `ChoicePicker`, `Image`, 1)

	out := Outbound{Kind: "event"}
	if err := withDetail(&out, good, time.Now()); err != nil || out.Surface == nil {
		t.Fatalf("withDetail = %v, %+v", err, out.Surface)
	}
	if out.Surface.By != "researcher" || string(out.Surface.Message) != string(msg) || len(out.Surface.Blocks) != 2 {
		t.Errorf("shown = %+v", out.Surface)
	}
	for name, detail := range map[string][]byte{
		"words":         nil,
		"not a surface": []byte(`{"caption":"x"}`),
		"not JSON":      []byte(`{`),
		"changed since": []byte(tampered),
	} {
		t.Run(name, func(t *testing.T) {
			out := Outbound{Kind: "event"}
			if err := withDetail(&out, detail, time.Now()); err != nil || out.Surface != nil {
				t.Errorf("withDetail = %v, %+v; want text", err, out.Surface)
			}
		})
	}
}

// Two first taps at once: both read the surface as open, and the index lets
// one in. The one that lost is delivered again, not refused to the platform:
// it is told what was chosen and starts nothing.
func TestATapThatLosesTheRaceIsToldWhatWasChosen(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-2", "")
	_, ref := a.show(t, d, false)
	a.store.rival = &db.InsertMessageParams{
		ExternalID: "tap-1", Text: "Pause Digest? → Yes",
		Choice: []byte(`{"surface":"` + ref + `","values":["y"]}`),
	}
	if err := a.deliver(t, tapOn(d, ref, `{"h":2}`, 1)); err != nil {
		t.Fatalf("Deliver = %v, want the lost tap told, not an error", err)
	}
	m := a.store.stored[a.ch.ID.String()+"/tap-2"]
	if !m.Answer || m.Choice != nil {
		t.Errorf("the losing tap was stored as %+v", m)
	}
	if len(a.store.created) != 0 {
		t.Errorf("the losing tap started %d runs", len(a.store.created))
	}
	if len(a.store.notices) != 1 || a.store.notices[0].Text != "Already answered: Pause Digest? → Yes" {
		t.Errorf("notices = %+v", a.store.notices)
	}
	// It lost, and was delivered again to find the winner.
	if a.store.rival != nil || len(a.store.committed) != 1 {
		t.Errorf("the race never happened: rival %v, committed %d", a.store.rival, len(a.store.committed))
	}
}

// Only a tap losing its surface's race is delivered again: any other
// unique violation, or one on a message that is no tap, is the error it was.
func TestOnlyALostTapIsDeliveredAgain(t *testing.T) {
	t.Parallel()

	race := &pgconn.PgError{Code: "23505", ConstraintName: "messages_one_choice_per_surface"}
	other := &pgconn.PgError{Code: "23505", ConstraintName: "messages_channel_id_external_id_key"}
	tapped := tapOn(delivery("t", ""), "r:1", "", 0)
	typed := delivery("t", "hi")
	for name, tc := range map[string]struct {
		m    Delivery
		err  error
		want bool
	}{
		"a tap that lost":            {tapped, fmt.Errorf("store message: %w", race), true},
		"a tap, another constraint":  {tapped, other, false},
		"a typed message, the index": {typed, race, false},
		"a tap, another error":       {tapped, errors.New("connection reset"), false},
		"a tap, no error":            {tapped, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := lostTap(tc.m, tc.err); got != tc.want {
				t.Errorf("lostTap = %v, want %v", got, tc.want)
			}
		})
	}
}

// A tap nothing could answer now (no run working, and none can start: no
// agent answers the conversation) is refused before it is stored, so the
// surface stays open.
func TestATapNothingCanAnswerLeavesTheSurfaceOpen(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.ch.AgentID = nil
	d := delivery("tap-1", "")
	_, ref := a.show(t, d, false)
	if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 0)); err != nil {
		t.Fatal(err)
	}
	if len(a.store.stored) != 0 || len(a.store.notices) != 0 {
		t.Errorf("stored %d, noticed %d; want the surface left open", len(a.store.stored), len(a.store.notices))
	}
	if !strings.Contains(a.log.String(), "no agent answers") {
		t.Errorf("the refusal does not say why: %s", a.log.String())
	}
}

// A tap is delivered again once, not until it lands: one that loses the race
// a second time is the error it was, for the platform to retry.
func TestATapThatLosesTwiceIsAnError(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-3", "")
	_, ref := a.show(t, d, false)
	a.store.rivals = 2
	err := a.deliver(t, tapOn(d, ref, "", 1))
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != "messages_one_choice_per_surface" {
		t.Fatalf("Deliver = %v, want the second loss", err)
	}
	if len(a.store.created) != 0 || len(a.store.notices) != 0 {
		t.Errorf("a tap that lost twice started %d runs and %d notices", len(a.store.created), len(a.store.notices))
	}
	// Both losses were spent, so it was delivered twice; no run shows a
	// third delivery did not follow, as one would have succeeded.
	if a.store.rivals != 0 {
		t.Errorf("delivered %d times, want 2", 2-a.store.rivals)
	}
}

// Where the channel answers is asked only of an open surface: a later tap on
// an answered one is told what was chosen wherever it is, as the first tap
// was taken where the channel answered.
func TestALaterTapIsToldEvenWhereTheChannelNoLongerAnswers(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-1", "")
	_, ref := a.show(t, d, false)
	if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 0)); err != nil {
		t.Fatal(err)
	}
	a.ch.AnswersIn = AnswersInGroups
	if err := a.deliver(t, tapOn(delivery("tap-2", ""), ref, `{"h":2}`, 1)); err != nil {
		t.Fatal(err)
	}
	m, ok := a.store.stored[a.ch.ID.String()+"/tap-2"]
	if !ok || !m.Answer || m.Choice != nil {
		t.Fatalf("the later tap was stored as %+v (%v); want it kept out of reads", m, ok)
	}
	if len(a.store.notices) != 2 || a.store.notices[1].Text != "Already answered: Pause Digest? → Yes" {
		t.Errorf("notices = %+v, want the later tap told what was chosen", a.store.notices)
	}
}

// A choice with no question settles as what was chosen alone.
func TestAChoiceWithNoQuestionSettlesAsWhatWasChosen(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("tap-1", "")
	_, ref := a.showSurface(t, d, `{"components":[{"id":"root","component":"ChoicePicker","options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}]}`)
	if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 1)); err != nil {
		t.Fatal(err)
	}
	if got := a.store.stored[a.ch.ID.String()+"/tap-1"].Text; got != "No" {
		t.Errorf("stored %q, want the label alone", got)
	}
	if len(a.store.notices) != 1 || a.store.notices[0].Text != "Asha chose No." {
		t.Errorf("notices = %+v", a.store.notices)
	}
}

// Where the channel answers is asked of a tap too: one from a chat it no
// longer answers in (answers_in changed since the surface was shown) is
// refused before it is stored, so nothing settles with no run to follow.
func TestATapWhereTheChannelNoLongerAnswersIsRefused(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.ch.AnswersIn = AnswersInGroups
	d := delivery("tap-1", "")
	_, ref := a.show(t, d, false)
	if err := a.deliver(t, tapOn(d, ref, `{"h":1}`, 0)); err != nil {
		t.Fatal(err)
	}
	if len(a.store.stored) != 0 || len(a.store.created) != 0 || len(a.store.notices) != 0 {
		t.Errorf("stored %d, started %d, noticed %d; want nothing", len(a.store.stored), len(a.store.created), len(a.store.notices))
	}
	if !strings.Contains(a.log.String(), "no longer answers") {
		t.Errorf("the refusal does not say why: %s", a.log.String())
	}
}

// choiceSession is the id of the session the one surface shown is in.
func choiceSession(t *testing.T, a *answering) string {
	t.Helper()
	for key := range a.store.shown {
		if _, session, ok := strings.Cut(key, "/"); ok {
			return session
		}
	}
	t.Fatal("nothing shown")
	return ""
}

// The dashboard tells a refused tap's causes apart by these words
// (choiceRefusal in apps/dashboard/src/lib/ask.ts, whose own test holds the
// same words): a change here fails this until the dashboard follows.
func TestARefusedTapIsWordedAsTheDashboardReadsIt(t *testing.T) {
	if notShown != "a choice on nothing shown in this conversation" {
		t.Errorf("notShown = %q; change the dashboard's choiceRefusal with it", notShown)
	}
	if notOffered != "a choice of options the surface does not offer" {
		t.Errorf("notOffered = %q; change the dashboard's choiceRefusal with it", notOffered)
	}
}
