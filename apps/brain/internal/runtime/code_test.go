package runtime

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// An agent in code mode is built with its limits and the tools kept beside
// run_code; one with it off has none; and on a worker with no sandbox the
// run is refused, saying why.
func TestAnAgentInCodeModeIsBuiltWithItsLimits(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		code   bool
		memory int64
		err    error
	}{
		{"off", false, 256 << 20, nil},
		{"on", true, 256 << 20, nil},
		{"on, with no sandbox", true, 0, errNoCodeSandbox},
		{"off, with no sandbox", false, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture()
			f.agent.Code = tc.code
			f.store.agents[f.agent.ID] = f.agent
			built, err := f.builder.WithCode(tc.memory).Build(t.Context(), f.run, &noSession{}, Lineage{})
			if !errors.Is(err, tc.err) {
				t.Fatalf("Build: %v, want %v", err, tc.err)
			}
			if err != nil {
				return
			}
			code := built.Spec.Code
			if !tc.code {
				if code != nil {
					t.Errorf("code mode off built %+v", code)
				}
				return
			}
			if code == nil {
				t.Fatal("code mode on built no code mode")
			}
			l := code.Limits
			if l.Memory != tc.memory || l.Compute != 10*time.Second || l.Wall != 5*time.Minute || l.Output != 16<<10 ||
				l.Bridge != 1<<20 || l.CallsPerCell != 50 || l.CallsPerRun != 500 || l.Source != 32<<10 {
				t.Errorf("limits = %+v", l)
			}
			for _, name := range []string{
				DelegateToolName, ReplyToolName, AskToolName, SendFileToolName, HistoryToolName,
				AttachmentsToolName, ReadAttachmentToolName, PlanToolName, BrowserScreenshotToolName, GraphToolName,
				ShowToolName, RememberToolName,
			} {
				if !slices.Contains(code.Direct, name) {
					t.Errorf("%s is not kept beside run_code", name)
				}
			}
		})
	}
}

// A script's calls are inside its run_code call: only that is busy.
func TestAScriptsCallsAreNotBusyOnTheirOwn(t *testing.T) {
	t.Parallel()

	b := newBusyCalls(time.Now)
	b.track(agent.ToolCallEvent{ID: "c1#1", Name: "crm", ParentID: "c1"})
	if _, busy := b.oldest(); busy {
		t.Error("a script's call was counted as busy on its own")
	}
	b.track(agent.ToolCallEvent{ID: "c1", Name: agent.RunCodeToolName})
	if _, busy := b.oldest(); !busy {
		t.Error("the run_code call was not busy")
	}
}
