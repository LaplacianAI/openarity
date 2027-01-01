package learn

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory/requests"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

//go:embed prompts/reader.md
var readerPrompt string

const (
	// mostFacts is the most facts kept from one stretch.
	mostFacts = 3
	// instructionChars is the most of each agent's instructions the reader is
	// given, and knownChars the most of each list of memories.
	instructionChars = 6000
	knownChars       = 12000
)

// Store is what reading a conversation reads and writes.
type Store interface {
	Conversations
	InTx(ctx context.Context, fn func(*db.Queries) error) error
	GetMemorySortSettings(ctx context.Context, arg db.GetMemorySortSettingsParams) (db.GetMemorySortSettingsRow, error)
	ListOwnerActiveMemories(ctx context.Context, arg db.ListOwnerActiveMemoriesParams) ([]db.ListOwnerActiveMemoriesRow, error)
	ListReaderAgents(ctx context.Context, arg db.ListReaderAgentsParams) ([]db.ListReaderAgentsRow, error)
	CountFailedReading(ctx context.Context, arg db.CountFailedReadingParams) (int32, error)
}

// Reader asks a team's judge model, or its own, for the facts in a stretch.
// It gives the model no tools: all a conversation can make it do is suggest.
type Reader struct {
	store  Store
	model  requests.Model
	logger *slog.Logger
	now    func() time.Time
}

// NewReader reads conversations in s with the model m reaches.
func NewReader(s Store, m requests.Model, logger *slog.Logger) *Reader {
	return &Reader{store: s, model: m, logger: logger, now: time.Now}
}

// Fact is one thing found in a stretch.
type Fact struct {
	Text  string       `json:"text"`
	Scope memory.Scope `json:"scope"`
	// Agent is whose memory it would be, for scope agent.
	Agent   *uuid.UUID `json:"agent,omitempty"`
	Guessed bool       `json:"guessed,omitempty"`
	SaidAt  time.Time  `json:"said_at"`
}

// Reading is what reading a stretch gave, kept as its step's result so a
// workflow resumed after a restart saves the same facts. Done is a
// conversation with nothing to read any more.
type Reading struct {
	Done    bool       `json:"done,omitempty"`
	Session uuid.UUID  `json:"session"`
	Team    uuid.UUID  `json:"team"`
	Person  *uuid.UUID `json:"person,omitempty"`
	From    int64      `json:"from"`
	To      int64      `json:"to"`
	Facts   []Fact     `json:"facts,omitempty"`
}

// The owners a fact may be given, as the model names them.
const (
	whosePerson       = "person"
	whoseTeam         = "team"
	whoseAgent        = "agent"
	whoseConversation = "conversation"

	saidOutright = "outright"
	saidGuessed  = "guessed"
)

// found is one fact as the model gives it.
type found struct {
	Text  string `json:"text"`
	Whose string `json:"whose"`
	Agent string `json:"agent"`
	Said  string `json:"said"`
	At    string `json:"at"`
}

// readerSchema is the answer's shape, with whose a fact may be in this
// conversation: a person's own only from their private chat, and a
// conversation's only from a group chat.
func readerSchema(whose []string) *agent.OutputSchema {
	owners, _ := json.Marshal(whose) // Strings always encode.
	return &agent.OutputSchema{
		Name:   "facts_found",
		Strict: true,
		JSON: json.RawMessage(`{"type":"object","properties":{"facts":{"type":"array","items":{"type":"object","properties":{` +
			`"text":{"type":"string"},` +
			`"whose":{"type":"string","enum":` + string(owners) + `},` +
			`"agent":{"type":"string","description":"an agent's handle, for whose agent; otherwise empty"},` +
			`"said":{"type":"string","enum":["outright","guessed"]},` +
			`"at":{"type":"string","description":"the time of the message it comes from, as shown"}},` +
			`"required":["text","whose","agent","said","at"],"additionalProperties":false}}},` +
			`"required":["facts"],"additionalProperties":false}`),
	}
}

// Next is a conversation's next stretch, from and up to where, before it is
// read: what a try that fails is counted against, whatever is said since.
func (r *Reader) Next(ctx context.Context, session, team uuid.UUID) (Reading, error) {
	set, err := r.store.GetMemorySortSettings(ctx, requests.SortSettings(team))
	if err != nil {
		return Reading{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	if _, ok := requests.ModelOf(set); !ok {
		// Left unread, and not a failure: read once the team names a model.
		return Reading{Done: true}, nil
	}
	s, ok, err := stretchOf(ctx, r.store, session, 0, requests.Zone(set.Timezone))
	if err != nil || !ok {
		return Reading{Done: true}, err
	}
	return Reading{Session: s.Session, Team: s.Team, Person: s.Person, From: s.From, To: s.To}, nil
}

// Read reads a stretch Next gave, if it may still be read.
func (r *Reader) Read(ctx context.Context, next Reading) (Reading, error) {
	session, team := next.Session, next.Team
	if next.Done {
		return next, nil
	}
	set, err := r.store.GetMemorySortSettings(ctx, requests.SortSettings(team))
	if err != nil {
		return Reading{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	zone := requests.Zone(set.Timezone)
	s, ok, err := stretchOf(ctx, r.store, session, next.To, zone)
	if err != nil || !ok || s.From != next.From {
		return Reading{Done: true}, err
	}
	model, ok := requests.ModelOf(set)
	if !ok {
		return Reading{Done: true}, nil
	}
	out := next
	p, err := r.prompt(ctx, s, set)
	if err != nil {
		return Reading{}, err
	}
	var answer struct {
		Facts []found `json:"facts"`
	}
	if err := r.model.Answer(ctx, model, p.system, p.user, readerSchema(p.whose), &answer); err != nil {
		return Reading{}, err
	}
	for _, f := range answer.Facts {
		fact, why := p.take(f, s, zone, int(set.MaxChars))
		if why != "" {
			// Never the text: what someone said.
			r.logger.InfoContext(ctx, "A fact found in a conversation was dropped", "session", session, "reason", why)
			continue
		}
		if out.Facts = append(out.Facts, fact); len(out.Facts) == mostFacts {
			break
		}
	}
	return out, nil
}

// prompt is what the model is asked about one stretch.
type prompt struct {
	system, user string
	whose        []string
	// agents are those it may name, by handle.
	agents map[string]uuid.UUID
}

func (r *Reader) prompt(ctx context.Context, s Stretch, set db.GetMemorySortSettingsRow) (prompt, error) {
	p := prompt{agents: map[string]uuid.UUID{}}
	owners := []memory.Owner{{Scope: memory.Team}}
	words := `"team" when it is true for everyone in the team, "agent" when only one agent needs it`
	if s.Person != nil {
		p.whose = []string{whosePerson, whoseTeam}
		owners = append(owners, memory.Owner{Scope: memory.User, UserID: *s.Person})
		words = `"person" when it is about the person in this private chat or how to work with them, even if others could use it, ` + words + "."
	} else {
		p.whose = []string{whoseConversation, whoseTeam}
		owners = append(owners, memory.Owner{Scope: memory.Conversation, SessionID: s.Session})
		words = `"conversation" when it holds only in this group chat, ` + words +
			". Give nothing about one person here, not what they do and not what they like: that is learned another way."
	}

	agents, err := r.store.ListReaderAgents(ctx, db.ListReaderAgentsParams{TeamID: s.Team, Ids: s.Agents})
	if err != nil {
		return prompt{}, fmt.Errorf("reading the conversation's agents: %w", err)
	}
	var told strings.Builder
	for i, a := range agents {
		h := "a" + strconv.Itoa(i+1)
		p.agents[h] = a.ID
		owners = append(owners, memory.Owner{Scope: memory.Agent, AgentID: a.ID})
		fmt.Fprintf(&told, "%s: %s, whose instructions are:\n    %s\n", h, requests.Inert(names.AgentName(a.Name)),
			strings.ReplaceAll(requests.Inert(cut(strings.TrimSpace(a.Instructions), instructionChars)), "\n", "\n    "))
	}
	if len(agents) > 0 {
		p.whose = append(p.whose, whoseAgent)
	}
	remembered, err := r.remembered(ctx, s.Team, owners, set)
	if err != nil {
		return prompt{}, err
	}

	p.system = strings.NewReplacer("{{max}}", strconv.Itoa(int(set.MaxChars)), "{{whose}}", words).Replace(readerPrompt)
	p.user = "What the agents already remember:\n<memories>\n" + orNone(remembered) + "</memories>\n\n" +
		"The agents that spoke:\n<agents>\n" + orNone(told.String()) + "</agents>\n\n" +
		"The conversation, in the team's zone, " + set.Timezone + ":\n<conversation>\n" + s.Text + "</conversation>"
	return p, nil
}

// remembered is what those owners' memories say already, each list cut.
func (r *Reader) remembered(ctx context.Context, team uuid.UUID, owners []memory.Owner, set db.GetMemorySortSettingsRow) (string, error) {
	var b strings.Builder
	for _, o := range owners {
		ids := o.IDs()
		rows, err := r.store.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
			TeamID: team, Scope: string(o.Scope), AgentID: ids.Agent, SessionID: ids.Session, UserID: ids.User,
			Today: memory.Today(r.now()), PageSize: set.MaxPerOwner,
		})
		if err != nil {
			return "", fmt.Errorf("reading what is remembered: %w", err)
		}
		size := 0
		for _, m := range rows {
			l := "- " + requests.Inert(strings.Join(strings.Fields(m.Text), " ")) + "\n"
			if size += len(l); size > knownChars {
				break
			}
			b.WriteString(l)
		}
	}
	return b.String(), nil
}

// take is a fact the model gave, held to what it was asked for, or why it is
// dropped.
func (p prompt) take(f found, s Stretch, zone *time.Location, maxChars int) (Fact, string) {
	out := Fact{Text: strings.TrimSpace(requests.Uninert(f.Text)), Guessed: f.Said != saidOutright, SaidAt: s.saidAt(f.At, zone)}
	if err := memory.Screen(out.Text, maxChars, false); err != nil {
		return Fact{}, err.Error()
	}
	switch {
	case f.Whose == whosePerson && s.Person != nil:
		out.Scope = memory.User
	case f.Whose == whoseConversation && s.Person == nil:
		out.Scope = memory.Conversation
	case f.Whose == whoseTeam:
		out.Scope = memory.Team
	case f.Whose == whoseAgent:
		id, ok := p.agents[strings.TrimSpace(f.Agent)]
		if !ok {
			return Fact{}, "it is for an agent that is not there"
		}
		out.Scope, out.Agent = memory.Agent, &id
	default:
		return Fact{}, "it is for nobody it may be for"
	}
	return out, ""
}

// saidAt is when a fact was said, as the model names it, held to the stretch:
// one it got wrong is as old as the stretch's end.
func (s Stretch) saidAt(at string, zone *time.Location) time.Time {
	t, err := time.ParseInLocation(stampLayout, strings.TrimSpace(at), zone)
	if err != nil || t.Before(s.First.Add(-time.Minute)) || t.After(s.Last) {
		return s.Last
	}
	return t
}

func orNone(s string) string {
	if s == "" {
		return "(none)\n"
	}
	return s
}

func cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

// Save moves the conversation's reading on and adds the facts found as
// requests, in one transaction, so a crash between the two neither loses a
// fact nor keeps one twice. It is the requests added: none when this stretch
// was saved already, by another try of it.
func (r *Reader) Save(ctx context.Context, in Reading) ([]uuid.UUID, error) {
	if in.Done {
		return nil, nil
	}
	var added []uuid.UUID
	err := r.store.InTx(ctx, func(q *db.Queries) error {
		added = nil
		// Their person before the rows that name them, as every path takes
		// the two (store/members.go).
		if in.Person != nil {
			err := memory.HoldOwner(ctx, q, in.Team, memory.Owner{Scope: memory.User, UserID: *in.Person})
			if memory.KindOf(err) == memory.NotFound {
				return nil // Gone from the team, and what they said with them.
			}
			if err != nil {
				return err
			}
		}
		at, err := q.HoldReading(ctx, in.Session)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // The conversation is gone.
		}
		if err != nil {
			return fmt.Errorf("holding the conversation's reading: %w", err)
		}
		if at.ReadTo != in.From {
			return nil
		}
		if err := q.MoveReading(ctx, db.MoveReadingParams{SessionID: in.Session, ReadTo: in.To}); err != nil {
			return fmt.Errorf("moving the conversation's reading: %w", err)
		}
		if len(in.Facts) == 0 {
			return nil
		}
		// Turned off while the model read: the reading has moved on, so what
		// was said then is not read again, and nothing of it is stored.
		learns, err := q.StillLearns(ctx, db.StillLearnsParams{TeamID: in.Team, UserID: in.Person})
		if err != nil {
			return fmt.Errorf("reading whether conversations are still learned from: %w", err)
		}
		if !learns {
			return nil
		}
		outsider, err := q.SessionHasOutsider(ctx, db.SessionHasOutsiderParams{SessionID: in.Session, TeamID: in.Team})
		if err != nil {
			return fmt.Errorf("reading who spoke in the conversation: %w", err)
		}
		for _, f := range in.Facts {
			id, err := q.InsertFoundRequest(ctx, db.InsertFoundRequestParams{
				TeamID: in.Team, SessionID: &in.Session, AgentID: f.Agent, UserID: in.Person, Scope: string(f.Scope),
				Text: f.Text, Outsider: outsider, SaidAt: &f.SaidAt, Guessed: f.Guessed,
			})
			if err != nil {
				return fmt.Errorf("adding a fact found: %w", err)
			}
			added = append(added, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return added, nil
}

// maxTries is how many tries a stretch gets, one each idEvery: a day.
const maxTries = 6

// Failed counts a try that failed, and passes over a stretch that failed its
// last: an unreachable model is tried for a day, and one that cannot answer
// does not hold up what comes after it.
func (r *Reader) Failed(ctx context.Context, in Reading, failure error) error {
	tries, err := r.store.CountFailedReading(ctx, db.CountFailedReadingParams{SessionID: in.Session, ReadTo: in.From})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Gone, or read since.
	}
	if err != nil {
		return fmt.Errorf("counting the try: %w", err)
	}
	if tries < maxTries {
		return nil
	}
	r.logger.WarnContext(ctx, "A conversation could not be read, and is passed over",
		"session", in.Session, "team", in.Team, "tries", tries, "error", failure)
	in.Facts = nil
	_, err = r.Save(ctx, in)
	return err
}
