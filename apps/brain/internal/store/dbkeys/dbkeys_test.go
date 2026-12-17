package dbkeys

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Each key answers as its kind, through a wrapped error too; any other
// constraint, or an error that is no database's, answers as none.
func TestEachKeyAnswersAsItsKind(t *testing.T) {
	t.Parallel()

	refused := func(name string) error {
		return fmt.Errorf("write: %w", &pgconn.PgError{Code: "23503", ConstraintName: name})
	}
	for _, c := range []struct {
		err              error
		held, key, taken bool
	}{
		{refused("bots_agent_fkey"), true, true, false},
		{refused("channels_default_agent_fkey"), true, true, false},
		{refused("sessions_agent_fkey"), false, true, false},
		{refused("sessions_agent_in_team"), false, true, false},
		{refused("bots_channel_agent_key"), false, false, true},
		{refused("runs_agent_fkey"), false, false, false},
		{errors.New("connection reset"), false, false, false},
	} {
		if got := [3]bool{IsAgentHeld(c.err), IsAgentRefused(c.err), IsChannelAgentTaken(c.err)}; got != [3]bool{c.held, c.key, c.taken} {
			t.Errorf("%v: held, key, taken = %v; want %v", c.err, got, [3]bool{c.held, c.key, c.taken})
		}
	}
}
