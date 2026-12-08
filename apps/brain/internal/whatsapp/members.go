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
	// fails, and is waited out, well before the send's own deadline.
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

// groupMembers is the members to tag a group's handles by: read from
// WhatsApp about once in membersFor; while it cannot be read, the members
// read last, within membersStaleFor; else none. The error is a read that
// failed now, with by then the members read last, or nil; a group in a
// failure's wait is not asked, and answers with no error, as that failure
// was said when it happened. now is the clock: a read is stamped when it
// ends, so a slow one does not spend its own wait. The map is shared: it is
// never changed.
func (c *conn) groupMembers(ctx context.Context, cli Client, group types.JID, now func() time.Time) (map[string]types.JID, error) {
	at := now()
	m := c.groups.get(group)
	if m.fresh(at) {
		return m.by, nil
	}
	if m.waiting(at) {
		return m.lastRead(at), nil
	}
	read, cancel := context.WithTimeout(ctx, membersReadFor)
	info, err := cli.GetGroupInfo(read, group)
	cancel()
	at = now()
	if err == nil && info == nil {
		err = errors.New("WhatsApp answered with no group")
	}
	if err != nil {
		// A caller who gave up says nothing of the group; a read that ran
		// out of time, its own or the send's, does.
		if !errors.Is(ctx.Err(), context.Canceled) {
			m = c.groups.fail(group, at)
		}
		return m.lastRead(at), fmt.Errorf("reading the group's members: %w", err)
	}
	m = membersOf(info, at, c.selfUsers()...)
	c.groups.put(group, m, at)
	return m.by, nil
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
// then each member one of its handles names (gwa.Handles of text), each
// once, at most mention.KeptMax in all. A handle of a member tagged is
// written as the address the mention carries, as WhatsApp draws a tag only
// there; any other handle stays as the model wrote it.
func tagMembers(text string, handles, own []string, by map[string]types.JID) (string, []string) {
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
	for _, s := range own {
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
	return gwa.Retag(text, retag), mentions
}
