package custom

import "github.com/LaplacianAI/openarity/apps/brain/internal/gateway"

// CanHandTo is a custom channel's rule: it has no bots, and each reply to its
// reply URL names the agent that wrote it, so any agent of the team can be
// handed to in any of its conversations.
func (provider) CanHandTo(kind gateway.SessionKind, bot *gateway.HandOverBot) (bool, string) {
	return gateway.HandsOverAnywhere(kind, bot)
}

// Mention is the plain @name: the receiver reads the reply's agent to know
// who wrote it.
func (provider) Mention(m gateway.OutMention) string { return m.Plain() }
