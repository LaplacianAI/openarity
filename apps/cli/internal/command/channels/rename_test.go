package channels

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

// --name sends the new name trimmed, and alone, and says the channel was
// renamed under its new name.
func TestUpdateRenamesAChannel(t *testing.T) {
	renamed := `{"id": "` + channelID + `", "team_id": "` + teamID + `", "provider": "custom", "name": "Orders hook"}`
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: renamed}))

	out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--name", "  Orders hook ")
	if err != nil {
		t.Fatalf("channels update --name: %v\n%s", err, out)
	}
	if body := patchBody(t, script); body != `{"name":"Orders hook"}` {
		t.Errorf("sent %s, want the trimmed name alone", body)
	}
	if !strings.Contains(out, "renamed") || !strings.Contains(out, "Orders hook") {
		t.Errorf("output does not say it was renamed, under its new name:\n%s", out)
	}
}

// An empty name is refused before anything is asked of the brain.
func TestUpdateRefusesAnEmptyName(t *testing.T) {
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: updated("")}))

	_, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--name", "  ")
	if err == nil || !strings.Contains(err.Error(), "--name cannot be empty") {
		t.Fatalf("err = %v, want the empty name refused", err)
	}
	if n := len(script.All()); n != 0 {
		t.Errorf("%d requests sent, want none", n)
	}
}

// A name another channel has is the brain's 409, said in its words.
func TestARenameToATakenNameSaysSo(t *testing.T) {
	clitest.Routes(t, updateRoutes(clitest.Reply{
		Status: http.StatusConflict, Body: "a channel with that name already exists", ContentType: "text/plain",
	}))

	_, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--name", "engineering")
	if err == nil || !strings.Contains(err.Error(), "a channel with that name already exists") {
		t.Errorf("err = %v, want the brain's refusal", err)
	}
}

// --name with another change sends both in one request.
func TestUpdateRenamesAlongsideAnotherChange(t *testing.T) {
	renamed := `{"id": "` + channelID + `", "team_id": "` + teamID + `", "provider": "custom", "name": "Orders hook", "reply_mode": "events"}`
	script := clitest.Routes(t, updateRoutes(clitest.Reply{Status: http.StatusOK, Body: renamed}))

	out, err := clitest.Execute(t, commands, "channels", "update", "platform", "support", "--name", "Orders hook", "--reply-mode", "events")
	if err != nil {
		t.Fatalf("channels update --name --reply-mode: %v\n%s", err, out)
	}
	body := patchBody(t, script)
	if !strings.Contains(body, `"name":"Orders hook"`) || !strings.Contains(body, `"reply_mode":"events"`) {
		t.Errorf("sent %s, want the name and the reply mode together", body)
	}
}
