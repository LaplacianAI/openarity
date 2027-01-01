package store

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Learning is on from when it was turned on, whatever is saved after, and
// from the new time when it is turned off and on again.
func TestLearningIsSinceItWasLastTurnedOn(t *testing.T) {
	s := queryStore(t)
	team := mustCreate(t, s, "learning-since").ID
	save := func(on pgtype.Bool) db.TeamSetting {
		t.Helper()
		p := settings(team)
		p.MemoryLearn = on
		row, err := s.UpsertTeamSettings(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	on, off, left := pgtype.Bool{Bool: true, Valid: true}, pgtype.Bool{Valid: true}, pgtype.Bool{}
	if row := save(left); row.MemoryLearn || row.MemoryLearnSince != nil {
		t.Fatalf("a first save = %t since %v, want off", row.MemoryLearn, row.MemoryLearnSince)
	}
	first := save(on)
	if !first.MemoryLearn || first.MemoryLearnSince == nil {
		t.Fatalf("turned on = %t since %v", first.MemoryLearn, first.MemoryLearnSince)
	}
	for name, v := range map[string]pgtype.Bool{"left out": left, "on again": on} {
		if row := save(v); !row.MemoryLearn || !row.MemoryLearnSince.Equal(*first.MemoryLearnSince) {
			t.Errorf("%s = %t since %v, want on since the same time", name, row.MemoryLearn, row.MemoryLearnSince)
		}
	}
	save(off)
	if row := save(on); !row.MemoryLearnSince.After(*first.MemoryLearnSince) {
		t.Error("turned off and on, it is still since the first time: what was said between would be read")
	}
}
