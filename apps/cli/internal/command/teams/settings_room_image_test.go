package teams

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

func TestSettingsSetSendsTheRoomImage(t *testing.T) {
	script := settingsRoutes(t, daytonaSaved, http.StatusOK)
	if _, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--room-image", "standard"); err != nil {
		t.Fatal(err)
	}
	s := sandbox(t, put(t, script))
	if s["room_image"] != "standard" || s["provider"] != "daytona" {
		t.Fatalf("sandbox = %v", s)
	}
}

// Left out, the image is not sent, so the brain keeps the stored one.
func TestSettingsSetLeavesTheRoomImageOutUnlessNamed(t *testing.T) {
	script := settingsRoutes(t, daytonaSaved, http.StatusOK)
	if _, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--keep-stopped-hours", "48"); err != nil {
		t.Fatal(err)
	}
	if v, ok := sandbox(t, put(t, script))["room_image"]; ok {
		t.Fatalf("room_image = %v was sent, though no flag named it", v)
	}
}

// A refused image, or standard with too small a workspace, is refused here,
// in the flags' own words, before anything is sent.
func TestSettingsSetRefusesARoomImageItCannotSend(t *testing.T) {
	for want, args := range map[string][]string{
		`--room-image is lite or standard, not "gpu"`: {"--room-image", "gpu"},
		`--room-image is lite or standard, not ""`:    {"--room-image", ""},
		"needs --workspace-memory-mb of at least 768": {
			"--room-image", "standard", "--workspace-memory-mb", "512", "--workspace-cpus", "1", "--workspace-disk-mb", "1024",
		},
	} {
		script := settingsRoutes(t, daytonaSaved, http.StatusOK)
		_, err := clitest.Execute(t, commands, append([]string{"teams", "settings", "set", teamID}, args...)...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: err = %v, want %q", args, err, want)
		}
		if n := script.Calls(http.MethodPut, settingsPath); n != 0 {
			t.Errorf("%v: %d saves sent, want none", args, n)
		}
	}
}

// show names the team's room image.
func TestSettingsShowNamesTheRoomImage(t *testing.T) {
	settingsRoutes(t, strings.Replace(daytonaSaved, `"key_set":true}`, `"key_set":true,"room_image":"standard"}`, 1), http.StatusOK)
	out, err := clitest.Execute(t, commands, "teams", "settings", "show", teamID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "room image") || !strings.Contains(out, "standard") {
		t.Fatalf("show lacks the room image:\n%s", out)
	}
}
