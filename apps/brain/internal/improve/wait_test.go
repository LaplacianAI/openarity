package improve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

func TestAModelAskingToBeLeftIsWaitedAsItAsked(t *testing.T) {
	limited := func(status int, after time.Duration) error {
		return fmt.Errorf("running pass p: step 1: %w", &agent.ModelError{Status: status, Code: "model_cooldown", RetryAfter: after})
	}
	for _, tc := range []struct {
		name string
		err  error
		wait time.Duration
		ok   bool
	}{
		{"as asked", limited(http.StatusTooManyRequests, 78*time.Second), 78 * time.Second, true},
		{"unsaid", limited(http.StatusTooManyRequests, 0), waitUnsaid, true},
		{"unavailable", limited(http.StatusServiceUnavailable, 30*time.Second), 30 * time.Second, true},
		{"too short", limited(http.StatusTooManyRequests, time.Second), waitLeast, true},
		{"too long", limited(http.StatusTooManyRequests, time.Hour), waitMost, true},
		{"a server error", limited(http.StatusInternalServerError, 78*time.Second), 0, false},
		{"refused", limited(http.StatusUnauthorized, 0), 0, false},
		{"not the model's", errors.New("429 in a message"), 0, false},
		{"none", nil, 0, false},
	} {
		if d, ok := waitFor(tc.err); d != tc.wait || ok != tc.ok {
			t.Errorf("%s: waits %s, %v; want %s, %v", tc.name, d, ok, tc.wait, tc.ok)
		}
	}
}

// waits runs waitingOut over answers, one a try, recording each try
// and each wait.
type waits struct {
	answers  []error
	tries    int
	slept    []time.Duration
	sleepErr error
}

func (w *waits) run(t *testing.T) error {
	t.Helper()
	run := func(try func(context.Context) (time.Duration, error)) (time.Duration, error) { return try(t.Context()) }
	sleep := func(d time.Duration) error {
		w.slept = append(w.slept, d)
		return w.sleepErr
	}
	return waitingOut(run, sleep, slog.New(slog.NewTextHandler(io.Discard, nil)), "check", func(context.Context) error {
		w.tries++
		if w.tries > len(w.answers) {
			return nil
		}
		return w.answers[w.tries-1]
	})
}

func TestARateLimitedStepIsWaitedOutAndTriedAgain(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests, RetryAfter: 78 * time.Second}
	w := &waits{answers: []error{cooling, fmt.Errorf("asking m: %w", cooling)}}
	if err := w.run(t); err != nil || w.tries != 3 || !slices.Equal(w.slept, []time.Duration{78 * time.Second, 78 * time.Second}) {
		t.Errorf("err %v, %d tries, slept %v: want two waits of 78s, then the third try", err, w.tries, w.slept)
	}
}

func TestAnotherErrorIsTheStepsWithNoWait(t *testing.T) {
	failed := &agent.ModelError{Status: http.StatusInternalServerError}
	w := &waits{answers: []error{failed}}
	if err := w.run(t); !errors.Is(err, failed) || w.tries != 1 || len(w.slept) != 0 {
		t.Errorf("err %v, %d tries, slept %v: want the error, once, no wait", err, w.tries, w.slept)
	}
}

// The waiting is bounded: once it is spent, the model's answer is the
// step's error, for its retries and give-up to take as before.
func TestTheWaitingEndsAndTheModelsErrorIsReturned(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests, RetryAfter: 8 * time.Minute}
	w := &waits{answers: slices.Repeat([]error{cooling}, 10)}
	err := w.run(t)
	var total time.Duration
	for _, d := range w.slept {
		total += d
	}
	if !errors.Is(err, cooling) || total > waitingMost || len(w.slept) != 3 || w.tries != 4 {
		t.Errorf("err %v, %d tries, slept %v (%s): want three waits of 8m, then the error", err, w.tries, w.slept, total)
	}
}

// A wait cut short, the worker shutting down, ends the step with no more
// tries: recovery resumes the workflow.
func TestAWaitCutShortEndsTheStep(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests}
	w := &waits{answers: []error{cooling}, sleepErr: context.Canceled}
	if err := w.run(t); !errors.Is(err, context.Canceled) || w.tries != 1 {
		t.Errorf("err %v, %d tries: want the cancel, after one try", err, w.tries)
	}
}

// A workflow resumed after a restart reads a try's recorded wait back
// rather than trying again: the wait is the step's value, not its error,
// which a recording would keep only as text.
func TestARecordedWaitIsReadBackNotTriedAgain(t *testing.T) {
	recorded := []time.Duration{90 * time.Second}
	tries := 0
	run := func(try func(context.Context) (time.Duration, error)) (time.Duration, error) {
		if len(recorded) > 0 {
			d := recorded[0]
			recorded = recorded[1:]
			return d, nil
		}
		return try(t.Context())
	}
	var slept []time.Duration
	err := waitingOut(run, func(d time.Duration) error { slept = append(slept, d); return nil },
		slog.New(slog.NewTextHandler(io.Discard, nil)), "run", func(context.Context) error { tries++; return nil })
	if err != nil || tries != 1 || !slices.Equal(slept, []time.Duration{90 * time.Second}) {
		t.Errorf("err %v, %d tries, slept %v", err, tries, slept)
	}
}
