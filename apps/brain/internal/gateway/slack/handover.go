package slack

import "github.com/LaplacianAI/openarity/apps/brain/internal/gateway"

// CanHandTo is a Slack channel's rule: an agent can be handed to in a
// channel's thread or a group chat where its app is.
func (provider) CanHandTo(kind gateway.SessionKind, bot *gateway.HandOverBot) (bool, string) {
	return gateway.HandsOverInChats(kind, bot)
}

// Mention is a Slack mention of the bot's own user or the person's account,
// <@U…>, which Slack draws as their name and notifies; a ref Slack would not
// read is the plain name.
func (provider) Mention(m gateway.OutMention) string {
	if !userPattern.MatchString(m.Ref) {
		return m.Plain()
	}
	return "<@" + m.Ref + ">"
}
