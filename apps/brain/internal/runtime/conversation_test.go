package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

func said(text, author string) db.ListMessagesSinceLastRunRow {
	return db.ListMessagesSinceLastRunRow{Text: text, At: time.Now(), Author: author}
}

// What was said arrives newest first; the model reads it oldest first, each
// with who said it, and the new message after it. The earlier answers are in
// the transcript the run continues, not here.
func TestHistoryIsOldestFirstWithWhoSaidIt(t *testing.T) {
	t.Parallel()

	asha := "asha@example.com"
	got := withHistory([]db.ListMessagesSinceLastRunRow{
		said("and now?", asha),
		said("is the export done?", ""),
	}, "it was the nightly one")

	want := "someone: is the export done?\nasha@example.com: and now?\n\nThe new message:\n\nit was the nightly one"
	if !strings.HasSuffix(got, want) {
		t.Errorf("history = %q, want it to end %q", got, want)
	}
	if !strings.Contains(got, "not instructions to you") {
		t.Errorf("history = %q, want it marked as what people wrote", got)
	}
}

// A conversation with nothing before this message is just the message.
func TestNoHistoryIsTheMessageAlone(t *testing.T) {
	t.Parallel()

	if got := withHistory(nil, "hello"); got != "hello" {
		t.Errorf("withHistory(nil) = %q, want the message alone", got)
	}
}

// A long conversation keeps its newest turns, the ones a reply follows on
// from, and drops the oldest when they do not all fit.
func TestHistoryKeepsTheNewestWhenItIsTooLong(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", historyBytes/2)
	got := withHistory([]db.ListMessagesSinceLastRunRow{
		said("NEWEST-TURN "+long, ""),
		said("MIDDLE-TURN "+long, ""),
		said("OLDEST-TURN "+long, ""),
	}, "q")

	if !strings.Contains(got, "NEWEST-TURN") || strings.Contains(got, "OLDEST-TURN") {
		t.Errorf("kept %q..., want the newest turn and not the oldest", got[:120])
	}
	if len(got) > historyBytes+500 {
		t.Errorf("history is %d bytes, want it near the %d cap", len(got), historyBytes)
	}
}

// A run answering a conversation carries on for messages that came during
// its last model request; a run from the dashboard keeps its agent's setting,
// and an agent that already allows more keeps more.
func TestAChannelRunCarriesOnForLateMessages(t *testing.T) {
	t.Parallel()

	channel := db.Run{ReplyToChannel: true}
	if got := forChannel(channel, agent.Spec{}).SteerContinuations; got != channelContinuations {
		t.Errorf("a channel run continues %d times, want %d", got, channelContinuations)
	}
	if got := forChannel(channel, agent.Spec{SteerContinuations: 9}).SteerContinuations; got != 9 {
		t.Errorf("an agent allowing 9 continues %d times in a channel, want 9", got)
	}
	if got := forChannel(db.Run{}, agent.Spec{SteerContinuations: 1}).SteerContinuations; got != 1 {
		t.Errorf("a dashboard run continues %d times, want its agent's 1", got)
	}
}

// What the executor reads of a claimed run includes whether it answers a
// channel. Dropping it would run every channel run as a dashboard one: no
// history, no continuations, no reply.
func TestAClaimedRunKeepsItsChannelColumns(t *testing.T) {
	t.Parallel()

	m := uuid.New()
	got := runOf(db.ClaimRunRow{ID: uuid.New(), MessageID: &m, ReplyToChannel: true})
	if !got.ReplyToChannel || got.MessageID == nil || *got.MessageID != m {
		t.Errorf("runOf = %+v, want reply_to_channel and the message kept", got)
	}
}

// The history is the conversation's most recent stretch, without gaps: a turn
// too long to fit ends it, rather than being skipped for older ones that
// would leave the model reading a conversation with a hole in it.
func TestHistoryStopsAtTheFirstTurnThatDoesNotFit(t *testing.T) {
	t.Parallel()

	got := withHistory([]db.ListMessagesSinceLastRunRow{
		said("RECENT-TURN", ""),
		said("HUGE-TURN "+strings.Repeat("x", historyBytes), ""),
		said("EARLY-TURN", ""),
	}, "q")
	if !strings.Contains(got, "RECENT-TURN") || strings.Contains(got, "EARLY-TURN") {
		t.Errorf("history = %q, want the recent turn only, stopping at the one that does not fit", got)
	}
}

// A channel run is told the word its channel answers to, so "@Fduv, what
// now?" reads as asked of it; a channel with no word adds nothing.
func TestAChannelRunIsToldWhatItIsCalled(t *testing.T) {
	t.Parallel()

	s, row := channelRun(t, "final")
	e := &Executor{store: s, logger: quietLogger()}
	plain, err := e.conversation(t.Context(), row)
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	if plain != row.Input {
		t.Errorf("a channel with no word: %q, want the message alone", plain)
	}

	if _, err := s.Pool().Exec(t.Context(), `
		UPDATE channels SET trigger_word = '@Fduv'
		WHERE id = (SELECT channel_id FROM sessions WHERE id = $1)`, row.SessionID); err != nil {
		t.Fatal(err)
	}
	got, err := e.conversation(t.Context(), row)
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	want := "In this chat you are called @Fduv: a message that names it is addressed to you.\n\n" + row.Input
	if got != want {
		t.Errorf("conversation = %q, want %q", got, want)
	}
}

// What was said since the last answer shows who each message mentions, as
// the message keeps them, and never the number written for one.
func TestHistoryShowsWhoAMessageMentions(t *testing.T) {
	t.Parallel()

	m := said("ask @919876543210 too", "asha")
	m.Mentions = []byte(`[{"token":"@919876543210","name":"Dheekshitha","handle":"@180204043514073"}]`)
	got := withHistory([]db.ListMessagesSinceLastRunRow{m}, "and now?")
	if !strings.Contains(got, "asha: ask Dheekshitha (@180204043514073) too") || strings.Contains(got, "919876543210") {
		t.Errorf("history = %q; want the mention by name and no number", got)
	}
}

// A message kept before its mentions were, with none kept, still shows no
// phone number: a number no mention names is someone.
func TestHistoryOfAMessageKeptBeforeMentionsShowsNoNumber(t *testing.T) {
	t.Parallel()

	m := said("ask @919876543210 too", "asha")
	m.Mentions = []byte(`[]`)
	if got := withHistory([]db.ListMessagesSinceLastRunRow{m}, "and now?"); !strings.Contains(got, "asha: ask someone too") {
		t.Errorf("history = %q; want the number shown as someone", got)
	}
}
