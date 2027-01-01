package store

import (
	"testing"
	"time"

	"github.com/google/uuid"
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

// Memory off and on again is learning off and on again: what was said between
// is never read. People's own memory has a time of its own, as only private
// chats are not read without it.
func TestMemoryOffAndOnMovesWhenLearningIsFrom(t *testing.T) {
	s := queryStore(t)
	team := mustCreate(t, s, "learning-memory").ID
	on, off := pgtype.Bool{Bool: true, Valid: true}, pgtype.Bool{Valid: true}
	save := func(change func(*db.UpsertTeamSettingsParams)) db.TeamSetting {
		t.Helper()
		p := settings(team)
		change(&p)
		return mustUpsertSettings(t, s, p)
	}
	first := save(func(p *db.UpsertTeamSettingsParams) { p.MemoryLearn = on })

	save(func(p *db.UpsertTeamSettingsParams) { p.Memory = off })
	back := save(func(p *db.UpsertTeamSettingsParams) { p.Memory = on })
	if !back.MemoryLearn || !back.MemoryLearnSince.After(*first.MemoryLearnSince) {
		t.Errorf("memory back on: learning %t since %v, want on and since now", back.MemoryLearn, back.MemoryLearnSince)
	}

	save(func(p *db.UpsertTeamSettingsParams) { p.MemoryUser = off })
	people := save(func(p *db.UpsertTeamSettingsParams) { p.MemoryUser = on })
	if people.MemoryUserSince == nil || !people.MemoryLearnSince.Equal(*back.MemoryLearnSince) {
		t.Errorf("people's back on: since %v, and learning since %v; want its own time, and the other left", people.MemoryUserSince, people.MemoryLearnSince)
	}
}

// Who changes role is read from then on, as a guest's chats are not; saved
// with the role they have, nothing moves.
func TestANewRoleIsReadFromThen(t *testing.T) {
	s := queryStore(t)
	team := mustCreate(t, s, "learning-role").ID
	user := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('test', $1) RETURNING id`, uuid.NewString())
	addMember(t, s, team, user, "guest")
	since := func(role string) time.Time {
		t.Helper()
		if err := s.SetTeamMemberRole(t.Context(), db.SetTeamMemberRoleParams{TeamID: team, UserID: user, Role: role}); err != nil {
			t.Fatal(err)
		}
		return scalar[time.Time](t, s, `SELECT memory_learn_since FROM team_members WHERE user_id = $1`, user)
	}
	joined := since("guest")
	member := since("member")
	if !member.After(joined) {
		t.Errorf("a guest made a member is read since %v, when they joined", member)
	}
	if again := since("member"); !again.Equal(member) {
		t.Error("saved with the same role, its time moved")
	}
}
