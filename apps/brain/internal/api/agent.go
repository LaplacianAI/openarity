package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

// NotTeamsAgent refuses an agent_id the team has no agent of: another
// team's, one deleted, or none at all, so another team's are not told apart.
// The dashboard reads this text to forget a pick that has gone.
const NotTeamsAgent = "agent_id is not an agent of this team"

// TeamAgents is what reads whether an agent is a team's.
type TeamAgents interface {
	TeamHasAgent(ctx context.Context, arg db.TeamHasAgentParams) (bool, error)
}

// RequireTeamAgent is whether id is an agent of the team, answering 400 with
// NotTeamsAgent when it is not, as every request naming an agent is checked.
func RequireTeamAgent(w http.ResponseWriter, r *http.Request, logger *slog.Logger, q TeamAgents, teamID, id uuid.UUID) bool {
	has, err := q.TeamHasAgent(r.Context(), db.TeamHasAgentParams{ID: id, TeamID: teamID})
	switch {
	case err != nil:
		Fail(w, logger, Caller(r), "failed to read the agent", err)
		return false
	case !has:
		http.Error(w, NotTeamsAgent, http.StatusBadRequest)
		return false
	}
	return true
}

// AgentKeyRefused answers a write whose agent its key refused (one deleted
// or moved since it was checked) as the check would have, 400 with
// NotTeamsAgent, and says whether it did.
func AgentKeyRefused(w http.ResponseWriter, err error) bool {
	if !dbkeys.IsAgentRefused(err) {
		return false
	}
	http.Error(w, NotTeamsAgent, http.StatusBadRequest)
	return true
}
