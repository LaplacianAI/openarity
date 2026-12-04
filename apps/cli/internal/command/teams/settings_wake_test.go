package teams

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const wakeURL = "https://api.instabox.sh/v1/machines/m_abc/wake"

const sandboxdSaved = `{"model":null,
  "search":{"provider":"none","url":null,"key_set":false},
  "sandbox":{"provider":"sandboxd","url":"http://100.64.0.1:9090","key_set":true,
             "wake":{"url":"` + wakeURL + `","key_set":true}},
  "improvement":false,"compaction_messages":100,"updated_at":"2026-12-04T09:00:00Z"}`

const sandboxdNoWake = `{"model":null,
  "search":{"provider":"none","url":null,"key_set":false},
  "sandbox":{"provider":"sandboxd","url":"http://100.64.0.1:9090","key_set":true},
  "improvement":false,"compaction_messages":100,"updated_at":"2026-12-04T09:00:00Z"}`

func TestSettingsSetSendsTheWakeURLAndItsKeyFromStdin(t *testing.T) {
	script := settingsRoutes(t, sandboxdNoWake, http.StatusOK)

	if _, err := clitest.ExecuteWithStdin(t, commands, "ibk_secret\n", "teams", "settings", "set", teamID,
		"--sandbox-wake-url", wakeURL, "--sandbox-wake-key-stdin"); err != nil {
		t.Fatalf("teams settings set: %v", err)
	}
	body := put(t, script)
	s := sandbox(t, body)
	w, ok := s["wake"].(map[string]any)
	if !ok || w["url"] != wakeURL || w["api_key"] != "ibk_secret" {
		t.Errorf("wake = %v, want the URL and the piped key", s["wake"])
	}
	if s["api_key"] != nil {
		t.Errorf("the wake key was sent as the sandbox token: %v", s)
	}
}

// A key alone rotates the key for the URL already stored.
func TestAWakeKeyAloneIsForTheStoredURL(t *testing.T) {
	script := settingsRoutes(t, sandboxdSaved, http.StatusOK)

	if _, err := clitest.ExecuteWithStdin(t, commands, "ibk_new\n", "teams", "settings", "set", teamID,
		"--sandbox-wake-key-stdin"); err != nil {
		t.Fatalf("teams settings set: %v", err)
	}
	w, _ := sandbox(t, put(t, script))["wake"].(map[string]any)
	if w["url"] != wakeURL || w["api_key"] != "ibk_new" {
		t.Errorf("wake = %v", w)
	}
}

func TestAWakeKeyWithNoURLToGiveItToIsRefused(t *testing.T) {
	settingsRoutes(t, sandboxdNoWake, http.StatusOK)

	_, err := clitest.ExecuteWithStdin(t, commands, "ibk\n", "teams", "settings", "set", teamID,
		"--sandbox-wake-key-stdin")
	if err == nil || !strings.Contains(err.Error(), "--sandbox-wake-url") {
		t.Fatalf("err = %v, want it to name --sandbox-wake-url", err)
	}
}

func TestNoSandboxWakeSendsNull(t *testing.T) {
	script := settingsRoutes(t, sandboxdSaved, http.StatusOK)

	if _, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--no-sandbox-wake"); err != nil {
		t.Fatalf("teams settings set: %v", err)
	}
	s := sandbox(t, put(t, script))
	if v, ok := s["wake"]; !ok || v != nil {
		t.Errorf("wake = %v (present %v), want an explicit null", v, ok)
	}
}

// Left out, the brain keeps the stored wake, key and all.
func TestOtherSandboxFlagsLeaveTheWakeOut(t *testing.T) {
	script := settingsRoutes(t, sandboxdSaved, http.StatusOK)

	if _, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--keep-stopped-hours", "48"); err != nil {
		t.Fatalf("teams settings set: %v", err)
	}
	if v, ok := sandbox(t, put(t, script))["wake"]; ok {
		t.Errorf("sent wake %v, want it left out", v)
	}
}

func TestWakeFlagsContradictAndNeedAURL(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		stdin string
		says  string
	}{
		"clear and set": {[]string{"--no-sandbox-wake", "--sandbox-wake-url", wakeURL}, "", "cannot be combined"},
		"clear and key": {[]string{"--no-sandbox-wake", "--sandbox-wake-key-stdin"}, "k\n", "cannot be combined"},
		"an empty URL":  {[]string{"--sandbox-wake-url", " "}, "", "takes a URL"},
		"two keys":      {[]string{"--sandbox-wake-key-stdin", "--sandbox-key-stdin"}, "k\n", "stdin holds one key"},
	} {
		t.Run(name, func(t *testing.T) {
			settingsRoutes(t, sandboxdSaved, http.StatusOK)
			args := append([]string{"teams", "settings", "set", teamID}, tc.args...)
			_, err := clitest.ExecuteWithStdin(t, commands, tc.stdin, args...)
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("err = %v, want it to say %q", err, tc.says)
			}
		})
	}
}

func TestSettingsShowNamesTheWake(t *testing.T) {
	for name, tc := range map[string]struct {
		saved string
		wants []string
	}{
		"set":     {sandboxdSaved, []string{"wake url", wakeURL, "wake key"}},
		"not set": {sandboxdNoWake, []string{"wake url", "not set"}},
		"daytona": {daytonaSaved, nil},
	} {
		t.Run(name, func(t *testing.T) {
			settingsRoutes(t, tc.saved, http.StatusOK)
			out, err := clitest.Execute(t, commands, "teams", "settings", "show", teamID)
			if err != nil {
				t.Fatalf("teams settings show: %v", err)
			}
			for _, want := range tc.wants {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q:\n%s", want, out)
				}
			}
			if tc.wants == nil && strings.Contains(out, "wake") {
				t.Errorf("a provider with no wake printed one:\n%s", out)
			}
			if strings.Contains(out, "ibk_") {
				t.Errorf("a key reached the output:\n%s", out)
			}
		})
	}
}
