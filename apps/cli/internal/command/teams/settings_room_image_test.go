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
	for _, tc := range []struct {
		name, saved, want string
		args              []string
	}{
		{"unknown image", daytonaSaved, `--room-image is lite, standard or own, not "gpu"`, []string{"--room-image", "gpu"}},
		{"empty image", daytonaSaved, `--room-image is lite, standard or own, not ""`, []string{"--room-image", ""}},
		{"own with no reference sent or stored", daytonaSaved, "--room-image own needs --own-image", []string{"--room-image", "own"}},
		{"empty reference", daytonaSaved, "--own-image takes an image's reference", []string{"--own-image", "  "}},
		{
			"reference beside lite", daytonaSaved, "--own-image is for --room-image own; --room-image lite leaves",
			[]string{"--room-image", "lite", "--own-image", "ghcr.io/acme/room:1"},
		},
		{
			"reference beside a template", daytonaSaved, "--own-image cannot be used with --e2b-template",
			[]string{"--own-image", "ghcr.io/acme/room:1", "--e2b-template", "acme/ours"},
		},
		{
			"reference while a template is stored", e2bSaved, `the e2b template "acme/openarity-sandbox": add --no-e2b-template`,
			[]string{"--own-image", "ghcr.io/acme/room:1"},
		},
		{
			"template while an own image is stored", ownSaved, "add --room-image lite or standard",
			[]string{"--e2b-template", "acme/ours"},
		},
		{
			"template beside own, its reference stored", ownSaved, "--e2b-template cannot be used with --room-image own",
			[]string{"--room-image", "own", "--e2b-template", "acme/ours"},
		},
		{
			"template beside own, no reference stored", daytonaSaved, "--e2b-template cannot be used with --room-image own",
			[]string{"--room-image", "own", "--e2b-template", "acme/ours"},
		},
		{
			"standard under its memory", daytonaSaved, "needs --workspace-memory-mb of at least 768",
			[]string{"--room-image", "standard", "--workspace-memory-mb", "512", "--workspace-cpus", "1", "--workspace-disk-mb", "1024"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := settingsRoutes(t, tc.saved, http.StatusOK)
			_, err := clitest.Execute(t, commands, append([]string{"teams", "settings", "set", teamID}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			if n := script.Calls(http.MethodPut, settingsPath); n != 0 {
				t.Errorf("%d saves sent, want none", n)
			}
		})
	}
}

// What the stored settings allow is sent: a template cleared for an own
// image, an own image left for one of ours with a template, and own named
// again for a team that has its reference stored, which the brain keeps.
func TestSettingsSetSendsWhatTheStoredSettingsAllow(t *testing.T) {
	for _, tc := range []struct {
		name, saved string
		args        []string
		want        map[string]any
		absent      []string
	}{
		{
			"template cleared for an own image", e2bSaved,
			[]string{"--own-image", "ghcr.io/acme/room:1", "--no-e2b-template"},
			map[string]any{"room_image": "own", "own_image": "ghcr.io/acme/room:1"},
			[]string{"template"},
		},
		{
			"own left for lite with a template", ownE2BSaved,
			[]string{"--room-image", "lite", "--e2b-template", "acme/ours"},
			map[string]any{"room_image": "lite", "template": "acme/ours"},
			[]string{"own_image"},
		},
		{
			"own named again with its reference stored", ownSaved,
			[]string{"--room-image", "own"},
			map[string]any{"room_image": "own"},
			[]string{"own_image"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := settingsRoutes(t, tc.saved, http.StatusOK)
			if _, err := clitest.Execute(t, commands, append([]string{"teams", "settings", "set", teamID}, tc.args...)...); err != nil {
				t.Fatal(err)
			}
			s := sandbox(t, put(t, script))
			for k, v := range tc.want {
				if s[k] != v {
					t.Errorf("%s = %v, want %v; sandbox = %v", k, s[k], v, s)
				}
			}
			for _, k := range tc.absent {
				if v, ok := s[k]; ok && v != nil {
					t.Errorf("%s = %v was sent", k, v)
				}
			}
		})
	}
}

const ownSaved = `{"model":null,
  "search":{"provider":"none","url":null,"key_set":false},
  "sandbox":{"provider":"daytona","url":"https://daytona.example","key_set":true,"room_image":"own","own_image":"ghcr.io/acme/room:1"},
  "improvement":false,"compaction_messages":100,"updated_at":"2026-11-18T09:00:00Z"}`

const ownE2BSaved = `{"model":null,
  "search":{"provider":"none","url":null,"key_set":false},
  "sandbox":{"provider":"e2b","url":null,"key_set":true,"room_image":"own","own_image":"ghcr.io/acme/room:1"},
  "improvement":false,"compaction_messages":100,"updated_at":"2026-11-18T09:00:00Z"}`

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
