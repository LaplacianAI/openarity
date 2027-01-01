package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20270101110000_more_schedules_per_member.sql.
const moreSchedules = 20270101110000

// A person in a team at the old limit of five may have twenty, or as many as
// the team may where that is fewer. A team that chose another number keeps it.
// Down puts the default back and moves no team, and up again is as before.
func TestPeopleAtFiveSchedulesMayHaveTwenty(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), moreSchedules-1); err != nil {
		t.Fatalf("UpTo: %v", err)
	}
	// team is a new team with a settings row that says nothing of schedules.
	team := func(name string) uuid.UUID {
		id := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name)
		return scalar[uuid.UUID](t, s, `INSERT INTO team_settings (team_id) VALUES ($1) RETURNING team_id`, id)
	}
	limit := func(id uuid.UUID) int32 {
		return scalar[int32](t, s, `SELECT schedules_per_member FROM team_settings WHERE team_id = $1`, id)
	}
	type has struct {
		name               string
		person, team, then int32
	}
	teams := map[uuid.UUID]has{}
	for _, h := range []has{
		{"large", 5, 1000, 20}, {"of eight", 5, 8, 8}, {"of five", 5, 5, 5}, {"chose fewer", 3, 20, 3}, {"chose more", 50, 50, 50},
	} {
		id := team(h.name)
		scalar[uuid.UUID](t, s, `UPDATE team_settings SET schedules_per_member = $2, schedules_per_team = $3 WHERE team_id = $1 RETURNING team_id`, id, h.person, h.team)
		teams[id] = h
	}
	teams[team("silent")] = has{"silent", 5, 20, 20}

	for _, round := range []string{"first", "again"} {
		if _, err := p.UpTo(t.Context(), moreSchedules); err != nil {
			t.Fatalf("up: %v", err)
		}
		if got := limit(team("new, " + round)); got != 20 {
			t.Errorf("up: in a new team a person may have %d, want 20", got)
		}
		if _, err := p.DownTo(t.Context(), moreSchedules-1); err != nil {
			t.Fatalf("down: %v", err)
		}
		if got := limit(team("old, " + round)); got != 5 {
			t.Errorf("down: in a new team a person may have %d, want 5", got)
		}
		for id, h := range teams {
			if got := limit(id); got != h.then {
				t.Errorf("%s, the %s team: a person had %d of %d and may have %d, want %d", round, h.name, h.person, h.team, got, h.then)
			}
			if got := scalar[int32](t, s, `SELECT schedules_per_team FROM team_settings WHERE team_id = $1`, id); got != h.team {
				t.Errorf("%s, the %s team: it may have %d, want %d as before", round, h.name, got, h.team)
			}
		}
	}
}
