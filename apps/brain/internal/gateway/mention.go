package gateway

import (
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
)

// kept is what a message keeps of its mentions, for a model to be shown
// them by: each name cleaned as a sender's is, the account's own marked as
// itself, then held to mention.Keep's rules. A mention that breaks them is
// dropped, never the message.
func kept(m Delivery) mention.Mentions {
	named := make([]mention.Named, 0, len(m.Mentions))
	for _, x := range m.Mentions {
		n := mention.Named{Token: x.Token, Name: names.CleanName(x.DisplayName), Handle: x.Handle, Self: x.IsUs, At: x.At, Person: x.Person}
		if x.Agent != "" {
			n.Name, n.Bot, n.Self, n.Person = names.CleanName(x.Agent), x.Bot, false, false
		}
		named = append(named, n)
	}
	return mention.Keep(m.Text, named)
}
