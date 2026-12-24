package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// errNotHeld is a group of a number this process has no connection of.
var errNotHeld = errors.New("the number is not connected here")

// People is a group's members, but the account itself, each by the name the
// linked device knows them by: one with none is in the group and has no name.
// A group lists all of its members, and says what it is called.
func (a *Accounts) People(ctx context.Context, chat db.ClaimChatReadRow) (gateway.ChatListing, error) {
	c := a.conn(chat.ChannelID)
	if c == nil {
		return gateway.ChatListing{}, errNotHeld
	}
	cli, dir := c.client(), c.directory()
	if cli == nil || dir == nil {
		return gateway.ChatListing{}, errNotHeld
	}
	group, err := types.ParseJID(chat.ProviderRef)
	if err != nil || group.Server != types.GroupServer {
		return gateway.ChatListing{}, errors.New("the chat is not a WhatsApp group")
	}
	read, cancel := context.WithTimeout(ctx, a.groupReadFor)
	defer cancel()
	info, err := cli.GetGroupInfo(read, group)
	if err != nil {
		return gateway.ChatListing{}, fmt.Errorf("reading the group's members: %w", err)
	}
	if info == nil {
		return gateway.ChatListing{}, errors.New("WhatsApp answered with no group")
	}
	return gateway.ChatListing{People: peopleOf(ctx, dir, info, c.selfUsers()), Everyone: true, Name: info.Name}, nil
}

// ChatName says nothing more: People gives the group's name.
func (a *Accounts) ChatName(context.Context, db.ClaimChatReadRow) (string, error) {
	return "", gateway.ErrCannot
}

// Person names nobody: People names everyone it can.
func (a *Accounts) Person(context.Context, db.ClaimChatReadRow, string) (gateway.ChatPerson, error) {
	return gateway.ChatPerson{}, gateway.ErrCannot
}

// peopleOf is a group's members as they write: by their number where it is
// known, as Map has a sender, and mentioned by the address the group knows
// them by, their LID first, so a number is written only where the group
// itself goes by numbers.
func peopleOf(ctx context.Context, dir directory, info *types.GroupInfo, self []string) []gateway.ChatPerson {
	out := make([]gateway.ChatPerson, 0, len(info.Participants))
	for _, p := range info.Participants {
		if p.JID.IsEmpty() || isSelf(self, p.JID, p.PhoneNumber) {
			continue
		}
		lid, pn := p.LID, p.PhoneNumber
		switch p.JID.Server {
		case types.HiddenUserServer:
			lid = p.JID
		case types.DefaultUserServer:
			pn = p.JID
		}
		if pn.IsEmpty() && !lid.IsEmpty() {
			// Unread, it is the LID that names them, as a message that
			// carries no number does.
			pn, _ = dir.GetPNForLID(ctx, lid)
		}
		ref, by := pn, lid
		if ref.IsEmpty() {
			ref = lid
		}
		if by.IsEmpty() {
			by = p.JID
		}
		out = append(out, gateway.ChatPerson{
			Ref: ref.ToNonAD().String(), MentionRef: by.User, Name: writesAs(ctx, dir, lid, pn), Named: true,
		})
	}
	return out
}

// writesAs is the name a person set for themselves, which their messages
// carry, before one the phone's owner saved: a person has one name in a chat
// however it was learnt. "" is none, or one that could not be read.
func writesAs(ctx context.Context, dir directory, jids ...types.JID) string {
	saved := ""
	for _, j := range jids {
		if j.IsEmpty() {
			continue
		}
		c, err := dir.GetContact(ctx, j)
		if err != nil {
			continue
		}
		for _, name := range []string{c.PushName, c.BusinessName} {
			if name = strings.TrimSpace(name); name != "" {
				return name
			}
		}
		if saved == "" {
			saved = strings.TrimSpace(c.FullName)
		}
	}
	return saved
}
