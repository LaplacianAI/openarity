package db

import (
	"strings"

	"github.com/google/uuid"
)

// What an agent's post is, as posts.kind stores it and its CHECK names them.
// Written by hand beside the generated code, which sqlc leaves alone, so
// every package that writes a post spells it once.
const (
	PostSaid   = "said"
	PostShow   = "show"
	PostAsked  = "asked"
	PostFile   = "file"
	PostAnswer = "answer"
)

// PostKinds is every kind, in the CHECK's order.
var PostKinds = []string{PostSaid, PostShow, PostAsked, PostFile, PostAnswer}

// Speaker is who said a line of the conversation, as an agent reading it is
// told: self's own posts as "you", another agent's by its name and
// "(agent)", a person by name. A person's name is theirs to choose, so one
// that reads as either of the agents' forms says it is a person's.
// uuid.Nil as self is a reader that is no agent.
func (r ListSessionHistoryRow) Speaker(self uuid.UUID) string {
	switch {
	case r.Agent != "" && r.AgentID != nil && *r.AgentID == self && self != uuid.Nil:
		return "you"
	case r.Agent != "":
		return r.Agent + " (agent)"
	case r.Who == "":
		return "someone"
	}
	name := strings.ToLower(strings.TrimSpace(r.Who))
	if name == "you" || strings.HasSuffix(name, "(agent)") {
		return r.Who + " (a person)"
	}
	return r.Who
}
