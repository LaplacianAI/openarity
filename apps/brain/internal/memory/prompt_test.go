package memory

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func TestEachScopeIsABlockOfItsOwnAndAMemoryOneLine(t *testing.T) {
	rows := []db.ListPromptMemoriesRow{
		{ID: uuid.New(), Scope: "agent", Text: "The deploy repo\nis infra-live."},
		{ID: uuid.New(), Scope: "team", Text: "Prod runs on GCP."},
		{ID: uuid.New(), Scope: "user", Text: "Works in IST."},
		{ID: uuid.New(), Scope: "elsewhere", Text: "never shown"},
	}

	b := BlocksOf(rows)

	if !strings.HasSuffix(b.Agent, "\n- The deploy repo is infra-live.") {
		t.Errorf("agent block = %q, want the memory on one line", b.Agent)
	}
	if !strings.Contains(b.Team, "this team") || !strings.HasSuffix(b.Team, "- Prod runs on GCP.\nWhen this disagrees with your own memory, yours wins.") {
		t.Errorf("team block = %q, want its memory then the agent's own over it", b.Team)
	}
	if b.Own() != b.Person || !strings.HasSuffix(b.Person, "theirs wins.") {
		t.Errorf("own block = %q, want the person's block with its order", b.Own())
	}
	if b.Conversation != "" {
		t.Errorf("conversation block = %q, want none", b.Conversation)
	}
	if len(b.IDs) != 3 {
		t.Errorf("ids = %d, want the three shown", len(b.IDs))
	}
	for _, block := range []string{b.Agent, b.Team, b.Person} {
		if strings.Contains(block, "never shown") {
			t.Errorf("an unknown scope reached a block")
		}
	}
}

func TestNoMemoriesIsNoBlocks(t *testing.T) {
	if b := BlocksOf(nil); b.Agent != "" || b.Team != "" || b.Own() != "" {
		t.Errorf("blocks of nothing = %+v", b)
	}
}

func TestMoreIsSaidOnceForWhatIsSharedAndOnceForWhatIsOnesOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		scopes      []string
		shared, own string
	}{
		"none":             {},
		"the agent's":      {scopes: []string{"agent"}, shared: moreShared},
		"agent and team":   {scopes: []string{"agent", "team"}, shared: moreShared},
		"team and person":  {scopes: []string{"team", "user"}, shared: moreShared, own: morePerson},
		"a conversation's": {scopes: []string{"conversation"}, own: moreConversation},
		"someone in chat":  {scopes: []string{"about"}},
	} {
		if shared, own := More(tc.scopes); shared != tc.shared || own != tc.own {
			t.Errorf("%s: More = %q, %q; want %q, %q", name, shared, own, tc.shared, tc.own)
		}
	}
}
