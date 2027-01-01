package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
// memory deleted is in no later turn. Where the run can search for memories,
// each block ends by saying so when there are more. The builder has none; a
// delegate has its agent's and the team's.
func (b *Builder) remember(ctx context.Context, run db.Run, owners memoryOwners, built *Built) error {
	if !owners.on {
		return nil
	}
	rows, err := b.store.ListPromptMemories(ctx, db.ListPromptMemoriesParams{
		TeamID: run.TeamID, Today: memory.Today(time.Now()),
		AgentID: owners.agent, SessionID: owners.session, UserID: owners.person,
	})
	if err != nil {
		return fmt.Errorf("reading the run's memories: %w", err)
	}
	blocks := memory.BlocksOf(rows)
	var moreShared, moreOwn string
	if b.graph.searchesMemories() {
		scopes, err := b.store.ListSearchScopes(ctx, db.ListSearchScopesParams{
			TeamID: run.TeamID, Today: memory.Today(time.Now()),
			AgentID: owners.agent, SessionID: owners.session, UserID: owners.person,
		})
		if err != nil {
			return fmt.Errorf("reading what more the run remembers: %w", err)
		}
		moreShared, moreOwn = memory.More(scopes)
	}
	// One block, not one each: a request may mark four breakpoints, and the
	// instructions, skills and discovery already take three.
	if shared := paragraphs(blocks.Agent, blocks.Team, moreShared); shared != "" {
		built.Spec.System = append(built.Spec.System, agent.Content{Type: agent.ContentText, Text: shared, Cacheable: true})
	}
	if own := paragraphs(blocks.Own(), moreOwn); own != "" {
		built.Spec.System = append(built.Spec.System, agent.Content{Type: agent.ContentText, Text: own})
	}
	built.memories = blocks.IDs
	return nil
}

// paragraphs is the texts that say something, a blank line between them.
func paragraphs(texts ...string) string {
	return strings.Join(slices.DeleteFunc(texts, func(t string) bool { return t == "" }), "\n\n")
}

// memorySession is a top-level run's conversation, as memory reads it: whose
// memory its prompt carries, and what it may ask to remember. Nil for a
// delegate, the builder, a team with memory off, and a conversation gone.
func (b *Builder) memorySession(ctx context.Context, run db.Run, settings db.TeamSetting) (*db.GetMemorySessionRow, error) {
	if !isTopLevel(run) || run.Builder || !settings.Memory {
		return nil, nil
	}
	sess, err := b.store.GetMemorySession(ctx, db.GetMemorySessionParams{TeamID: run.TeamID, ID: run.SessionID, RunID: &run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the run's conversation for its memory: %w", err)
	}
	return &sess, nil
}

// memoryOwners is whose memories a run reads, in its prompt and by search:
// the team's always, its agent's when it has one, and a person's or a
// conversation's as reachOfMemory says. Off for the builder, which designs
// the team and remembers nothing, and in a team with memory off.
type memoryOwners struct {
	on              bool
	agent           *uuid.UUID
	session, person *uuid.UUID
}

func memoryOwnersOf(run db.Run, a db.Agent, sess *db.GetMemorySessionRow, settings db.TeamSetting) memoryOwners {
	if run.Builder || !settings.Memory {
		return memoryOwners{}
	}
	o := memoryOwners{on: true}
	if a.ID != uuid.Nil {
		o.agent = &a.ID
	}
	if sess != nil {
		o.session, o.person = reachOfMemory(run, *sess, settings.MemoryUser)
	}
	return o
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
