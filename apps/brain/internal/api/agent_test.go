package api

import "testing"

// The dashboard reads this refusal's words to let go of an agent the team no
// longer has (lib/ask.ts, NOT_TEAMS_AGENT): a reword here breaks that there
// without a sound, so the words are held here.
func TestNotTeamsAgentKeepsTheWordsTheDashboardReads(t *testing.T) {
	t.Parallel()
	if NotTeamsAgent != "agent_id is not an agent of this team" {
		t.Errorf("NotTeamsAgent = %q; the dashboard's NOT_TEAMS_AGENT reads the old words", NotTeamsAgent)
	}
}
