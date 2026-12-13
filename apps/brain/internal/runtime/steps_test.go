package runtime

import (
	"errors"
	"slices"
	"testing"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// withStepsBefore records steps 1 to n as an earlier execution of the
// fixture's run did, and its transcript, so the run resumes.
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
	if !slices.Equal(steps[18:], []int{19, 20}) || !wrapped {
		t.Errorf("steps after 18: %v, wrapped up %v; want 19 and 20, wrapped up", steps[18:], wrapped)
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
	} {
		if got := stepsLeftOf(c.limit, c.before, leastSteps(c.pattern)); got != c.want {
			t.Errorf("%s: stepsLeftOf(%d, %d) = %d, want %d", c.pattern, c.limit, c.before, got, c.want)
		}
	}
}

// leastSteps is what each pattern the brain runs refuses to start below:
// one step fewer is refused, the least is not.
func TestLeastStepsIsWhatEachPatternStartsWith(t *testing.T) {
	t.Parallel()
	for _, p := range Patterns() {
		least := leastSteps(p.Name())
		for steps, refused := range map[int]bool{least - 1: true, least: false} {
			_, err := p.Run(t.Context(), agent.Input{Model: newScripted(answer("done", 1, 1)), Spec: agent.Spec{MaxSteps: steps}})
			if got := errors.Is(err, agent.ErrNoMaxSteps); got != refused {
				t.Errorf("%s with %d steps: refused %v (%v), want %v", p.Name(), steps, got, err, refused)
			}
		}
	}
}
