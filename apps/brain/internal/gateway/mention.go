package gateway

import "github.com/LaplacianAI/openarity/apps/brain/internal/mention"

// mentionsKept bounds how many of a message's mentions are kept: a message
// names a few people, and its row is not the place for a crowd.
const mentionsKept = 32

// named is how a message's mentions are shown to a model: those with a
// token whose showing changes the text, each name cleaned as a sender's is,
// at most mentionsKept. Its names are typed by the people themselves.
func named(ms []Mention) []mention.Named {
	var out []mention.Named
	for _, m := range ms {
		n := mention.Named{Token: m.Token, Name: CleanName(m.DisplayName), Handle: m.Handle}
		if !n.Changes() {
			continue
		}
		if out = append(out, n); len(out) == mentionsKept {
			break
		}
	}
	return out
}

// shownText is a message's text as a model is shown it: its mentions by
// name, and no phone number its platform wrote for one.
func shownText(m Delivery) string {
	return mention.Shown(m.Text, named(m.Mentions))
}
