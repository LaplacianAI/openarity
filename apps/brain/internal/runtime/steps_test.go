package runtime

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// withStepsBefore records steps 1 to n as an earlier execution of the
// fixture's run did, and its transcript, so the run resumes. The run must
// have no events yet: their seqs start at 1.
func (f *execFixture) withStepsBefore(t *testing.T, n int) {
	t.Helper()
	for step := 1; step <= n; step++ {
		f.mustExec(t, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, 'step', jsonb_build_object('step', $2::int))`,
			f.run, step)
	}
	f.resumes(t, []agent.Message{userSaid(runInput)})
}

// stepsOf is the steps the fixture's run recorded, in order, and whether
// it was asked to wrap up for its steps.
func (f *execFixture) stepsOf(t *testing.T) (steps []int, wrapped bool) {
	t.Helper()
	for _, e := range f.events(t) {
		switch e.Kind {
		case "step":
			steps = append(steps, payload[stepPayload](t, e).Step)
		case "wrap_up":
			wrapped = wrapped || payload[wrapUpPayload](t, e).Reason == "steps"
		}
	}
	return steps, wrapped
}

// A resumed run numbers its steps on from its last, so a person reading it
// never sees step 1 again.
func TestAResumedRunsStepsGoOnFromItsLast(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("c4", "nosuch", "{}"), answer("done", 1, 1)))
	f.withStepsBefore(t, 3)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if steps, _ := f.stepsOf(t); !slices.Equal(steps, []int{1, 2, 3, 4, 5}) {
		t.Errorf("steps %v, want 4 and 5 after the 3 before", steps)
	}
}

// A run's first execution numbers from 1, as before.
func TestAFreshRunsStepsStartAtOne(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("c1", "nosuch", "{}"), answer("done", 1, 1)))

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if steps, _ := f.stepsOf(t); !slices.Equal(steps, []int{1, 2}) {
		t.Errorf("steps %v, want 1 and 2", steps)
	}
}

// A run resumed at step 18 of its agent's 20 has two left: it is asked to
// wrap up at once, as at step 19 of a run never stopped, and the model is
// asked no more than twice.
func TestARunResumedNearItsLimitWrapsUpAndStopsThere(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("c19", "nosuch", "{}"), callTool("c20", "nosuch", "{}"), callTool("c21", "nosuch", "{}"), answer("done", 1, 1),
	))
	f.mustExec(t, `UPDATE agents SET max_steps = 20 WHERE id = $1`, f.agent)
	f.withStepsBefore(t, 18)

	f.mustExecute(t)

	if n := len(f.model.requests()); n != 2 {
		t.Errorf("the model was asked %d times, want the 2 steps left", n)
	}
	steps, wrapped := f.stepsOf(t)
	if len(steps) != 20 || !slices.Equal(steps[18:], []int{19, 20}) || !wrapped {
		t.Errorf("steps %v, wrapped up %v; want 19 and 20 after the 18, wrapped up", steps, wrapped)
	}
}

// A run resumed at or past its limit still makes the one step its pattern
// starts with, and is asked to wrap up in it, rather than refused.
func TestARunResumedAtItsLimitMakesOneStepAndWrapsUp(t *testing.T) {
	for _, before := range []int{20, 25} {
		t.Run(strconv.Itoa(before), func(t *testing.T) {
			f := newExecFixture(t, newScripted(answer("done with what I have", 1, 1)))
			f.mustExec(t, `UPDATE agents SET max_steps = 20 WHERE id = $1`, f.agent)
			f.withStepsBefore(t, before)

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			if n := len(f.model.requests()); n != 1 {
				t.Errorf("the model was asked %d times, want once", n)
			}
			steps, wrapped := f.stepsOf(t)
			if len(steps) != before+1 || steps[before] != before+1 || !wrapped {
				t.Errorf("steps %v, wrapped up %v; want %d after the %d, wrapped up", steps, wrapped, before+1, before)
			}
		})
	}
}

// A small limit pays for a resume: an agent of 3 steps resumed after 2 has
// one left, is never asked to wrap up (too few steps to ask), and ends at
// its limit, failed, if that step calls a tool.
func TestASmallLimitResumedHasOneStepAndNoWrapUp(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("c3", "nosuch", "{}"), answer("done", 1, 1)))
	f.mustExec(t, `UPDATE agents SET max_steps = 3 WHERE id = $1`, f.agent)
	f.withStepsBefore(t, 2)

	f.mustExecute(t)

	if n := len(f.model.requests()); n != 1 {
		t.Errorf("the model was asked %d times, want once", n)
	}
	steps, wrapped := f.stepsOf(t)
	if !slices.Equal(steps, []int{1, 2, 3}) || wrapped {
		t.Errorf("steps %v, wrapped up %v; want 3 after the 2, never asked to wrap up", steps, wrapped)
	}
	if r := f.row(t); r.Status != "failed" || !strings.Contains(deref(r.Error), "hit MaxSteps") {
		t.Errorf("run %s %q, want failed at its limit", r.Status, deref(r.Error))
	}
}

// A step and a skipped step are numbered on from the steps before; nothing
// else is touched, and a fresh run's, or no lines', are as the SDK gave them.
// This execution's first step is the one after the steps before.
func TestStepsAreNumberedOnFromTheStepsBefore(t *testing.T) {
	t.Parallel()
	on := &softLines{stepsBefore: 3}
	for _, c := range []struct {
		lines *softLines
		in    agent.Event
		want  agent.Event
	}{
		{on, agent.StepEvent{Step: 1}, agent.StepEvent{Step: 4}},
		{on, agent.SkippedEvent{Step: 2, What: "plan"}, agent.SkippedEvent{Step: 5, What: "plan"}},
		{on, agent.TextEvent{Delta: "hi"}, agent.TextEvent{Delta: "hi"}},
		{&softLines{}, agent.StepEvent{Step: 1}, agent.StepEvent{Step: 1}},
		{nil, agent.StepEvent{Step: 1}, agent.StepEvent{Step: 1}},
	} {
		if got := c.lines.numbered(c.in); got != c.want {
			t.Errorf("numbered(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
	for step, first := range map[int]bool{4: true, 1: false, 5: false} {
		on.step = step
		if on.firstStep() != first {
			t.Errorf("step %d after 3: first %v, want %v", step, on.firstStep(), first)
		}
	}
}

// What is left of the limit, and never less than the pattern starts with,
// so a run resumed at or past it still makes the step it is asked to wrap
// up in, and no more.
func TestStepsLeftOfALimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		pattern             agent.PatternName
		limit, before, want int
	}{
		{agent.PatternReAct, 20, 0, 20},
		{agent.PatternReAct, 20, 18, 2},
		{agent.PatternReAct, 20, 20, 1},
		{agent.PatternReAct, 20, 25, 1},
		{agent.PatternPlan, 20, 19, 2},
		{agent.PatternReflection, 20, 19, 3},
		{agent.PatternReWOO, 20, 20, 1},
		// No limit is left as it is, for the SDK to refuse.
		{agent.PatternReAct, 0, 5, 0},
		{agent.PatternPlan, -1, 5, -1},
	} {
		if got := remainingSteps(c.limit, c.before, leastSteps(c.pattern)); got != c.want {
			t.Errorf("%s: remainingSteps(%d, %d) = %d, want %d", c.pattern, c.limit, c.before, got, c.want)
		}
	}
}

// leastSteps is what each pattern the brain runs refuses to start below:
// one step fewer is refused, the least is not.
func TestLeastStepsIsWhatEachPatternStartsWith(t *testing.T) {
	t.Parallel()
	for _, p := range slices.Concat(Patterns(), StreamingPatterns()) {
		least := leastSteps(p.Name())
		for steps, refused := range map[int]bool{least - 1: true, least: false} {
			_, err := p.Run(t.Context(), agent.Input{Model: newScripted(answer("done", 1, 1)), Spec: agent.Spec{MaxSteps: steps}})
			if got := errors.Is(err, agent.ErrNoMaxSteps); got != refused {
				t.Errorf("%s with %d steps: refused %v (%v), want %v", p.Name(), steps, got, err, refused)
			}
		}
	}
}
