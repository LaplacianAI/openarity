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
	quota := func(code string) error {
		return &agent.ModelError{Status: http.StatusTooManyRequests, Code: code, RetryAfter: time.Minute}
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
		{"least, exactly", limited(http.StatusTooManyRequests, waitLeast), waitLeast, true},
		{"most, exactly", limited(http.StatusTooManyRequests, waitMost), waitMost, true},
		{"unavailable, unsaid", limited(http.StatusServiceUnavailable, 0), waitUnsaid, true},
		{"joined", errors.Join(errors.New("closing"), limited(http.StatusTooManyRequests, 30*time.Second)), 30 * time.Second, true},
		{"out of quota", quota("insufficient_quota"), 0, false},
		{"billing off", quota("billing_not_active"), 0, false},
		{"billing limit", quota("billing_hard_limit_reached"), 0, false},
		{"a server error", limited(http.StatusInternalServerError, 78*time.Second), 0, false},
		{"a gateway timeout", limited(http.StatusGatewayTimeout, 0), 0, false},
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
	// sleepErrs, when set, are the sleeps' answers in turn, in place of
	// sleepErr.
	sleepErrs []error
}

func (w *waits) run(t *testing.T) error {
	t.Helper()
	run := func(try func(context.Context) (time.Duration, error)) (time.Duration, error) { return try(t.Context()) }
	sleep := func(d time.Duration) error {
		w.slept = append(w.slept, d)
		if n := len(w.slept); n <= len(w.sleepErrs) {
			return w.sleepErrs[n-1]
		}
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

// The waiting may spend exactly waitingMost: six waits of five minutes, and
// the seventh ask is the step's error.
func TestTheWaitingMaySpendItAllAndNoMore(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests, RetryAfter: 5 * time.Minute}
	w := &waits{answers: slices.Repeat([]error{cooling}, 10)}
	if err := w.run(t); !errors.Is(err, cooling) || len(w.slept) != 6 || w.tries != 7 {
		t.Errorf("err %v, %d tries, slept %v: want six waits, then the error", err, w.tries, w.slept)
	}
}

// A wait the store failed to keep is counted as waited, and the step is
// tried again rather than failed: the store's blip is not the model's.
func TestAWaitTheStoreLostTriesAgain(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests}
	w := &waits{answers: []error{cooling}, sleepErr: errors.New("connection reset")}
	if err := w.run(t); err != nil || w.tries != 2 {
		t.Errorf("err %v, %d tries: want a second try that answers", err, w.tries)
	}
}

// A wait the store keeps failing to keep ends the step after sleepFailures
// in a row, rather than asking the model again and again with no pause.
func TestWaitsTheStoreKeepsLosingEndTheStep(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests}
	lost := errors.New("connection reset")
	w := &waits{answers: slices.Repeat([]error{cooling}, 100), sleepErr: lost}
	if err := w.run(t); !errors.Is(err, lost) || w.tries != sleepFailures {
		t.Errorf("err %v, %d tries: want the store's error after %d", err, w.tries, sleepFailures)
	}
}

// Only failures in a row end the step: a wait kept between them starts the
// count again.
func TestAWaitKeptStartsTheFailuresAgain(t *testing.T) {
	cooling := &agent.ModelError{Status: http.StatusTooManyRequests}
	lost := errors.New("connection reset")
	w := &waits{
		answers:   slices.Repeat([]error{cooling}, 6),
		sleepErrs: []error{lost, lost, nil, lost, lost, nil},
	}
	if err := w.run(t); err != nil || w.tries != 7 {
		t.Errorf("err %v, %d tries: want every try made, never three failures in a row", err, w.tries)
	}
}

// A check or digest retries a short ask within its step, and leaves a
// cooldown longer than its retries for the next hour.
func TestACheckRetriesAShortAskAndLeavesALongOne(t *testing.T) {
	limited := func(after time.Duration) error {
		return &agent.ModelError{Status: http.StatusTooManyRequests, RetryAfter: after}
	}
	for _, tc := range []struct {
		name  string
		err   error
		retry bool
	}{
		{"a second", limited(time.Second), true},
		{"as long as the retries", limited(retryLongest), true},
		{"unsaid", limited(0), true},
		{"a one-off 503", &agent.ModelError{Status: http.StatusServiceUnavailable, RetryAfter: 10 * time.Second}, true},
		{"longer than the retries", limited(retryLongest + time.Second), false},
		{"a cooldown of minutes", limited(4 * time.Minute), false},
		{"out of quota", &agent.ModelError{Status: http.StatusTooManyRequests, Code: "insufficient_quota"}, true},
		{"a server error", errors.New("500"), true},
		{"the worker stopping", fmt.Errorf("asking: %w", context.Canceled), false},
	} {
		if got := retryable(tc.err); got != tc.retry {
			t.Errorf("%s: retried %v, want %v", tc.name, got, tc.retry)
		}
	}
}

// A pass waiting is never taken as lost: one wait leaves half of passAlive
// for the model call around it.
func TestAWaitLeavesRoomUnderPassAlive(t *testing.T) {
	if waitMost*2 > passAlive {
		t.Errorf("waitMost %s is over half of passAlive %s", waitMost, passAlive)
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
