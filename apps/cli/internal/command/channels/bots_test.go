package channels

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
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

// listed is a bot as the brain lists it: a Slack bot of slackChan,
// answering everywhere with no word unless told otherwise.
type listed struct {
	id, name, agent, where, word string
	first                        bool
}

func (b listed) json() string {
	if b.where == "" {
		b.where = "everywhere"
	}
	w := "null"
	if b.word != "" {
		w = `"` + b.word + `"`
	}
	return `{"id":"` + b.id + `","channel_id":"` + slackChan + `","team_id":"` + teamID + `","provider":"slack",` +
		`"name":"` + b.name + `","agent_id":"` + testAgentID + `","agent_name":"` + b.agent + `","answers_in":"` + b.where + `",` +
		`"trigger_word":` + w + `,"bot_ref":null,"first":` + strconv.FormatBool(b.first) + `,"created_at":"2026-12-19T09:00:00Z"}`
}

// bothBots are a channel's first bot and one added after it; twoBots is a
// last page of them, morePages one with more to come.
var (
	bothBots = listed{id: firstBotID, name: "triage", agent: "triage", first: true}.json() + `,` +
		listed{id: botID, name: "billing", agent: "billing", where: "groups", word: "@bill"}.json()
	twoBots   = `{"items":[` + bothBots + `]}`
	morePages = `{"items":[` + bothBots + `],"next_cursor":"eyJjIjoiYm90cyJ9"}`
	// twinBots are two bots of one name.
	twinBots = listed{id: firstBotID, name: "billing", agent: "a", first: true}.json() + `,` +
		listed{id: botID, name: "billing", agent: "b"}.json()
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
	if want := `oa channels bots list platform 'Acme Slack' --cursor eyJjIjoiYm90cyJ9`; !strings.Contains(out, want) {
		t.Errorf("output %q, want %q", out, want)
	}
}

// A name the brain gives back is pasted into a shell, so whatever it holds
// stays one word: nothing in it runs.
func TestBotsListQuotesAHostileNameWhole(t *testing.T) {
	routes := botRoutes()
	routes["GET /teams/{id}/channels"] = clitest.Reply{Status: http.StatusOK, Body: strings.Replace(acmeChannels,
		`"name":"Acme Slack"`, `"name":"Acme; rm -rf ~ $(id) 'x'"`, 1)}
	routes["GET /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: http.StatusOK, Body: morePages}
	clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "bots", "list", "platform", "Acme; rm -rf ~ $(id) 'x'")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if want := `oa channels bots list platform 'Acme; rm -rf ~ $(id) '\''x'\''' --cursor`; !strings.Contains(out, want) {
		t.Errorf("output %q, want %q", out, want)
	}
}

// A channel with no bots says so, and is no failure.
func TestBotsListOfNoBotsSaysSo(t *testing.T) {
	routes := botRoutes()
	routes["GET /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: http.StatusOK, Body: `{"items":[]}`}
	clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "bots", "list", "platform", "Acme Slack")
	if err != nil || !strings.Contains(out, "no bots") {
		t.Errorf("list = %v\n%s, want no bots", err, out)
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

// A bot's secret comes only with its credentials, which take the one
// stdin: --secret-stdin is no bot's flag, and a secret file alone is
// refused before anything is read or sent.
func TestBotsASecretComesOnlyWithItsCredentials(t *testing.T) {
	script := clitest.Routes(t, botAddRoutes(http.StatusCreated, addedSlack))
	secret := filepath.Join(t.TempDir(), "s")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"add", "--credential-stdin", "bot_token", "--secret-stdin"}, "unknown flag: --secret-stdin"},
		{[]string{"add", "--secret-file", secret}, "add --credential-stdin"},
		{[]string{"update", "billing", "--secret-file", secret}, "add --credential-stdin"},
		{[]string{"update", "billing", "--name", "x", "--secret-file", secret}, "add --credential-stdin"},
		{[]string{"add", "--credential-stdin", "bot_token", "--secret-file", ""}, "--secret-file needs the path"},
		{[]string{"update", "billing", "--agent", " "}, "--agent cannot be empty"},
	} {
		args := append([]string{"channels", "bots", c.args[0], "platform", "Acme Slack"}, c.args[1:]...)
		if c.args[0] == "add" {
			args = append(args, "--agent", testAgentID)
		}
		_, err := clitest.ExecuteWithStdin(t, commands, "x\n", args...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v = %v, want %q", c.args, err, c.want)
		}
	}
	if n := len(script.All()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

// A name or a place that cannot be is refused before anything is sent.
func TestBotsAddRefusesABlankNameOrAnUnknownPlace(t *testing.T) {
	script := clitest.Routes(t, botAddRoutes(http.StatusCreated, addedSlack))

	for _, flags := range [][]string{{"--name", "  "}, {"--answers-in", "somewhere"}} {
		args := append([]string{"channels", "bots", "add", "platform", "Acme Slack", "--agent", testAgentID}, flags...)
		if _, err := clitest.Execute(t, commands, args...); err == nil {
			t.Errorf("%v was accepted", flags)
		}
	}
	if n := len(script.All()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

// An agent by name is the id sent.
func TestBotsAddTakesTheAgentByName(t *testing.T) {
	routes := botAddRoutes(http.StatusCreated, addedSlack)
	routes["GET /teams/{id}/agents"] = clitest.Reply{Status: http.StatusOK, Body: triageAgents}
	script := clitest.Routes(t, routes)

	if out, err := clitest.Execute(t, commands, "channels", "bots", "add", "platform", "Acme Slack", "--agent", "triage"); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if body := postBody(t, script); body != `{"agent_id":"`+testAgentID+`"}` {
		t.Errorf("body %s, want the agent's id alone", body)
	}
}

// In json the added bot is the document whole, its generated secret, hook
// URL and the brain's warnings fields of it, and no note in it.
func TestBotsAddAsJSONIsTheBotWithItsSecret(t *testing.T) {
	clitest.Routes(t, botAddRoutes(http.StatusCreated, addedTelegram))

	out, err := clitest.ExecuteWithStdin(t, commands, botToken, "channels", "bots", "add", "platform", "Acme Slack",
		"--agent", testAgentID, "--credential-stdin", "bot_token", "-o", "json")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	var b struct {
		SigningSecret string   `json:"signing_secret"`
		HookURL       string   `json:"hook_url"`
		Warnings      []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &b); err != nil || b.SigningSecret != "oawh_SHOWN-ONCE" || b.HookURL == "" ||
		len(b.Warnings) != 1 {
		t.Errorf("json %s: %v", out, err)
	}
}

// A brain from before bots said their provider leaves it out: no hint is
// guessed at, and nothing is printed with a hole where it was.
func TestBotsAddFromABrainThatNamesNoProvider(t *testing.T) {
	added := strings.Replace(addedTelegram, `"provider":"telegram",`, "", 1)
	clitest.Routes(t, botAddRoutes(http.StatusCreated, added))

	out, err := clitest.ExecuteWithStdin(t, commands, botToken, "channels", "bots", "add", "platform", "Acme Slack",
		"--agent", testAgentID, "--credential-stdin", "bot_token")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if !strings.Contains(out, "the platform now sends this bot's messages") || strings.Contains(out, "Point the bot") {
		t.Errorf("output %q", out)
	}
	var b client.AddedBot
	if err := json.Unmarshal([]byte(added), &b); err != nil {
		t.Fatal(err)
	}
	if got := providerAndID(b); got != botID {
		t.Errorf("the added row's provider and id = %q, want the id alone", got)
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

// Another agent by name is its id; an empty word takes the word away.
func TestBotsUpdateTakesAnAgentByNameAndAWordAway(t *testing.T) {
	routes := botUpdateRoutes(addedSlack)
	routes["GET /teams/{id}/agents"] = clitest.Reply{Status: http.StatusOK, Body: triageAgents}
	script := clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "bots", "update", "platform", "Acme Slack", "billing",
		"--agent", "triage", "--trigger-word", "")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	var patched string
	for _, e := range script.All() {
		if e.Method == http.MethodPatch {
			patched = e.Body
		}
	}
	if patched != `{"agent_id":"`+testAgentID+`","trigger_word":""}` {
		t.Errorf("body %s", patched)
	}
	if !strings.Contains(out, "agent billing") || !strings.Contains(out, "no word") {
		t.Errorf("output %q, want the agent and the word gone", out)
	}
}

// A Telegram bot given a new token that the brain could not point here is
// told how, its secret the one it keeps: shown when it was added, never again.
func TestBotsUpdateATelegramTokenNotPointedSaysHow(t *testing.T) {
	updated := strings.Replace(strings.Replace(addedTelegram, `"connected":true`, `"connected":false`, 1),
		`"signing_secret":"oawh_SHOWN-ONCE",`, "", 1)
	clitest.Routes(t, botUpdateRoutes(updated))

	out, err := clitest.ExecuteWithStdin(t, commands, botToken, "channels", "bots", "update", "platform", "Acme Slack", botID,
		"--credential-stdin", "bot_token")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	for _, want := range []string{"setWebhook", "url=https://hooks.example.com/hooks/telegram/" + botID, "<its signing secret>"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want %q", out, want)
		}
	}
	if strings.Contains(out, "shown once") {
		t.Errorf("output %q says a secret is shown", out)
	}
}

// A rename alone says so; a signing secret the brain sends back with any
// change is shown, said to be shown once.
func TestBotsUpdateARenameSaysSo(t *testing.T) {
	clitest.Routes(t, botUpdateRoutes(addedTelegram))

	out, err := clitest.Execute(t, commands, "channels", "bots", "update", "platform", "Acme Slack", "billing", "--name", "billing")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	for _, want := range []string{"renamed", "shown once", "oawh_SHOWN-ONCE"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q, want %q", out, want)
		}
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
		twinBots + `]}`}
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

// In json a removed bot is its ids, nothing made up; by id, the table
// shows the id once.
func TestBotsRemoveAsJSONIsTheBotsIDs(t *testing.T) {
	routes := botRoutes()
	routes["DELETE /teams/{id}/channels/{channelID}/bots/{botID}"] = clitest.Reply{Status: http.StatusNoContent}
	clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "bots", "remove", "platform", "Acme Slack", "billing", "-o", "json")
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 3 || got["id"] != botID ||
		got["channel_id"] != slackChan || got["team_id"] != teamID {
		t.Errorf("json %s: %v", out, err)
	}

	out, err = clitest.Execute(t, commands, "channels", "bots", "remove", "platform", "Acme Slack", botID)
	if err != nil || strings.Count(out, botID) != 1 {
		t.Errorf("remove by id = %v\n%s, want the id once", err, out)
	}
}

// Update and remove refused for want of channel:write say so; a bot not
// there is the brain's 404; a miss and a name two bots share are said
// before anything is changed.
func TestBotsUpdateAndRemoveRefusals(t *testing.T) {
	twins := `{"items":[` + twinBots + `]}`
	for _, c := range []struct {
		name   string
		status int
		list   string
		args   []string
		want   string
	}{
		{"update 403", http.StatusForbidden, twoBots, []string{"update", "billing", "--name", "x"}, "channel:write"},
		{"remove 403", http.StatusForbidden, twoBots, []string{"remove", "billing"}, "channel:write"},
		{"remove 404", http.StatusNotFound, twoBots, []string{"remove", botID}, "not found"},
		{"update miss", http.StatusOK, twoBots, []string{"update", "nobody", "--name", "x"}, `no bot named "nobody"`},
		{"remove twins", http.StatusNoContent, twins, []string{"rm", "billing"}, "pass the id"},
	} {
		t.Run(c.name, func(t *testing.T) {
			routes := botRoutes()
			routes["GET /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{Status: http.StatusOK, Body: c.list}
			body := "not found"
			if c.status == http.StatusForbidden {
				body = "forbidden"
			}
			routes["PATCH /teams/{id}/channels/{channelID}/bots/{botID}"] = clitest.Reply{Status: c.status, Body: body}
			routes["DELETE /teams/{id}/channels/{channelID}/bots/{botID}"] = clitest.Reply{Status: c.status, Body: body}
			script := clitest.Routes(t, routes)

			args := append([]string{"channels", "bots", c.args[0], "platform", "Acme Slack"}, c.args[1:]...)
			_, err := clitest.Execute(t, commands, args...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%v = %v, want %q", c.args, err, c.want)
			}
			if c.status == http.StatusOK || c.status == http.StatusNoContent {
				for _, e := range script.All() {
					if e.Method != http.MethodGet {
						t.Errorf("%s %s sent", e.Method, e.Path)
					}
				}
			}
		})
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

// Add's flags are a new bot's, update's a change's: the agent required on
// one, the word taken away on the other, and no --secret-stdin on either.
func TestBotsAddAndUpdateSayTheirOwnFlags(t *testing.T) {
	for _, c := range []struct {
		cmd, want, not string
	}{
		{"add", "by name or id (required)", "takes it away"},
		{"update", `"" takes it away`, "(required)"},
	} {
		out, err := clitest.Execute(t, commands, "channels", "bots", c.cmd, "--help")
		if err != nil {
			t.Fatalf("%s --help: %v", c.cmd, err)
		}
		if !strings.Contains(out, c.want) || strings.Contains(out, c.not) || strings.Contains(out, "--secret-stdin ") {
			t.Errorf("%s --help:\n%s\nwant %q, not %q", c.cmd, out, c.want, c.not)
		}
	}
}
