package proposals

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func fact(text string) *MemoryState { return &MemoryState{Scope: "team", Text: text} }

func held(text string) *MemoryState {
	id := uuid.New()
	return &MemoryState{ID: &id, Scope: "team", Text: text}
}

// Each memory kind has one shape, and a memory is held to its owner's
// columns and to the text rules a person's memory meets.
func TestAMemoryProposalIsHeldToItsShape(t *testing.T) {
	agent, session := uuid.New(), uuid.New()
	old := held("Prod runs on GCP.")
	moved := *old
	moved.ID, moved.Text = nil, "Prod runs on GKE."
	otherOwner := moved
	otherOwner.Scope, otherOwner.AgentID = "agent", &agent
	same := *old
	same.ID = nil
	badDate := "Friday"
	custom := AgentState{Agent: harness.Request{Kind: harness.KindCustom, Instructions: "Answer."}}
	edit := AgentState{Agent: harness.Request{Kind: harness.KindCustom, Instructions: "Answer, then close."}}
	if err := Check(KindInstructions, Snapshot{Agent: &custom}, Snapshot{Agent: &edit}); err != nil {
		t.Fatalf("the agent change alone: %v", err)
	}

	ok := []struct {
		name string
		kind Kind
		b, a *MemoryState
	}{
		{"new", KindMemoryNew, nil, fact("Prod runs on GKE.")},
		{"edit", KindMemoryEdit, old, &moved},
		{"drop", KindMemoryDrop, old, nil},
		{"an agent's", KindMemoryNew, nil, &MemoryState{Scope: "agent", AgentID: &agent, Text: "Refunds go through Stripe."}},
		{"a conversation's", KindMemoryNew, nil, &MemoryState{Scope: "conversation", SessionID: &session, Text: "This is release 3.2."}},
	}
	for _, c := range ok {
		t.Run(c.name, func(t *testing.T) {
			if err := Check(c.kind, Snapshot{Memory: c.b}, Snapshot{Memory: c.a}); err != nil {
				t.Errorf("%v, want it allowed", err)
			}
		})
	}

	refused := []struct {
		name string
		kind Kind
		b, a Snapshot
		want string
	}{
		{"new replacing one", KindMemoryNew, Snapshot{Memory: old}, Snapshot{Memory: fact("x")}, "replaces none"},
		{"new with an id", KindMemoryNew, Snapshot{}, Snapshot{Memory: held("x")}, "replaces none"},
		{"edit naming nothing", KindMemoryEdit, Snapshot{Memory: fact("x")}, Snapshot{Memory: fact("y")}, "names the memory it replaces"},
		{"edit to another owner", KindMemoryEdit, Snapshot{Memory: old}, Snapshot{Memory: &otherOwner}, "keeps the memory's owner"},
		{"edit changing nothing", KindMemoryEdit, Snapshot{Memory: old}, Snapshot{Memory: &same}, "changes nothing"},
		{"drop making one", KindMemoryDrop, Snapshot{Memory: old}, Snapshot{Memory: fact("x")}, "makes none"},
		{"a person's own", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "user", Text: "I work in IST."}}, "never proposed"},
		{"an agent's with no agent", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "agent", Text: "x"}}, "names its agent"},
		{"the team's naming a conversation", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "team", SessionID: &session, Text: "x"}}, "names no agent or conversation"},
		{"a conversation's naming an agent", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "conversation", SessionID: &session, AgentID: &agent, Text: "x"}}, "names its conversation, and no agent"},
		{"empty", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("  ")}, "needs some text"},
		{"an invisible character", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("Prod\u200b runs on GKE.")}, "invisible"},
		{"space around it", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact(" Prod runs on GKE.")}, "no space around it"},
		{"a date that is not one", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "team", Text: "x", ValidUntil: &badDate}}, "is not a date"},
		{"an agent beside it", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("x"), Agent: &AgentState{}}, "and nothing else"},
		{"a memory on an agent kind", KindInstructions, Snapshot{Agent: &custom}, Snapshot{Agent: &edit, Memory: fact("x")}, "only a memory proposal carries a memory"},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			err := Check(c.kind, c.b, c.a)
			if !Refused(err) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want refused saying %q", err, c.want)
			}
		})
	}
}

// The change a person reads is the fact as text, and always and the date as
// values, each only when it differs.
func TestAMemoryChangeIsTheFact(t *testing.T) {
	old := held("Prod runs on GCP.")
	old.Always = true
	moved := *old
	moved.ID, moved.Text = nil, "Prod runs on GKE."

	edit := Changes(Proposal{Row: row(KindMemoryEdit), Before: Snapshot{Memory: old}, After: Snapshot{Memory: &moved}}, Names{})
	if len(edit) != 1 || edit[0].Field != "text" || edit[0].Before != "Prod runs on GCP." || edit[0].After != "Prod runs on GKE." {
		t.Errorf("edit = %+v, want only the text", edit)
	}
	drop := Changes(Proposal{Row: row(KindMemoryDrop), Before: Snapshot{Memory: old}}, Names{})
	if len(drop) != 2 || drop[0].After != nil || drop[1].Field != "always" || drop[1].After != "off" {
		t.Errorf("drop = %+v, want the text gone and always off", drop)
	}

	if m := Marks(KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("found by search")}); len(m) != 0 {
		t.Errorf("marks of a memory found by search = %v, want none", m)
	}
	if m := Marks(KindMemoryDrop, Snapshot{Memory: old}, Snapshot{}); len(m) != 1 || m[0] != MarkChangesBehaviour {
		t.Errorf("marks of dropping a memory in every prompt = %v, want changes_behaviour", m)
	}
}

func row(k Kind) db.ImprovementProposal { return db.ImprovementProposal{Kind: string(k)} }

// A stored proposal missing a side is an error when it is decided, never a
// nil followed: a revert reads the row as stored, without Check.
func TestAStoredProposalMissingASideIsAnError(t *testing.T) {
	id := uuid.New()
	for name, p := range map[string]Proposal{
		"no before":           {Row: row(KindMemoryEdit)},
		"a before with no id": {Row: row(KindMemoryDrop), Before: Snapshot{Memory: fact("x")}},
	} {
		if _, err := changedMemory(p); err == nil {
			t.Errorf("%s: changedMemory gave no error", name)
		}
	}
	if _, err := madeMemory(Proposal{Row: row(KindMemoryNew)}); err == nil {
		t.Error("no after: madeMemory gave no error")
	}
	if _, err := createdMemory(Proposal{Row: row(KindMemoryNew)}); err == nil {
		t.Error("no created memory: createdMemory gave no error")
	}
	got, err := changedMemory(Proposal{Row: row(KindMemoryDrop), Before: Snapshot{Memory: &MemoryState{ID: &id, Scope: "team", Text: "x"}}})
	if err != nil || *got.ID != id {
		t.Errorf("a whole before = %+v, %v", got, err)
	}
}
