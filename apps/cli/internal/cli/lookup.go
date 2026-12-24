package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
)

const (
	lookupPageSize int32 = 100
	maxLookupPages int32 = 50
)

func ResolveTeam(ctx context.Context, api *client.ClientWithResponses, ref string) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return uuid.Nil, errors.New("name a team by name or id")
	}
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}

	limit := lookupPageSize
	var cursor *string

	for range maxLookupPages {
		page, err := Result(api.ListTeamsWithResponse(ctx,
			&client.ListTeamsParams{Limit: &limit, Cursor: cursor}))
		if err != nil {
			return uuid.Nil, fmt.Errorf("look up the team %q: %w", ref, err)
		}

		for _, team := range page.Items {
			if team.Name == ref {
				return team.ID, nil
			}
		}

		if page.NextCursor == nil {
			return uuid.Nil, fmt.Errorf(
				"no team named %q — `oa teams list` shows the ones you can see", ref)
		}
		cursor = page.NextCursor
	}

	return uuid.Nil, fmt.Errorf(
		"gave up looking for a team named %q after %d pages — pass its id instead",
		ref, maxLookupPages)
}

// ResolveDeletedTeam looks a name up among deleted teams only, so a live
// team that has taken the name since is never the answer. Every page is read:
// a name can belong to more than one deleted team, and that is reported with
// their ids rather than guessed.
func ResolveDeletedTeam(ctx context.Context, api *client.ClientWithResponses, ref string) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return uuid.Nil, errors.New("name a deleted team by name or id")
	}
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}

	deleted := true
	limit := lookupPageSize
	var cursor *string
	var found []uuid.UUID

	for range maxLookupPages {
		page, err := Result(api.ListTeamsWithResponse(ctx,
			&client.ListTeamsParams{Limit: &limit, Cursor: cursor, Deleted: &deleted}))
		if err != nil {
			return uuid.Nil, fmt.Errorf("look up the deleted team %q: %w", ref, err)
		}

		// Anyone but a super admin is answered with their live teams.
		for _, team := range page.Items {
			if team.Name == ref && team.DeletedAt != nil {
				found = append(found, team.ID)
			}
		}

		if page.NextCursor == nil {
			return onlyOne(ref, found)
		}
		cursor = page.NextCursor
	}

	return uuid.Nil, fmt.Errorf(
		"gave up looking for a deleted team named %q after %d pages — pass its id instead",
		ref, maxLookupPages)
}

func onlyOne(ref string, found []uuid.UUID) (uuid.UUID, error) {
	switch len(found) {
	case 0:
		return uuid.Nil, fmt.Errorf(
			"no deleted team named %q — `oa teams list --deleted` shows them", ref)
	case 1:
		return found[0], nil
	}

	ids := make([]string, len(found))
	for i, id := range found {
		ids[i] = id.String()
	}
	return uuid.Nil, fmt.Errorf("%d deleted teams are named %q — pass one of their ids: %s",
		len(found), ref, strings.Join(ids, ", "))
}

func ResolveMember(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string,
) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return uuid.Nil, errors.New("name a member by subject or id")
	}
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}

	limit := lookupPageSize
	var cursor *string

	for range maxLookupPages {
		page, err := Result(api.ListTeamMembersWithResponse(ctx, team,
			&client.ListTeamMembersParams{Limit: &limit, Cursor: cursor}))
		if err != nil {
			return uuid.Nil, fmt.Errorf("look up %q in that team: %w", ref, err)
		}

		for _, member := range page.Items {
			if member.Subject == ref {
				return member.UserID, nil
			}
		}

		if page.NextCursor == nil {
			return uuid.Nil, fmt.Errorf(
				"nobody with the subject %q is in that team — "+
					"`oa teams members list` shows who is", ref)
		}
		cursor = page.NextCursor
	}

	return uuid.Nil, fmt.Errorf(
		"gave up looking for %q after %d pages — pass their user id instead",
		ref, maxLookupPages)
}

func ResolveChannel(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string,
) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return uuid.Nil, errors.New("name a channel by name or id")
	}
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}

	limit := lookupPageSize
	var cursor *string

	for range maxLookupPages {
		page, err := Result(api.ListChannelsWithResponse(ctx, team,
			&client.ListChannelsParams{Limit: &limit, Cursor: cursor}))
		if err != nil {
			return uuid.Nil, fmt.Errorf("look up the channel %q: %w", ref, err)
		}

		for _, ch := range page.Items {
			if ch.Name == ref {
				return ch.ID, nil
			}
		}

		if page.NextCursor == nil {
			return uuid.Nil, fmt.Errorf(
				"no channel named %q in that team — `oa channels list` shows them", ref)
		}
		cursor = page.NextCursor
	}

	return uuid.Nil, fmt.Errorf(
		"gave up looking for a channel named %q after %d pages — pass its id instead",
		ref, maxLookupPages)
}

// byName walks a paged list until an item's name matches. Every resolver
// below is this loop with a different list, so a skill, an agent and a server
// cannot drift apart in how they look one up or in what they say on a miss.
func byName[T any](
	ctx context.Context, ref, kind, hint string,
	list func(ctx context.Context, limit int32, cursor *string) ([]T, *string, error),
	name func(T) string, id func(T) uuid.UUID,
) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return uuid.Nil, fmt.Errorf("name a %s by name or id", kind)
	}
	if parsed, err := uuid.Parse(ref); err == nil {
		return parsed, nil
	}

	var cursor *string
	for range maxLookupPages {
		items, next, err := list(ctx, lookupPageSize, cursor)
		if err != nil {
			return uuid.Nil, fmt.Errorf("look up the %s %q: %w", kind, ref, err)
		}

		for _, item := range items {
			if name(item) == ref {
				return id(item), nil
			}
		}

		if next == nil {
			return uuid.Nil, fmt.Errorf("no %s named %q in that team — `%s` shows them", kind, ref, hint)
		}
		cursor = next
	}

	return uuid.Nil, fmt.Errorf(
		"gave up looking for a %s named %q after %d pages — pass its id instead",
		kind, ref, maxLookupPages)
}

func ResolveSkill(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string,
) (uuid.UUID, error) {
	return byName(ctx, ref, "skill", "oa skills list",
		func(ctx context.Context, limit int32, cursor *string) ([]client.ListedSkill, *string, error) {
			page, err := Result(api.ListSkillsWithResponse(ctx, team,
				&client.ListSkillsParams{Limit: &limit, Cursor: cursor}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(s client.ListedSkill) string { return s.Name },
		func(s client.ListedSkill) uuid.UUID { return s.ID })
}

func ResolveAgent(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string,
) (uuid.UUID, error) {
	return byName(ctx, ref, "agent", "oa agents list",
		func(ctx context.Context, limit int32, cursor *string) ([]client.ListedAgent, *string, error) {
			page, err := Result(api.ListAgentsWithResponse(ctx, team,
				&client.ListAgentsParams{Limit: &limit, Cursor: cursor}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(a client.ListedAgent) string { return a.Name },
		func(a client.ListedAgent) uuid.UUID { return a.ID })
}

// ResolveBot is one of a channel's bots, by name or id. Two bots of one
// channel may share a name, so a name both have asks for the id instead. A
// name matches exactly, case and all; anything that parses as an id is
// taken as one.
func ResolveBot(
	ctx context.Context, api *client.ClientWithResponses, team, channel uuid.UUID, ref, hint string,
) (uuid.UUID, error) {
	return onlyNamed(ctx, ref, "bot", hint, "in that channel (a name matches exactly, case and all)",
		func(ctx context.Context, limit int32, cursor *string) ([]client.Bot, *string, error) {
			page, err := Result(api.ListBotsWithResponse(ctx, team, channel,
				&client.ListBotsParams{Limit: &limit, Cursor: cursor}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(b client.Bot) string { return b.Name },
		func(b client.Bot) uuid.UUID { return b.ID })
}

// ResolveDevice is a computer linked to a team's app channel, by its name; or
// by its id, and then nothing else of it is known. A Mac names itself "Lee’s
// MacBook Pro" with a quote nobody types, so a curly quote is a straight one,
// and the case does not count. Two people's computers may have one name; then
// it asks for the id.
func ResolveDevice(
	ctx context.Context, api *client.ClientWithResponses, team, channel uuid.UUID, ref, hint string,
) (client.Device, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return client.Device{ID: id}, nil
	}
	name := straightQuotes.Replace(ref)
	// The brain finds a name by a part of it: the longest that has no quote.
	part := ""
	for _, p := range strings.FieldsFunc(name, func(r rune) bool { return r == '\'' || r == '"' }) {
		if p = strings.TrimSpace(p); len(p) > len(part) {
			part = p
		}
	}
	for len(part) > searchMost {
		_, last := utf8.DecodeLastRuneInString(part)
		part = part[:len(part)-last]
	}
	linked := []client.ListDevicesParamsStatus{client.ListDevicesParamsStatusLinked}
	return only(ctx, ref, "computer", hint, "linked there",
		func(ctx context.Context, limit int32, cursor *string) ([]client.Device, *string, error) {
			page, err := Result(api.ListDevicesWithResponse(ctx, team, channel,
				&client.ListDevicesParams{Q: &part, Status: &linked, Limit: &limit, Cursor: cursor}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(d client.Device) bool { return strings.EqualFold(straightQuotes.Replace(d.Name), name) })
}

// searchMost is the most the brain looks for a name by, in bytes.
const searchMost = 200

var straightQuotes = strings.NewReplacer("‘", "'", "’", "'", "“", `"`, "”", `"`)

func ResolveMCPServer(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string,
) (uuid.UUID, error) {
	return byName(ctx, ref, "MCP server", "oa mcp-servers list",
		func(ctx context.Context, limit int32, cursor *string) ([]client.MCPServer, *string, error) {
			page, err := Result(api.ListMCPServersWithResponse(ctx, team,
				&client.ListMCPServersParams{Limit: &limit, Cursor: cursor}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(s client.MCPServer) string { return s.Name },
		func(s client.MCPServer) uuid.UUID { return s.ID })
}

// ResolveSchedule is one of the caller's own schedules, or with everyone
// anyone's, by name or id. A name is unique among a person's own, so only
// everyone's can hold two; then it asks for the id rather than guess whose.
func ResolveSchedule(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string, everyone bool,
) (uuid.UUID, error) {
	return onlyNamed(ctx, ref, "schedule", "oa schedules list"+allFlag(everyone), whose(everyone),
		func(ctx context.Context, limit int32, cursor *string) ([]client.Schedule, *string, error) {
			page, err := Result(api.ListSchedulesWithResponse(ctx, team,
				&client.ListSchedulesParams{Limit: &limit, Cursor: cursor, All: &everyone}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(s client.Schedule) string { return s.Name },
		func(s client.Schedule) uuid.UUID { return s.ID })
}

// ResolveWatcher is ResolveSchedule for a watcher.
func ResolveWatcher(
	ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string, everyone bool,
) (uuid.UUID, error) {
	return onlyNamed(ctx, ref, "watcher", "oa watchers list"+allFlag(everyone), whose(everyone),
		func(ctx context.Context, limit int32, cursor *string) ([]client.Watcher, *string, error) {
			page, err := Result(api.ListWatchersWithResponse(ctx, team,
				&client.ListWatchersParams{Limit: &limit, Cursor: cursor, All: &everyone}))
			if err != nil {
				return nil, nil, err
			}
			return page.Items, page.NextCursor, nil
		},
		func(w client.Watcher) string { return w.Name },
		func(w client.Watcher) uuid.UUID { return w.ID })
}

func allFlag(everyone bool) string {
	if everyone {
		return " --all"
	}
	return ""
}

// whose is where a name was looked for: only the caller's own, or everyone's.
func whose(everyone bool) string {
	if everyone {
		return "in that team"
	}
	return "among yours"
}

// onlyNamed is byName for a list that may hold one name twice (only).
func onlyNamed[T any](
	ctx context.Context, ref, kind, hint, where string,
	list func(ctx context.Context, limit int32, cursor *string) ([]T, *string, error),
	name func(T) string, id func(T) uuid.UUID,
) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if parsed, err := uuid.Parse(ref); err == nil {
		return parsed, nil
	}
	item, err := only(ctx, ref, kind, hint, where, list, func(item T) bool { return name(item) == ref })
	if err != nil {
		return uuid.Nil, err
	}
	return id(item), nil
}

// only is the one item of a list that goes by a name: it reads every page, and
// two are an error rather than the first.
func only[T any](
	ctx context.Context, ref, kind, hint, where string,
	list func(ctx context.Context, limit int32, cursor *string) ([]T, *string, error),
	named func(T) bool,
) (none T, _ error) {
	if ref == "" {
		return none, fmt.Errorf("name a %s by name or id", kind)
	}

	var found []T
	var cursor *string
	for range maxLookupPages {
		items, next, err := list(ctx, lookupPageSize, cursor)
		if err != nil {
			return none, fmt.Errorf("look up the %s %q: %w", kind, ref, err)
		}
		for _, item := range items {
			if named(item) {
				found = append(found, item)
			}
		}
		if next == nil {
			switch len(found) {
			case 0:
				return none, fmt.Errorf("no %s named %q %s — `%s` shows them", kind, ref, where, hint)
			case 1:
				return found[0], nil
			}
			return none, fmt.Errorf("%d %ss are named %q — pass the id of the one you mean; `%s` shows them",
				len(found), kind, ref, hint)
		}
		cursor = next
	}

	return none, fmt.Errorf(
		"gave up looking for a %s named %q after %d pages — pass its id instead",
		kind, ref, maxLookupPages)
}
