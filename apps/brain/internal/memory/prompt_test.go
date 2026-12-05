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
