package cli_test

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/mcpservers"
)

const (
	slowTeam   = "6f1b8f4e-6d2a-4d1e-9a1e-2b8f4e6d2a4d"
	slowServer = "1c0e5b71-8d2c-4b0d-9a11-3f9a41c27e58"
	slowTeams  = `{"items":[{"id":"` + slowTeam + `","name":"platform","role":"admin"}]}`
	slowList   = `{"items":[{"id":"` + slowServer + `","team_id":"` + slowTeam + `","name":"linkedin",
  "command":["uvx","linkedin-api-mcp"],"env":{},"bare":false,
  "created_at":"2026-10-01T00:00:00Z","updated_at":"2026-10-01T00:00:00Z"}]}`
	slowTools = `{"items":[{"name":"search_people","description":"Search people","input_schema":{"type":"object"}}]}`

	// The timeouts the tests shorten to, and a reply slower than the
	// ordinary one and well inside the slow one, with room on each side
	// for a loaded runner under -race.
	testOrdinary = 500 * time.Millisecond
	testSlow     = 10 * time.Second
	testDelay    = 2 * time.Second
)

// A command server's first discovery waits for its sandbox room to start,
// longer than any other request takes. The other commands, and the lookups
// discover makes first, still give up at the ordinary timeout. Not parallel:
// it shortens both timeouts for the package.
func TestDiscoverWaitsForASlowRoomThatAnOrdinaryRequestWouldNot(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	slow := testDelay
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams":                  {Status: http.StatusOK, Body: slowTeams},
		"GET /teams/{id}/mcp-servers": {Status: http.StatusOK, Body: slowList},
		"POST /teams/{id}/mcp-servers/{serverID}/discover": {Status: http.StatusOK, Body: slowTools, Delay: slow},
		"GET /teams/{id}/mcp-servers/{serverID}/tools":     {Status: http.StatusOK, Body: slowTools, Delay: slow},
	})
	commands := []clitest.Build{mcpservers.New}

	out, err := clitest.Execute(t, commands, "mcp-servers", "discover", "platform", "linkedin")
	if err != nil || !strings.Contains(out, "search_people") {
		t.Fatalf("discover gave up on a slow room: %v\n%s", err, out)
	}
	// The same wait on an ordinary command is past its timeout.
	_, err = clitest.Execute(t, commands, "mcp-servers", "tools", "platform", "linkedin")
	if !timedOut(err) {
		t.Fatalf("an ordinary command waited as long as discovery: %v", err)
	}
}

// Finding the server is an ordinary request: a brain slow to list servers is
// not given discovery's wait.
func TestDiscoverLooksTheServerUpWithTheOrdinaryTimeout(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams":                  {Status: http.StatusOK, Body: slowTeams},
		"GET /teams/{id}/mcp-servers": {Status: http.StatusOK, Body: slowList, Delay: testDelay},
		"POST /teams/{id}/mcp-servers/{serverID}/discover": {Status: http.StatusOK, Body: slowTools},
	})
	_, err := clitest.Execute(t, []clitest.Build{mcpservers.New}, "mcp-servers", "discover", "platform", "linkedin")
	if !timedOut(err) {
		t.Fatalf("looking the server up waited as long as discovery: %v", err)
	}
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
