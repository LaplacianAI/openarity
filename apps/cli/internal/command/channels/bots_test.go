package channels

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	firstBotID = "3f2a91c4-1111-4a5b-9c3d-0123456789ab"
	botID      = "9c41d0e2-2222-4a5b-9c3d-0123456789ab"
	slackChan  = "5d1e2f30-3333-4a5b-9c3d-0123456789ab"
	botsPath   = "/teams/" + teamID + "/channels/" + slackChan + "/bots"
)

// A channel whose name needs quoting in a shell.
const acmeChannels = `{"items":[{"id":"` + slackChan + `","team_id":"` + teamID + `","provider":"slack","name":"Acme Slack"}]}`

func bot(id, name, agent, where, word string, first bool) string {
	w := "null"
	if word != "" {
		w = `"` + word + `"`
	}
	f := "false"
	if first {
		f = "true"
	}
	return `{"id":"` + id + `","channel_id":"` + slackChan + `","team_id":"` + teamID + `","provider":"slack",` +
		`"name":"` + name + `","agent_id":"` + testAgentID + `","agent_name":"` + agent + `","answers_in":"` + where + `",` +
		`"trigger_word":` + w + `,"bot_ref":null,"first":` + f + `,"created_at":"2026-12-19T09:00:00Z"}`
}

// twoBots is a channel's last page of bots; morePages the same with more to
// come.
var (
	bothBots = bot(firstBotID, "triage", "triage", "everywhere", "", true) + `,` +
		bot(botID, "billing", "billing", "groups", "@bill", false)
	twoBots   = `{"items":[` + bothBots + `]}`
	morePages = `{"items":[` + bothBots + `],"next_cursor":"eyJjIjoiYm90cyJ9"}`
)

// botRoutes is the team, the channel by its name, and its bots.
func botRoutes() map[string]clitest.Reply {
	routes := teamRoute()
	routes["GET /teams/{id}/channels"] = clitest.Reply{Status: http.StatusOK, Body: acmeChannels}
	routes["GET /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: http.StatusOK, Body: twoBots}
	return routes
}

// The list says, for each bot, whom it speaks for, where and by what word it
// answers, and which is the first: the one remove refuses.
func TestBotsListShowsEachBotsAgentWordAndTheFirst(t *testing.T) {
	clitest.Routes(t, botRoutes())

	out, err := clitest.Execute(t, commands, "channels", "bots", "list", "platform", "Acme Slack")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 2 || !strings.Contains(lines[0], "triage") || !strings.Contains(lines[0], "first") ||
		!strings.Contains(lines[0], firstBotID) {
		t.Errorf("first row %q, want triage marked first with its id", lines[0])
	}
	if !strings.Contains(out, "groups · @bill") || strings.Contains(lines[1], "first") {
		t.Errorf("output %q: want billing's place and word, not marked first", out)
	}
}

// The next page is offered as the person typed the command, the channel's
// name quoted, so it pastes back as it is.
func TestBotsListOffersTheNextPageAsTyped(t *testing.T) {
	routes := botRoutes()
	routes["GET /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: http.StatusOK, Body: morePages}
	clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "bots", "list", "platform", "Acme Slack")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if want := `oa channels bots list platform "Acme Slack" --cursor eyJjIjoiYm90cyJ9`; !strings.Contains(out, want) {
		t.Errorf("output %q, want %q", out, want)
	}
}

// In json the list is the page, so a script reads every field.
func TestBotsListAsJSONIsThePage(t *testing.T) {
	clitest.Routes(t, botRoutes())

	out, err := clitest.Execute(t, commands, "channels", "bots", "list", "platform", slackChan, "-o", "json")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	var page struct {
		Items []struct {
			Name     string `json:"name"`
			Provider string `json:"provider"`
			First    bool   `json:"first"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil || len(page.Items) != 2 || !page.Items[0].First ||
		page.Items[1].Provider != "slack" {
		t.Errorf("json %s: %v", out, err)
	}
}

const addedSlack = `{"id":"` + botID + `","channel_id":"` + slackChan + `","team_id":"` + teamID + `","provider":"slack",` +
	`"name":"billing","agent_id":"` + testAgentID + `","agent_name":"billing","answers_in":"everywhere",` +
	`"trigger_word":null,"bot_ref":"U0BILL","first":false,"created_at":"2026-12-19T09:00:00Z","connected":false,` +
	`"hook_url":"https://hooks.example.com/hooks/slack/` + botID + `"}`

func botAddRoutes(status int, body string) map[string]clitest.Reply {
	routes := botRoutes()
	routes["POST /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: status, Body: body}
	return routes
}

// A Slack bot is added with its token from stdin and the app's signing
// secret from a file, neither echoed, and the person is shown the one step
// Slack leaves them: saving the bot's Request URL.
func TestBotsAddASlackBotShowsTheRequestURLStep(t *testing.T) {
	script := clitest.Routes(t, botAddRoutes(http.StatusCreated, addedSlack))
	secret := filepath.Join(t.TempDir(), "signing")
	if err := os.WriteFile(secret, []byte("slack-signing-TEST\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := clitest.ExecuteWithStdin(t, commands, "xoxb-TEST-ONLY\n", "channels", "bots", "add", "platform", "Acme Slack",
		"--agent", testAgentID, "--credential-stdin", "bot_token", "--secret-file", secret)
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	body := postBody(t, script)
	for _, want := range []string{
		`"agent_id":"` + testAgentID + `"`, `"credentials":{"bot_token":"xoxb-TEST-ONLY"}`,
		`"signing_secret":"slack-signing-TEST"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body %s, want %s", body, want)
		}
	}
	for _, want := range []string{"Request URL", "https://hooks.example.com/hooks/slack/" + botID, "added", "slack " + botID} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want %q", out, want)
		}
	}
	if strings.Contains(out, "xoxb-TEST-ONLY") || strings.Contains(out, "slack-signing-TEST") {
		t.Errorf("a credential was echoed:\n%s", out)
	}
}

const addedTelegram = `{"id":"` + botID + `","channel_id":"` + slackChan + `","team_id":"` + teamID + `","provider":"telegram",` +
	`"name":"billing","agent_id":"` + testAgentID + `","agent_name":"billing","answers_in":"everywhere",` +
	`"trigger_word":null,"bot_ref":"BillBot","first":false,"created_at":"2026-12-19T09:00:00Z","connected":true,` +
	`"hook_url":"https://hooks.example.com/hooks/telegram/` + botID + `","signing_secret":"oawh_SHOWN-ONCE",` +
	`"warnings":["the bot's privacy mode hides group messages it is not named in"]}`

// A Telegram bot the brain pointed says so, and its generated secret is
// shown once, in the output itself, with the brain's warnings.
func TestBotsAddATelegramBotShowsItsSecretOnce(t *testing.T) {
	clitest.Routes(t, botAddRoutes(http.StatusCreated, addedTelegram))

	out, err := clitest.ExecuteWithStdin(t, commands, botToken, "channels", "bots", "add", "platform", "Acme Slack",
		"--agent", testAgentID, "--credential-stdin", "bot_token")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	for _, want := range []string{
		"shown once", "telegram now sends this bot's messages to the brain.", "privacy mode", "oawh_SHOWN-ONCE",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want %q", out, want)
		}
	}
	if strings.Contains(out, botToken) {
		t.Errorf("the token was echoed:\n%s", out)
	}
}

// A WhatsApp bot is its word: sent, and shown on the added row.
func TestBotsAddAWhatsAppWordShowsIt(t *testing.T) {
	added := strings.Replace(strings.Replace(addedSlack, `"trigger_word":null`, `"trigger_word":"@bill"`, 1),
		`"provider":"slack"`, `"provider":"whatsapp"`, 1)
	script := clitest.Routes(t, botAddRoutes(http.StatusCreated, added))

	out, err := clitest.Execute(t, commands, "channels", "bots", "add", "platform", "Acme Slack",
		"--agent", testAgentID, "--trigger-word", " @bill ")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if body := postBody(t, script); !strings.Contains(body, `"trigger_word":"@bill"`) || strings.Contains(body, "credentials") {
		t.Errorf("body %s, want the trimmed word and no credentials", body)
	}
	if !strings.Contains(out, "whatsapp "+botID) || !strings.Contains(out, "word @bill") {
		t.Errorf("output %q, want the provider, id and word", out)
	}
}

// Every bot speaks for an agent: without --agent nothing is sent.
func TestBotsAddNeedsAnAgent(t *testing.T) {
	script := clitest.Routes(t, botAddRoutes(http.StatusCreated, addedSlack))

	_, err := clitest.Execute(t, commands, "channels", "bots", "add", "platform", "Acme Slack", "--trigger-word", "@x")
	if err == nil || !strings.Contains(err.Error(), "--agent") {
		t.Fatalf("add with no agent = %v, want --agent asked for", err)
	}
	if n := script.Calls(http.MethodPost, botsPath); n != 0 {
		t.Errorf("%d bots posted", n)
	}
}

// There is one stdin: a bot's token and its secret cannot both come from it.
func TestBotsAddRefusesTwoThingsOnStdin(t *testing.T) {
	script := clitest.Routes(t, botAddRoutes(http.StatusCreated, addedSlack))

	_, err := clitest.ExecuteWithStdin(t, commands, "x\n", "channels", "bots", "add", "platform", "Acme Slack",
		"--agent", testAgentID, "--credential-stdin", "bot_token", "--secret-stdin")
	if err == nil || !strings.Contains(err.Error(), "--secret-stdin") {
		t.Fatalf("add = %v, want both stdin flags refused", err)
	}
	if n := script.Calls(http.MethodPost, botsPath); n != 0 {
		t.Errorf("%d bots posted", n)
	}
}

// A refusal is the brain's own sentence; one for want of channel:write
// says so.
func TestBotsAddRefusalsAreTheBrainsSentence(t *testing.T) {
	for _, c := range []struct {
		status    int
		body, out string
	}{
		{http.StatusConflict, "another bot in this channel already speaks for that agent", "already speaks for that agent"},
		{http.StatusForbidden, "forbidden", "channel:write"},
	} {
		clitest.Routes(t, botAddRoutes(c.status, c.body))
		_, err := clitest.Execute(t, commands, "channels", "bots", "add", "platform", "Acme Slack", "--agent", testAgentID)
		if err == nil || !strings.Contains(err.Error(), c.out) {
			t.Errorf("%d: add = %v, want %q", c.status, err, c.out)
		}
	}
}

func botUpdateRoutes(body string) map[string]clitest.Reply {
	routes := botRoutes()
	routes["PATCH /teams/{id}/channels/{channelID}/bots/{botID}"] = clitest.Reply{Status: http.StatusOK, Body: body}
	return routes
}

// An update sends what it was given and nothing else, to the bot named, and
// says what changed.
func TestBotsUpdateSendsOnlyWhatChanged(t *testing.T) {
	updated := strings.Replace(addedSlack, `"answers_in":"everywhere"`, `"answers_in":"direct"`, 1)
	script := clitest.Routes(t, botUpdateRoutes(updated))

	out, err := clitest.Execute(t, commands, "channels", "bots", "update", "platform", "Acme Slack", "billing", "--answers-in", "direct")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	var patched string
	for _, e := range script.All() {
		if e.Method == http.MethodPatch {
			patched = e.Body
			if e.Path != botsPath+"/"+botID {
				t.Errorf("patched %s, want billing's path", e.Path)
			}
		}
	}
	if patched != `{"answers_in":"direct"}` {
		t.Errorf("body %s, want answers_in alone", patched)
	}
	if !strings.Contains(out, "updated") || !strings.Contains(out, "direct") {
		t.Errorf("output %q", out)
	}
}

// A new token is said to have been checked; a signing secret alone, or
// nothing at all, is refused before anything is sent.
func TestBotsUpdateNeedsSomethingAndASecretWithItsToken(t *testing.T) {
	script := clitest.Routes(t, botUpdateRoutes(addedTelegram))

	out, err := clitest.ExecuteWithStdin(t, commands, botToken, "channels", "bots", "update", "platform", "Acme Slack", botID,
		"--credential-stdin", "bot_token")
	if err != nil || !strings.Contains(out, "new token checked") {
		t.Fatalf("update with a token = %v\n%s", err, out)
	}
	secret := filepath.Join(t.TempDir(), "s")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"channels", "bots", "update", "platform", "Acme Slack", botID},
		{"channels", "bots", "update", "platform", "Acme Slack", botID, "--name", "x", "--secret-file", secret},
		{"channels", "bots", "update", "platform", "Acme Slack", botID, "--name", " "},
	} {
		if _, err := clitest.Execute(t, commands, args...); err == nil {
			t.Errorf("%v was accepted", args[6:])
		}
	}
	if n := script.Calls(http.MethodPatch, botsPath+"/"+botID); n != 1 {
		t.Errorf("%d patches, want only the token's", n)
	}
}

// Two bots of one channel may share a name: then the id is asked for, and
// nothing is changed.
func TestBotsANameTwoBotsShareAsksForTheID(t *testing.T) {
	routes := botUpdateRoutes(addedSlack)
	routes["GET /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: http.StatusOK, Body: `{"items":[` +
		bot(firstBotID, "billing", "a", "everywhere", "", true) + `,` + bot(botID, "billing", "b", "everywhere", "", false) + `]}`}
	script := clitest.Routes(t, routes)

	_, err := clitest.Execute(t, commands, "channels", "bots", "update", "platform", "Acme Slack", "billing", "--name", "x")
	if err == nil || !strings.Contains(err.Error(), "pass the id") {
		t.Fatalf("update = %v, want the id asked for", err)
	}
	if n := script.Calls(http.MethodPatch, botsPath+"/"+botID) + script.Calls(http.MethodPatch, botsPath+"/"+firstBotID); n != 0 {
		t.Errorf("%d patches", n)
	}
}

// A bot named by id is removed without its channel's bots being read; one
// named by name is looked up.
func TestBotsRemoveByIDReadsNoList(t *testing.T) {
	routes := botRoutes()
	routes["DELETE /teams/{id}/channels/{channelID}/bots/{botID}"] = clitest.Reply{Status: http.StatusNoContent}
	script := clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "bots", "remove", "platform", slackChan, botID)
	if err != nil || !strings.Contains(out, "removed") {
		t.Fatalf("remove = %v\n%s", err, out)
	}
	if n := script.Calls(http.MethodGet, botsPath); n != 0 {
		t.Errorf("the bots were listed %d times to remove one by id", n)
	}

	out, err = clitest.Execute(t, commands, "channels", "bots", "rm", "platform", "Acme Slack", "billing")
	if err != nil || !strings.Contains(out, "billing") {
		t.Fatalf("rm by name = %v\n%s", err, out)
	}
	if n := script.Calls(http.MethodDelete, botsPath+"/"+botID); n != 2 {
		t.Errorf("%d deletes of billing, want 2", n)
	}
}

// The first bot is refused by the brain with its own sentence, which reaches
// the person whole.
func TestBotsRemovingTheFirstIsTheBrainsRefusal(t *testing.T) {
	routes := botRoutes()
	routes["DELETE /teams/{id}/channels/{channelID}/bots/{botID}"] = clitest.Reply{
		Status: http.StatusConflict,
		Body:   "triage is the channel's first bot and carries its hook URL: change its agent instead, or delete the channel",
	}
	clitest.Routes(t, routes)

	_, err := clitest.Execute(t, commands, "channels", "bots", "remove", "platform", "Acme Slack", "triage")
	if err == nil || !strings.Contains(err.Error(), "change its agent instead") {
		t.Errorf("remove = %v, want the brain's sentence", err)
	}
}
