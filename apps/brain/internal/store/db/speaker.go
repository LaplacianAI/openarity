package db

import "github.com/LaplacianAI/openarity/apps/brain/internal/names"

// Speaker is who wrote a message, as an agent handed it is told: PersonName,
// and marked as the list of who is here marks a person when an agent of the
// team has the name too, or the agent would call on that one by it.
func (r MessageSpeakerRow) Speaker() string {
	if names.IsAgents(r.Name, r.Agents) {
		return names.PersonName(r.Name) + names.PersonMark
	}
	return names.PersonName(r.Name)
}
