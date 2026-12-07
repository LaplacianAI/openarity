package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
// itself, whose users are self: a reply never tags its own sender. A group
// sends to the account at its LID or its number, and self holds both.
func membersOf(info *types.GroupInfo, at time.Time, self ...string) members {
	m := members{by: make(map[string]types.JID, 2*len(info.Participants)), read: at}
	for _, p := range info.Participants {
		if p.JID.IsEmpty() || slices.Contains(self, p.JID.User) {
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

// usable is the members to tag by: those read within membersFor, or, while
// WhatsApp cannot be read, within membersStaleFor more.
func (m members) usable(now time.Time, stale bool) (map[string]types.JID, bool) {
	limit := membersFor
	if stale {
		limit += membersStaleFor
	}
	if m.by == nil || now.Sub(m.read) >= limit {
		return nil, false
	}
	return m.by, true
}

// members is the group's members, read from WhatsApp about once in
// membersFor, and not again within membersFailFor of a failed read; one
// that fails is answered from the last members read, for membersStaleFor.
// The connection's lock is not held while it asks.
func (c *conn) members(ctx context.Context, cli Client, group types.JID, now time.Time) (map[string]types.JID, error) {
	c.mu.Lock()
	m := c.groups[group]
	c.mu.Unlock()
	if by, ok := m.usable(now, false); ok {
		return by, nil
	}
	if !m.failed.IsZero() && now.Sub(m.failed) < membersFailFor {
		if by, ok := m.usable(now, true); ok {
			return by, nil
		}
		return nil, errors.New("the group's members could not be read a moment ago")
	}
	info, err := cli.GetGroupInfo(ctx, group)
	if err == nil && info == nil {
		err = errors.New("WhatsApp answered with no group")
	}
	if err != nil {
		// A read the caller gave up on says nothing about the group.
		if ctx.Err() == nil {
			m.failed = now
			c.keepGroup(group, m, now)
		}
		if by, ok := m.usable(now, true); ok {
			return by, nil
		}
		return nil, fmt.Errorf("reading the group's members: %w", err)
	}
	m = membersOf(info, now, c.selfUsers()...)
	c.keepGroup(group, m, now)
	return m.by, nil
}

// keepGroup keeps what was learnt of a group, and forgets groups whose
// members are past use and whose failure is past its wait.
func (c *conn) keepGroup(group types.JID, m members, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.groups == nil {
		c.groups = map[types.JID]members{}
	}
	for g, old := range c.groups {
		if _, ok := old.usable(now, true); !ok && now.Sub(old.failed) >= membersFailFor {
			delete(c.groups, g)
		}
	}
	c.groups[group] = m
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

// tag is a group part's text and the people it mentions, once its handles
// of members are tagged: the part's own mentions first, each at the address
// the group sends them at, then each member a handle names, at most
// mention.KeptMax in all and each once. A handle of a member tagged is
// written as the address the mention carries, as WhatsApp draws a tag only
// there; any other handle stays as the model wrote it.
func tag(text string, own []string, by map[string]types.JID) (string, []string) {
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
	for _, h := range gwa.Handles(text) {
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
