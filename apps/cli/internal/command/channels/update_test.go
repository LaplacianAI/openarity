package channels

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const repliesTo = "https://support.example.com/replies"

func updated(url string) string {
	field := ""
	if url != "" {
		field = `, "reply_url": "` + url + `"`
	}
	return `{"id": "` + channelID + `", "team_id": "` + teamID + `", "provider": "custom", "name": "support", "can_reply": true` + field + `}`
}

func patchBody(t *testing.T, script *clitest.Transcript) string {
	t.Helper()
	for _, e := range script.All() {
		if e.Method == http.MethodPatch {
			if e.Path != "/teams/"+teamID+"/channels/"+channelID {
				t.Errorf("PATCH %s, want the resolved channel", e.Path)
			}
			return e.Body
		}
	}
	t.Fatal("no PATCH was sent")
	return ""
}

func updateRoutes(reply clitest.Reply) map[string]clitest.Reply {
	routes := teamRoute()
	routes["GET /teams/{id}/channels"] = clitest.Reply{Status: http.StatusOK, Body: twoChannels}
	routes["PATCH /teams/{id}/channels/{channelID}"] = reply
	return routes
}

func TestUpdateSetsWhereRepliesGo(t *testing.T) {
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated(repliesTo)}))

	out, err := clitest.Execute(t, commands,
		"channels", "update", "platform", "support", "--reply-url", "  "+repliesTo+" ")
	if err != nil {
		t.Fatalf("channels update: %v\n%s", err, out)
	}
	if body := patchBody(t, script); body != `{"reply_url":"`+repliesTo+`"}` {
		t.Errorf("sent %s, want the trimmed URL", body)
	}
	if !strings.Contains(out, "replies to") || !strings.Contains(out, repliesTo) {
		t.Errorf("output does not say where replies go:\n%s", out)
	}
}

// Stopping replies is said with its own flag, and sent as the empty string
// the brain reads as "none".
func TestUpdateStopsReplies(t *testing.T) {
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")}))

	out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--no-reply-url")
	if err != nil {
		t.Fatalf("channels update --no-reply-url: %v\n%s", err, out)
	}
	if body := patchBody(t, script); body != `{"reply_url":""}` {
		t.Errorf("sent %s, want an empty reply_url", body)
	}
	if !strings.Contains(out, "replies stopped") {
		t.Errorf("output does not say replies stopped:\n%s", out)
	}
}

// Neither flag, both, or an empty URL: nothing is sent, and the error says
// what to do. An empty --reply-url silently stopping replies would be a
// surprise to anyone whose variable was unset.
func TestUpdateNeedsExactlyOneOfItsFlags(t *testing.T) {
	for name, args := range map[string][]string{
		"neither":   {},
		"both":      {"--reply-url", repliesTo, "--no-reply-url"},
		"empty url": {"--reply-url", "  "},
	} {
		t.Run(name, func(t *testing.T) {
			script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated(repliesTo)}))

			_, err := clitest.Execute(t, commands, append([]string{"channels", "update", "platform", "support"}, args...)...)
			if err == nil {
				t.Fatal("update succeeded")
			}
			if !strings.Contains(err.Error(), "--no-reply-url") {
				t.Errorf("the error does not say how to stop replies: %v", err)
			}
			if len(script.All()) != 0 {
				t.Errorf("made %d calls before refusing", len(script.All()))
			}
		})
	}
}

// The brain's reason for refusing a URL is the one thing worth reading.
func TestARefusedReplyURLSaysWhy(t *testing.T) {
	clitest.Routes(t, updateRoutes(clitest.Reply{
		Status: http.StatusBadRequest,
		Body:   "reply_url must not have a query or a fragment; the signature is what authenticates a reply",
	}))

	_, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--reply-url", repliesTo+"?t=1")
	if err == nil || !strings.Contains(err.Error(), "must not have a query") {
		t.Errorf("err = %v, want the brain's reason", err)
	}
}

// A refused write names the permission it needed.
func TestAnUpdateWithoutChannelWriteSaysSo(t *testing.T) {
	clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusForbidden, Body: "forbidden"}))

	_, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--no-reply-url")
	if err == nil || !strings.Contains(err.Error(), "channel:write") {
		t.Errorf("err = %v, want it to name channel:write", err)
	}
}

func TestCreateSendsTheReplyURLOnlyWhenGiven(t *testing.T) {
	routes := teamRoute()
	routes["POST /teams/{id}/channels"] = clitest.Reply{Status: http.StatusCreated, Body: createdWithSecret}
	script := clitest.Routes(t, routes)

	if out, err := clitest.Execute(t, commands,
		"channels", "create", "platform", "support", "--agent", testAgentID, "--provider", "custom", "--reply-url", repliesTo); err != nil {
		t.Fatalf("channels create --reply-url: %v\n%s", err, out)
	}
	if body := postBody(t, script); !strings.Contains(body, `"reply_url":"`+repliesTo+`"`) {
		t.Errorf("body = %s, want the reply URL", body)
	}
}

func telegramUpdated(notify bool) string {
	state := "false"
	if notify {
		state = "true"
	}
	return `{"id": "` + channelID + `", "team_id": "` + teamID + `", "provider": "telegram", "name": "support", ` +
		`"can_reply": true, "can_notify": true, "notify_strangers": ` + state + `}`
}

// The switch is sent alone: a reply URL left out is left as it is, so
// nothing but notify_strangers is in the body.
func TestUpdateSwitchesNoticesToStrangers(t *testing.T) {
	for flag, want := range map[string]string{
		"--no-notify-strangers": `{"notify_strangers":false}`,
		"--notify-strangers":    `{"notify_strangers":true}`,
	} {
		t.Run(flag, func(t *testing.T) {
			script := clitest.Routes(t, updateRoutes(clitest.Reply{
				Status: http.StatusOK, Body: telegramUpdated(flag == "--notify-strangers"),
			}))

			out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", flag)
			if err != nil {
				t.Fatalf("channels update %s: %v\n%s", flag, err, out)
			}
			if body := patchBody(t, script); body != want {
				t.Errorf("sent %s, want %s", body, want)
			}
			state := "off"
			if flag == "--notify-strangers" {
				state = "on"
			}
			if !strings.Contains(out, "told they are waiting: "+state) || strings.Contains(out, "replies") {
				t.Errorf("output should say only the notices are %s:\n%s", state, out)
			}
		})
	}
}

func TestUpdateCanChangeBothAtOnce(t *testing.T) {
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated(repliesTo)}))

	if _, err := clitest.Execute(t, commands,
		"channels", "update", "platform", "support", "--reply-url", repliesTo, "--no-notify-strangers"); err != nil {
		t.Fatal(err)
	}
	if body := patchBody(t, script); body != `{"notify_strangers":false,"reply_url":"`+repliesTo+`"}` {
		t.Errorf("sent %s", body)
	}
}

func TestUpdateRefusesTheSwitchBothWays(t *testing.T) {
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: telegramUpdated(true)}))

	_, err := clitest.Execute(t, commands,
		"channels", "update", "platform", "support", "--notify-strangers", "--no-notify-strangers")
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("err = %v, want it to refuse both", err)
	}
	if len(script.All()) != 0 {
		t.Errorf("made %d calls before refusing", len(script.All()))
	}
}

// The mode is sent alone, and the output says what the conversation will be
// sent in words, not the wire value.
func TestUpdateSetsTheReplyMode(t *testing.T) {
	for mode, words := range map[string]string{"events": "every step, then the answer", "final": "the answer alone"} {
		t.Run(mode, func(t *testing.T) {
			body := `{"id": "` + channelID + `", "team_id": "` + teamID + `", "provider": "telegram", "name": "support", ` +
				`"can_reply": true, "can_show_events": true, "reply_mode": "` + mode + `"}`
			script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: body}))

			out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--reply-mode", mode)
			if err != nil {
				t.Fatalf("channels update --reply-mode %s: %v\n%s", mode, err, out)
			}
			if got := patchBody(t, script); got != `{"reply_mode":"`+mode+`"}` {
				t.Errorf("sent %s", got)
			}
			if !strings.Contains(out, "replies: "+words) {
				t.Errorf("output should say %q:\n%s", words, out)
			}
		})
	}
}

func TestUpdateRefusesAModeItDoesNotKnow(t *testing.T) {
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: telegramUpdated(true)}))

	_, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--reply-mode", "tokens")
	if err == nil || !strings.Contains(err.Error(), "final or events") {
		t.Errorf("err = %v, want it to name the two modes", err)
	}
	if len(script.All()) != 0 {
		t.Errorf("made %d calls before refusing", len(script.All()))
	}
}

// --agent gives the channel another agent, sent by id and said by its name;
// an empty one sends nothing.
func TestUpdateGivesTheChannelAnotherAgent(t *testing.T) {
	routes := updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")})
	routes["GET /teams/{id}/agents/{agentID}"] = clitest.Reply{Status: http.StatusOK, Body: triageAgent}
	script := clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--agent", testAgentID)
	if err != nil {
		t.Fatalf("channels update --agent: %v\n%s", err, out)
	}
	if body := patchBody(t, script); body != `{"agent_id":"`+testAgentID+`"}` {
		t.Errorf("sent %s, want the agent's id alone", body)
	}
	// Named as the agent is, though it was given by id.
	if !strings.Contains(out, "answered by triage") {
		t.Errorf("output does not name who answers:\n%s", out)
	}

	clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")}))
	if _, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--agent", " "); err == nil ||
		!strings.Contains(err.Error(), "--agent cannot be empty") {
		t.Errorf("err = %v, want --agent cannot be empty", err)
	}
}

// triageAgents is the team's agents as the brain lists them: one, triage,
// whose id is testAgentID.
const triageAgents = `{"items":[{"id":"` + testAgentID + `","team_id":"` + teamID + `","name":"triage",
  "kind":"custom","model":{"name":"m","max_tokens":1024},"pattern":"react",
  "created_at":"2026-10-01T00:00:00Z","updated_at":"2026-10-01T00:00:00Z"}]}`

// The agent's name is read back only for the table: JSON asks nothing more,
// and a read-back that fails says the agent's id rather than failing.
func TestUpdateReadsTheAgentBackOnlyForItsTable(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")}))
		if out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--agent", testAgentID, "-o", "json"); err != nil {
			t.Fatalf("channels update --agent -o json: %v\n%s", err, out)
		}
		for _, c := range script.All() {
			if c.Method == http.MethodGet && strings.Contains(c.Path, "/agents/") {
				t.Errorf("read the agent back for JSON: %s %s", c.Method, c.Path)
			}
		}
	})

	t.Run("a failed read-back", func(t *testing.T) {
		routes := updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")})
		routes["GET /teams/{id}/agents/{agentID}"] = clitest.Reply{Status: http.StatusInternalServerError, Body: "boom"}
		clitest.Routes(t, routes)
		out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--agent", testAgentID)
		if err != nil {
			t.Fatalf("channels update --agent: %v\n%s", err, out)
		}
		if !strings.Contains(out, "answered by "+testAgentID) {
			t.Errorf("output does not fall back to the agent's id:\n%s", out)
		}
	})
}

// triageAgent is triage as the brain reads it back.
const triageAgent = `{"id":"` + testAgentID + `","team_id":"` + teamID + `","name":"triage",
  "kind":"custom","model":{"name":"m","max_tokens":1024},"pattern":"react",
  "created_at":"2026-10-01T00:00:00Z","updated_at":"2026-10-01T00:00:00Z"}`

// --agent takes a name as well as an id: create and update look the name up
// among the team's agents and send its id.
func TestTheAgentIsNamedByName(t *testing.T) {
	withAgents := func(routes map[string]clitest.Reply) map[string]clitest.Reply {
		routes["GET /teams/{id}/agents"] = clitest.Reply{Status: http.StatusOK, Body: triageAgents}
		return routes
	}

	t.Run("create", func(t *testing.T) {
		routes := withAgents(teamRoute())
		routes["POST /teams/{id}/channels"] = clitest.Reply{Status: http.StatusCreated, Body: createdWithSecret}
		script := clitest.Routes(t, routes)
		if out, err := clitest.Execute(t, commands,
			"channels", "create", "platform", "support", "--agent", "triage", "--provider", "custom"); err != nil {
			t.Fatalf("channels create --agent triage: %v\n%s", err, out)
		}
		if body := postBody(t, script); !strings.Contains(body, `"agent_id":"`+testAgentID+`"`) {
			t.Errorf("sent %s, want triage's id", body)
		}
	})

	t.Run("update", func(t *testing.T) {
		routes := withAgents(updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")}))
		routes["GET /teams/{id}/agents/{agentID}"] = clitest.Reply{Status: http.StatusOK, Body: triageAgent}
		script := clitest.Routes(t, routes)
		if out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--agent", "triage"); err != nil {
			t.Fatalf("channels update --agent triage: %v\n%s", err, out)
		}
		if body := patchBody(t, script); body != `{"agent_id":"`+testAgentID+`"}` {
			t.Errorf("sent %s, want triage's id alone", body)
		}
	})

	t.Run("an unknown name", func(t *testing.T) {
		clitest.Routes(t, withAgents(updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")})))
		if _, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--agent", "nope"); err == nil ||
			!strings.Contains(err.Error(), "oa agents list") {
			t.Errorf("err = %v, want a pointer to oa agents list", err)
		}
	})
}

// The fast model is sent alone, and what the channel has now is told; "" takes it away.
func TestUpdateSetsTheFastModel(t *testing.T) {
	for name, words := range map[string]string{"quick-one": "fast model quick-one", "": "no fast model"} {
		model := name + " " // as it may be pasted
		has := "null"
		if name != "" {
			has = `"` + name + `"`
		}
		body := `{"id": "` + channelID + `", "team_id": "` + teamID + `", "provider": "device", "name": "support", "takes_fast_model": true, "fast_model": ` + has + `}`
		script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: body}))
		out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--fast-model", model)
		if err != nil {
			t.Fatalf("channels update --fast-model %q: %v\n%s", model, err, out)
		}
		if got := patchBody(t, script); got != `{"fast_model":"`+name+`"}` {
			t.Errorf("sent %s", got)
		}
		if !strings.Contains(out, words) {
			t.Errorf("output should say %q:\n%s", words, out)
		}
	}
}
