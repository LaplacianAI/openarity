package memory

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// keep stores one memory and its vector, as the projector would have, so a
// search ranks it. A nil vector is a memory not embedded yet.
func (w *world) keep(t *testing.T, scope, ownerColumn string, owner *uuid.UUID, text string, vector []float32) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if ownerColumn == "" {
		w.scan(t, &id, `INSERT INTO memories (team_id, scope, text, source) VALUES ($1, $2, $3, 'person') RETURNING id`,
			w.team, scope, text)
	} else {
		w.scan(t, &id, `INSERT INTO memories (team_id, scope, `+ownerColumn+`, text, source) VALUES ($1, $2, $3, $4, 'person') RETURNING id`,
			w.team, scope, owner, text)
	}
	if vector != nil {
		w.exec(t, `INSERT INTO memory_embeddings (memory_id, model, content_sha256, embedding) VALUES ($1, 'embed-model', '\x00', $2)`, id, vector)
	}
	return id
}

func (w *world) searchOwn(t *testing.T, session, person *uuid.UUID, limit int) []Found {
	t.Helper()
	found, err := SearchOwn(t.Context(), w.store, db.ListOwnSearchMemoriesParams{
		TeamID: w.team, Today: Today(w.clock), Model: "embed-model", SessionID: session, UserID: person,
	}, []float32{1, 0}, limit)
	if err != nil {
		t.Fatalf("SearchOwn: %v", err)
	}
	return found
}

func textsOf(found []Found) []string {
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.Text
	}
	return out
}

// A person's search finds their own memories, best first, and nothing of
// another person's, a conversation's, the team's, an always memory (already
// in the prompt), an ended one, one with no vector, or one of another model.
func TestAPersonsSearchFindsOnlyTheirOwnSearchableMemories(t *testing.T) {
	w := newWorld(t)
	w.keep(t, "user", "user_id", &w.person, "Works in IST.", []float32{1, 0})
	w.keep(t, "user", "user_id", &w.person, "Prefers short answers.", []float32{1, 1})
	w.keep(t, "user", "user_id", &w.person, "Likes tea.", []float32{0, 1})
	w.keep(t, "user", "user_id", &w.other, "Works in CET.", []float32{1, 0})
	w.keep(t, "conversation", "session_id", &w.group, "Post in English.", []float32{1, 0})
	w.keep(t, "team", "", nil, "Prod is on GCP.", []float32{1, 0})
	always := w.keep(t, "user", "user_id", &w.person, "Signs off as S.", []float32{1, 0})
	w.exec(t, `UPDATE memories SET always = true WHERE id = $1`, always)
	ended := w.keep(t, "user", "user_id", &w.person, "On leave until December.", []float32{1, 0})
	w.exec(t, `UPDATE memories SET valid_until = $2 WHERE id = $1`, ended, w.clock.AddDate(0, 0, -1))
	lastDay := w.keep(t, "user", "user_id", &w.person, "In Pune today.", []float32{-1, 0})
	w.exec(t, `UPDATE memories SET valid_until = $2 WHERE id = $1`, lastDay, w.clock)
	dropped := w.keep(t, "user", "user_id", &w.person, "Used to work in PST.", []float32{1, 0})
	w.exec(t, `UPDATE memories SET status = 'dropped' WHERE id = $1`, dropped)
	w.keep(t, "user", "user_id", &w.person, "Not embedded yet.", nil)
	other := w.keep(t, "user", "user_id", &w.person, "Embedded by another model.", nil)
	w.exec(t, `INSERT INTO memory_embeddings (memory_id, model, content_sha256, embedding) VALUES ($1, 'old-model', '\x00', '{1,0}')`, other)

	found := w.searchOwn(t, nil, &w.person, 10)
	// One ending today is still true today; it scores worst here.
	if got, want := textsOf(found), []string{"Works in IST.", "Prefers short answers.", "Likes tea.", "In Pune today."}; !slices.Equal(got, want) {
		t.Fatalf("found %q, want %q", got, want)
	}
	if found[0].Score < 0.999 || found[0].Scope != User {
		t.Errorf("the best is %+v, want a user memory scoring 1", found[0])
	}
	if got := textsOf(w.searchOwn(t, nil, &w.person, 2)); len(got) != 2 {
		t.Errorf("a limit of 2 found %q", got)
	}
}

func TestAConversationsSearchFindsOnlyItsOwn(t *testing.T) {
	w := newWorld(t)
	w.keep(t, "conversation", "session_id", &w.group, "Post in English.", []float32{1, 0})
	w.keep(t, "conversation", "session_id", &w.direct, "Use metric units.", []float32{1, 0})
	w.keep(t, "user", "user_id", &w.person, "Works in IST.", []float32{1, 0})

	if got := textsOf(w.searchOwn(t, &w.group, nil, 10)); !slices.Equal(got, []string{"Post in English."}) {
		t.Errorf("the group's search found %q", got)
	}
}

// A run for nobody's own memory, a delegate's, asks nothing; nor does a
// search for fewer than one.
func TestARunForNobodysMemoryFindsNoneAndAsksNothing(t *testing.T) {
	person := uuid.New()
	for name, c := range map[string]struct {
		p     db.ListOwnSearchMemoriesParams
		limit int
	}{
		"nobody's":      {db.ListOwnSearchMemoriesParams{}, 10},
		"a limit of 0":  {db.ListOwnSearchMemoriesParams{UserID: &person}, 0},
		"a limit of -1": {db.ListOwnSearchMemoriesParams{UserID: &person}, -1},
	} {
		asked := 0
		found, err := SearchOwn(t.Context(), countingSearcher{&asked}, c.p, []float32{1}, c.limit)
		if err != nil || len(found) != 0 || asked != 0 {
			t.Errorf("%s: found %v, err %v, asked %d times; want none and no query", name, found, err, asked)
		}
	}
}

type countingSearcher struct{ n *int }

func (c countingSearcher) ListOwnSearchMemories(_ context.Context, _ db.ListOwnSearchMemoriesParams) ([]db.ListOwnSearchMemoriesRow, error) {
	*c.n++
	return []db.ListOwnSearchMemoriesRow{{Text: "x", Embedding: []float32{1}}}, nil
}

func TestCosineScoresAsTheGraphDoes(t *testing.T) {
	for _, c := range []struct {
		a, b []float32
		want float64
		ok   bool
	}{
		{[]float32{1, 0}, []float32{2, 0}, 1, true},
		{[]float32{1, 0}, []float32{0, 3}, 0, true},
		{[]float32{1, 0}, []float32{-1, 0}, -1, true},
		{[]float32{1, 0}, []float32{1, 0, 0}, 0, false},
		{[]float32{0, 0}, []float32{1, 0}, 0, false},
	} {
		got, ok := cosine(c.a, c.b)
		if ok != c.ok || (ok && (got < c.want-1e-9 || got > c.want+1e-9)) {
			t.Errorf("cosine(%v, %v) = %v, %v; want %v, %v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}

// What is known of someone is found in their chat alone: in no other chat, not
// once they left, and never by a run in no chat.
func TestWhatIsKnownOfSomeoneIsFoundInTheirChatAlone(t *testing.T) {
	w := newWorld(t)
	var channel, there uuid.UUID
	w.scan(t, &channel, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme people') RETURNING id`, w.team)
	person := func(chat, ref, name string) (id uuid.UUID) {
		w.scan(t, &there, `INSERT INTO chats (team_id, channel_id, provider_ref) VALUES ($1, $2, $3)
			ON CONFLICT (channel_id, provider_ref) DO UPDATE SET wanted = false RETURNING id`, w.team, channel, chat)
		w.scan(t, &id, `INSERT INTO chat_people (chat_id, sender_ref, name) VALUES ($1, $2, $3) RETURNING id`, there, ref, name)
		return id
	}
	raj, elsewhere, left := person("C1", "U1", "Raj"), person("C2", "U1", "Raj"), person("C1", "U2", "Tom")
	w.keep(t, "about", "person_id", &raj, "approves payouts", []float32{1, 0})
	w.keep(t, "about", "person_id", &raj, "not embedded yet", nil)
	w.keep(t, "about", "person_id", &elsewhere, "is new here", []float32{1, 0})
	w.keep(t, "about", "person_id", &left, "left us", []float32{1, 0})
	ended := w.keep(t, "about", "person_id", &raj, "was on leave", []float32{1, 0})
	w.exec(t, `UPDATE memories SET valid_until = '2020-01-01' WHERE id = $1`, ended)
	w.exec(t, `UPDATE chat_people SET left_at = now() WHERE id = $1`, left)

	search := func(team uuid.UUID, chat string, limit int) []Found {
		t.Helper()
		found, err := SearchChat(t.Context(), w.store, db.ListChatSearchMemoriesParams{
			TeamID: team, ChannelID: channel, Chat: chat, Today: Today(time.Now()), Model: "embed-model",
		}, []float32{1, 0}, limit)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if got := search(w.team, "C1", 10); len(got) != 1 || got[0].Text != "approves payouts" || got[0].Person != "Raj" || got[0].Scope != About {
		t.Errorf("found %+v, want what is known of Raj in this chat", got)
	}
	for name, got := range map[string][]Found{
		"no chat": search(w.team, "", 10), "another team": search(uuid.New(), "C1", 10), "a limit of 0": search(w.team, "C1", 0),
	} {
		if len(got) != 0 {
			t.Errorf("%s: found %+v, want none", name, got)
		}
	}
}
