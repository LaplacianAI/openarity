package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const (
	// ReplyToolName tells the person something now, while the run carries on.
	ReplyToolName = "reply"

	// repliesPerTree is how often a run and its delegates together tell the
	// person something before the answer: past it they are narrating.
	repliesPerTree = 10
	// keepReplies is how many of those a nudge never spends (nudge.go), and
	// reply's description asks the model to keep: for answering a person
	// who writes while the tree works.
	keepReplies = 2
	// maxReply is one message, short of every platform's limit.
	maxReply = 4000
)

// ReplyStore is what telling a person something mid-run takes: where the
// run's tree answers, the reply that posts it to a channel, and how often the
// tree has already spoken.
type ReplyStore interface {
	PersonReach
	InsertSaidReply(ctx context.Context, arg db.InsertSaidReplyParams) (int64, error)
	CountSaidInTree(ctx context.Context, rootID uuid.UUID) (int64, error)
}

// saying holds a tree's count and its next said event together, so delegates
// calling reply at once cannot both pass at nine. A tree runs in one process
// (a delegate on its parent's tool call, a resumed one adopted by its root),
// so a lock in the process is the tree's; trees share a stripe only by chance
// of their id, and wait for each other's few milliseconds.
var saying [64]sync.Mutex

func sayingFor(root uuid.UUID) *sync.Mutex { return &saying[root[15]%byte(len(saying))] }

// PersonReach is where a run's tree reaches its person, which reply and ask
// both read.
type PersonReach interface {
	GetReplyReach(ctx context.Context, runID uuid.UUID) (db.GetReplyReachRow, error)
}

// replying is the tool. toChannel is a tree answering a channel, whose words
// are also a reply; a conversation read on its stream has the event alone.
// With no store, as in a replay, it is a stand-in that is never made.
type replying struct {
	store     ReplyStore
	run       db.Run
	toChannel bool
	// noChannel is a conversation the API or the CLI began: read on its
	// stream, with no chat where a surface's choice could be tapped.
	noChannel bool
	note      func(ctx context.Context, kind string, payload any) (int32, error)
	kick      func(seq int32)
	// heard marks the tree's person as told something (nudge.go); nil
	// where nothing is nudged.
	heard func()
	// opened is the brain's opening line, from its said event until the
	// model's next reply meets it (opening.go). Set and read under the
	// tree's saying lock, with the count and the event's write.
	opened atomic.Pointer[openedLine]
	// hand decides a reply's hand_to and its mentions (handover.go); nil
	// where nothing is handed over, as in a replay. kickHandovers has the
	// hand-over job deliver what a reply handed now.
	hand HandoverDecider
	// asked is that this run asked its person something (ask.go) and waits
	// for them once its turn ends: what it says now would only say so again.
	// held is how many replies were not sent for it, and enough ends the
	// turn of a run that does not end it itself. Nil where nothing can.
	asked         atomic.Bool
	held          atomic.Int32
	enough        func()
	logger        *slog.Logger
	kickHandovers func(seq int32)
}

// openedLine is an opening the model has not yet been told of: the step it
// was said in had its request out already, and the note that tells the
// model rides the next one. A reply from a later step is the model's own.
type openedLine struct {
	text string
	step int64
	now  func() int64
}

func (r *replying) tool() agent.Tool {
	return agent.Tool{
		Name: ReplyToolName,
		Description: fmt.Sprintf("Tell the person something now, without ending your work: what you have done "+
			"so far, or an answer to something they wrote while you worked, which reaches you labelled "+
			"\"The user sent this while you were working\". Then carry on. Before work that will take more "+
			"than a moment (several tool calls, a delegate, a long command), say first, in a line, what you are "+
			"about to do. Your answer still comes at the end; do not repeat in it what you sent here. At most %d "+
			"for the whole task, your delegates' included; keep the last %d for answering what they write while "+
			"you work.",
			repliesPerTree, keepReplies),
		Schema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
			`"text":{"type":"string","maxLength":%d,"description":"what to tell them, in a line or a few"},`+
			`"hand_to":{"type":"array","maxItems":%d,"items":{"type":"string","maxLength":200},`+
			`"description":"who in this chat to call on, by name. An agent of your team is handed this work: `+
			`it takes it up here, as itself, where everyone can follow it and step in. This is how to `+
			`give work to an agent in this chat, before delegate if you have it, unless the work is `+
			keptPrivate+`. Do so also when you lead the work and need what it finds: say in text what each `+
			`is to do and, if you need it back, to hand it back to you. Once you are told it was handed `+
			`over, end your turn: being handed it back starts you again. If it was not, delegate it or do it `+
			`yourself. Name several at once when `+
			`their parts do not wait on each other. A person, or a bot that is not your team's, is notified `+
			`with a real @mention: use it to ask them something, and do not wait for the answer. Write `+
			`each as @Name in text too. You are told what became of each name. Leave it out to only name `+
			`someone."}},`+
			`"required":["text"],"additionalProperties":false}`, maxReply, gateway.MaxHandTo)),
		Invoke: r.invoke,
	}
}

func (r *replying) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Text   string   `json:"text"`
		HandTo []string `json:"hand_to"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, a text and who to call on: %w", ReplyToolName, err)
	}
	if r.store == nil {
		return "", errors.New("nothing was sent: this run has no conversation to tell")
	}
	text, err := replyText(a.Text, r.prefix())
	if err != nil {
		return "", err
	}
	call, err := callOf(ctx)
	if err != nil {
		return "", fmt.Errorf("nothing was sent: %w", err)
	}
	if r.asked.Load() && !callsOn(a.HandTo) {
		if r.held.Add(1) > 1 && r.enough != nil {
			r.enough()
		}
		return replyAsked, nil
	}
	// The model opening as its system prompt asks, after the brain opened
	// for it and before it read so: not sent, and not counted. Once only,
	// so a second reply, something new, is sent; and never one that calls on
	// someone, which the opening did not. Checked with the count,
	// so the opening and this reply are never both said.
	var opened *openedLine
	seq, err := r.recordIf(ctx, "said", stream.Said{ToolCallID: call, Agent: r.run.AgentName, Text: text},
		func(int64) error {
			if o := r.opened.Swap(nil); o != nil && o.now() <= o.step && !callsOn(a.HandTo) {
				opened = o
				return errOpened
			}
			return nil
		})
	if errors.Is(err, errOpened) {
		return fmt.Sprintf(openNotSent, opened.text), nil
	}
	if err != nil {
		return "", err
	}
	// Said is sent: a hand-over that fails is told beside "Sent.", never as
	// the reply not going out, which it did.
	decided, handNote := r.decideHandovers(ctx, seq, call, text, a.HandTo)
	if err := r.told(ctx, seq, decided.Text, nil); err != nil {
		return "", err
	}
	if r.kickHandovers != nil && anyHandedOver(decided.Outcomes) {
		r.kickHandovers(seq)
	}
	note := ""
	if handNote != "" {
		note = " Note: " + handNote + "."
	}
	return "Sent." + handoverLines(decided.Outcomes) + note + " Carry on; your answer still comes at the end, without repeating this.", nil
}

// replyAsked answers a reply after the run asked its person something: on
// staging one said six times in half a minute that it was still waiting. A
// run resumed by the answer is built afresh, and may say what it likes.
const replyAsked = "Not sent: your question is with them, and your work waits for their answer. End your turn now, with no " +
	"more tool calls. If you have something new to tell them, say it as you end it."

// askedWrapUp ends the turn of a run that went on replying after that.
const askedWrapUp = "Your question is with your person, and your work waits for their answer. Stop calling tools and end " +
	"your turn now."

// waitsOnPerson is that the run asked its person something and waits.
func (r *replying) waitsOnPerson() { r.asked.Store(true) }

// callsOn is whether hand_to names anyone.
func callsOn(names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.TrimSpace(n) != "" })
}

// errOpened is a reply the opening already said, and errSaidAlready an
// opening for a tree that has said something: neither is written.
var (
	errOpened      = errors.New("the brain opened already")
	errSaidAlready = errors.New("the tree has said something already")
)

// send says text under call and delivers it: what a side answer sends. Its
// errors are the model's to read, as reply returns them.
func (r *replying) send(ctx context.Context, call, text string) error {
	seq, err := r.say(ctx, call, text)
	if err != nil {
		return err
	}
	return r.told(ctx, seq, text, nil)
}

// open says and delivers the brain's opening, only for a tree that has said
// nothing yet, checked with the count: false is one that has, and nothing
// sent. From its said event, the model's next reply in step or before is
// not sent; a post that fails takes that back. A reply bounced while the
// post was under way stays bounced: left open, as the post failing is.
func (r *replying) open(ctx context.Context, text string, step int64, now func() int64) (bool, error) {
	line := &openedLine{text: text, step: step, now: now}
	seq, err := r.recordIf(ctx, "said", stream.Said{ToolCallID: openCall, Agent: r.run.AgentName, Text: text},
		func(said int64) error {
			if said > 0 {
				return errSaidAlready
			}
			r.opened.Store(line)
			return nil
		})
	if errors.Is(err, errSaidAlready) {
		return false, nil
	}
	if err == nil {
		err = r.told(ctx, seq, text, nil)
	}
	if err != nil {
		r.opened.CompareAndSwap(line, nil)
		return false, err
	}
	return true, nil
}

// say writes the said event when the tree has room for one: the count and
// the write held together, and nothing else, so a post's latency is no other
// tree's wait.
func (r *replying) say(ctx context.Context, call, text string) (int32, error) {
	return r.record(ctx, "said", stream.Said{ToolCallID: call, Agent: r.run.AgentName, Text: text})
}

// record is say for what the tree tells its person in any form: a said event,
// or a ui event, each counted in the one limit.
func (r *replying) record(ctx context.Context, kind string, payload any) (int32, error) {
	return r.recordIf(ctx, kind, payload, nil)
}

// recordIf is record with gate asked first, under the lock, with what the
// tree has said: an error from it writes nothing and is returned as it is.
func (r *replying) recordIf(ctx context.Context, kind string, payload any, gate func(said int64) error) (int32, error) {
	mu := sayingFor(r.run.RootRunID)
	mu.Lock()
	defer mu.Unlock()
	said, err := r.store.CountSaidInTree(ctx, r.run.RootRunID)
	if err != nil {
		return 0, fmt.Errorf("nothing was sent: %w", err)
	}
	if gate != nil {
		if err := gate(said); err != nil {
			return 0, err
		}
	}
	if said >= repliesPerTree {
		return 0, fmt.Errorf("the person has been told %d things while this task went on, the most it tells them; "+
			"keep the rest for your answer", repliesPerTree)
	}
	seq, err := r.note(ctx, kind, payload)
	if err != nil {
		return 0, fmt.Errorf("nothing was sent: %w", err)
	}
	return seq, nil
}

// told delivers what say wrote, posting it where the tree answers a
// channel, and only once it reached the person marks them as having heard.
// detail is what a provider may draw in place of text, or nil.
func (r *replying) told(ctx context.Context, seq int32, text string, detail []byte) error {
	if r.toChannel {
		if err := r.post(ctx, seq, text, detail); err != nil {
			return err
		}
	}
	if r.heard != nil {
		r.heard()
	}
	return nil
}

// delegate is whose words they are on a channel, when not the root's: the
// delegate's agent's name. A root's are nobody's but the conversation's.
func (r *replying) delegate() string {
	if isTopLevel(r.run) || !r.toChannel {
		return ""
	}
	return r.run.AgentName
}

// prefix is what a delegate's words carry on a channel: its agent's name, as
// they are its own, in the form surface.SplitSaid reads back. A root's carry
// nothing.
func (r *replying) prefix() string {
	return surface.SaidBy(r.delegate(), "")
}

// post queues what was said for the tree's channel and has it sent now. The
// said event is already written, so a post that fails leaves it in the run's
// trace and counted, and the model is told it did not reach the person, not
// to try again: the event stands as the record of what it meant to say.
func (r *replying) post(ctx context.Context, seq int32, text string, detail []byte) error {
	if by := r.delegate(); detail == nil && by != "" {
		// Whose words they are, so a platform draws the name apart from
		// them; Text still starts with it, for one that draws nothing.
		var err error
		if detail, err = json.Marshal(surface.Detail{By: by}); err != nil {
			return fmt.Errorf("it did not reach the person: %w", err)
		}
	}
	n, err := r.store.InsertSaidReply(ctx, db.InsertSaidReplyParams{
		RunID: r.run.ID, EventSeq: seq, Text: r.prefix() + text, Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("it did not reach the person; do not send it again, put it in your answer: %w", err)
	}
	if n == 0 {
		return errors.New("it did not reach the person: this conversation can no longer be posted to; put it in your answer")
	}
	if r.kick != nil {
		r.kick(seq)
	}
	return nil
}

// replyText is what a person is sent: line breaks kept, a tab a space,
// nothing they cannot see (see hidden), and one message long with prefix. A
// flag's tags are hidden characters too, and stay only when they spell one of
// the three flags made of them (see flagLen).
func replyText(s, prefix string) (string, error) {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteRune(' ')
		case r == blackFlag:
			// The tags after it stay whole or not at all: a run that spells
			// no flag is text, so none of it is kept, and the black flag
			// stands alone. Kept tags are skipped past rather than reached
			// again, where they would be dropped as hidden.
			b.WriteRune(r)
			n := flagLen(rs[i+1:])
			b.WriteString(string(rs[i+1 : i+1+n]))
			i += n
		case hidden(r):
			// Dropped: text the person would not see.
		default:
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(b.String())
	if s == "" {
		return "", errNoWords
	}
	if most := maxReply - utf8.RuneCountInString(prefix); utf8.RuneCountInString(s) > most {
		return "", fmt.Errorf("that is %d characters; one message is %d at most, so keep the rest for your answer",
			utf8.RuneCountInString(s), most)
	}
	return s, nil
}

const (
	blackFlag = '\U0001F3F4'
	cancelTag = '\U000E007F'
	// tagOffset is how far a tag is from the ASCII character it stands for.
	tagOffset = 0xE0000
	// flagTags is how many tags spell a flag, before the cancel tag.
	flagTags = 5
)

// errNoWords is a message with nothing left in it to send.
var errNoWords = errors.New("there is nothing to send; say what to tell them")

// visible is s without what hidden drops, its line breaks kept and a tab a
// space: what a surface stores, so a client that draws it draws only what a
// person can see.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case hidden(r):
			return -1
		}
		return r
	}, s)
}

// hidden is a character a person would not see that can still carry text to
// whoever reads the reply next, a model among them: a control character, a
// line or paragraph separator, an invisible format mark (one that reorders
// the text around it among them, and every tag), and a variation selector
// other than the two that choose text or emoji style. The joiners stay, as
// emoji are made of them.
func hidden(r rune) bool {
	switch {
	case unicode.IsControl(r), r == '\u2028', r == '\u2029':
		return true
	case r == '\u200c', r == '\u200d':
		return false
	case unicode.Is(unicode.Cf, r):
		return true
	case r == '\uFE0E', r == '\uFE0F':
		return false
	default:
		return unicode.Is(unicode.Variation_Selector, r)
	}
}

// flagLen is how many runes at the start of rs are a flag's tags, the cancel
// tag among them, or 0 when they are not. Only England, Scotland and Wales are
// made of tags. Allowing any subdivision's shape, two letters and one to three
// more, would let five hidden characters ride in each flag, and a reply holds
// hundreds of flags.
func flagLen(rs []rune) int {
	if len(rs) <= flagTags || rs[flagTags] != cancelTag {
		return 0
	}
	var spelled [flagTags]byte
	for i, r := range rs[:flagTags] {
		c := r - tagOffset
		if c < 'a' || c > 'z' {
			return 0
		}
		spelled[i] = byte(c)
	}
	switch string(spelled[:]) {
	case "gbeng", "gbsct", "gbwls":
		return flagTags + 1
	}
	return 0
}

// WithReplies gives a run whose tree answers a person's message reply, on
// the dashboard or a channel it can post to, through s. A schedule's or a
// watcher's never has it: nobody is waiting, and its answer is its one
// message. Without it no run is given reply.
func (b *Builder) WithReplies(s ReplyStore) *Builder {
	b.replies = s
	return b
}

// replyFor is the tool for a run, when its tree answers a person: a
// delegate's as its root's. A replay holds a stand-in wherever a run might,
// as it has no conversation to ask; called, it says so and sends nothing.
// says is what it sends with, for a side answer to send with too: nil for
// the stand-in.
func (b *Builder) replyFor(run db.Run, l Lineage, reach db.GetReplyReachRow) (t agent.Tool, ok bool, says *replying) {
	if b.replay {
		return (&replying{run: run}).tool(), true, nil
	}
	if b.replies == nil || b.noteSeq == nil || !reach.Answers {
		return agent.Tool{}, false, nil
	}
	r := &replying{
		store: b.replies, run: run, toChannel: !reach.Streamed, noChannel: reach.NoChannel, hand: b.handovers, logger: b.handoverLog,
		note: func(ctx context.Context, kind string, p any) (int32, error) {
			return b.noteSeq(ctx, run.ID, l.Worker, kind, p)
		},
	}
	if b.kickEvent != nil {
		r.kick = func(seq int32) { b.kickEvent(run.ID, seq) }
	}
	if b.kickHandovers != nil {
		r.kickHandovers = func(seq int32) { b.kickHandovers(run.ID, seq) }
	}
	if b.quiet != nil {
		r.heard = func() { b.quiet.markHeard(run.RootRunID) }
	}
	return r.tool(), true, r
}

// reachOf is where a run's tree reaches its person, read once for reply
// and ask: nowhere for a replay, which reaches nobody, or a builder given
// neither.
func (b *Builder) reachOf(ctx context.Context, run db.Run) (db.GetReplyReachRow, error) {
	if b.replay || b.replies == nil && b.questions == nil {
		return db.GetReplyReachRow{}, nil
	}
	var reach PersonReach = b.questions
	if b.replies != nil {
		reach = b.replies
	}
	r, err := reach.GetReplyReach(ctx, run.ID)
	if err != nil {
		return db.GetReplyReachRow{}, fmt.Errorf("reading whether the run reaches a person: %w", err)
	}
	return r, nil
}
