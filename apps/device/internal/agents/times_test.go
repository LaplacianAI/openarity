package agents

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// What is to begin here at a time, and what is looked for here, as the server has it: what is paused has no next
// time. A time that came and a find go out with the leave to work this computer, also with no window.
func TestWhatIsToBeginHere(t *testing.T) {
	t.Parallel()

	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	b := newBrain(t,
		says(200, `{"items":[{"id":"s/1","name":"Mail","agent":"Max","next_at":"2027-01-02T09:00:00Z","paused":false},{"id":"s2","name":"Old","agent":"Max","next_at":null,"paused":true}]}`),
		says(200, `{"run_id":"r","outcome":"started"}`),
		says(200, `{"outcome":"missed"}`),
		says(200, `{"items":[{"id":"w/1","name":"Export","agent":"Max","source":"window","place":"Editor","objective":"Tell me.","every_seconds":60,"once":true,"paused":false,"paused_reason":null,"ready_at":null}]}`),
		says(200, `{"outcome":"held"}`),
		says(409, "this watcher does not look any more"),
	)
	c := b.client()
	list, err := c.Schedules(t.Context())
	if err != nil || len(list) != 2 || !list[0].Next.Equal(at) || list[0].Paused || !list[1].Next.IsZero() || !list[1].Paused {
		t.Errorf("to begin here: %+v, %v", list, err)
	}
	if got, err := c.ItIsTime(t.Context(), "s/1", Due{For: at, Computer: &Computer{}}); err != nil || got != (Begun{Run: "r", Outcome: "started"}) {
		t.Errorf("it is time: %+v, %v", got, err)
	}
	if got, err := c.ItIsTime(t.Context(), "s/1", Due{For: at, Skip: true}); err != nil || got.Run != "" {
		t.Errorf("not this time: %+v, %v", got, err)
	}
	looks, err := c.Watchers(t.Context())
	if err != nil || len(looks) != 1 || looks[0] != (Watcher{ID: "w/1", Name: "Export", Agent: "Max", Source: "window", Place: "Editor", Objective: "Tell me.", Every: 60, Once: true}) {
		t.Errorf("to look for: %+v, %v", looks, err)
	}
	f := Find{Key: "k", What: "New there: “Export finished”"}
	if got, err := c.ItFound(t.Context(), "w/1", f); err != nil || got.Outcome != Held {
		t.Errorf("it found something: %+v, %v", got, err)
	}
	no := new(RefusedError)
	if _, err := c.ItFound(t.Context(), "w/1", f); !errors.As(err, &no) || no.Status != 409 {
		t.Errorf("one that does not look any more: %v", err)
	}
	seen := b.seen()
	for i, want := range []string{
		"GET /device/schedules map[]",
		"POST /device/schedules/s/1/due map[computer:map[] for:2027-01-02T09:00:00Z]",
		"POST /device/schedules/s/1/due map[for:2027-01-02T09:00:00Z skip:true]",
		"GET /device/watchers map[]",
		"POST /device/watchers/w/1/found map[computer:map[] key:k what:New there: “Export finished”]",
	} {
		if got := fmt.Sprint(seen[i].what, " ", seen[i].body); got != want {
			t.Errorf("asked with %s, want %s", got, want)
		}
	}
}
