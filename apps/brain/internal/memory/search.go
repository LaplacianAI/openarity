package memory

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Found is a memory a search matched, and how closely: 1 is the same meaning.
type Found struct {
	ID    uuid.UUID
	Scope Scope
	// Person is who in the chat it is about, for About alone.
	Person string
	Text   string
	Score  float64
}

type OwnSearcher interface {
	ListOwnSearchMemories(ctx context.Context, arg db.ListOwnSearchMemoriesParams) ([]db.ListOwnSearchMemoriesRow, error)
}

// SearchOwn ranks one person's or one conversation's memories against a
// query's vector, best first, at most limit. They are never in the team's
// graph, which every run searches, so they are ranked here, over the one
// owner the run is for; a run for nobody's names neither and finds none, as
// does a limit below one.
func SearchOwn(ctx context.Context, q OwnSearcher, p db.ListOwnSearchMemoriesParams, query []float32, limit int) ([]Found, error) {
	if limit < 1 || (p.SessionID == nil && p.UserID == nil) {
		return nil, nil
	}
	rows, err := q.ListOwnSearchMemories(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("reading the memories to rank: %w", err)
	}
	found := make([]Found, 0, len(rows))
	for _, r := range rows {
		if score, ok := cosine(query, r.Embedding); ok {
			found = append(found, Found{ID: r.ID, Scope: Scope(r.Scope), Text: r.Text, Score: score})
		}
	}
	return best(found, limit), nil
}

type ChatSearcher interface {
	ListChatSearchMemories(ctx context.Context, arg db.ListChatSearchMemoriesParams) ([]db.ListChatSearchMemoriesRow, error)
}

// SearchChat ranks what is known of those in one chat, as SearchOwn does: it
// is in no graph either, being that chat's alone.
func SearchChat(ctx context.Context, q ChatSearcher, p db.ListChatSearchMemoriesParams, query []float32, limit int) ([]Found, error) {
	if limit < 1 || p.Chat == "" {
		return nil, nil
	}
	rows, err := q.ListChatSearchMemories(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("reading what is known of who is in the chat: %w", err)
	}
	found := make([]Found, 0, len(rows))
	for _, r := range rows {
		if score, ok := cosine(query, r.Embedding); ok {
			found = append(found, Found{ID: r.ID, Scope: About, Person: r.Name, Text: r.Text, Score: score})
		}
	}
	return best(found, limit), nil
}

// best is the closest of found, at most limit.
func best(found []Found, limit int) []Found {
	slices.SortFunc(found, func(a, b Found) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		return cmp.Compare(a.Text, b.Text)
	})
	return found[:min(len(found), limit)]
}

// cosine is the graph's score, 1 less the cosine distance; false for vectors
// that cannot be compared, of two widths or with no length.
func cosine(a, b []float32) (float64, bool) {
	if len(a) != len(b) {
		return 0, false
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot, na, nb = dot+x*y, na+x*x, nb+y*y
	}
	if na == 0 || nb == 0 {
		return 0, false
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb)), true
}
