package graph

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// memory projects an agent's or the team's memory as a node of the team's
// graph, and embeds a person's or a conversation's into memory_embeddings,
// never the graph: a run's search reads the graph, and those two are read
// only by a run for that person or in that conversation. Each side clears
// the other's copy, so a memory whose scope moved leaves where it was; one
// no longer active (replaced, dropped, deleted) leaves both. Each branch
// writes in its own order; every write is idempotent, so a failure part way
// is put right when the outbox retries the memory.
func (p *Projector) memory(ctx context.Context, team, id uuid.UUID) error {
	ref := Ref{Label: LabelMemory, ID: id}
	unembed := func() error {
		return p.store.DeleteMemoryEmbedding(ctx, db.DeleteMemoryEmbeddingParams{TeamID: team, MemoryID: id})
	}

	row, err := p.store.GetMemory(ctx, db.GetMemoryParams{TeamID: team, ID: id})
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		return err
	}
	if missing || row.Status != memory.Active {
		if err := p.graph.DeleteNode(ctx, team, ref); err != nil {
			return err
		}
		return unembed()
	}

	switch memory.Scope(row.Scope) {
	case memory.Agent, memory.Team:
		if err := unembed(); err != nil {
			return err
		}
		return p.graphMemory(ctx, team, ref, row)
	case memory.User, memory.Conversation, memory.About:
		if err := p.graph.DeleteNode(ctx, team, ref); err != nil {
			return err
		}
		return p.ownMemory(ctx, row)
	default:
		return fmt.Errorf("graph: memory %s has the scope %q, which nothing here projects", id, row.Scope)
	}
}

func (p *Projector) graphMemory(ctx context.Context, team uuid.UUID, ref Ref, row db.Memory) error {
	n := Node{Ref: ref, Props: map[string]any{
		"text": row.Text, "scope": row.Scope, "always": row.Always,
		// null removes what an earlier projection set.
		"agent_id": nil, "valid_until": nil,
	}}
	if row.AgentID != nil {
		n.Props["agent_id"] = row.AgentID.String()
	}
	if row.ValidUntil.Valid {
		n.Props["valid_until"] = row.ValidUntil.Time.Format(time.DateOnly)
	}
	if err := p.withVector(ctx, team, &n, row.Text); err != nil {
		return err
	}
	if err := p.graph.PutNode(ctx, team, n); err != nil {
		return err
	}

	owner, edge := Ref{Label: LabelTeam, ID: team}, EdgeOwns
	if memory.Scope(row.Scope) == memory.Agent {
		owner, edge = Ref{Label: LabelAgent, ID: *row.AgentID}, EdgeRemembers
	}
	if err := p.graph.Link(ctx, team, owner, edge, ref); err != nil {
		return err
	}
	return p.graph.UnlinkOthers(ctx, team, ref, owner.ID, EdgeRemembers, EdgeOwns)
}

func (p *Projector) ownMemory(ctx context.Context, row db.Memory) error {
	was, err := p.store.GetMemoryEmbeddingFingerprint(ctx, row.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// A vector of another width was made for another EMBEDDING_DIMENSIONS,
	// even by a model of the same name, so it is made again.
	model := was.Model
	if stale := int(was.Dimensions) != p.embed.Dimensions(); stale {
		model = ""
	}
	vector, sum, err := p.vector(ctx, row.Text, model, was.ContentSha256)
	if err != nil || vector == nil {
		return err
	}
	return p.store.UpsertMemoryEmbedding(ctx, db.UpsertMemoryEmbeddingParams{
		MemoryID: row.ID, Model: p.embed.Model(), ContentSha256: sum, Embedding: vector,
	})
}
