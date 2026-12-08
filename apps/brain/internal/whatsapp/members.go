package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types"

	gwa "github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

const (
	// membersFor is how long a group's members are used before WhatsApp is
	// asked again: about one question a group every ten minutes, however
	// much the bot posts there. Two parts posted at once may both ask.
	membersFor = 10 * time.Minute
	// membersFailFor is how long a group whose members could not be read is
	// not asked about again, so a failing group does not cost every part a
	// question and its wait.
	membersFailFor = 30 * time.Second
	// membersStaleFor is how long past membersFor a group's last members
	// are still used while WhatsApp cannot be read.
	membersStaleFor = time.Hour
	// membersReadFor bounds a read of a group's members, so one that hangs
	// fails, and is waited out. It is read before the send's deadline
	// starts, so it never spends the send's time.
	membersReadFor = 10 * time.Second
)

// members is what the connection knows of a group's members: each one's
// address to send a mention to, by the user of their LID and of the address
// the group sends them at, as a handle names one of those; when they were
// read; and when a read last failed. A phone number is never a key in a
// group that sends by LID: a handle the model was never shown must not find
// whose number it is. LID and phone users are told apart by the group's
// own addresses, never by their digits.
type members struct {
	by     map[string]types.JID
	read   time.Time
	failed time.Time
}

// membersOf is a group's members as WhatsApp lists them, but the account
// itself, whose users are self: a reply never tags its own sender. The
// account is known by any of its users, as its LID may not be known yet.
func membersOf(info *types.GroupInfo, at time.Time, self ...string) members {
	m := members{by: make(map[string]types.JID, 2*len(info.Participants)), read: at}
	for _, p := range info.Participants {
		if p.JID.IsEmpty() || isSelf(self, p.JID, p.PhoneNumber) {
			continue
		}
		for _, j := range []types.JID{p.LID, p.JID} {
			if !j.IsEmpty() {
				m.by[j.User] = p.JID.ToNonAD()
			}
		}
	}
	return m
}

func isSelf(self []string, js ...types.JID) bool {
	for _, j := range js {
		if slices.Contains(self, j.User) {
			return true
		}
	}
	return false
}

// fresh is whether the members were read within membersFor.
func (m members) fresh(now time.Time) bool {
	return m.by != nil && now.Sub(m.read) < membersFor
}

// lastRead is the members read last, while within membersStaleFor past
// membersFor; nil when there are none so recent.
func (m members) lastRead(now time.Time) map[string]types.JID {
	if m.by == nil || now.Sub(m.read) >= membersFor+membersStaleFor {
		return nil
	}
	return m.by
}

// waiting is whether a read failed within membersFailFor.
func (m members) waiting(now time.Time) bool {
	return !m.failed.IsZero() && now.Sub(m.failed) < membersFailFor
}

// groupCache is what a connection knows of the members of groups whose
// parts held a handle. Its lock is its own, and never held while WhatsApp
// is asked.
type groupCache struct {
	mu sync.Mutex
	by map[types.JID]members
}

func (g *groupCache) get(group types.JID) members {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.by[group]
}

// put keeps a group's members as read.
func (g *groupCache) put(group types.JID, m members, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.evict(now)
	g.by[group] = m
}

// fail marks a group's read failed, on what is kept now: members another
// part read meanwhile are kept. It is that entry.
func (g *groupCache) fail(group types.JID, now time.Time) members {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.evict(now)
	m := g.by[group]
	m.failed = now
	g.by[group] = m
	return m
}

// evict forgets groups whose members are past use and whose failure is
// past its wait. The lock is held.
func (g *groupCache) evict(now time.Time) {
	if g.by == nil {
		g.by = map[types.JID]members{}
	}
	for j, m := range g.by {
		if m.lastRead(now) == nil && !m.waiting(now) {
			delete(g.by, j)
		}
	}
}

// groupRead is what a part learns of its group's members.
type groupRead struct {
	// by is the members to tag by, nil for none.
	by map[string]types.JID
	// old is whether by is the members read last, as a read failed.
	old bool
	// failed is a read that failed now, to be said. It is nil when the
	// members were fresh or read, while a failure's wait is on (it was said
	// when it happened), and when the caller gave up, cancelled or out of
	// its own time.
	failed error
}

// groupMembers is a group's members to tag its handles by, read from
// WhatsApp about once in membersFor, each read given readFor. While the
// group cannot be read, the members read last tag, within membersStaleFor;
// past that, nobody does. Reads and failures are stamped by now when the
// read ends, so a slow one does not spend its own wait. The map is shared:
// it is never changed.
func (c *conn) groupMembers(ctx context.Context, cli Client, group types.JID, now func() time.Time, readFor time.Duration) groupRead {
	start := now()
	m := c.groups.get(group)
	if m.fresh(start) {
		return groupRead{by: m.by}
	}
	if m.waiting(start) {
		by := m.lastRead(start)
		return groupRead{by: by, old: by != nil}
	}
	read, cancel := context.WithTimeout(ctx, readFor)
	info, err := cli.GetGroupInfo(read, group)
	cancel()
	end := now()
	if err == nil && info == nil {
		err = errors.New("WhatsApp answered with no group")
	}
	if err == nil {
		m = membersOf(info, end, c.selfUsers()...)
		c.groups.put(group, m, end)
		return groupRead{by: m.by}
	}
	// A caller who gave up, cancelled or out of its own time, says nothing
	// of the group; a read that ran out of its own time does.
	if ctx.Err() != nil {
		by := m.lastRead(end)
		return groupRead{by: by, old: by != nil}
	}
	m = c.groups.fail(group, end)
	failed := fmt.Errorf("reading the group's members: %w", err)
	if m.fresh(end) {
		// Another part read them meanwhile: they are no older list.
		return groupRead{by: m.by, failed: failed}
	}
	by := m.lastRead(end)
	return groupRead{by: by, old: by != nil, failed: failed}
}

// selfUsers are the account's own users, by phone number and by LID.
func (c *conn) selfUsers() []string {
	dev := c.device()
	if dev == nil {
		return nil
	}
	var out []string
	if dev.ID != nil {
		out = append(out, dev.ID.User)
	}
	if !dev.LID.IsEmpty() {
		out = append(out, dev.LID.User)
	}
	return out
}

// tagMembers is a group part's text and the people it mentions. The part's
// own mentions come first, each at the address the group sends them at;
// then each member one of its handles names (gwa.Handles of its text), each
// once, at most mention.KeptMax in all. A handle of a member tagged is
// written as the address the mention carries, as WhatsApp draws a tag only
// there; any other handle stays as the model wrote it.
func tagMembers(p gwa.Part, handles []string, by map[string]types.JID) (string, []string) {
	var mentions []string
	seen := map[string]bool{}
	add := func(j string) bool {
		if seen[j] {
			return true
		}
		if len(mentions) == mention.KeptMax {
			return false
		}
		seen[j] = true
		mentions = append(mentions, j)
		return true
	}
	for _, s := range p.Mentions {
		if j, err := types.ParseJID(s); err == nil {
			if member, ok := by[j.User]; ok {
				s = member.String()
			}
		}
		add(s)
	}
	retag := map[string]string{}
	for _, h := range handles {
		j, ok := by[h]
		if !ok || !add(j.String()) {
			continue
		}
		if j.User != h {
			retag[h] = j.User
		}
	}
	return gwa.Retag(p.Text, retag), mentions
}
