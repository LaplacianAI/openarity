// Package learn reads conversations that have gone quiet and picks out the
// few facts a team's agents should remember. It keeps nothing itself: each
// fact becomes a memory request, which the memory job (memory/requests)
// compares with what is known and puts to a person.
package learn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory/requests"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// quietFor is how long nobody writes in a conversation before it is read.
	quietFor = 3 * time.Hour
	// stretchChars is the most of a conversation read at once: the rest is
	// the next stretch.
	stretchChars = 40000
	// answerChars is the most of each of an agent's messages: a fact is in
	// what people say, and an answer is there for what they say it to.
	answerChars = 800
	// stretchRows is how many messages are read from the store at a time.
	stretchRows = 500

	// stampLayout is when a message was said, as the reader is shown it and
	// names it back.
	stampLayout = "2006-01-02 15:04"
)

// Stretch is the part of a conversation read at once: what was said after
// From, up to and with To, in the conversation's own numbering.
type Stretch struct {
	Session uuid.UUID
	Team    uuid.UUID
	// Person is whose private chat it is; nil for a group's.
	Person *uuid.UUID
	From   int64
	To     int64
	// Tries is how often reading it has failed.
	Tries int
	// Text is the conversation as the reader is given it, and First and Last
	// when its first and last messages were said.
	Text        string
	First, Last time.Time
	// Agents are those that spoke in it.
	Agents []uuid.UUID
}

// Conversations is what finding and writing out a stretch reads.
type Conversations interface {
	ListDueReadings(ctx context.Context, arg db.ListDueReadingsParams) ([]db.ListDueReadingsRow, error)
	ListStretch(ctx context.Context, arg db.ListStretchParams) ([]db.ListStretchRow, error)
}

// due is a page of the conversations to read, after one by id.
func due(ctx context.Context, r Conversations, after uuid.UUID, page int32) ([]db.ListDueReadingsRow, error) {
	rows, err := r.ListDueReadings(ctx, db.ListDueReadingsParams{
		AfterID: after, Keeps: memory.WriteAction, QuietSeconds: int32(quietFor.Seconds()), PageSize: page,
	})
	if err != nil {
		return nil, fmt.Errorf("listing the conversations to read: %w", err)
	}
	return rows, nil
}

// stretchOf is a conversation's next stretch, with its times in zone. ok is
// false when there is none to read any more: someone wrote again, an agent is
// at work in it, or learning was turned off since it was listed. upTo is where
// it ends, or 0 to go on while there is room.
func stretchOf(ctx context.Context, r Conversations, session uuid.UUID, upTo int64, zone *time.Location) (s Stretch, ok bool, err error) {
	rows, err := r.ListDueReadings(ctx, db.ListDueReadingsParams{
		SessionID: &session, Keeps: memory.WriteAction, QuietSeconds: int32(quietFor.Seconds()), PageSize: 1,
	})
	if err != nil {
		return Stretch{}, false, fmt.Errorf("reading whether the conversation is to be read: %w", err)
	}
	if len(rows) == 0 {
		return Stretch{}, false, nil
	}
	d := rows[0]
	s = Stretch{Session: d.ID, Team: d.TeamID, From: d.ReadTo, To: d.ReadTo, Tries: int(d.Tries)}
	if memory.DirectKind(d.Kind) {
		if d.UserID == nil {
			return Stretch{}, false, errors.New("a private conversation with nobody in it was listed to read")
		}
		s.Person = d.UserID
	}
	if err := s.write(ctx, r, d.Since, upTo, zone); err != nil {
		return Stretch{}, false, err
	}
	return s, s.Text != "", nil
}

// write reads the conversation into the stretch until it is full.
func (s *Stretch) write(ctx context.Context, r Conversations, since time.Time, upTo int64, zone *time.Location) error {
	var b strings.Builder
	size := 0
	for {
		rows, err := r.ListStretch(ctx, db.ListStretchParams{
			SessionID: s.Session, After: s.To, UpTo: upTo, Since: since, Longest: stretchChars, PageSize: stretchRows,
		})
		if err != nil {
			return fmt.Errorf("reading the conversation: %w", err)
		}
		for _, m := range rows {
			l := line(m, zone)
			n := len([]rune(l))
			// One message over the size alone is a stretch of its own.
			if size > 0 && size+n > stretchChars {
				s.Text = b.String()
				return nil
			}
			b.WriteString(l)
			size += n
			if s.First.IsZero() {
				s.First = m.At
			}
			s.To, s.Last = m.Seq, m.At
			if m.AgentID != nil && !slices.Contains(s.Agents, *m.AgentID) {
				s.Agents = append(s.Agents, *m.AgentID)
			}
		}
		if len(rows) < stretchRows {
			s.Text = b.String()
			return nil
		}
	}
}

// line is one message as the reader is shown it: when, who and what, its own
// lines set in, so none reads as another message.
func line(m db.ListStretchRow, zone *time.Location) string {
	who, text := "PERSON "+names.PersonName(m.Who), mention.Render(m.Text, m.Mentions)
	if m.Agent != "" {
		who = "AGENT " + names.AgentName(m.Agent)
		if r := []rune(text); len(r) > answerChars {
			text = string(r[:answerChars]) + " [cut]"
		}
	}
	text = strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n    ")
	return m.At.In(zone).Format(stampLayout) + " " + requests.Inert(who+": "+text) + "\n"
}
