package runtime

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// quietFor is how long a tree that holds reply may say nothing to its
	// person before a step of it is nudged to.
	quietFor = 3 * time.Minute
	// countWithin bounds the count a nudge makes, so a slow store skips a
	// nudge rather than holding up the run's recorder.
	countWithin = 2 * time.Second
)

// openingLine is the system prompt's line for a root that holds reply, so a
// model opens on its own. openingNote catches one that does not: it is
// handed to the root as its first step starts, and rides the first request
// still to be sent, the step's own or, when that has left already, the one
// after its tool calls. By then the model may have opened, or be on a task
// of one step: it is worded for both, which carry on.
const openingLine = "When a task takes more than one step, your first call is reply: one line telling your " +
	"person what you are about to do. Then do the work."

const openingNote = "If this task takes more than one step and you have not yet told your person what you are " +
	"about to do, say it now in one line with reply, then carry on. Otherwise carry on."

var nudgeText = fmt.Sprintf("Your person has heard nothing from you for %d minutes. With reply, say in a few words "+
	"what you are doing now, then carry on.", int(quietFor/time.Minute))

// quietBook is, for each tree whose root runs on this executor, when its
// person last heard from it. A tree runs in one process (a delegate on its
// parent's tool call, a resumed one adopted by its root), as reply.go's lock
// relies on, so the executor's book is the tree's. A tree with no entry is
// never nudged: a replay, a run that answers nobody, a channel that already
// shows its person every step.
type quietBook struct {
	now   func() time.Time
	trees sync.Map // root run id → *quiet
}

// quiet is one tree's entry. gen moves each time the person hears from the
// tree, so a nudge decided across a count is dropped if they heard meanwhile.
type quiet struct {
	mu     sync.Mutex
	at     time.Time
	gen    uint64
	nudged bool
	// open is a tree whose person has just asked it something and heard
	// nothing yet: its root's first step is noted to open (openingNote).
	open bool
	// spent is a tree with too few replies left to be nudged again: what it
	// has said only grows.
	spent bool
}

func newQuietBook(now func() time.Time) *quietBook { return &quietBook{now: now} }

// listen enters a root's tree: its person has just heard from it, by asking
// or by an answer that resumed it. The func it returns leaves it, unless a
// newer entry for the same root replaced it.
func (b *quietBook) listen(root uuid.UUID) (leave func()) {
	q := &quiet{at: b.now()}
	b.trees.Store(root, q)
	return func() { b.trees.CompareAndDelete(root, q) }
}

// opening marks a root's tree as just asked, by a message that started it
// rather than an answer that resumed it, so its first step opens.
func (b *quietBook) opening(root uuid.UUID) {
	q, ok := b.of(root)
	if !ok {
		return
	}
	q.mu.Lock()
	if q.gen == 0 {
		q.open = true
	}
	q.mu.Unlock()
}

// of is the tree's entry, when its root listens.
func (b *quietBook) of(root uuid.UUID) (*quiet, bool) {
	v, ok := b.trees.Load(root)
	if !ok {
		return nil, false
	}
	q, ok := v.(*quiet)
	return q, ok
}

// markHeard marks the tree's person as just told something: a reply, or a
// side answer, once it reached them.
func (b *quietBook) markHeard(root uuid.UUID) {
	q, ok := b.of(root)
	if !ok {
		return
	}
	q.mu.Lock()
	q.at, q.nudged, q.open = b.now(), false, false
	q.gen++
	q.mu.Unlock()
}

// saidCounter is what a nudge reads of the store: how often the tree has
// told its person something.
type saidCounter interface {
	CountSaidInTree(ctx context.Context, rootID uuid.UUID) (int64, error)
}

// nudging is a run of a tree whose root listens: as each of its steps
// starts, due says whether the tree has been quiet long enough to be nudged.
type nudging struct {
	book *quietBook
	root uuid.UUID
	said saidCounter
	// isRoot is the tree's root, the one run that opens.
	isRoot bool
}

// opens is whether n is the root of its tree, the one run that opens; a run
// with no nudge does not.
func (n *nudging) opens() bool { return n != nil && n.isRoot }

// withOpeningLine is spec told to open, when n is the root that is noted to:
// not a delegate, and not a run whose channel shows its person every step.
// Static, so a cached prefix before it still matches; not a breakpoint of
// its own, as instructions, skills, discovery and memory take all four.
// spec's own System is never written to.
func withOpeningLine(spec agent.Spec, n *nudging) agent.Spec {
	if !n.opens() {
		return spec
	}
	spec.System = append(slices.Clip(spec.System), agent.Content{Type: agent.ContentText, Text: openingLine})
	return spec
}

// claimOpening reports and consumes the tree's pending opening: true once,
// for the root of a tree marked to open whose person has heard nothing
// since. The quiet stretch starts from it, so the 3-minute nudge comes 3
// minutes after the opening. No reply count is needed: a tree marked to open
// was just started by a message, so it has said nothing yet.
func (n *nudging) claimOpening() bool {
	if !n.opens() {
		return false
	}
	q, ok := n.book.of(n.root)
	if !ok {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.open {
		return false
	}
	q.open, q.at = false, n.book.now()
	return true
}

// due is true once per quiet stretch: the tree has said nothing for
// quietFor, has not been nudged since it last spoke, and has more than
// keepReplies of its replies left. True marks it nudged, and gen is the
// stretch it was marked in. A count that fails, or is slow, nudges nothing,
// and the tree is not counted again for another quietFor.
func (n *nudging) due(ctx context.Context) (gen uint64, ok bool) {
	q, ok := n.book.of(n.root)
	if !ok {
		return 0, false
	}
	q.mu.Lock()
	if q.spent || q.nudged || n.book.now().Sub(q.at) < quietFor {
		q.mu.Unlock()
		return 0, false
	}
	gen = q.gen
	q.mu.Unlock()

	// Not under q.mu: markHeard takes it as a reply is sent, and a slow
	// count must not hold up the person being told something.
	count, cancel := context.WithTimeout(ctx, countWithin)
	defer cancel()
	said, err := n.said.CountSaidInTree(count, n.root)

	q.mu.Lock()
	defer q.mu.Unlock()
	if err != nil {
		// A store that cannot answer now is asked again a stretch later,
		// not at every step.
		if q.gen == gen {
			q.at = n.book.now()
		}
		return 0, false
	}
	if said >= repliesPerTree-keepReplies {
		q.spent = true
		return 0, false
	}
	if q.nudged || q.gen != gen {
		// Another of the tree's runs was nudged, or the person heard from
		// it, while this one counted.
		return 0, false
	}
	q.nudged = true
	return gen, true
}

// unnudge takes back a nudge that never reached the model, so a later step
// of the same stretch may be nudged instead. A stretch that has ended since
// is left as it is.
func (n *nudging) unnudge(gen uint64) {
	q, ok := n.book.of(n.root)
	if !ok {
		return
	}
	q.mu.Lock()
	if q.gen == gen {
		q.nudged = false
	}
	q.mu.Unlock()
}
