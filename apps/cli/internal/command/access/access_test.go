package access

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	teamID   = "0c2b5f0e-5a39-4a1a-9a53-0a4f6a5f0b11"
	githubID = "7f1f3a3c-8a55-4a5e-8f0a-5f2f5b0c9d21"
	tomID    = "a8d1f6c0-31d5-4f7d-9a3a-2b6f0c1d4e55"

	oneTeam = `{"items":[{"id":"` + teamID + `","name":"northwind","created_at":"2027-01-01T00:00:00Z","updated_at":"2027-01-01T00:00:00Z"}],"next_cursor":null}`
	servers = `{"items":[{"id":"` + githubID + `","team_id":"` + teamID + `","name":"github","url":"https://x.example","env":{},"auth_kind":"static","bare":false,` +
		`"created_at":"2027-01-01T00:00:00Z","updated_at":"2027-01-01T00:00:00Z"}],"next_cursor":null}`
	people = `{"items":[{"user_id":"` + tomID + `","subject":"tom","role":"guest","created_at":"2027-01-01T00:00:00Z"}],"next_cursor":null}`
)

var commands = []clitest.Build{New}

// said is a team with the sandbox for its members, github for them but for
// two tools, and mail for its admins; may is what the person may use.
func said(may string) string {
	return `{"sandbox":"members","may":` + may + `,"servers":[` +
		`{"id":"` + githubID + `","name":"github","used_by":"members","tools":42,"exceptions":[` +
		`{"tool":"list_issues","used_by":"everyone","found":true},{"tool":"merge","used_by":"admins","found":true},{"tool":"gone","used_by":"everyone","found":false}],"secret_also_on":["notes"]},` +
		`{"id":"` + tomID + `","name":"mail","used_by":"admins","tools":5,"exceptions":[],"secret_also_on":["wiki"]},` +
		`{"id":"` + teamID + `","name":"alone","used_by":"admins","tools":1,"exceptions":[],"secret_also_on":[]}]}`
}

func routes(t *testing.T, extra map[string]clitest.Reply) *clitest.Transcript {
	t.Helper()
	r := map[string]clitest.Reply{
		"GET /teams":                  {Status: http.StatusOK, Body: oneTeam},
		"GET /teams/{id}/mcp-servers": {Status: http.StatusOK, Body: servers},
		"GET /teams/{id}/members":     {Status: http.StatusOK, Body: people},
		"GET /teams/{id}/access":      {Status: http.StatusOK, Body: said(`["everyone"]`)},
	}
	for k, v := range extra {
		r[k] = v
	}
	return clitest.Routes(t, r)
}

func row(t *testing.T, out, what string) string {
	t.Helper()
	for l := range strings.Lines(out) {
		if f := strings.Fields(l); len(f) > 0 && f[0] == what {
			return strings.Join(f[1:], " ")
		}
	}
	t.Fatalf("no row for %s:\n%s", what, out)
	return ""
}

func TestWhoCanUseWhatIsATable(t *testing.T) {
	routes(t, nil)
	out, err := clitest.Execute(t, commands, "access", "northwind")
	if err != nil {
		t.Fatal(err)
	}
	for what, want := range map[string]string{"sandbox": "no yes yes -", "github": "no yes yes list_issues: everyone, merge: admins, gone: everyone (not there now)", "mail": "no no yes -"} {
		if got := row(t, out, what); got != want {
			t.Errorf("%s is %q, want %q", what, got, want)
		}
	}
	if !strings.Contains(out, "reach github's account through notes") || !strings.Contains(out, "reach mail's account through wiki") || strings.Contains(out, "reach alone's") {
		t.Errorf("the accounts shared with a wider server, and no other, are not said:\n%s", out)
	}
}

// Many tools set apart are counted after the first few, so a row stays one.
func TestManyToolsSetApartAreCounted(t *testing.T) {
	body := strings.Replace(said(`[]`), `"exceptions":[{`, `"exceptions":[{"tool":"a","used_by":"admins","found":true},{"tool":"b","used_by":"admins","found":true},{`, 1)
	routes(t, map[string]clitest.Reply{"GET /teams/{id}/access": {Status: http.StatusOK, Body: body}})
	out, err := clitest.Execute(t, commands, "access", "northwind")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := row(t, out, "github"), "no yes yes a: admins, b: admins, list_issues: everyone, and 2 more"; got != want {
		t.Errorf("github is %q, want %q", got, want)
	}
}

// Where nobody is there to ask, a piped yes is not one: --yes says it.
func TestOpeningToEveryoneIsNotAskedOfAScript(t *testing.T) {
	for _, what := range [][]string{{"sandbox"}, {"github"}, {"github", "--tool", "merge"}} {
		script := routes(t, nil)
		args := append([]string{"--non-interactive", "access", "set", "northwind", "--to", "everyone"}, what...)
		if _, err := clitest.ExecuteWithStdin(t, commands, "y\n", args...); err == nil || !strings.Contains(err.Error(), "--yes") {
			t.Errorf("%v: %v, want it to name --yes", what, err)
		}
		for _, e := range script.All() {
			if e.Method == http.MethodPut {
				t.Errorf("%v: it was sent", what)
			}
		}
	}
}

// What agents may use for someone names the tools set apart that they do or
// do not have, whichever is the exception, and none its server dropped.
func TestWhatAPersonMayUse(t *testing.T) {
	for may, want := range map[string]map[string]string{
		`["everyone"]`:                    {"sandbox": "no", "github": "only list_issues", "mail": "no"},
		`["everyone","members"]`:          {"sandbox": "yes", "github": "all but merge", "mail": "no"},
		`["everyone","members","admins"]`: {"sandbox": "yes", "github": "yes", "mail": "yes"},
	} {
		script := routes(t, map[string]clitest.Reply{"GET /teams/{id}/access": {Status: http.StatusOK, Body: said(may)}})
		out, err := clitest.Execute(t, commands, "access", "northwind", "--person", "tom")
		if err != nil {
			t.Fatal(err)
		}
		for what, w := range want {
			if got := row(t, out, what); got != w {
				t.Errorf("%s: %s is %q, want %q", may, what, got, w)
			}
		}
		asked := false
		for _, e := range script.All() {
			asked = asked || strings.Contains(e.Query, "user_id="+tomID)
		}
		if !asked {
			t.Error("it was not asked about tom")
		}
	}
}

func TestSettingWhoCanUseSomething(t *testing.T) {
	for name, c := range map[string]struct {
		args       []string
		stdin      string
		path, body string
		says       string
	}{
		"a server":         {[]string{"github", "--to", "admins"}, "", "/servers/" + githubID, `{"used_by":"admins"}`, "Only admins can use github"},
		"the sandbox":      {[]string{"sandbox", "--to", "Members"}, "", "/sandbox", `{"used_by":"members"}`, "Members, approvers and admins can use the sandbox"},
		"a tool":           {[]string{"github", "--tool", "merge", "--to", "admins"}, "", "/servers/" + githubID + "/tools/merge", `{"used_by":"admins"}`, "github's merge"},
		"a tool, back":     {[]string{"github", "--tool", "merge", "--to", "server"}, "", "/servers/" + githubID + "/tools/merge", `{"used_by":null}`, "whoever can use github"},
		"everyone, a yes":  {[]string{"github", "--to", "everyone"}, "y\n", "/servers/" + githubID, `{"used_by":"everyone"}`, "Everyone, guests too"},
		"everyone, --yes":  {[]string{"sandbox", "--to", "everyone", "--yes"}, "", "/sandbox", `{"used_by":"everyone"}`, "Everyone, guests too"},
		"a tool, everyone": {[]string{"github", "--tool", "list", "--to", "everyone"}, "yes\n", "/servers/" + githubID + "/tools/list", `{"used_by":"everyone"}`, "Everyone"},
	} {
		t.Run(name, func(t *testing.T) {
			ok := clitest.Reply{Status: http.StatusOK, Body: said(`["everyone"]`)}
			script := routes(t, map[string]clitest.Reply{
				"PUT /teams/{id}/access/sandbox": ok, "PUT /teams/{id}/access/servers/{serverID}": ok, "PUT /teams/{id}/access/servers/{serverID}/tools/{tool}": ok,
			})
			out, err := clitest.ExecuteWithStdin(t, commands, c.stdin, append([]string{"access", "set", "northwind"}, c.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, c.says) {
				t.Errorf("it says %q, want %q in it", out, c.says)
			}
			if shared := strings.Contains(out, "through notes"); shared != (strings.HasPrefix(c.says, "Only") || strings.Contains(c.path, "/servers/") && c.body != `{"used_by":null}`) {
				t.Errorf("who else reaches the account is said %t: %q", shared, out)
			}
			if strings.Contains(out, "wiki") {
				t.Errorf("another server's account is said: %q", out)
			}
			if n := script.Calls(http.MethodPut, "/teams/"+teamID+"/access"+c.path); n != 1 {
				t.Fatalf("%d calls to %s, in %v", n, c.path, script.All())
			}
			for _, e := range script.All() {
				if e.Method != http.MethodPut {
					continue
				}
				var got, want map[string]any
				if json.Unmarshal([]byte(e.Body), &got) != nil || json.Unmarshal([]byte(c.body), &want) != nil {
					t.Fatalf("sent %s", e.Body)
				}
				if got["used_by"] != want["used_by"] || len(got) != 1 {
					t.Errorf("sent %v, want %v", got, want)
				}
			}
		})
	}
}

// What is not agreed to, or not understood, sends nothing.
func TestNothingIsSetUnasked(t *testing.T) {
	for name, c := range map[string]struct {
		args        []string
		stdin, says string
	}{
		"a no":                {[]string{"sandbox", "--to", "everyone"}, "n\n", "nothing was changed"},
		"no answer":           {[]string{"github", "--to", "everyone"}, "", "nothing was changed"},
		"a tool, no answer":   {[]string{"github", "--tool", "merge", "--to", "everyone"}, "", "nothing was changed"},
		"a level unknown":     {[]string{"github", "--to", "owners"}, "", `"owners"`},
		"a server as itself":  {[]string{"github", "--to", "server"}, "", `"server"`},
		"a tool of a sandbox": {[]string{"sandbox", "--tool", "Bash", "--to", "admins"}, "", "--tool"},
		"no level":            {[]string{"github"}, "", "to"},
	} {
		script := routes(t, nil)
		_, err := clitest.ExecuteWithStdin(t, commands, c.stdin, append([]string{"access", "set", "northwind"}, c.args...)...)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", name, err, c.says)
		}
		for _, e := range script.All() {
			if e.Method == http.MethodPut {
				t.Errorf("%s: it was sent: %+v", name, e)
			}
		}
	}
}

func TestARefusalNamesThePermission(t *testing.T) {
	routes(t, map[string]clitest.Reply{"PUT /teams/{id}/access/sandbox": {Status: http.StatusForbidden, Body: "no"}})
	_, err := clitest.Execute(t, commands, "access", "set", "northwind", "sandbox", "--to", "admins")
	if err == nil || !strings.Contains(err.Error(), settingsPermission) {
		t.Errorf("err = %v", err)
	}
}
