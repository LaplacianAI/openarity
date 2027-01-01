// Package access is who can have agents use what: each MCP server, a tool
// set apart from its server, and the sandbox each have a level, and a run is
// given only what the person it works for may use. The store's may_use
// decides it, so every way to a tool asks the same.
package access

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Level is who can use something, each holding those after it. They are
// permissions and not roles: whoever may write to agents, whoever holds
// tool:use or team:settings, and whoever holds team:settings.
type Level string

const (
	Everyone Level = "everyone"
	Members  Level = "members"
	Admins   Level = "admins"
)

// Levels are all there are, the widest first.
var Levels = []Level{Everyone, Members, Admins}

// Known is whether l is one of them.
func (l Level) Known() bool { return l == Everyone || l == Members || l == Admins }

// Wider is whether l is for more people than than is.
func (l Level) Wider(than Level) bool { return slices.Index(Levels, l) < slices.Index(Levels, than) }

// Store reads what someone may use.
type Store interface {
	GetToolAccess(ctx context.Context, arg db.GetToolAccessParams) (db.GetToolAccessRow, error)
}

// Held is what someone may use in a team. The zero value is a guest's, and
// that of a run with nobody behind it: what everyone can use.
type Held struct{ members, admins bool }

// Of is what person, nil for nobody, may have agents use in a team now.
func Of(ctx context.Context, s Store, team uuid.UUID, person *uuid.UUID) (Held, error) {
	row, err := s.GetToolAccess(ctx, db.GetToolAccessParams{TeamID: team, Person: person})
	if err != nil {
		return Held{}, fmt.Errorf("reading what the run's person may use: %w", err)
	}
	return Held{members: row.Members, admins: row.Admins}, nil
}

// May is whether they may use what is at a level. One it does not know is
// nobody's: the safe way round.
func (h Held) May(l Level) bool {
	switch l {
	case Everyone:
		return true
	case Members:
		return h.members
	case Admins:
		return h.admins
	}
	return false
}
