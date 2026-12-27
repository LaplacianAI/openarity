package whatsapp

import (
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

// CanHandTo is a WhatsApp channel's rule: an agent can be handed to in a
// group the channel's number is in. Every bot of a number shares its one
// device, so the agent's word is in every chat the device gets.
func (provider) CanHandTo(kind gateway.SessionKind, bot *gateway.HandoverBot) (bool, string) {
	if bot == nil {
		return false, "it has no word on this channel's number"
	}
	if kind == gateway.SessionDirect {
		return false, "this is a direct chat, so it is not in it"
	}
	return true, ""
}

// ChatOf is the group itself: WhatsApp has no conversations inside one.
func (provider) ChatOf(conversation string) string { return conversation }

// Mention is a bot by its word, which is how the number's device is asked
// for it, and a person by their number as a handle, which the reply tags as
// a member of the group. Anyone else is their plain name.
func (provider) Mention(m gateway.OutMention) string {
	switch {
	case m.Kind == gateway.MentionBot && m.Trigger != "":
		return m.Trigger
	case m.Kind == gateway.MentionPerson && len(m.Ref) >= mention.NumberDigits && digitsOnly(m.Ref):
		return "@" + m.Ref
	}
	return m.Plain()
}

func digitsOnly(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}
