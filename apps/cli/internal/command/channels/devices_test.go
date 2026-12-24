package channels

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	appChan     = "6f0e2a41-4444-4a5b-9c3d-0123456789ab"
	leesMac     = "11111111-5555-4a5b-9c3d-0123456789ab"
	danasPhone  = "22222222-5555-4a5b-9c3d-0123456789ab"
	devicesPath = "/teams/" + teamID + "/channels/" + appChan + "/devices"
	appChannels = `{"items":[{"id":"` + appChan + `","team_id":"` + teamID + `","provider":"device","name":"Openarity app"}]}`
)

// linkedDevice is a computer as the brain lists it, seen so long ago.
func linkedDevice(id, name, owner, platform string, seen time.Duration) string {
	at := time.Now().Add(-seen).UTC().Format(time.RFC3339)
	return `{"id":"` + id + `","name":"` + name + `","platform":"` + platform + `","app_version":"0.1.0",` +
		`"owner":{"user_id":"` + userID + `","name":"` + owner + `","email":null},"status":"linked",` +
		`"linked_at":"2026-08-22T12:00:00Z","last_seen_at":"` + at + `","signed_out_at":null,"signed_out_by":null}`
}

func signedOutDevice(by string) string {
	d := linkedDevice(danasPhone, "Dana's phone", "Dana Kim", "android", time.Hour)
	d = strings.Replace(d, `"status":"linked"`, `"status":"signed_out"`, 1)
	d = strings.Replace(d, `"signed_out_at":null`, `"signed_out_at":"`+time.Now().Add(-2*time.Hour).UTC().Format(time.RFC3339)+`"`, 1)
	return strings.Replace(d, `"signed_out_by":null`, `"signed_out_by":`+by, 1)
}

// deviceRoutes is the team, its app channel by name, and these computers.
func deviceRoutes(devices ...string) map[string]clitest.Reply {
	routes := teamRoute()
	routes["GET /teams/{id}/channels"] = clitest.Reply{Status: http.StatusOK, Body: appChannels}
	routes["GET /teams/{id}/channels/{channelID}/devices"] = clitest.Reply{Status: http.StatusOK, Body: `{"items":[` + strings.Join(devices, ",") + `]}`}
	routes["DELETE /teams/{id}/channels/{channelID}/devices/{deviceID}"] = clitest.Reply{Status: http.StatusNoContent}
	return routes
}

// lookedFor are the queries the list of computers was read with.
func lookedFor(t *testing.T, script *clitest.Transcript) (out []url.Values) {
	t.Helper()
	for _, e := range script.All() {
		if e.Method == http.MethodGet && e.Path == devicesPath {
			q, err := url.ParseQuery(e.Query)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, q)
		}
	}
	return out
}

// A lost computer is found by whose it is and when it was last at work.
func TestDevicesListSaysWhoseEachIsAndWhenItWasSeen(t *testing.T) {
	clitest.Routes(t, deviceRoutes(
		linkedDevice(leesMac, "Lee’s MacBook Pro", "Lee Park", "macos", 34*24*time.Hour+time.Hour), signedOutDevice(`"Asha"`)))

	out, err := clitest.Execute(t, commands, "channels", "devices", "list", "platform", "Openarity app")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i, want := range [][]string{
		{"Lee’s MacBook Pro", "Lee Park", "Mac", "seen 34 days ago", leesMac},
		{"Dana's phone", "Dana Kim", "Android", "signed out 2 hours ago by Asha", danasPhone},
	} {
		for _, w := range want {
			if len(lines) != 2 || !strings.Contains(lines[i], w) {
				t.Errorf("row %d of %q is missing %q", i, out, w)
			}
		}
	}
}

func TestWhenADeviceWasSeenIsSaidAsAPersonSaysIt(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		0: "just now", 59 * time.Second: "just now", -time.Minute: "just now", // a clock a little behind
		time.Minute: "1 minute ago", 59 * time.Minute: "59 minutes ago", time.Hour: "1 hour ago", 23 * time.Hour: "23 hours ago",
		24 * time.Hour: "1 day ago", 34 * 24 * time.Hour: "34 days ago",
	} {
		if got := ago(now, now.Add(-d)); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}

// What is looked for goes to the brain, and is in the command for the next
// page as well: a cursor means something only with the same filters.
func TestDevicesListFiltersAndOffersTheNextPageAsTyped(t *testing.T) {
	routes := deviceRoutes()
	routes["GET /teams/{id}/channels/{channelID}/devices"] = clitest.Reply{
		Status: http.StatusOK, Body: `{"items":[` + linkedDevice(leesMac, "Lee's Mac", "Lee Park", "macos", 0) + `],"next_cursor":"abc"}`,
	}
	script := clitest.Routes(t, routes)

	out, err := clitest.Execute(t, commands, "channels", "devices", "list", "platform", "Openarity app",
		"--search", " lee park ", "--status", "signed-out", "--limit", "5", "--cursor", "xyz")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	q := lookedFor(t, script)
	if len(q) != 1 || q[0].Get("q") != "lee park" || q[0].Get("status") != "signed_out" || q[0].Get("limit") != "5" || q[0].Get("cursor") != "xyz" {
		t.Errorf("asked %v, want the search, the state, the size and the cursor", q)
	}
	if want := "oa channels devices list platform 'Openarity app' --search 'lee park' --status signed-out --cursor abc"; !strings.Contains(out, want) {
		t.Errorf("%q does not offer %q", out, want)
	}
}

func TestDevicesListRefusesAStateThatIsNone(t *testing.T) {
	script := clitest.Routes(t, deviceRoutes())
	_, err := clitest.Execute(t, commands, "channels", "devices", "list", "platform", "Openarity app", "--status", "lost")
	if err == nil || !strings.Contains(err.Error(), "linked or signed-out") || len(script.All()) != 0 {
		t.Errorf("list = %v after %d calls, want it refused before any", err, len(script.All()))
	}
}

func TestDevicesListOfNoneSaysSo(t *testing.T) {
	clitest.Routes(t, deviceRoutes())
	if out, err := clitest.Execute(t, commands, "channels", "devices", "list", "platform", "Openarity app"); err != nil || !strings.Contains(out, "no computers") {
		t.Errorf("list = %v\n%s", err, out)
	}
}

// What the brain sends as null is null to a script too, and not the year 1.
func TestDevicesListAsJSONKeepsWhatIsAbsentAbsent(t *testing.T) {
	clitest.Routes(t, deviceRoutes(linkedDevice(leesMac, "Lee's Mac", "Lee Park", "macos", 0), signedOutDevice("null")))

	out, err := clitest.Execute(t, commands, "channels", "devices", "list", "platform", "Openarity app", "-o", "json")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	var got struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Items) != 2 {
		t.Fatalf("not two computers: %v\n%s", err, out)
	}
	lee, dana := got.Items[0], got.Items[1]
	owner, _ := lee["owner"].(map[string]any)
	if lee["status"] != "linked" || lee["signed_out_at"] != nil || lee["signed_out_by"] != nil || owner["email"] != nil || owner["name"] != "Lee Park" {
		t.Errorf("a linked one is %v", lee)
	}
	if when, _ := dana["signed_out_at"].(string); dana["status"] != "signed_out" || when == "" || dana["signed_out_by"] != nil {
		t.Errorf("one whose owner left the team is %v", dana)
	}
}

// A Mac names itself with a quote that nobody types. What was signed out is
// said as the brain has it, and whose it was: a name may be another person's.
func TestDevicesRemoveFindsAComputerByTheNameAPersonTypes(t *testing.T) {
	for _, typed := range []string{"Lee’s MacBook Pro", "Lee's MacBook Pro", " lee's macbook pro "} {
		script := clitest.Routes(t, deviceRoutes(
			linkedDevice(danasPhone, "Lee’s MacBook Pro (2)", "Lee Park", "macos", 0), linkedDevice(leesMac, "Lee’s MacBook Pro", "Lee Park", "macos", 0)))
		out, err := clitest.Execute(t, commands, "channels", "devices", "remove", "platform", "Openarity app", typed)
		if err != nil || !strings.Contains(out, "signed out") || !strings.Contains(out, "Lee’s MacBook Pro") || !strings.Contains(out, "Lee Park can link it again") {
			t.Fatalf("%q: remove = %v\n%s", typed, err, out)
		}
		if n := script.Calls(http.MethodDelete, devicesPath+"/"+leesMac); n != 1 {
			t.Errorf("%q: signed out %d times, want once", typed, n)
		}
		q := lookedFor(t, script)
		if len(q) != 1 || !strings.EqualFold(q[0].Get("q"), "s MacBook Pro") || !slices.Equal(q[0]["status"], []string{"linked"}) {
			t.Errorf("%q: looked for with %v, want the part with no quote, among the linked", typed, q)
		}
	}
}

// The brain looks for a name by a part of it, and by no more than it takes.
func TestDevicesRemoveLooksForAPartOfTheNameTheBrainTakes(t *testing.T) {
	long := "x" + strings.Repeat("Ж", 120) // two bytes each
	for typed, c := range map[string]struct{ name, part string }{
		`the 14" macbook`: {"The 14” MacBook", "macbook"},
		long:              {long, long[:199]},
		"“work”":          {`\"Work\"`, "work"},
	} {
		script := clitest.Routes(t, deviceRoutes(linkedDevice(leesMac, c.name, "Lee Park", "macos", 0)))
		if out, err := clitest.Execute(t, commands, "channels", "devices", "remove", "platform", "Openarity app", typed); err != nil {
			t.Errorf("%q: remove = %v\n%s", typed, err, out)
		}
		if q := lookedFor(t, script); len(q) != 1 || q[0].Get("q") != c.part {
			t.Errorf("%q: looked for with %v, want %q", typed, q, c.part)
		}
		if n := script.Calls(http.MethodDelete, devicesPath+"/"+leesMac); n != 1 {
			t.Errorf("%q: signed out %d times, want once", typed, n)
		}
	}
}

func TestDevicesRemoveByIDReadsNoList(t *testing.T) {
	script := clitest.Routes(t, deviceRoutes())
	out, err := clitest.Execute(t, commands, "channels", "devices", "rm", "platform", appChan, leesMac, "-o", "json")
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 3 || got["id"] != leesMac || got["channel_id"] != appChan || got["team_id"] != teamID {
		t.Errorf("json %s: %v", out, err)
	}
	if len(lookedFor(t, script)) != 0 || script.Calls(http.MethodDelete, devicesPath+"/"+leesMac) != 1 {
		t.Errorf("calls: %v", script.All())
	}
	if out, err = clitest.Execute(t, commands, "channels", "devices", "rm", "platform", appChan, leesMac); err != nil || !strings.Contains(out, leesMac) || !strings.Contains(out, "its owner can link it again") {
		t.Errorf("remove = %v\n%s", err, out)
	}
}

// Nothing is signed out when it is not clear which, or nobody has it, or the
// brain says no.
func TestDevicesRemoveSignsOutNothingInDoubt(t *testing.T) {
	twin := linkedDevice(danasPhone, "lee's macbook pro", "Dana Kim", "macos", 0)
	one := linkedDevice(leesMac, "Lee’s MacBook Pro", "Lee Park", "macos", 0)
	for name, c := range map[string]struct {
		devices []string
		ref     string
		want    string
	}{
		"two of one name": {[]string{one, twin}, "Lee's MacBook Pro", "2 computers are named"},
		"none":            {[]string{one}, "Lee's Mac", `no computer named "Lee's Mac" linked there`},
		"no name":         {[]string{one}, "  ", "name a computer by name or id"},
	} {
		t.Run(name, func(t *testing.T) {
			script := clitest.Routes(t, deviceRoutes(c.devices...))
			_, err := clitest.Execute(t, commands, "channels", "devices", "remove", "platform", "Openarity app", c.ref)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("remove = %v, want %q", err, c.want)
			}
			if c.ref != "  " && !strings.Contains(err.Error(), "oa channels devices list platform 'Openarity app'") {
				t.Errorf("%v does not say what shows them", err)
			}
			for _, e := range script.All() {
				if e.Method == http.MethodDelete {
					t.Errorf("signed out %s", e.Path)
				}
			}
		})
	}

	routes := deviceRoutes(one)
	routes["DELETE /teams/{id}/channels/{channelID}/devices/{deviceID}"] = clitest.Reply{Status: http.StatusNotFound, Body: "not found", ContentType: "text/plain"}
	clitest.Routes(t, routes)
	if out, err := clitest.Execute(t, commands, "channels", "devices", "remove", "platform", "Openarity app", leesMac); err == nil || strings.Contains(out, "signed out") {
		t.Errorf("not theirs: %v\n%s", err, out)
	}
}

// The app's channel has no platform that sends anything, so nothing says one
// does.
func TestTheAppsChannelSaysWhatComesNext(t *testing.T) {
	routes := teamRoute()
	routes["GET /teams/{id}/channels"] = clitest.Reply{Status: http.StatusOK, Body: appChannels}
	routes["POST /teams/{id}/channels"] = clitest.Reply{
		Status: http.StatusCreated,
		Body:   `{"id":"` + appChan + `","team_id":"` + teamID + `","provider":"device","name":"Openarity app","connected":true}`,
	}
	routes["POST /teams/{id}/channels/{channelID}/bots"] = clitest.Reply{
		Status: http.StatusCreated,
		Body: `{"id":"` + botID + `","channel_id":"` + appChan + `","team_id":"` + teamID + `","provider":"device","name":"coder","agent_id":"` + testAgentID +
			`","agent_name":"coder","answers_in":"everywhere","trigger_word":"Coder","bot_ref":null,"first":false,"created_at":"2026-12-19T09:00:00Z","connected":true}`,
	}
	clitest.Routes(t, routes)
	says := func(want string, args ...string) {
		t.Helper()
		out, err := clitest.Execute(t, commands, append([]string{"channels"}, args...)...)
		if err != nil || !strings.Contains(out, want) || strings.Contains(out, "to the brain") {
			t.Errorf("%v: %v\n%s\nwant %q", args, err, out, want)
		}
	}
	says("People link their own computers to it from the app.", "create", "platform", "Openarity app", "--provider", "device", "--agent", testAgentID)
	says("People call it by its word", "bots", "add", "platform", "Openarity app", "--agent", testAgentID, "--trigger-word", "Coder")

	added := routes["POST /teams/{id}/channels/{channelID}/bots"]
	added.Body = strings.Replace(added.Body, `"trigger_word":"Coder"`, `"trigger_word":null`, 1)
	routes["POST /teams/{id}/channels/{channelID}/bots"] = added
	clitest.Routes(t, routes)
	says("People call it by its agent's name", "bots", "add", "platform", "Openarity app", "--agent", testAgentID)
}
