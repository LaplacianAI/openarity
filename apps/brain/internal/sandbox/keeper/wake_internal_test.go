package keeper

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// downRooms answers every call with err.
type downRooms struct {
	sandbox.Rooms
	err error
}

func (d downRooms) Create(context.Context, sandbox.Spec) (string, error) { return "", d.err }
func (d downRooms) Start(context.Context, string, []string) error        { return d.err }
func (d downRooms) Delete(context.Context, string) error                 { return d.err }

func TestACallThatGotNoAnswerWakesTheMachineAndFailsAsBefore(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err   error
		wakes int
	}{
		"no answer":        {fmt.Errorf("%w: i/o timeout", sandbox.ErrUnavailable), 1},
		"a refusal":        {sandbox.ErrRefused, 0},
		"no room for it":   {sandbox.ErrFull, 0},
		"a room not found": {sandbox.ErrNotFound, 0},
		"it worked":        {nil, 0},
		"another failure":  {errors.New("boom"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			var wakes int
			w := &waking{Rooms: downRooms{err: tc.err}, wake: func() { wakes++ }}

			_, createErr := w.Create(t.Context(), sandbox.Spec{})
			startErr := w.Start(t.Context(), "r", nil)

			if !errors.Is(createErr, tc.err) {
				t.Errorf("Create returned %v, want %v", createErr, tc.err)
			}
			if !errors.Is(startErr, tc.err) {
				t.Errorf("Start returned %v, want %v", startErr, tc.err)
			}
			if want := tc.wakes * 2; wakes != want {
				t.Errorf("woke %d times for two calls, want %d", wakes, want)
			}
		})
	}
}
