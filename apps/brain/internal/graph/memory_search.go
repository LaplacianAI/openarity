package graph

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

const KindMemory Kind = "memory"

// MemorySearch finds the team's memories and one agent's, by meaning. Agent
// is nil for a run with no agent of its own, the built-in hub. Today is the
// day an end date is held to, as YYYY-MM-DD.
type MemorySearch struct {
	Vector []float32
	Model  string
	Agent  *uuid.UUID
	Today  string
	Limit  int
}

type MemoryHit struct {
	ID    uuid.UUID
	Scope string
	Text  string
	Score float64
}

// A filter over the scope's memories, not the vector index: the index finds
// the nearest k first and filters after, so a small scope can come back
// empty. An always memory is in the run's prompt already, and one past its
// end date is no longer true.
const memoryCypher = `MATCH (m:Memory)
WHERE (m.scope = 'team' OR (m.scope = 'agent' AND m.agent_id = $agent))
  AND m.always = false AND (m.valid_until IS NULL OR m.valid_until >= $today)
  AND m.model = $model AND m.embedding IS NOT NULL
WITH m, 1 - vec.cosineDistance(m.embedding, vecf32($q)) AS score
RETURN m.id, m.scope, m.text, score
ORDER BY score DESC, m.text
LIMIT $limit`

func (g *Graph) SearchMemories(ctx context.Context, team uuid.UUID, s MemorySearch) ([]MemoryHit, error) {
	if s.Limit < 1 {
		return nil, fmt.Errorf("graph: a search needs at least one result, and %d were asked for", s.Limit)
	}
	agent := ""
	if s.Agent != nil {
		agent = s.Agent.String()
	}

	res, err := g.run(ctx, team, true, memoryCypher, map[string]any{
		"agent": agent, "today": s.Today, "model": s.Model, "q": s.Vector, "limit": s.Limit,
	})
	if absent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var hits []MemoryHit
	for res.Next() {
		row := res.Record().Values()
		rawID, _ := row[0].(string)
		id, err := uuid.Parse(rawID)
		if err != nil {
			return nil, fmt.Errorf("graph: a Memory node has the id %q, which is not a uuid", rawID)
		}
		h := MemoryHit{ID: id}
		h.Scope, _ = row[1].(string)
		h.Text, _ = row[2].(string)
		switch score := row[3].(type) {
		case float64:
			h.Score = score
		case float32:
			h.Score = float64(score)
		default:
			return nil, fmt.Errorf("graph: a score came back as %T", row[3])
		}
		hits = append(hits, h)
	}
	return hits, nil
}
