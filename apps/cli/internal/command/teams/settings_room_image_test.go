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
	s := sandbox(t, put(t, script))
	for _, field := range []string{"room_image", "own_image"} {
		if v, ok := s[field]; ok {
			t.Fatalf("%s = %v was sent, though no flag named it", field, v)
		}
	}
}

// An own image is sent with its reference, trimmed; the reference alone
// says own too, so a team moving to a new tag names only the tag.
func TestSettingsSetSendsAnOwnImage(t *testing.T) {
	for _, args := range [][]string{
		{"--room-image", "own", "--own-image", " ghcr.io/acme/room:1 "},
		{"--own-image", "ghcr.io/acme/room:1"},
	} {
		script := settingsRoutes(t, daytonaSaved, http.StatusOK)
		if _, err := clitest.Execute(t, commands, append([]string{"teams", "settings", "set", teamID}, args...)...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		s := sandbox(t, put(t, script))
		if s["room_image"] != "own" || s["own_image"] != "ghcr.io/acme/room:1" || s["provider"] != "daytona" {
			t.Errorf("%v: sandbox = %v", args, s)
		}
	}
}

// A refused image, or standard with too small a workspace, is refused here,
// in the flags' own words, before anything is sent.
func TestSettingsSetRefusesARoomImageItCannotSend(t *testing.T) {
	for want, args := range map[string][]string{
		`--room-image is lite, standard or own, not "gpu"`: {"--room-image", "gpu"},
		`--room-image is lite, standard or own, not ""`:    {"--room-image", ""},
		"--room-image own needs --own-image":               {"--room-image", "own"},
		"--own-image takes an image's reference":           {"--own-image", "  "},
		"--own-image is for --room-image own; --room-image lite leaves": {
			"--room-image", "lite", "--own-image", "ghcr.io/acme/room:1",
		},
		"--own-image cannot be used with --e2b-template": {
			"--own-image", "ghcr.io/acme/room:1", "--e2b-template", "acme/ours",
		},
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

// show names an own image's reference, and no reference for one of ours.
func TestSettingsShowNamesAnOwnImage(t *testing.T) {
	settingsRoutes(t, strings.Replace(daytonaSaved, `"key_set":true}`,
		`"key_set":true,"room_image":"own","own_image":"ghcr.io/acme/room:1"}`, 1), http.StatusOK)
	out, err := clitest.Execute(t, commands, "teams", "settings", "show", teamID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "own image") || !strings.Contains(out, "ghcr.io/acme/room:1") {
		t.Fatalf("show lacks the own image:\n%s", out)
	}

	settingsRoutes(t, strings.Replace(daytonaSaved, `"key_set":true}`, `"key_set":true,"room_image":"lite"}`, 1), http.StatusOK)
	if out, err = clitest.Execute(t, commands, "teams", "settings", "show", teamID); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "own image") {
		t.Fatalf("show names an own image for lite:\n%s", out)
	}
}
