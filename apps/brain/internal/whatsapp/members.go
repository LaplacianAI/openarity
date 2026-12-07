package whatsapp

import (
	"context"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// membersFor is how long a group's members are kept before WhatsApp is
// asked again: one question a group every ten minutes, however much the
// bot posts there.
const membersFor = 10 * time.Minute

// members is a group's participants as of when they were read: each
// person's address to send a mention to, by the user of their LID and of
// their phone number, as a handle may name either.
type members struct {
	by map[string]types.JID
	at time.Time
}

func membersOf(info *types.GroupInfo, at time.Time) members {
	m := members{by: make(map[string]types.JID, 2*len(info.Participants)), at: at}
	for _, p := range info.Participants {
		if p.JID.IsEmpty() {
			continue
		}
		for _, j := range []types.JID{p.LID, p.PhoneNumber, p.JID} {
			if !j.IsEmpty() {
				m.by[j.User] = p.JID.ToNonAD()
			}
		}
	}
	return m
}

// members is the group's members, read from WhatsApp at most once in
// membersFor. The connection's lock is not held while it asks.
func (c *conn) members(ctx context.Context, cli Client, group types.JID, now time.Time) (map[string]types.JID, error) {
	c.mu.Lock()
	m, ok := c.groups[group]
	c.mu.Unlock()
	if ok && now.Sub(m.at) < membersFor {
		return m.by, nil
	}
	info, err := cli.GetGroupInfo(ctx, group)
	if err != nil {
		return nil, fmt.Errorf("reading the group's members: %w", err)
	}
	m = membersOf(info, now)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.groups == nil {
		c.groups = map[types.JID]members{}
	}
	for g, old := range c.groups {
		if now.Sub(old.at) >= membersFor {
			delete(c.groups, g)
		}
	}
	c.groups[group] = m
	return m.by, nil
}
