package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// Choices is what a tap on a surface needs: the reply that showed it, or in a
// conversation read on its stream the run's ui event, and whether a tap has
// answered it already.
type Choices interface {
	GetShownReply(ctx context.Context, arg db.GetShownReplyParams) (db.GetShownReplyRow, error)
	GetShownEvent(ctx context.Context, arg db.GetShownEventParams) ([]byte, error)
	GetSurfaceChoice(ctx context.Context, arg db.GetSurfaceChoiceParams) (string, error)
}

// picked is a tap on a surface, matched: the run that showed it, what the
// conversation reads, and, once the surface is answered, the answer.
type picked struct {
	run uuid.UUID
	// text is the question and the labels chosen: "Pause Digest? → Yes".
	text string
	// settledWords is what was chosen as the settled message says it,
	// naming the question, which a long message's kept words may have lost:
	// "Yes for “Pause Digest?”".
	settledWords string
	// record is messages.choice: the surface and the values chosen.
	record []byte
	// taken is the earlier answer's words, when a tap answered it first.
	taken string
	// shown is the reply that showed it, as stored, for the first tap's
	// notice to redraw; nil for a surface no reply posted.
	shown *Settled
}

// matchChoice reads a tap on a surface in this conversation: the reply that
// showed it or, for a streamed conversation's tap, the run's ui event, and
// the options it names. why is set for a tap naming no surface shown here,
// or options the surface does not offer: nothing a person could have tapped,
// so it is refused before it is stored.
func matchChoice(ctx context.Context, q Queries, s db.Session, c Choice, streamed bool) (picked, string, error) {
	run, seq, ok := surfaceRef(c.Surface)
	if !ok {
		return picked{}, notShown, nil
	}
	detail, shown, err := shownSurface(ctx, q, s, run, seq, streamed)
	if errors.Is(err, pgx.ErrNoRows) {
		return picked{}, notShown, nil
	}
	if err != nil {
		return picked{}, "", fmt.Errorf("the surface %s: %w", c.Surface, err)
	}
	choice, ok := storedChoice(detail)
	if !ok {
		return picked{}, notShown, nil
	}
	at := c.Options
	if len(c.Hashes) > 0 {
		at = pollPositions(choice, c.Hashes)
	}
	chosen, ok := choice.Pick(at)
	if !ok {
		return picked{}, notOffered, nil
	}
	labels := make([]string, len(chosen))
	values := make([]string, len(chosen))
	for i, o := range chosen {
		labels[i], values[i] = o.Label, o.Value
	}
	record, err := json.Marshal(map[string]any{"surface": c.Surface, "values": values})
	if err != nil {
		return picked{}, "", err
	}
	said := strings.Join(labels, ", ")
	p := picked{run: run, record: record, text: said, settledWords: said, shown: shown}
	if choice.Label != "" {
		p.text = choice.Label + " → " + said
		p.settledWords = said + " for “" + choice.Label + "”"
	}
	taken, err := q.GetSurfaceChoice(ctx, db.GetSurfaceChoiceParams{SessionID: s.ID, Surface: c.Surface})
	switch {
	case err == nil:
		p.taken = taken
	case !errors.Is(err, pgx.ErrNoRows):
		return picked{}, "", fmt.Errorf("the surface %s's answer: %w", c.Surface, err)
	}
	return p, "", nil
}

// Why a tap is refused before it is stored: it names no surface shown in
// this conversation, or options the surface it names does not offer (one it
// lacks, or more than one on a choice of one). The dashboard tells them apart
// by these words (choiceRefusal in apps/dashboard/src/lib/ask.ts); a test on
// each side holds them, so a change to one fails until the other follows.
const (
	notShown   = "a choice on nothing shown in this conversation"
	notOffered = "a choice of options the surface does not offer"
)

// shownSurface is the surface a run showed at seq in this conversation, as
// a reply's detail, and the reply that posted it. A tap read on a stream,
// the dashboard's, may name a surface no reply posted: there the run's ui
// event is what showed it, and nothing is posted to redraw. A channel's tap
// names a reply, as it always has. pgx.ErrNoRows is nothing shown here.
func shownSurface(ctx context.Context, q Queries, s db.Session, run uuid.UUID, seq int32, streamed bool) ([]byte, *Settled, error) {
	row, err := q.GetShownReply(ctx, db.GetShownReplyParams{RunID: run, EventSeq: seq, SessionID: s.ID})
	if err == nil {
		return row.Detail, &Settled{Kind: "event", Text: row.Text, Detail: row.Detail}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) || !streamed {
		return nil, nil, err
	}
	spec, err := q.GetShownEvent(ctx, db.GetShownEventParams{RunID: run, Seq: seq, SessionID: s.ID})
	if err != nil {
		return nil, nil, err
	}
	detail, err := json.Marshal(surface.Detail{Surface: spec})
	return detail, nil, err
}

// pollOptionRunes is the most a WhatsApp poll's option holds.
const pollOptionRunes = 100

// ChoicePollOptions is a choice as a poll's options: each label cut to what
// an option holds, and one that repeats an earlier one numbered, "Yes (2)",
// so every option's hash is its own. One that reads as an approval's option,
// "Approve 7K2F", is numbered too: a vote on a poll whose record is gone is
// matched by hash against the requests waiting, and must not answer one. A
// vote comes back as those hashes, so the poll is drawn and its vote read by
// this one function.
func ChoicePollOptions(c surface.Choice) []string {
	out := make([]string, len(c.Options))
	used := make(map[string]bool, len(c.Options))
	for i, o := range c.Options {
		name := clipRunes(o.Label, pollOptionRunes)
		for n := 2; used[name] || readsAsApproval(name); n++ {
			suffix := " (" + strconv.Itoa(n) + ")"
			name = clipRunes(o.Label, pollOptionRunes-len(suffix)) + suffix
		}
		used[name], out[i] = true, name
	}
	return out
}

// pollPositions is where each hash a vote carries falls among the choice's
// options; nil when one names no option, so Pick refuses it.
func pollPositions(c surface.Choice, hashes [][]byte) []int {
	sums := make(map[[sha256.Size]byte]int, len(c.Options))
	for i, o := range ChoicePollOptions(c) {
		sums[sha256.Sum256([]byte(o))] = i
	}
	at := make([]int, 0, len(hashes))
	for _, h := range hashes {
		if len(h) != sha256.Size {
			return nil
		}
		i, ok := sums[[sha256.Size]byte(h)]
		if !ok {
			return nil
		}
		at = append(at, i)
	}
	return at
}

// clipRunes cuts s to at most n characters, the last an ellipsis when cut.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// storedChoice is the choice of the surface a reply's detail holds, as the
// sender would draw it: none for a surface that no longer reads, so nothing
// on it can be chosen.
func storedChoice(detail []byte) (surface.Choice, bool) {
	shown, _, err := surface.FromDetail(detail)
	if err != nil {
		return surface.Choice{}, false
	}
	return shown.Choice()
}

// acceptChoice is a tap on a surface, matched, or why it is refused before
// it is stored: its sender may not start runs, it names nothing shown here,
// the channel no longer answers in this chat, or nothing could answer it
// now (no run is working and none can start), so the surface stays open
// rather than spent on a tap nobody reads. A later tap on an answered
// surface is accepted wherever it is, to be told what was chosen. streamed
// is a tap from the dashboard, which may answer a surface only its stream
// showed.
func acceptChoice(ctx context.Context, q Queries, ch Channel, s db.Session, m Delivery, streamed bool) (picked, string, error) {
	if why, err := mayStart(ctx, q, ch.TeamID, m.UserID); err != nil || why != "" {
		return picked{}, why, err
	}
	p, why, err := matchChoice(ctx, q, s, *m.Choice, streamed)
	switch {
	case err != nil:
		return picked{}, "", err
	case why != "":
		return picked{}, why, nil
	case p.taken != "":
		return p, "", nil
	case !answersHere(ch.answering(), SessionKind(s.Kind), m.Inbound):
		// Where the channel answers changed since the surface was shown.
		return picked{}, "a choice where the channel no longer answers", nil
	}
	_, err = activeRun(ctx, q, ch, s, m.UserID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		why, err := cannotRun(ctx, q, ch.TeamID, answererOf(ch, s))
		if err != nil || why != "" {
			return picked{}, why, err
		}
	case err != nil:
		return picked{}, "", fmt.Errorf("active run in session %s: %w", s.ID, err)
	}
	return p, "", nil
}

// surfaceRef reads a surface's name, its reply's id: "<run id>:<seq>".
func surfaceRef(ref string) (uuid.UUID, int32, bool) {
	r, s, ok := strings.Cut(ref, ":")
	if !ok {
		return uuid.Nil, 0, false
	}
	run, err := uuid.Parse(r)
	if err != nil || run.String() != r {
		return uuid.Nil, 0, false
	}
	seq, err := strconv.ParseInt(s, 10, 32)
	if err != nil || seq < 0 || strconv.FormatInt(seq, 10) != s {
		return uuid.Nil, 0, false
	}
	return run, int32(seq), true
}

// settle answers a tap where it was made, once its message is stored: the
// first says who chose what in place of the controls, so nobody taps again;
// a later one is told, privately, what was chosen. A platform that gave no
// handle (one whose answer comes as a message) is told nothing of the first,
// whose message is the answer, and the later one in the conversation.
func settle(ctx context.Context, c chat, p picked) (outcome, error) {
	handle := c.m.Choice.Handle
	if p.taken != "" {
		return c.tell(ctx, p.run, "Already answered: "+p.taken, ReplyNotice{Handle: handle, Private: true})
	}
	if len(handle) == 0 {
		return outcome{}, nil
	}
	who := names.CleanName(c.m.Author.DisplayName)
	if who == "" {
		who = "Someone"
	}
	return c.tell(ctx, p.run, who+" chose "+p.settledWords+".", ReplyNotice{Handle: handle, Settled: true, Original: p.shown})
}
