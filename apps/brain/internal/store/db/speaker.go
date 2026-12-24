package db

import "github.com/LaplacianAI/openarity/apps/brain/internal/names"

// Speaker is who wrote a message, as an agent handed it is told: marked a
// person when an agent of the team has the name too, or the agent would call
// on that one by it.
func (r MessageSpeakerRow) Speaker() string { return names.PersonAmong(r.Name, r.Agents) }
