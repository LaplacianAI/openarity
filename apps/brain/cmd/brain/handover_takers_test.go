package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// takers is who the run is told can take work, at most most of them, and
// fails unless TakerIDs counts as many.
func (w *handWorld) takers(t *testing.T, run uuid.UUID, most int32) gateway.Takers {
	t.Helper()
	got, err := w.decider.Takers(t.Context(), run, most, 15)
	if err != nil {
		t.Fatalf("Takers: %v", err)
	}
	ids, err := w.decider.TakerIDs(t.Context(), run)
	if err != nil {
		t.Fatalf("TakerIDs: %v", err)
	}
	if int64(len(ids)) != got.Total {
		t.Errorf("%d ids, want the %d counted", len(ids), got.Total)
	}
	return got
}

// addAgent is another agent of team, with a bot on the channel when withBot.
func (w *handWorld) addAgent(t *testing.T, team uuid.UUID, name string, withBot bool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, description, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, $2, 'does ' || $2, 'test/model', 1024, 'react', 5) RETURNING id`, team, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if withBot {
		w.exec(t, `INSERT INTO bots (team_id, channel_id, agent_id, name) VALUES ($1, $2, $3, $4)`, team, w.channel.ID, id, name)
	}
	return id
}

func names(t gateway.Takers) []string {
	var out []string
	for _, a := range t.Agents {
		out = append(out, a.Name)
	}
	return out
}

// The first message of a thread is told who can take work there: every agent
// with a bot on the channel, but the one asked, and that the platform has not
// been heard from through it. Nothing is asked of the platform for it, and
// the agent named is then one a hand-over takes.
func TestAThreadsFirstMessageIsToldWhoCanTakeWork(t *testing.T) {
	w := newNewThreadWorld(t, "slack")
	w.exec(t, `UPDATE agents SET description = 'sends reminders' WHERE id = $1`, w.agent)
	w.platform.body = inTheChannel
	w.slackOpens(t, true)

	got := w.takers(t, w.theRun(t), 10)
	want := []gateway.Taker{{Name: "ledger", Description: "sends reminders", Unseen: true}}
	if !slices.Equal(got.Agents, want) || got.Total != 1 || got.Anyone {
		t.Errorf("takers = %+v, want %+v", got, want)
	}
	if len(w.platform.asked) != 0 {
		t.Errorf("the platform was asked %d times for the list, want none", len(w.platform.asked))
	}
	w.takenUp(t)
}

// Those seen in the chat come first, then by name in any case; past the most
// asked for they are counted. An agent with no bot on the channel is no taker.
func TestTakersAreThoseWithABotSeenOnesFirst(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.addAgent(t, w.team, "Courier", true)
	w.addAgent(t, w.team, "auditor", true)
	w.addAgent(t, w.team, "botless", false)

	got := w.takers(t, w.run, 10)
	if want := []string{"ledger", "auditor", "Courier"}; !slices.Equal(names(got), want) {
		t.Errorf("takers = %v, want %v", names(got), want)
	}
	if got.Agents[0].Unseen || !got.Agents[1].Unseen {
		t.Errorf("takers = %+v, want only ledger seen", got.Agents)
	}
	if two := w.takers(t, w.run, 2); len(two.Agents) != 2 || two.Total != 3 {
		t.Errorf("at most 2 = %+v, want 2 of 3", two)
	}
}

// On the dashboard any agent of the team can take work, a bot or none, and
// no other team's; a custom webhook is told of nobody, though a hand-over
// there still works; and on WhatsApp a bot is in every chat of its number, so
// none is unseen.
func TestWhoCanTakeWorkIsTheChannels(t *testing.T) {
	for provider, want := range map[string]gateway.Takers{
		gateway.DashboardProvider: {Agents: []gateway.Taker{
			{Name: "botless", Description: "does botless"}, {Name: "ledger"},
		}, Total: 2, Anyone: true},
		"custom":   {},
		"whatsapp": {Agents: []gateway.Taker{{Name: "ledger"}}, Total: 1},
	} {
		t.Run(provider, func(t *testing.T) {
			w := newHandWorld(t, "group", false)
			w.exec(t, `UPDATE agents SET description = '' WHERE id = $1`, w.agent)
			w.addAgent(t, w.team, "botless", false)
			var other uuid.UUID
			if err := w.raw.QueryRow(t.Context(), `INSERT INTO teams (name) VALUES ('Other') RETURNING id`).Scan(&other); err != nil {
				t.Fatal(err)
			}
			w.addAgent(t, other, "stranger", false)
			if provider == gateway.DashboardProvider {
				w.exec(t, `UPDATE sessions SET agent_id = $2, channel_id = (SELECT id FROM channels WHERE team_id = $3 AND provider = 'dashboard')
					WHERE id = $1`, w.session, w.scout, w.team)
			} else {
				w.exec(t, `UPDATE channels SET provider = $2, default_agent_id = $3 WHERE id = $1`, w.channel.ID, provider, w.scout)
			}
			got := w.takers(t, w.run, 10)
			if !slices.Equal(got.Agents, want.Agents) || got.Total != want.Total || got.Anyone != want.Anyone {
				t.Errorf("takers = %+v, want %+v", got, want)
			}
			if provider == "custom" {
				if h := w.post(t, w.run, 2, "@ledger take it", "ledger"); h.Outcomes[0].State != gateway.OutcomePending {
					t.Errorf("handed = %+v, want a hand-over still taken", h.Outcomes)
				}
			}
		})
	}
}

// An agent is handed to by the name it is shown as, whatever its team typed:
// a doubled space, or a character that shows as nothing. A name two are shown
// as is neither's, though each still has its own as written.
func TestAnAgentIsHandedToByTheNameItIsShownAs(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `UPDATE agents SET name = $2 WHERE id = $1`, w.agent, "Ledger  \u200bBot")
	if h := w.post(t, w.run, 2, "take it", "ledger bot"); h.Outcomes[0].State != gateway.OutcomePending {
		t.Errorf("handed = %+v, want it handed over", h.Outcomes)
	}
	if h := w.post(t, w.run, 5, "take it", "Ledger Bot", "ledger  bot", "nobody", "no one"); len(h.Outcomes) != 3 ||
		h.Outcomes[0].State != gateway.OutcomePending || !strings.Contains(h.Outcomes[2].Reason, "not an agent") {
		t.Errorf("handed = %+v, want the agent once, and its other spelling in no one's place", h.Outcomes)
	}
	w.addAgent(t, w.team, "Ledger   Bot", true)
	if h := w.post(t, w.run, 3, "take it", "Ledger Bot"); !strings.Contains(h.Outcomes[0].Reason, "more than one agent of this team is shown as") {
		t.Errorf("handed = %+v, want no one: two are shown as it", h.Outcomes)
	}
	w.exec(t, `INSERT INTO session_bots (session_id, bot_id) SELECT $1, id FROM bots WHERE name = 'Ledger   Bot'`, w.session)
	if h := w.post(t, w.run, 4, "take it", "Ledger   Bot"); h.Outcomes[0].State != gateway.OutcomePending {
		t.Errorf("handed = %+v, want the one written so", h.Outcomes)
	}
}

// Where nothing more can be handed over, nobody is named.
func TestNobodyCanTakeWorkWhereNothingIsHandedOver(t *testing.T) {
	handOne := func(t *testing.T, w *handWorld) {
		if h := w.post(t, w.run, 2, "@ledger one", "ledger"); h.Outcomes[0].State != gateway.OutcomePending {
			t.Fatalf("handed = %+v", h.Outcomes)
		}
	}
	for name, as := range map[string]func(t *testing.T, w *handWorld) uuid.UUID{
		"a direct chat": func(t *testing.T, w *handWorld) uuid.UUID {
			w.exec(t, `UPDATE sessions SET kind = 'direct', user_id = $2 WHERE id = $1`, w.session, w.user)
			return w.run
		},
		"hand-overs off": func(t *testing.T, w *handWorld) uuid.UUID {
			w.exec(t, `INSERT INTO team_settings (team_id, handovers) VALUES ($1, false)`, w.team)
			return w.run
		},
		"a chain at its limit": func(t *testing.T, w *handWorld) uuid.UUID {
			w.exec(t, `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 1)`, w.team)
			handOne(t, w)
			return w.run
		},
		"a chain that was stopped": func(t *testing.T, w *handWorld) uuid.UUID {
			handOne(t, w)
			w.exec(t, `UPDATE chains SET stopped_at = now()`)
			return w.run
		},
		"a chain that is spent": func(t *testing.T, w *handWorld) uuid.UUID {
			w.exec(t, `UPDATE runs SET token_budget = 1000 WHERE id = $1`, w.run)
			handOne(t, w)
			w.exec(t, `UPDATE runs SET input_tokens = 1000 WHERE id = $1`, w.run)
			return w.run
		},
		"a delegate": func(t *testing.T, w *handWorld) uuid.UUID {
			child := uuid.New()
			w.exec(t, `INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id, agent_name, input)
				VALUES ($1, $2, $3, $4, $4, 'c1', 1, $5, 'scout', 'look')`, child, w.team, w.session, w.run, w.scout)
			return child
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			if got := w.takers(t, w.run, 10); len(got.Agents) != 1 {
				t.Fatalf("before = %+v, want ledger", got)
			}
			if got := w.takers(t, as(t, w), 10); len(got.Agents) != 0 || got.Total != 0 {
				t.Errorf("takers = %+v, want nobody", got)
			}
		})
	}
}

// A chain with room left still names who can take the next hand-over.
func TestAHandedRunIsToldWhoCanTakeWorkNext(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	if got := w.takers(t, ids[0], 10); !slices.Equal(names(got), []string{"scout"}) {
		t.Errorf("ledger is told %v, want scout", names(got))
	}
}
