package gateway

import "github.com/LaplacianAI/openarity/apps/brain/internal/mention"

// kept is what a message keeps of its mentions, for a model to be shown
// them by: each name cleaned as a sender's is, then held to mention.Kept's
// rules. A mention that breaks them is dropped, never the message.
func kept(m Delivery) []mention.Named {
	named := make([]mention.Named, 0, len(m.Mentions))
	for _, x := range m.Mentions {
		named = append(named, mention.Named{Token: x.Token, Name: CleanName(x.DisplayName), Handle: x.Handle})
	}
	return mention.Kept(m.Text, named)
}
