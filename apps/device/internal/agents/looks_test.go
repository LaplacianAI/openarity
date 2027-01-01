package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// A step and a look are what an event asks of a computer, and nothing else is.
func TestWhatAnEventAsksOfAComputer(t *testing.T) {
	t.Parallel()

	device := func(value string) stream.Event {
		return stream.Custom{Name: "device", Value: json.RawMessage(value)}
	}
	for name, c := range map[string]struct {
		event stream.Event
		want  Asked
		asks  bool
	}{
		"a step":              {device(`{"device_id":"d","do":"press 4"}`), Asked{DeviceID: "d", Do: "press 4"}, true},
		"a look":              {device(`{"device_id":"d","look":"l","call":"c"}`), Asked{DeviceID: "d", Look: "l"}, true},
		"a look back":         {device(`{"device_id":"d","look":"l","at":["22:08:21.4"]}`), Asked{DeviceID: "d", Look: "l", At: []string{"22:08:21.4"}}, true},
		"at a while":          {device(`{"device_id":"d","look":"l","from":"22:08:20","to":"22:08:22"}`), Asked{DeviceID: "d", Look: "l", From: "22:08:20", To: "22:08:22"}, true},
		"neither":             {device(`{"device_id":"d"}`), Asked{DeviceID: "d"}, false},
		"nonsense":            {device(`["press 4"]`), Asked{}, false},
		"another of its kind": {stream.Custom{Name: "wrap_up", Value: json.RawMessage(`{"do":"press 4"}`)}, Asked{}, false},
		"words":               {stream.TextMessageChunk{Delta: `{"do":"press 4"}`}, Asked{}, false},
	} {
		if got, asks := AskedIn(Event{Envelope: stream.Envelope{Event: c.event}}); !reflect.DeepEqual(got, c.want) || asks != c.asks {
			t.Errorf("%s: %+v %v, want %+v %v", name, got, asks, c.want, c.asks)
		}
	}
}

// An answer to a look is sent again while the server cannot be reached, for as
// long as an agent waits for it, and once where it is refused: that is final. No
// window to show is not an empty one.
func TestALookIsAnswered(t *testing.T) {
	t.Parallel()

	empty := ""
	for name, c := range map[string]struct {
		answer Answer
		is     []http.HandlerFunc
		body   string
		asked  int
		status int // of the error, 0 for none
	}{
		"at once":            {Answer{Run: "r", Done: []string{"Pressed “Reply”"}, Screen: &empty}, []http.HandlerFunc{says(204, "")}, "map[done:[Pressed “Reply”] run_id:r screen:]", 1, 0},
		"with no window":     {Answer{Run: "r", Problem: "They said no."}, []http.HandlerFunc{says(204, "")}, "map[problem:They said no. run_id:r]", 1, 0},
		"with one of before": {Answer{Run: "r", Moments: []Moment{{At: "22:08:21.4", Picture: []byte("p")}}}, []http.HandlerFunc{says(204, "")}, "map[moments:[map[at:22:08:21.4 picture:cA==]] run_id:r]", 1, 0},
		"still at it":        {Answer{Run: "r", Still: Asking}, []http.HandlerFunc{says(204, "")}, "map[run_id:r still:asking]", 1, 0},
		"after a while":      {Answer{Run: "r"}, []http.HandlerFunc{says(503, "starting"), says(502, ""), says(204, "")}, "map[run_id:r]", 3, 0},
		"to nobody":          {Answer{Run: "r"}, []http.HandlerFunc{says(404, "no run waits for that look")}, "map[run_id:r]", 1, 404},
		"with nobody there":  {Answer{Run: "r"}, []http.HandlerFunc{says(503, "down")}, "map[run_id:r]", answerTries, 503},
	} {
		b := newBrain(t, c.is...)
		err := b.client().Answer(t.Context(), "a/1", c.answer)
		if no := new(RefusedError); errors.As(err, &no) != (c.status != 0) || no.Status != c.status || (err == nil) != (c.status == 0) {
			t.Errorf("%s: %v, want %d", name, err, c.status)
		}
		seen := b.seen()
		if len(seen) != c.asked || seen[0].what != "POST /device/looks/a/1" || fmt.Sprint(seen[len(seen)-1].body) != c.body {
			t.Errorf("%s: asked with %+v, want %s, %d times", name, seen, c.body, c.asked)
		}
	}

	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := newBrain(t, says(503, "down")).client().Answer(ctx, "l", Answer{Run: "r"}); !errors.Is(err, context.Canceled) {
		t.Errorf("ended: %v", err)
	}
}

// A run that is over already is as good as one that was stopped.
func TestARunIsAskedToStop(t *testing.T) {
	t.Parallel()

	for status, fails := range map[int]bool{202: false, 409: false, 404: true, 503: true} {
		b := newBrain(t, says(status, "why"))
		if err := b.client().Stop(t.Context(), "r"); (err != nil) != fails {
			t.Errorf("%d: %v", status, err)
		}
		if seen := b.seen(); len(seen) != 1 || seen[0].what != "POST /device/stop" || fmt.Sprint(seen[0].body) != "map[run_id:r]" {
			t.Errorf("asked with %+v", seen)
		}
		if err := b.client().StopBehind(t.Context(), "r", 2); (err != nil) != fails {
			t.Errorf("%d: of one thing behind it: %v", status, err)
		}
		if seen := b.seen(); len(seen) != 2 || seen[1].what != "POST /device/stop" || fmt.Sprint(seen[1].body) != "map[behind:2 run_id:r]" {
			t.Errorf("of one thing behind it: asked with %+v", seen)
		}
	}
}
