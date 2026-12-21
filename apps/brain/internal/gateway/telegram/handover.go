package telegram

import (
	"regexp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// CanHandTo is a Telegram channel's rule: an agent can be handed to in a
// group, or a forum topic, where its bot is.
func (provider) CanHandTo(kind gateway.SessionKind, bot *gateway.HandoverBot) (bool, string) {
	return gateway.HandsOverInChats(kind, bot)
}

// username is a Telegram username as @username names it: 5 to 32 letters,
// digits and _, starting with a letter.
var username = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{4,31}$`)

// Mention is a bot by its @username, which Telegram links and the bot is
// sent. A person's account is their numeric id, which only a message entity
// can mention, so a person is their plain name.
func (provider) Mention(m gateway.OutMention) string {
	if m.Kind == gateway.MentionBot && username.MatchString(m.Ref) {
		return "@" + m.Ref
	}
	return m.Plain()
}
