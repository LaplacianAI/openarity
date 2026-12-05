package whatsapp

import (
	"context"
	"log/slog"
	"strings"

	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// directory is what the linked device knows of people: their contact, and
// which LID is which phone number. A *store.Device's Contacts and LIDs are
// one.
type directory interface {
	GetContact(ctx context.Context, user types.JID) (types.ContactInfo, error)
	GetPNForLID(ctx context.Context, lid types.JID) (types.JID, error)
	GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error)
}

// nameMentions names each person in's mentions as the device knows them,
// and gives a mention written as a phone number the LID it maps to as its
// handle, so a model is shown who they are and never their number. What the
// device cannot say is left unnamed, and the message is delivered all the
// same: a name is a nicety.
func nameMentions(ctx context.Context, dir directory, in *gateway.Inbound, logger *slog.Logger) {
	if dir == nil {
		return
	}
	for i := range in.Mentions {
		m := &in.Mentions[i]
		if m.Token == "" {
			continue
		}
		j, err := types.ParseJID(m.SenderRef)
		if err != nil {
			continue
		}
		var lid, pn types.JID
		switch j.Server {
		case types.HiddenUserServer:
			lid = j
			if pn, err = dir.GetPNForLID(ctx, j); err != nil {
				logger.WarnContext(ctx, "whatsapp: a mention's number is not known", "error", err)
			}
		case types.DefaultUserServer:
			pn = j
			if lid, err = dir.GetLIDForPN(ctx, j); err != nil {
				logger.WarnContext(ctx, "whatsapp: a mention's LID is not known", "error", err)
			}
			if !lid.IsEmpty() {
				m.Handle = "@" + lid.User
			}
		default:
			continue
		}
		m.DisplayName = nameOf(ctx, dir, logger, lid, pn)
	}
}

// nameOf is a person's name as the device knows it, by LID and then by
// number: a name the device's owner saved, else the one the person set.
func nameOf(ctx context.Context, dir directory, logger *slog.Logger, jids ...types.JID) string {
	for _, j := range jids {
		if j.IsEmpty() {
			continue
		}
		c, err := dir.GetContact(ctx, j)
		if err != nil {
			logger.WarnContext(ctx, "whatsapp: a mention's contact could not be read", "error", err)
			continue
		}
		for _, name := range []string{c.FullName, c.FirstName, c.PushName, c.BusinessName} {
			if name = strings.TrimSpace(name); name != "" {
				return name
			}
		}
	}
	return ""
}
