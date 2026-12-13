package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// Status is a run's status message: the steps it took and the words it said
// on the way to its answer, oldest first. Posted once, it is edited to show
// each line as it comes, so a run's progress is one message, not one each.
type Status struct {
	Lines []StatusLine
}

// StatusLine is one line of a status: a step (`Using Bash…`), or words the
// run said, a delegate's under its name.
type StatusLine struct {
	By   string
	Text string
	Step bool
}

// namedSteps is how many of a status's steps are named; earlier ones are
// counted.
const namedSteps = 3

// Said is the words the run said, in order, each whole.
func (s Status) Said() []StatusLine {
	var out []StatusLine
	for _, l := range s.Lines {
		if !l.Step {
			out = append(out, l)
		}
	}
	return out
}

// Steps is the steps as one line, the last namedSteps of them named and the
// earlier ones counted: "+4 steps · Using `Bash`… · Using `read_logs`…".
// Empty for a status of words alone.
func (s Status) Steps() string {
	var steps []string
	for _, l := range s.Lines {
		if l.Step {
			steps = append(steps, l.Text)
		}
	}
	if len(steps) == 0 {
		return ""
	}
	named := steps[max(0, len(steps)-namedSteps):]
	if earlier := len(steps) - len(named); earlier > 0 {
		word := " steps"
		if earlier == 1 {
			word = " step"
		}
		named = append([]string{"+" + strconv.Itoa(earlier) + word}, named...)
	}
	return strings.Join(named, " · ")
}

// StatusEditor is a Replier that edits a run's status message in place. A
// status row it is sent is drawn by Reply with Outbound.Status set when no
// message is open, and by EditStatus into the open one when one is.
type StatusEditor interface {
	Replier
	// EditStatus builds the edit of the open message, so it shows
	// out.Status whole. Its request fails with ErrNotEditable when the
	// platform no longer lets it be edited; EditStatus itself returns
	// ErrNotEditable for a message it knows is past its platform's time, and
	// ErrStatusFull when the status no longer fits one message.
	EditStatus(ch Channel, open OpenMessage, out Outbound, creds Credentials, now time.Time) (OutboundRequest, error)
}

// OpenMessage is a run's open status message: where it landed, in the form
// the provider's Posted reads, and when it was posted, for a platform that
// lets a message be edited only for a while. At is on the clock EditStatus's
// now is read from: the store says how long ago, never a time of its own.
type OpenMessage struct {
	Ref string
	At  time.Time
}

var (
	// ErrNotEditable is a status message the platform no longer lets the
	// brain edit, deleted or past its time: a new one is posted instead.
	ErrNotEditable = errors.New("the message can no longer be edited")
	// ErrStatusFull is a status grown past what one message holds: its next
	// lines start a new one.
	ErrStatusFull = errors.New("the status no longer fits one message")
)

// StatusStore is what the sender reads a status row's message with.
type StatusStore interface {
	OpenStatus(ctx context.Context, id int64) (db.OpenStatusRow, error)
	StatusLines(ctx context.Context, arg db.StatusLinesParams) ([]db.StatusLinesRow, error)
	StatusSent(ctx context.Context, arg db.StatusSentParams) (int64, error)
}

// isStatus is whether a reply is a status row: a step, or words the run
// said, rather than a surface it showed or anything else.
func isStatus(kind string, detail []byte) bool {
	if kind != "event" {
		return false
	}
	var d surface.Detail
	return len(detail) == 0 || (json.Unmarshal(detail, &d) == nil && len(d.Surface) == 0)
}

// statusLines is a status message's rows as its lines, and the rows queued
// after this one that it carries, which are sent with it.
func statusLines(rows []db.StatusLinesRow, self int64) ([]StatusLine, []int64) {
	lines := make([]StatusLine, 0, len(rows))
	var carried []int64
	for _, r := range rows {
		l := StatusLine{Text: r.Text, Step: r.Step}
		var d surface.Detail
		if json.Unmarshal(r.Detail, &d) == nil {
			l.By, l.Text = surface.SplitSaid(d.By, r.Text)
		}
		lines = append(lines, l)
		if r.ID > self && r.Status == "pending" {
			carried = append(carried, r.ID)
		}
	}
	return lines, carried
}

// statusSend is how a status row is sent: into the message open for its
// run's status, or as a new one.
type statusSend struct {
	editor StatusEditor
	ch     Channel
	id     int64
	// outbound is the row as it is sent, before its Status is set.
	outbound func(now time.Time) (Outbound, error)
}

// sendStatus sends a status row: an edit of the open status message with
// every line to the newest queued, or, with none open, one the platform no
// longer lets be edited, or a status past one message, a new message of the
// lines from this row on. The rows it carried are marked sent as that
// message, so a burst of steps is one edit.
func (s *Sender) sendStatus(ctx context.Context, o outgoing, creds Credentials) error {
	st := o.status
	if o.partsSent == 0 {
		done, err := s.editStatus(ctx, o, creds)
		if done || err != nil {
			return err
		}
	}
	out, carried, now, err := s.drawStatus(ctx, o, st.id)
	if err != nil {
		return err
	}
	parts, err := st.editor.Reply(st.ch, out, creds, now)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnsendable, err)
	}
	if o.partsSent > 0 || len(parts) == 0 || !parts[0].StatusDrawn {
		// Only what this send draws is carried. A retry's message went out
		// on an earlier attempt, before the rows queued since; a status past
		// one message is sent as this row's line alone. Either way the rows
		// after it send themselves.
		carried = nil
	}
	posted, err := s.postParts(ctx, o, parts, nil)
	if err != nil {
		return err
	}
	return s.carry(ctx, carried, posted)
}

// editStatus edits the open status message, when there is one: done is
// whether it was, and false is a new message to post, as none is open, the
// platform refused the edit, or the status is full.
func (s *Sender) editStatus(ctx context.Context, o outgoing, creds Credentials) (bool, error) {
	st := o.status
	open, err := s.store.OpenStatus(ctx, st.id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("reading the open status: %w", err)
	}
	out, carried, now, err := s.drawStatus(ctx, o, open.FirstID)
	if err != nil {
		return false, err
	}
	at := now.Add(-time.Duration(open.OpenMs) * time.Millisecond)
	req, err := st.editor.EditStatus(st.ch, OpenMessage{Ref: open.Ref, At: at}, out, creds, now)
	switch {
	case errors.Is(err, ErrStatusFull):
		return false, nil
	case errors.Is(err, ErrNotEditable):
		s.logger.InfoContext(ctx, "status message past editing; posting a new one", "reply", o.id)
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%w: %w", ErrUnsendable, err)
	}
	switch err := s.poster.Post(ctx, o.channelID, req); {
	case errors.Is(err, ErrNotEditable):
		s.logger.InfoContext(ctx, "status message not editable; posting a new one", "reply", o.id, "err", err)
		return false, nil
	case err != nil:
		return false, err
	}
	// The edit is the row's one part, landed where the message is.
	if err := o.recordPart(ctx, 1, open.Ref); err != nil {
		return false, err
	}
	return true, s.carry(ctx, carried, open.Ref)
}

// drawStatus is the row as sent with its status's lines from the row from
// on, and the rows queued after it that those lines carry.
func (s *Sender) drawStatus(ctx context.Context, o outgoing, from int64) (Outbound, []int64, time.Time, error) {
	st := o.status
	rows, err := s.store.StatusLines(ctx, db.StatusLinesParams{ID: st.id, FromID: from})
	if err != nil {
		return Outbound{}, nil, time.Time{}, fmt.Errorf("reading the status's lines: %w", err)
	}
	lines, carried := statusLines(rows, st.id)
	now := time.Now()
	out, err := st.outbound(now)
	if err != nil {
		return Outbound{}, nil, time.Time{}, fmt.Errorf("%w: %w", ErrUnsendable, err)
	}
	out.Status = &Status{Lines: lines}
	return out, carried, now, nil
}

// carry marks the rows a send drew after its own as sent, as the message it
// landed in: their lines went with it. One whose platform said nowhere is
// kept with none, so the next row starts a message of its own.
func (s *Sender) carry(ctx context.Context, ids []int64, posted string) error {
	if len(ids) == 0 {
		return nil
	}
	arg := db.StatusSentParams{Ids: ids}
	if posted != "" {
		arg.PostedRef = &posted
	}
	if _, err := s.store.StatusSent(ctx, arg); err != nil {
		return fmt.Errorf("marking the status's other rows sent: %w", err)
	}
	return nil
}
