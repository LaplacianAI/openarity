package whatsapp

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	gwa "github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

// directory is what the linked device knows of people: their contact, and
// which LID is which phone number. A *store.Device's Contacts and LIDs are
// one.
type directory interface {
	GetContact(ctx context.Context, user types.JID) (types.ContactInfo, error)
	GetPNForLID(ctx context.Context, lid types.JID) (types.JID, error)
	GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error)
}

// nameMentions is ms named as the device knows them: each person's name, and
// for a mention written as a phone number the LID it maps to as its handle,
// so a model is shown who they are and never their number. It looks up no
// more than a message keeps (mention.KeptMax), skips the account itself,
// which a model is shown as "you", and says once what the device could not
// read. What it
// cannot say is left unnamed, and the message is delivered all the same.
func nameMentions(ctx context.Context, dir directory, ms []gateway.Mention, logger *slog.Logger) []gateway.Mention {
	out := slices.Clone(ms)
	if dir == nil {
		return out
	}
	looked, failed := 0, 0
	for i := range out {
		m := &out[i]
		if m.Token == "" || m.IsUs {
			continue
		}
		if looked == mention.KeptMax {
			break
		}
		j, err := types.ParseJID(m.SenderRef)
		if err != nil {
			continue
		}
		looked++
		var lid, pn types.JID
		switch j.Server {
		case types.HiddenUserServer:
			lid = j
			if pn, err = dir.GetPNForLID(ctx, j); err != nil {
				failed++
			}
		case types.DefaultUserServer:
			pn = j
			if lid, err = dir.GetLIDForPN(ctx, j); err != nil {
				failed++
			}
			if !lid.IsEmpty() {
				m.Handle = gwa.HandleOf(lid)
			}
		default:
			continue
		}
		name, misses := nameOf(ctx, dir, lid, pn)
		m.DisplayName, failed = name, failed+misses
	}
	if failed > 0 {
		logger.WarnContext(ctx, "whatsapp: some mentions could not be named", "lookups_failed", failed)
	}
	return out
}

// nameOf is a person's name as the device knows it, by LID and then by
// number: a name the device's owner saved, else the one the person set. It
// says how many lookups failed.
func nameOf(ctx context.Context, dir directory, jids ...types.JID) (string, int) {
	failed := 0
	for _, j := range jids {
		if j.IsEmpty() {
			continue
		}
		c, err := dir.GetContact(ctx, j)
		if err != nil {
			failed++
			continue
		}
		for _, name := range []string{c.FullName, c.FirstName, c.PushName, c.BusinessName} {
			if name = strings.TrimSpace(name); name != "" {
				return name, failed
			}
		}
	}
	return "", failed
}
