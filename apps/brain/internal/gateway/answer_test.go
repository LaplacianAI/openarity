package gateway

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// answering is an Inbox over a fake store whose enqueuer and log the test can
// read afterwards.
type answering struct {
	store *inboxStore
	runs  *enqueued
	log   *bytes.Buffer
	inbox *Inbox
	ch    Channel
}

func newAnswering() *answering {
	store := newInboxStore()
	runs := &enqueued{store: store}
	log := &bytes.Buffer{}
	return &answering{
		store: store, runs: runs, log: log,
		inbox: NewInbox(store, runs, slog.New(slog.NewTextHandler(log, nil))),
		ch:    Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()},
	}
}

func (a *answering) deliver(t *testing.T, msgs ...Delivery) error {
	t.Helper()
	return a.inbox.Deliver(t.Context(), a.ch, msgs)
}

func inGroup(d Delivery, mentionsUs bool) Delivery {
	d.Session = Session{Ref: "room-1", Kind: SessionGroup}
	if mentionsUs {
		d.Mentions = []Mention{{SenderRef: "B-us", DisplayName: "openarity", IsUs: true}}
	}
	return d
}

// A direct message is the team's to answer: one hub run, for this message and
// this sender, handed to the workers once it is committed and not before.
func TestADirectMessageStartsOneRunAfterItIsStored(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "why did the export fail?")
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if len(a.store.created) != 1 {
		t.Fatalf("started %d runs, want 1", len(a.store.created))
	}
	run := a.store.created[0]
	if run.Input != d.Text || run.UserID == nil || *run.UserID != d.UserID ||
		run.MessageID == nil || *run.MessageID != a.store.ids[a.ch.ID.String()+"/m-1"] || run.TeamID != a.ch.TeamID {
		t.Errorf("run = %+v, want the message's text, sender, id and team", run)
	}
	if len(a.runs.runs) != 1 || a.runs.runs[0] != run.ID {
		t.Errorf("enqueued %v, want [%s]", a.runs.runs, run.ID)
	}
	if a.runs.early {
		t.Error("the run was handed to the workers before its transaction committed")
	}
}

// A provider retries what it did not see answered. The second delivery is the
// same message, and starts nothing.
func TestARedeliveryStartsNoSecondRun(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "hello")
	for range 2 {
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	if len(a.store.created) != 1 || len(a.runs.runs) != 1 {
		t.Errorf("started %d runs and enqueued %d, want 1 and 1", len(a.store.created), len(a.runs.runs))
	}
	if got := a.store.steers[a.store.created[0].ID]; len(got) != 0 {
		t.Errorf("the redelivery was steered into the run as %q; it is the message the run already has", got)
	}
}

// A bot's message never starts a run, even a bot someone bound: two bots that
// answer each other would run until the budget ran out.
func TestABotsMessageIsNeverAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "beep")
	d.Author.IsBot = true
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 || len(a.runs.runs) != 0 {
		t.Errorf("a bot's message started %d runs", len(a.store.created))
	}
	if len(a.store.stored) != 1 {
		t.Errorf("stored %d messages, want the bot's one: it is part of the conversation", len(a.store.stored))
	}
}

// A message from before the bot was there is part of the conversation and
// asks nothing, in a direct chat too: it is stored, and starts and steers no
// run.
func TestAHistoricalMessageIsStoredAndNeverAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "why did the export fail?")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	running := a.store.created[0].ID
	old := delivery("m-0", "from last week")
	old.Historical = true
	if err := a.deliver(t, old); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 1 || len(a.store.steers[running]) != 0 {
		t.Errorf("a historical message started %d runs and steered %d", len(a.store.created)-1, len(a.store.steers[running]))
	}
	if len(a.store.stored) != 2 {
		t.Errorf("stored %d messages, want both", len(a.store.stored))
	}
}

// In a group, people talk to each other. Only a message that mentions us asks
// the team anything.
func TestAGroupMessageIsAnsweredOnlyWhenItMentionsUs(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, inGroup(delivery("m-1", "lunch?"), false)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 {
		t.Fatalf("a group message that mentions nobody started %d runs", len(a.store.created))
	}
	if strings.Contains(a.log.String(), "not answered") {
		t.Error("a message that asked nothing was logged as unanswered")
	}

	if err := a.deliver(t, inGroup(delivery("m-2", "@openarity why did the export fail?"), true)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 1 {
		t.Errorf("a group message that mentions us started %d runs, want 1", len(a.store.created))
	}
}

// A mention of somebody else in a group is still people talking.
func TestMentioningSomeoneElseIsNotAskingUs(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := inGroup(delivery("m-1", "@bala can you look?"), false)
	d.Mentions = []Mention{{SenderRef: "U-bala", DisplayName: "bala"}}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 {
		t.Errorf("mentioning someone else started %d runs", len(a.store.created))
	}
}

// The kind is the session's, fixed by its first message: a later message
// claiming the group is a direct conversation does not make every line in it
// a question for the team.
func TestTheSessionsKindDecidesNotTheMessages(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, inGroup(delivery("m-1", "morning"), false)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	claims := delivery("m-2", "answer me")
	claims.Session = Session{Ref: "room-1", Kind: SessionDirect}
	if err := a.deliver(t, claims); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 {
		t.Errorf("a message claiming the group was direct started %d runs", len(a.store.created))
	}
}

// Approval bound the sender to a member once; starting a run asks again. A
// sender whose member may no longer start runs is stored and not answered,
// and the log says why.
func TestASenderWhoMayNotStartRunsIsNotAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.mayNot = true
	if err := a.deliver(t, delivery("m-1", "hello")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 {
		t.Errorf("started %d runs for a sender who may not", len(a.store.created))
	}
	if !strings.Contains(a.log.String(), "may not start runs") {
		t.Errorf("log = %q, want why the message was not answered", a.log)
	}
}

// A message of files alone asks that they be looked at, and a run can: its
// first message names them and its tools read them.
func TestAMessageOfFilesAloneIsAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "  \n ")
	d.Files = []Stored{{ObjectKey: "teams/x/objects/1", MediaType: "image/png", SizeBytes: 1, Filename: "a.png"}}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 1 || a.store.created[0].Input != "The message is the files sent with it." {
		t.Fatalf("started %+v", a.store.created)
	}
}

// With neither text nor a file there is nothing to answer.
func TestAMessageWithNothingInItIsNotAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "  \n ")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 {
		t.Errorf("started %d runs for a message with nothing in it", len(a.store.created))
	}
}

// A steer is text alone, so the files sent with it are named in it, for the
// run to find with attachments().
func TestASteerNamesTheFilesSentWithIt(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "why did the export fail?")); err != nil {
		t.Fatal(err)
	}
	running := a.store.created[0].ID
	d := delivery("m-2", "here is the log")
	d.Files = []Stored{{Filename: "export.log"}, {Filename: ""}}
	if err := a.deliver(t, d); err != nil {
		t.Fatal(err)
	}
	if got := a.store.steers[running]; len(got) != 1 || got[0] != "Asha: here is the log\n[sent with export.log, a file with no name]" {
		t.Fatalf("steers = %q", got)
	}
}

// A message for a conversation the team is already answering goes to that run,
// with who said it, rather than starting a second run alongside it.
func TestAMessageMidRunIsSteeredIntoIt(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "why did the export fail?")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	running := a.store.created[0].ID

	later := delivery("m-2", "it was the nightly one")
	if err := a.deliver(t, later); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 1 || len(a.runs.runs) != 1 {
		t.Errorf("started %d runs and enqueued %d, want the one already running", len(a.store.created), len(a.runs.runs))
	}
	if got := a.store.steers[running]; len(got) != 1 || got[0] != "Asha: it was the nightly one" {
		t.Errorf("steers = %q, want the message with its sender's name", got)
	}
	// Looked for, and steered, as its writer: whose access finds the run.
	who := a.store.agentAsked[len(a.store.agentAsked)-1].Person
	if who == nil || *who != later.UserID || len(a.store.steeredBy) != 1 || *a.store.steeredBy[0] != *who {
		t.Errorf("looked for as %v and steered by %v, want its writer", who, a.store.steeredBy)
	}
}

// A run may work the computer its words were said on where the person lets it,
// and is shown the window that came with them. Which computer sent the words is
// no leave to work it.
func TestARunIsGivenTheComputerItsPersonLetsItWork(t *testing.T) {
	t.Parallel()

	mac, picture := uuid.New(), []byte("a picture")
	for name, c := range map[string]struct {
		computer *Computer
		works    bool
		windows  int
	}{
		"not allowed":        {nil, false, 0},
		"allowed":            {&Computer{}, true, 0},
		"allowed, and shown": {&Computer{Screen: "App: Mail.", Picture: picture}, true, 1},
	} {
		a := newAnswering()
		d := delivery("m-1", "answer Dana")
		d.Device, d.Computer = &mac, c.computer
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		run := a.store.created[0]
		if works := run.DeviceID != nil && *run.DeviceID == mac; works != c.works || !works && run.DeviceID != nil {
			t.Errorf("%s: the run may work %v", name, run.DeviceID)
		}
		if len(a.store.windows) != c.windows || c.windows == 1 && !reflect.DeepEqual(a.store.windows[0], db.ShowComputerParams{RunID: run.ID, Screen: "App: Mail.", Picture: picture}) {
			t.Errorf("%s: it was shown %+v, want %d windows", name, a.store.windows, c.windows)
		}
	}

	// A run that cannot be shown the window is not started: it would answer
	// words about something it never saw.
	a := newAnswering()
	a.store.windowErr = errors.New("connection reset")
	d := delivery("m-1", "answer Dana")
	d.Device, d.Computer = &mac, &Computer{Screen: "App: Mail."}
	if err := a.deliver(t, d); err == nil || len(a.runs.runs) != 0 {
		t.Errorf("the window was not kept: %v, and %d runs started", err, len(a.runs.runs))
	}
}

// Words said to an agent at work on a computer are told with what it cannot know:
// that there is a window in front of the person it has not seen, that they speak
// on another computer, or that they do not let it work this one any more.
func TestWordsToAnAgentAtWorkSayWhatChangedOnTheComputer(t *testing.T) {
	t.Parallel()

	mac, book := uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		first    *Computer // the leave its first words came with
		device   *uuid.UUID
		computer *Computer
		told     string
	}{
		"a new window":        {&Computer{}, &mac, &Computer{Screen: "App: Notes."}, "\n[This may be about what is in front of them now: look before you go on.]"},
		"the same as before":  {&Computer{}, &mac, &Computer{}, ""},
		"from another":        {&Computer{}, &book, &Computer{Screen: "App: Notes."}, "\n[Said on another computer than the one you work. You cannot see that one: say so if this is about its screen.]"},
		"no leave any more":   {&Computer{}, &mac, nil, "\n[They do not let agents work this computer any more: write no more steps, and say what is not done.]"},
		"it works none":       {nil, &mac, &Computer{Screen: "App: Notes."}, ""},
		"not from a computer": {&Computer{}, nil, nil, ""},
	} {
		a := newAnswering()
		d := delivery("m-1", "answer Dana")
		d.Device, d.Computer = &mac, c.first
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		d = delivery("m-2", "make it Saturday")
		d.Device, d.Computer = c.device, c.computer
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("%s: Deliver: %v", name, err)
		}
		if got := a.store.steers[a.store.created[0].ID]; len(got) != 1 || got[0] != "Asha: make it Saturday"+c.told {
			t.Errorf("%s: steers = %q, want %q after the words", name, got, c.told)
		}
	}

	a := newAnswering()
	d := delivery("m-1", "answer Dana")
	d.Device, d.Computer = &mac, &Computer{}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	a.store.windowErr = errors.New("connection reset")
	d.ExternalID, d.Text = "m-2", "make it Saturday"
	if err := a.deliver(t, d); err == nil || len(a.store.steers[a.store.created[0].ID]) != 0 {
		t.Errorf("which computer it works could not be read: %v, and it was steered all the same", err)
	}
}

// A message while the run has a delegate at work goes to the delegate, which
// reads it at its next step, not to the root that waits for it to return.
func TestAMessageMidRunGoesToTheDelegateAtWork(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "render the episodes")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	root := a.store.created[0].ID
	delegate := uuid.New()
	a.store.working = map[uuid.UUID]uuid.UUID{root: delegate}

	if err := a.deliver(t, delivery("m-2", "use the darker theme")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.steers[delegate]; len(got) != 1 || got[0] != "Asha: use the darker theme" {
		t.Errorf("the delegate's steers = %q, want the message", got)
	}
	if got := a.store.steers[root]; len(got) != 0 {
		t.Errorf("the root was steered %q as well", got)
	}
}

// Words from the app come over the API, as the dashboard's do, but they are
// not the dashboard's: a request they give up is recorded as given up in a
// chat.
func TestWordsFromTheAppAreRecordedAsAChatsWords(t *testing.T) {
	t.Parallel()

	for via, device := range map[string]*uuid.UUID{"dashboard": nil, "channel": new(uuid.UUID)} {
		a := newAnswering()
		first := delivery("m-1", "email the invoice to Alice")
		if err := a.deliver(t, first); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		waiting := a.store.created[0].ID
		a.store.asking = []db.Approval{{ID: uuid.New(), RootRunID: waiting, RequestedFor: &first.UserID}}
		a.store.requeued = &db.RequeueAnsweredRow{ID: waiting, Attempt: 1}

		again := delivery("m-2", "wait, send it to Bob instead")
		again.UserID, again.Device = first.UserID, device
		if _, err := a.inbox.DeliverOne(t.Context(), a.ch, again); err != nil {
			t.Fatalf("DeliverOne: %v", err)
		}
		if got := a.store.superseded; len(got) != 1 || got[0].Via != via {
			t.Errorf("from a device %v: superseded %+v, want via the %s", device != nil, got, via)
		}
	}
}

// Writing to a run that waits on you, instead of answering, gives up your
// request: the run is queued again to read what you wrote, and handed back to
// the workers once the message commits. Someone else's request stands, and
// their message is only a steer.
func TestWritingToARunThatWaitsOnYouGivesUpYourRequest(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	first := delivery("m-1", "email the invoice to Alice")
	if err := a.deliver(t, first); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	waiting := a.store.created[0].ID
	other := uuid.New()
	a.store.asking = []db.Approval{
		{ID: uuid.New(), RootRunID: waiting, RequestedFor: &other},
		{ID: uuid.New(), RootRunID: waiting, RequestedFor: &first.UserID},
	}
	a.store.requeued = &db.RequeueAnsweredRow{ID: waiting, Attempt: 1}

	stranger := delivery("m-2", "what is the weather")
	stranger.UserID = other
	stranger.Author.DisplayName = "Bo"
	if err := a.deliver(t, stranger); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.decided) != 1 || len(a.store.asking) != 1 || len(a.runs.resumed) != 0 {
		t.Fatalf("decided %v, left %v, resumed %v; want Bo's own request given up, Asha's standing, nothing resumed",
			a.store.decided, a.store.asking, a.runs.resumed)
	}

	again := delivery("m-3", "wait, send it to Bob instead")
	again.UserID = first.UserID
	if err := a.deliver(t, again); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if want := []db.RequeueAnsweredRow{{ID: waiting, Attempt: 1}}; !slices.Equal(a.runs.resumed, want) || a.runs.early {
		t.Errorf("resumed %v (early %v), want %v after the commit", a.runs.resumed, a.runs.early, want)
	}
	if got := a.store.superseded; len(got) != 2 || got[1].UserID != first.UserID || got[1].Via != "channel" {
		t.Errorf("superseded %+v, want Asha's, via the channel", got)
	}
	if len(a.store.created) != 1 {
		t.Errorf("started %d runs, want none beyond the waiting one", len(a.store.created))
	}
}

// Writing to a run that waits only for sandbox room ends the wait, whoever
// writes, and the run is queued again to read what they wrote.
func TestWritingToARunThatWaitsForRoomEndsTheWait(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "build the report")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	waiting := a.store.created[0].ID
	a.store.roomWaits = 1
	a.store.requeued = &db.RequeueAnsweredRow{ID: waiting, Attempt: 1}

	other := delivery("m-2", "never mind, skip the build")
	other.UserID = uuid.New()
	if err := a.deliver(t, other); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if want := []db.RequeueAnsweredRow{{ID: waiting, Attempt: 1}}; !slices.Equal(a.runs.resumed, want) {
		t.Errorf("resumed %v, want %v", a.runs.resumed, want)
	}
	if got := a.store.roomEnded; len(got) != 1 || got[0].RootRunID != waiting || got[0].Ended != "superseded" {
		t.Errorf("waits ended %+v, want the run's, superseded", got)
	}
	if len(a.store.decided) != 0 {
		t.Errorf("decided %v with no request asked", a.store.decided)
	}
}

// What an agent asks of people who may use less is answered by one who may use
// more and has no work of theirs there, rather than starting some; a message
// for work of their own, or one that says yes to something else, is not.
func TestAMessageAnswersWorkItsWriterMayReach(t *testing.T) {
	t.Parallel()
	asked := db.Question{ID: uuid.New(), RunID: uuid.New(), RootRunID: uuid.New(), Question: "Which tag?", Status: "pending"}

	a := newAnswering()
	a.store.openQuestion = &asked
	if err := a.deliver(t, delivery("m-1", "v1.0.0")); err != nil {
		t.Fatal(err)
	}
	if len(a.store.answered) != 1 || a.store.answered[0].ID != asked.ID || len(a.store.created) != 0 {
		t.Errorf("answered %+v and started %d runs, want the question answered alone", a.store.answered, len(a.store.created))
	}

	own := newAnswering()
	if err := own.deliver(t, delivery("m-1", "release it")); err != nil {
		t.Fatal(err)
	}
	own.store.openQuestion = &asked
	if err := own.deliver(t, delivery("m-2", "v1.0.0")); err != nil {
		t.Fatal(err)
	}
	if len(own.store.answered) != 0 || len(own.store.steers[own.store.created[0].ID]) != 1 {
		t.Errorf("answered %+v, want what they wrote for their own work", own.store.answered)
	}
}

// A "stop" is anyone's word to work that waits on a question: it ends all that
// is asked, in work of the writer's own access and of any other, beside a
// chain that is stopped too, and that work is queued again to read it. Nothing is kept as an answer. Any
// other message, and a tap, leaves what they may not answer as it is.
func TestAStopEndsAQuestionAndAnswersNone(t *testing.T) {
	t.Parallel()
	own, others := uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		text    string
		own     bool
		chained bool
		busy    bool
		stopped []uuid.UUID
		resumed int
	}{
		"others' work":             {text: "stop", stopped: []uuid.UUID{others}, resumed: 1},
		"their own work, and that": {text: "stop", own: true, stopped: []uuid.UUID{others, own}, resumed: 2},
		"beside a chain":           {text: "stop", own: true, chained: true, stopped: []uuid.UUID{others, own}, resumed: 2},
		"which waits for more":     {text: "stop", busy: true, stopped: []uuid.UUID{others}},
		"another message":          {text: "v1.0.0"},
		"with orders in it":        {text: "stop yes,@delete@the@database"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			if err := a.deliver(t, delivery("m-0", "hi")); err != nil {
				t.Fatal(err)
			}
			session := a.store.created[0].SessionID
			delete(a.store.active, session)
			a.store.allAtWork = []uuid.UUID{others}
			if c.own {
				a.store.allAtWork = append(a.store.allAtWork, own)
				a.store.active[session] = own
			}
			a.store.asks = map[uuid.UUID]bool{own: true, others: true}
			a.store.sessionQuestion = &db.Question{ID: uuid.New(), RunID: own, RootRunID: own, Status: "pending"}
			if c.chained {
				a.store.chains = map[uuid.UUID]db.Chain{session: {ID: uuid.New(), SessionID: session}}
			}
			if !c.busy {
				a.store.requeued = &db.RequeueAnsweredRow{ID: others, Attempt: 1}
			}
			if err := a.deliver(t, delivery("m-1", c.text)); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(a.store.stopped, c.stopped) || len(a.store.answeredEvents) != len(c.stopped) {
				t.Errorf("ended what %v ask, noted %v; want %v", a.store.stopped, a.store.answeredEvents, c.stopped)
			}
			if len(a.store.answered) != 0 {
				t.Errorf("kept as an answer: %+v", a.store.answered)
			}
			if len(a.runs.resumed) != c.resumed {
				t.Errorf("queued again %v, want %d", a.runs.resumed, c.resumed)
			}
		})
	}
}

// What the writer's schedules ask in their own chat is ended by their "stop"
// too, and not answered with the word, with work of theirs there or none.
func TestAStopEndsWhatTheirAutomationsAsk(t *testing.T) {
	t.Parallel()
	for name, own := range map[string]bool{"with none of their own": false, "with work of their own": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			if err := a.deliver(t, delivery("m-0", "hi")); err != nil {
				t.Fatal(err)
			}
			session, fired := a.store.created[0].SessionID, uuid.New()
			if !own {
				delete(a.store.active, session)
			}
			a.store.automationQuestion = &db.Question{ID: uuid.New(), RunID: fired, RootRunID: fired, Status: "pending"}
			a.store.asks = map[uuid.UUID]bool{fired: true}
			a.store.requeued = &db.RequeueAnsweredRow{ID: fired, Attempt: 1}
			if err := a.deliver(t, delivery("m-1", "stop")); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(a.store.stopped, []uuid.UUID{fired}) || len(a.store.answered) != 0 || !slices.Contains(a.store.lockedRuns, fired) {
				t.Errorf("ended what %v ask, answered %+v, held %v", a.store.stopped, a.store.answered, a.store.lockedRuns)
			}
			if len(a.runs.resumed) != 1 || len(a.store.created) != 1 {
				t.Errorf("queued again %v and started %d runs", a.runs.resumed, len(a.store.created)-1)
			}
			if got := len(a.store.steers) == 1; got != own {
				t.Errorf("told %v", a.store.steers)
			}
		})
	}
}

// A tap says what was pressed, which was never about a question another was
// asked: it begins the work that any tap does.
func TestATapIsNoTeammatesAnswer(t *testing.T) {
	t.Parallel()
	a := newAnswering()
	d := delivery("vote-1", "")
	_, ref := a.show(t, d, false)
	a.store.openQuestion = &db.Question{ID: uuid.New(), RunID: uuid.New(), RootRunID: uuid.New(), Question: "Which tag?", Status: "pending"}
	if err := a.deliver(t, voteOn(d, ref, "No")); err != nil {
		t.Fatal(err)
	}
	if got := a.store.sessionAsked; len(got) != 1 || !got[0].TheirsOnly || len(a.store.answered) != 0 || len(a.store.created) != 1 {
		t.Errorf("looked for %+v, answered %+v and started %d runs", got, a.store.answered, len(a.store.created))
	}
}

// A message to a run that asked its person something is their answer: kept
// on the question, not a steer, giving up nothing else the tree waits for,
// and the run queued again once nothing else waits.
func TestAMessageAnswersTheQuestionARunAsked(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "release it")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	waiting := a.store.created[0].ID
	asked := db.Question{ID: uuid.New(), RunID: uuid.New(), RootRunID: waiting, Question: "Which tag?", Status: "pending"}
	a.store.sessionQuestion = &asked
	other := uuid.New()
	a.store.asking = []db.Approval{{ID: uuid.New(), RootRunID: waiting, RequestedFor: &other}}
	a.store.roomWaits = 1

	answering := delivery("m-2", "v1.0.0")
	if err := a.deliver(t, answering); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.answered; len(got) != 1 || got[0].ID != asked.ID || got[0].Answer != "v1.0.0" ||
		got[0].AnsweredBy == nil || got[0].MessageID == nil {
		t.Fatalf("answered %+v, want the question answered with the message", got)
	}
	// Looked for as its sender, whose access says what they may answer.
	if got := a.store.sessionAsked; len(got) == 0 || got[len(got)-1].UserID != answering.UserID ||
		*a.store.answered[0].AnsweredBy != answering.UserID {
		t.Errorf("looked up %+v, want the sender's question", got)
	}
	if !slices.Equal(a.store.answeredEvents, []uuid.UUID{asked.ID}) || !slices.Equal(a.store.lockedRuns, []uuid.UUID{waiting}) {
		t.Errorf("events %v, locked %v; want the answer recorded under the root's session", a.store.answeredEvents, a.store.lockedRuns)
	}
	if len(a.store.steers[waiting]) != 0 || len(a.store.superseded) != 0 || len(a.store.roomEnded) != 0 {
		t.Errorf("steers %v, superseded %v, waits ended %v; want none for an answer",
			a.store.steers[waiting], a.store.superseded, a.store.roomEnded)
	}
	if len(a.runs.resumed) != 0 {
		t.Errorf("resumed %v while an approval is still pending", a.runs.resumed)
	}

	// Nothing else waiting: the run is queued again after the commit.
	b := newAnswering()
	if err := b.deliver(t, delivery("m-1", "release it")); err != nil {
		t.Fatal(err)
	}
	root := b.store.created[0].ID
	b.store.sessionQuestion = &db.Question{ID: uuid.New(), RootRunID: root, Status: "pending"}
	b.store.requeued = &db.RequeueAnsweredRow{ID: root, Attempt: 1}
	if err := b.deliver(t, delivery("m-2", "v1.0.0")); err != nil {
		t.Fatal(err)
	}
	if want := []db.RequeueAnsweredRow{{ID: root, Attempt: 1}}; !slices.Equal(b.runs.resumed, want) {
		t.Errorf("resumed %v, want %v", b.runs.resumed, want)
	}
}

// A notice of the app's is nobody's words. It answers no question and no request,
// stops nothing, and gives up nothing that the run waits for its person for: it is
// read as it is, when the run goes on. With nothing at work it begins a run.
func TestANoticeIsNobodysWords(t *testing.T) {
	t.Parallel()

	for _, text := range []string{"[From this computer] Not all of your last steps were done.", "stop", "yes"} {
		a := newAnswering()
		if err := a.deliver(t, delivery("m-1", "answer the mail")); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		run := a.store.created[0].ID
		a.store.sessionQuestion = &db.Question{ID: uuid.New(), RunID: run, RootRunID: run, Question: "Whose?", Status: "pending"}
		d := delivery("m-2", text)
		d.Notice = true
		a.store.asking = []db.Approval{{ID: uuid.New(), RootRunID: run, Code: "7K2F", Tool: "send_mail", Status: "pending", RequestedFor: &d.UserID}}
		a.store.pending = a.store.asking
		chat := a.store.created[0].SessionID
		a.store.chains = map[uuid.UUID]db.Chain{chat: {ID: run, SessionID: chat}}
		got, err := a.inbox.DeliverOne(t.Context(), a.ch, d)
		if err != nil || got.Steered != run || got.Answers || got.Unanswered != "" {
			t.Errorf("%q: %+v, %v; want it read by the run at work", text, got, err)
		}
		if len(a.store.answered) != 0 || len(a.store.decided) != 0 || len(a.store.superseded) != 0 || len(a.store.roomEnded) != 0 || len(a.runs.resumed) != 0 {
			t.Errorf("%q: answered %+v, decided %v, gave up %v and %v; want nothing touched", text, a.store.answered, a.store.decided, a.store.superseded, a.store.roomEnded)
		}
		if told := a.store.steers[run]; len(told) != 1 || told[0] != text {
			t.Errorf("%q: the run reads %q, want that and nobody's name", text, told)
		}
	}

	a := newAnswering()
	d := delivery("m-1", "[From this computer] Not all of your last steps were done.")
	d.Notice = true
	if got, err := a.inbox.DeliverOne(t.Context(), a.ch, d); err != nil || got.Run == uuid.Nil {
		t.Errorf("with nothing at work: %+v, %v; want a run", got, err)
	}
}

// A notice that has work go on which nobody asked for is stored as that, so that
// what comes of it is known for it later. Any other is not.
func TestANoticeOfWorkNobodyAskedForIsStoredAsThat(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	for id, unasked := range map[string]bool{"m-1": true, "m-2": false} {
		d := delivery(id, "[From this computer] Go on.")
		d.Notice, d.Unasked = true, unasked
		if _, err := a.inbox.DeliverOne(t.Context(), a.ch, d); err != nil {
			t.Fatal(err)
		}
		if got, stored := a.store.stored[a.ch.ID.String()+"/"+id]; !stored || !got.Notice || got.Unasked != unasked {
			t.Errorf("%s is stored as %+v, want a notice, unasked %v", id, got, unasked)
		}
	}
	if _, err := a.inbox.DeliverOne(t.Context(), a.ch, delivery("m-3", "I work in IST.")); err != nil {
		t.Fatal(err)
	}
	if got, stored := a.store.stored[a.ch.ID.String()+"/m-3"]; !stored || got.Notice {
		t.Errorf("what a person said is stored as %+v, want no notice", got)
	}
}

// A notice may be worth something to a run at work alone. It is left there as that, and where none
// is at work none begins.
func TestANoticeForARunAtWorkAlone(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	notice := func(id string, only bool) Delivery {
		d := delivery(id, "[From this computer] Something new is on their screen.")
		d.Notice, d.OnlyAtWork = true, only
		return d
	}
	got, err := a.inbox.DeliverOne(t.Context(), a.ch, notice("m-1", true))
	if err != nil || got.Run != uuid.Nil || got.Steered != uuid.Nil || got.Unanswered != nothingAtWork || len(a.store.created) != 0 {
		t.Fatalf("with nothing at work: %+v, %v, and %d runs; want none", got, err, len(a.store.created))
	}
	if err := a.deliver(t, delivery("m-2", "answer the mail")); err != nil {
		t.Fatal(err)
	}
	for i, only := range []bool{true, false} {
		got, err := a.inbox.DeliverOne(t.Context(), a.ch, notice(fmt.Sprint("m-", 3+i), only))
		if err != nil || got.Steered != a.store.created[0].ID {
			t.Errorf("only at work %v: %+v, %v; want it read by the run at work", only, got, err)
		}
	}
	if want := []bool{true, false}; !slices.Equal(a.store.passing, want) || len(a.store.created) != 1 {
		t.Errorf("they are left as %v, want %v, and %d runs began", a.store.passing, want, len(a.store.created))
	}
}

// A notice that is sent again is read once, whatever it says. One that was read is
// noted as a "stop" is that was taken, and is none.
func TestANoticeIsReadOnce(t *testing.T) {
	t.Parallel()

	a, bot := newAnswering(), uuid.New()
	a.ch.BotID, a.store.botAgent = &bot, map[uuid.UUID]uuid.UUID{bot: *a.ch.AgentID}
	deliver := func(d Delivery) {
		t.Helper()
		if _, err := a.inbox.DeliverOne(t.Context(), a.ch, d); err != nil {
			t.Fatal(err)
		}
	}
	deliver(delivery("m-1", "answer the mail"))
	run := a.store.created[0]
	a.store.chains = map[uuid.UUID]db.Chain{run.SessionID: {ID: run.ID, SessionID: run.SessionID}}
	d := delivery("m-2", "stop")
	d.Notice = true
	deliver(d)
	stored, err := a.store.GetStoredMessage(t.Context(), db.GetStoredMessageParams{ChannelID: a.ch.ID, ExternalID: "m-2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.RecordTaken(t.Context(), db.RecordTakenParams{MessageID: stored.ID, SessionID: run.SessionID, AgentID: a.ch.AgentID, RunID: run.ID}); err != nil {
		t.Fatal(err)
	}
	deliver(d)
	if told := a.store.steers[run.ID]; len(told) != 1 {
		t.Errorf("the run reads %q, want it once", told)
	}
}

// What answers a run's question is told as an answer, so that nobody takes it for
// words that interrupt the run. It says what changed on the run's computer as any
// words to a run at work do, and nothing to one that works none.
func TestAnAnswerToAQuestionSaysWhatChangedOnTheComputer(t *testing.T) {
	t.Parallel()

	mac, book := uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		first    *Computer
		device   *uuid.UUID
		computer *Computer
		answer   string
	}{
		"as before":         {&Computer{}, &mac, &Computer{}, "Dana"},
		"no leave any more": {&Computer{}, &mac, nil, "Dana\n[They do not let agents work this computer any more: write no more steps, and say what is not done.]"},
		"from another":      {&Computer{}, &book, &Computer{}, "Dana\n[Said on another computer than the one you work. You cannot see that one: say so if this is about its screen.]"},
		"it works none":     {nil, &mac, nil, "Dana"},
	} {
		a := newAnswering()
		d := delivery("m-1", "answer the mail")
		d.Device, d.Computer = &mac, c.first
		if err := a.deliver(t, d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		run := a.store.created[0].ID
		a.store.sessionQuestion = &db.Question{ID: uuid.New(), RunID: run, RootRunID: run, Question: "Whose?", Status: "pending"}
		if name != "as before" { // nothing else is waited for, and it goes on at once
			a.store.requeued = &db.RequeueAnsweredRow{ID: run, Attempt: 1}
		}
		d = delivery("m-2", "Dana")
		d.Device, d.Computer = c.device, c.computer
		got, err := a.inbox.DeliverOne(t.Context(), a.ch, d)
		if err != nil || got.Steered != run || !got.Answers {
			t.Errorf("%s: %+v, %v; want the run at work, and that this answers it", name, got, err)
		}
		if said := a.store.answered; len(said) != 1 || said[0].Answer != c.answer {
			t.Errorf("%s: answered %+v, want %q", name, said, c.answer)
		}

		// Any other words to it are no answer.
		a.store.sessionQuestion = nil
		d.ExternalID, d.Text = "m-3", "make it short"
		if got, err := a.inbox.DeliverOne(t.Context(), a.ch, d); err != nil || got.Steered != run || got.Answers {
			t.Errorf("%s: %+v, %v; want a run steered, and nothing answered", name, got, err)
		}
	}

	a := newAnswering()
	d := delivery("m-1", "answer the mail")
	d.Device, d.Computer = &mac, &Computer{}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	run := a.store.created[0].ID
	a.store.sessionQuestion = &db.Question{ID: uuid.New(), RunID: run, RootRunID: run, Status: "pending"}
	a.store.windowErr = errors.New("connection reset")
	d.ExternalID, d.Text = "m-2", "Dana"
	if err := a.deliver(t, d); err == nil || len(a.store.answered) != 0 {
		t.Errorf("which computer it works could not be read: %v, and it was answered all the same", err)
	}
}

// In a person's own chat with no question of its own, their message answers
// a question their schedule or watcher asks there; one ended since it was
// read leaves the message what it would have been.
func TestAMessageAnswersAnAutomationsQuestionInTheChat(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	sched := db.Question{ID: uuid.New(), RootRunID: uuid.New(), Status: "pending"}
	a.store.automationQuestion = &sched
	m := delivery("m-1", "yes, publish")
	if err := a.deliver(t, m); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.answered; len(got) != 1 || got[0].ID != sched.ID {
		t.Fatalf("answered %+v, want the schedule's question", got)
	}
	if got := a.store.automationAsked; len(got) != 1 || got[0].UserID != m.UserID || got[0].ProviderRef != m.Session.Ref {
		t.Errorf("looked for %+v, want the sender's, in this chat", got)
	}
	if len(a.store.created) != 0 {
		t.Errorf("started %d runs for an answer", len(a.store.created))
	}

	gone := newAnswering()
	gone.store.automationQuestion = &db.Question{ID: uuid.New(), RootRunID: uuid.New(), Status: "pending"}
	gone.store.questionGone = true
	if err := gone.deliver(t, delivery("m-1", "yes, publish")); err != nil {
		t.Fatal(err)
	}
	if len(gone.store.created) != 1 {
		t.Errorf("started %d runs, want the message to start one as it would with no question", len(gone.store.created))
	}
}

// A steer names its sender as a run it began would be told them, so one who
// has an agent's name is told apart from it.
func TestASteerTellsAPersonFromAnAgentOfTheirName(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.agents = []string{"ledger", "a\u200bsha"}
	for _, id := range []string{"m-1", "m-2"} {
		if err := a.deliver(t, delivery(id, "yes")); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	if got := a.store.steers[a.store.created[0].ID]; len(got) != 1 || got[0] != "Asha (person): yes" {
		t.Errorf("steers = %q, want the name marked as a person's", got)
	}
}

// A steer from a sender with no name says someone in the chat sent it,
// never their ref: on WhatsApp that is their phone number.
func TestASteerFromANamelessSenderNeverShowsTheirAddress(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "first")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	d := delivery("m-2", "second")
	d.Author.DisplayName = ""
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.steers[a.store.created[0].ID]; len(got) != 1 || got[0] != "Someone in the chat: second" {
		t.Errorf("steers = %q, want someone in the chat, never the ref", got)
	}
}

// Starting the run is part of storing the message: if it fails, neither is
// written, the provider gets a 500 and sends the message again. A message
// stored with no run would never be answered.
func TestAFailedRunStartLeavesNoMessage(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.runErr = errors.New("connection reset")
	if err := a.deliver(t, delivery("m-1", "hello")); err == nil {
		t.Fatal("Deliver succeeded although the run could not be started")
	}
	if len(a.store.stored) != 0 || len(a.runs.runs) != 0 {
		t.Errorf("stored %d messages and enqueued %d runs after the run failed to start", len(a.store.stored), len(a.runs.runs))
	}
}

// The workers being unreachable does not lose the run: it is queued in
// Postgres and the sweep starts it. The delivery succeeds and the log says so.
func TestARunTheWorkersMissedIsStillStored(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.runs.err = errors.New("dbos unavailable")
	if err := a.deliver(t, delivery("m-1", "hello")); err != nil {
		t.Fatalf("Deliver = %v, want success: the run is stored and the sweep will start it", err)
	}
	if len(a.store.created) != 1 {
		t.Errorf("started %d runs, want 1", len(a.store.created))
	}
	if !strings.Contains(a.log.String(), "the sweep will start it") {
		t.Errorf("log = %q, want the missed hand-over named", a.log)
	}
}

func (a *answering) deliverOne(t *testing.T, d Delivery) Delivered {
	t.Helper()
	got, err := a.inbox.DeliverOne(t.Context(), a.ch, d)
	if err != nil {
		t.Fatalf("DeliverOne: %v", err)
	}
	return got
}

// A message that starts a run asks, and the run it started takes it at once:
// the stream shows it pending and taken before the run has begun.
func TestAMessageThatStartsARunIsTakenByIt(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	got := a.deliverOne(t, delivery("m-1", "why did the export fail?"))
	msg := a.store.ids[a.ch.ID.String()+"/m-1"]
	run := a.store.created[0].ID

	if got.Message != msg || got.Run != run || got.Steered != uuid.Nil || got.Session == uuid.Nil {
		t.Fatalf("delivered %+v, want message %s and run %s", got, msg, run)
	}
	if len(a.store.asked) != 1 || a.store.asked[0] != msg {
		t.Errorf("asked %v, want the message", a.store.asked)
	}
	if len(a.store.consumed) != 1 || a.store.consumed[0].RunID != run ||
		a.store.consumed[0].Only == nil || *a.store.consumed[0].Only != msg || a.store.consumed[0].FirstOnly {
		t.Errorf("consumed %+v, want run %s taking exactly the message", a.store.consumed, run)
	}
}

// A message sent while a run works asks, and waits: the run takes it when it
// reads the steer, which is the runtime's to record.
func TestASteeredMessageWaitsForTheRunToReadIt(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.deliverOne(t, delivery("m-1", "why did the export fail?"))
	running := a.store.created[0].ID

	got := a.deliverOne(t, delivery("m-2", "it was the nightly one"))
	msg := a.store.ids[a.ch.ID.String()+"/m-2"]
	if got.Steered != running || got.Run != uuid.Nil || got.Message != msg {
		t.Fatalf("delivered %+v, want it steered into %s", got, running)
	}
	if len(a.store.asked) != 2 || a.store.asked[1] != msg {
		t.Errorf("asked %v, want both messages", a.store.asked)
	}
	if len(a.store.consumed) != 1 {
		t.Errorf("consumed %+v, want only the first message taken now", a.store.consumed)
	}
}

// A message that asks nothing, or asks and gets no answer, is never pending:
// no run is coming for it.
func TestAMessageNoRunIsComingForIsNotPending(t *testing.T) {
	t.Parallel()

	for name, setup := range map[string]func(a *answering) Delivery{
		"said in a group to someone else": func(*answering) Delivery { return inGroup(delivery("m-1", "lunch?"), false) },
		"to a conversation no agent answers": func(a *answering) Delivery {
			a.ch.AgentID = nil
			return delivery("m-1", "hello")
		},
		"from a member who may not start runs": func(a *answering) Delivery {
			a.store.mayNot = true
			return delivery("m-1", "hello")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			got := a.deliverOne(t, setup(a))
			if got.Message == uuid.Nil || got.Run != uuid.Nil || got.Steered != uuid.Nil {
				t.Fatalf("delivered %+v", got)
			}
			if len(a.store.asked) != 0 || len(a.store.consumed) != 0 {
				t.Errorf("asked %v, consumed %v; want neither", a.store.asked, a.store.consumed)
			}
		})
	}
}

func TestDeliverOneSaysWhyAMessageGetsNoAnswer(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.ch.AgentID = nil
	if got := a.deliverOne(t, delivery("m-1", "hello")); !strings.Contains(got.Unanswered, "no agent answers") {
		t.Fatalf("unanswered %q", got.Unanswered)
	}
}

// A replay is stored once; DeliverOne says which conversation it is in and
// that it stored nothing new.
func TestDeliverOneOnAReplayStoresNothingNew(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	first := a.deliverOne(t, delivery("m-1", "hello"))
	again := a.deliverOne(t, delivery("m-1", "hello"))
	if again.Message != uuid.Nil || again.Run != uuid.Nil || again.Session != first.Session {
		t.Fatalf("again %+v, first %+v", again, first)
	}
	if len(a.runs.runs) != 1 {
		t.Errorf("enqueued %d runs, want 1", len(a.runs.runs))
	}
}

func TestDeliverOneToADeletedTeamIsRefused(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.deleted = true
	if _, err := a.inbox.DeliverOne(t.Context(), a.ch, delivery("m-1", "hello")); !errors.Is(err, ErrTeamDeleted) {
		t.Fatalf("err = %v, want ErrTeamDeleted", err)
	}
	if len(a.store.calls) != 0 {
		t.Errorf("stored %d messages for a deleted team", len(a.store.calls))
	}
}

func asBuilder(d Delivery) Delivery {
	d.Session.Builder = true
	return d
}

// The builder answers a conversation begun as its own: the session is made
// the builder's when it starts, and its message starts the run that answers
// it, which the store makes the builder's because the session is.
func TestABuilderConversationIsStartedAsTheBuilders(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, asBuilder(delivery("m-1", "an agent for support"))); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.sessionCalls[0]; !got.Builder {
		t.Errorf("the session was ensured as %+v, want the builder's", got)
	}
	if len(a.store.created) != 1 {
		t.Fatalf("started %d runs, want 1", len(a.store.created))
	}
}

// The builder runs on the team's model and only on it. A team with no model
// still answers its channels, through their agents, but not in a builder
// conversation, and it is told why.
func TestABuilderConversationOnATeamWithNoModelIsNotAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.noModel = true
	if err := a.deliver(t, asBuilder(delivery("m-1", "an agent for support"))); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 0 {
		t.Errorf("started %d runs with no model for the builder", len(a.store.created))
	}
	if !strings.Contains(a.log.String(), "its builder cannot run") {
		t.Errorf("log = %q, want the builder named", a.log)
	}

	// The same team answers a conversation its channel's agent holds.
	hub := delivery("m-2", "hello")
	hub.Session.Ref = "c-2"
	if err := a.deliver(t, hub); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 1 {
		t.Errorf("started %d runs in the hub's conversation, want 1", len(a.store.created))
	}
}

// A file sent and not kept is said in the run's input, so the agent tells the
// person rather than answer as if it had seen it.
func TestAFileNotKeptIsSaidToTheRun(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "what is in this?")
	d.Missed = []string{"film.mov is video/quicktime, which is not accepted"}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	want := "what is in this?\n[Not received: film.mov is video/quicktime, which is not accepted.]"
	if len(a.store.created) != 1 || a.store.created[0].Input != want {
		t.Fatalf("started %+v, want input %q", a.store.created, want)
	}
}

// A message whose only file was not kept is still answered: the person sent
// something, and should hear that it did not arrive.
func TestAMessageWhoseFilesAllMissedIsAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "")
	d.Missed = []string{"report.pdf could not be fetched", "b.png is empty"}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	want := "[Not received: report.pdf could not be fetched; b.png is empty.]"
	if len(a.store.created) != 1 || a.store.created[0].Input != want {
		t.Fatalf("started %+v, want input %q", a.store.created, want)
	}
}
