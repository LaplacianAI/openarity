package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// remember puts the run's always memories in its system prompt: its agent's
// and the team's together, one cacheable block shared by every run of the
// agent, then the person's or the conversation's, a block of its own and not
// marked, since it differs from one conversation to the next. The system
// prompt is built for every turn and never kept in the transcript, so a
// memory deleted is in no later turn. The builder has none; a delegate has
// its agent's and the team's.
func (b *Builder) remember(ctx context.Context, run db.Run, a db.Agent, settings db.TeamSetting, built *Built) error {
	if run.Builder || !settings.Memory {
		return nil
	}
	p := db.ListPromptMemoriesParams{TeamID: run.TeamID, Today: memory.Today(time.Now())}
	if a.ID != uuid.Nil {
		p.AgentID = &a.ID
	}
	if run.ParentRunID == nil {
		sess, err := b.store.GetMemorySession(ctx, db.GetMemorySessionParams{TeamID: run.TeamID, ID: run.SessionID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("reading the run's conversation for its memory: %w", err)
		}
		if err == nil {
			p.SessionID, p.UserID = reachOfMemory(run, sess, settings.MemoryUser)
		}
	}
	rows, err := b.store.ListPromptMemories(ctx, p)
	if err != nil {
		return fmt.Errorf("reading the run's memories: %w", err)
	}
	blocks := memory.BlocksOf(rows)
	// One block, not one each: a request may mark four breakpoints, and the
	// instructions, skills and discovery already take three.
	var kept []string
	for _, text := range []string{blocks.Agent, blocks.Team} {
		if text != "" {
			kept = append(kept, text)
		}
	}
	if len(kept) > 0 {
		built.Spec.System = append(built.Spec.System,
			agent.Content{Type: agent.ContentText, Text: strings.Join(kept, "\n\n"), Cacheable: true})
	}
	if own := blocks.Own(); own != "" {
		built.Spec.System = append(built.Spec.System, agent.Content{Type: agent.ContentText, Text: own})
	}
	built.memories = blocks.IDs
	return nil
}

// reachOfMemory is whose memory a top-level run reads besides its agent's and
// the team's: a person's in a run for them alone, their direct conversation;
// a conversation's in a group or thread. A conversation's message starts the
// hub's run, so the hub at the top reads them; no delegate ever does.
func reachOfMemory(run db.Run, sess db.GetMemorySessionRow, user bool) (session, person *uuid.UUID) {
	if memory.GroupKind(sess.Kind) {
		return &sess.ID, nil
	}
	alone := memory.DirectKind(sess.Kind) && sess.UserID != nil && run.UserID != nil && *sess.UserID == *run.UserID
	if alone && user {
		return nil, run.UserID
	}
	return nil, nil
}
