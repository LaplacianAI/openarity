package runtime

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// quietFor is how long a tree that holds reply may say nothing to its
	// person before a step of it is nudged to.
	quietFor = 3 * time.Minute
	// keepReplies is how many of the tree's repliesPerTree a nudge never
	// spends: kept for answering a person who writes while it works.
	keepReplies = 2

	nudgeText = "Your person has heard nothing from you for 3 minutes. With reply, say in a few words " +
		"what you are doing now, then carry on."
)

// quiet is when a tree's person last heard from it, and whether it has been
// nudged since. A tree runs in one process (a delegate on its parent's tool
// call, a resumed one adopted by its root), as reply.go's lock relies on, so
// it lives here, entered by the root and left when the root ends.
type quiet struct {
	now func() time.Time

	mu     sync.Mutex
	at     time.Time
	nudged bool
}

// quietTrees holds, for each tree whose root runs here, its quiet. A tree
// with none is never nudged: a replay, a run that answers nobody, a channel
// that already shows its person every step.
var quietTrees sync.Map

// listening enters a root's tree: its person has just heard from it, by
// asking or by an answer that resumed it. The func it returns leaves it.
func listening(root uuid.UUID, now func() time.Time) (leave func()) {
	q := &quiet{now: now, at: now()}
	quietTrees.Store(root, q)
	return func() { quietTrees.CompareAndDelete(root, q) }
}

// quietOf is the tree's quiet, when a root listens for it.
func quietOf(root uuid.UUID) (*quiet, bool) {
	v, ok := quietTrees.Load(root)
	if !ok {
		return nil, false
	}
	q, ok := v.(*quiet)
	return q, ok
}

// heard marks the tree's person as just told something: a reply, or a side
// answer. A tree with no quiet is no one's to nudge.
func heard(root uuid.UUID) {
	q, ok := quietOf(root)
	if !ok {
		return
	}
	q.mu.Lock()
	q.at, q.nudged = q.now(), false
	q.mu.Unlock()
}

// nudging is a run of a tree that holds reply: as each of its steps starts,
// due says whether its tree has been quiet long enough to be nudged.
type nudging struct {
	root    uuid.UUID
	replies ReplyStore
	after   time.Duration
}

// due is true once per quiet stretch: the tree has said nothing for after,
// has not been nudged since it last spoke, and has more than keepReplies of
// its replies left. True marks it nudged. A count that fails nudges nothing.
func (n *nudging) due(ctx context.Context) bool {
	q, ok := quietOf(n.root)
	if !ok {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.nudged || q.now().Sub(q.at) < n.after {
		return false
	}
	said, err := n.replies.CountSaidInTree(ctx, n.root)
	if err != nil || said >= repliesPerTree-keepReplies {
		return false
	}
	q.nudged = true
	return true
}
