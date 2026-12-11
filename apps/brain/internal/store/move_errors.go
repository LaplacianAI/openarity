package store

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// What refuses a sender's bind, unbind or move.

var (
	// ErrPrivateHistory is a move refused because it would hand someone's
	// own conversations and memories to a user the caller may not read them
	// for.
	ErrPrivateHistory = errors.New("moving this sender hands their own conversations and memories to that user")
	// ErrRoleNotCovered is an approval refused because the sender's own user
	// keeps a role the caller may not grant.
	ErrRoleNotCovered = errors.New("the sender's own user keeps a role the caller may not grant")
	// ErrGone is a change refused because the channel, or the user a
	// sender moves to, was deleted while it was decided.
	ErrGone = errors.New("the channel or the user was deleted while this was being decided")
)

// clashOf is a carry refused by a name unique key: a schedule or watcher of
// the new user renamed, or restored, between the check and the carry, which
// the users' lock does not hold back.
func clashOf(err error) (*NameClash, bool) {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" {
		return nil, false
	}
	switch pg.ConstraintName {
	case "schedules_name_key":
		return &NameClash{Names: []string{"a schedule by a name this move would bring"}}, true
	case "watchers_name_key":
		return &NameClash{Names: []string{"a watcher by a name this move would bring"}}, true
	}
	return nil, false
}

// NameClash is a move refused because the user a sender moves to already
// has a schedule or watcher named as one the old user would bring. A user
// has one schedule, and one watcher, by a name, and renaming someone's
// quietly would surprise them.
type NameClash struct {
	// User is the name of the user the sender moves to, "" when unknown.
	User string
	// Names are each one, as `schedule "Daily check-in"`, or as "a schedule
	// by a name this move would bring" when which is not known.
	Names []string
}

func (e *NameClash) Error() string {
	who := e.User
	if who == "" {
		who = "the user the sender moves to"
	}
	return who + " already has " + strings.Join(e.Names, ", ") +
		"; a user has one schedule or watcher by a name, so rename one of each, then try again"
}
