package teams

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const memorySaved = `{"model":{"name":"gpt-5","max_tokens":4096},"judge_model":null,
  "search":{"provider":"none","url":null,"key_set":false},
  "improvement":false,"compaction_messages":100,
  "memory":true,"memory_user":false,"memory_max_chars":500,"memory_always_bytes":2048,"memory_max_per_owner":200,"memory_learn":true,
  "updated_at":"2026-12-05T09:00:00Z"}`

func TestSettingsShowDisplaysMemory(t *testing.T) {
	settingsRoutes(t, memorySaved, http.StatusOK)
	out, err := clitest.Execute(t, commands, "teams", "settings", "show", teamID)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	for _, want := range []string{"memory", "people's own off", "500 characters a memory", "2048 bytes always", "200 an owner", "reads conversations"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestTheMemorySettingsAreSentOnlyWhenGiven(t *testing.T) {
	body, _, err := set(t, memorySaved, "--improvement", "on")
	if err != nil {
		t.Fatal(err)
	}
	for k := range body {
		if strings.HasPrefix(k, "memory") {
			t.Errorf("%s sent without a flag", k)
		}
	}
	body, _, err = set(t, memorySaved, "--memory", "off", "--memory-user", "on", "--memory-max-chars", "800",
		"--memory-always-bytes", "4096", "--memory-max-per-owner", "50", "--memory-learn", "on")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"memory": false, "memory_user": true, "memory_max_chars": float64(800),
		"memory_always_bytes": float64(4096), "memory_max_per_owner": float64(50), "memory_learn": true,
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}
}

func TestTheMemorySettingsOutOfRangeRefuseBeforeSending(t *testing.T) {
	for _, tc := range []struct {
		args []string
		says string
	}{
		{[]string{"--memory", "yes"}, "on or off"},
		{[]string{"--memory-user", "no"}, "on or off"},
		{[]string{"--memory-max-chars", "99"}, "100 to 2000"},
		{[]string{"--memory-max-chars", "2001"}, "100 to 2000"},
		{[]string{"--memory-always-bytes", "511"}, "512 to 8192"},
		{[]string{"--memory-always-bytes", "8193"}, "512 to 8192"},
		{[]string{"--memory-max-per-owner", "9"}, "10 to 1000"},
		{[]string{"--memory-max-per-owner", "1001"}, "10 to 1000"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			script := settingsRoutes(t, memorySaved, http.StatusOK)
			_, err := clitest.Execute(t, commands, append([]string{"teams", "settings", "set", teamID}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("err = %v, want %q", err, tc.says)
			}
			if len(script.All()) != 0 {
				t.Errorf("a refused flag made %d requests", len(script.All()))
			}
		})
	}
}

// The hand-over flags are sent only when given, and checked first.
func TestTheHandoverSettingsAreSentAndChecked(t *testing.T) {
	body, _, err := set(t, memorySaved, "--handovers", "off", "--max-handovers", "8")
	if err != nil {
		t.Fatal(err)
	}
	if body["handovers"] != false || body["max_handovers"] != float64(8) {
		t.Errorf("sent %v, want handovers off and 8", body)
	}
	for _, tc := range []struct {
		args []string
		says string
	}{
		{[]string{"--handovers", "maybe"}, "on or off"},
		{[]string{"--max-handovers", "0"}, "1 to 20"},
		{[]string{"--max-handovers", "21"}, "1 to 20"},
	} {
		script := settingsRoutes(t, memorySaved, http.StatusOK)
		_, err := clitest.Execute(t, commands, append([]string{"teams", "settings", "set", teamID}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.says)
		}
		if len(script.All()) != 0 {
			t.Errorf("%v: a refused flag made %d requests", tc.args, len(script.All()))
		}
	}
}

// Learning is shown off as well as on, and on with memory off says that
// nothing is read.
func TestSettingsShowSaysWhatLearningDoes(t *testing.T) {
	for body, want := range map[string]string{
		strings.Replace(memorySaved, `"memory_learn":true`, `"memory_learn":false`, 1): "learning",
		strings.Replace(memorySaved, `"memory":true`, `"memory":false`, 1):             "nothing is read while memory is off",
	} {
		settingsRoutes(t, body, http.StatusOK)
		out, err := clitest.Execute(t, commands, "teams", "settings", "show", teamID)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("output lacks %q, %v:\n%s", want, err, out)
		}
	}
}
