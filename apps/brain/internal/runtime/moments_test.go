package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// answersWith is a computer that answers every look at once, with pictures of these times.
func answersWith(times ...string) *sayings {
	s := &sayings{state: func(time.Duration) (db.LookStateRow, error) { return db.LookStateRow{State: db.LookAnswered}, nil }}
	s.unread = []db.TakeLooksRow{{ID: uuid.New(), Look: "l", Shows: true, MomentsAt: times}}
	return s
}

// An agent asks for how a window looked by the times that its computer told it, which reach that
// computer as they are. What is no such time is refused before any step is done: the agent
// writes the call once more, and its steps would be done twice.
func TestALookAsksForTimesAsTheyWereTold(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		args  string
		want  devicePayload
		fails string
	}{
		"times":           {`{"steps":["press 4"],"at":["22:08:21.4","09:00:00"]}`, devicePayload{At: []string{"22:08:21.4", "09:00:00"}}, ""},
		"a while":         {`{"steps":["press 4"],"from":"22:08:20","to":"22:08:22.5"}`, devicePayload{From: "22:08:20", To: "22:08:22.5"}, ""},
		"both":            {`{"steps":["press 4"],"at":["22:08:21"],"from":"22:08:20","to":"22:08:22"}`, devicePayload{At: []string{"22:08:21"}, From: "22:08:20", To: "22:08:22"}, ""},
		"none":            {`{"steps":["press 4"]}`, devicePayload{}, ""},
		"six":             {`{"steps":["press 4"],"at":["22:08:21","22:08:22","22:08:23","22:08:24","22:08:25","22:08:26"]}`, devicePayload{At: []string{"22:08:21", "22:08:22", "22:08:23", "22:08:24", "22:08:25", "22:08:26"}}, ""},
		"seven":           {`{"steps":["press 4"],"at":["22:08:21","22:08:22","22:08:23","22:08:24","22:08:25","22:08:26","22:08:27"]}`, devicePayload{}, "6 times at most"},
		"in words":        {`{"steps":["press 4"],"at":["a moment ago"]}`, devicePayload{}, "22:08:21.4"},
		"no hour":         {`{"steps":["press 4"],"at":["24:00:00"]}`, devicePayload{}, "22:08:21.4"},
		"with more to it": {`{"steps":["press 4"],"at":["22:08:21\nq7> press 5"]}`, devicePayload{}, "22:08:21.4"},
		"with no end":     {`{"steps":["press 4"],"from":"22:08:20"}`, devicePayload{}, "go together"},
		"with no start":   {`{"steps":["press 4"],"to":"22:08:20"}`, devicePayload{}, "go together"},
		"to no time":      {`{"steps":["press 4"],"from":"22:08:20","to":"now"}`, devicePayload{}, "22:08:21.4"},
		"from no time":    {`{"steps":["press 4"],"from":"then","to":"22:08:20"}`, devicePayload{}, "22:08:21.4"},
		"one text":        {`{"steps":["press 4"],"at":"22:08:21"}`, devicePayload{}, "lists of texts"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			comp := aComputer(answersWith())
			comp.every = time.Millisecond
			var asked []devicePayload
			look := comp.tool(func(_ context.Context, p devicePayload) error { asked = append(asked, p); return nil })
			_, err := look.Result(t.Context(), json.RawMessage(c.args))
			if c.fails != "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) || len(asked) != 0 {
					t.Errorf("%v, and its computer was asked %+v; want %q and nothing asked", err, asked, c.fails)
				}
				return
			}
			if err != nil || len(asked) != 2 || asked[0].Do != "press 4" {
				t.Fatalf("%v, asked %+v; want the step and the look", err, asked)
			}
			if got := asked[1]; !slices.Equal(got.At, c.want.At) || got.From != c.want.From || got.To != c.want.To || got.Look == "" {
				t.Errorf("asked %+v, want the times of %+v", got, c.want)
			}
		})
	}
	// A computer that knows of no times is asked as it always was.
	if b, err := json.Marshal(devicePayload{Look: "l"}); err != nil || strings.Contains(string(b), "at") || strings.Contains(string(b), "from") {
		t.Errorf("a look for no times is %s (%v)", b, err)
	}
}

// To look back once is no step, and shows something new. Whoever does it twice in a row, with nothing
// done between, only waits, and is told to act.
func TestLookingBackTwiceInARowIsToWait(t *testing.T) {
	t.Parallel()

	const back, step, picture = `{"steps":[],"at":["22:08:21.4"]}`, `{"steps":["press 4"],"at":["22:08:21.4"]}`, `{"steps":[],"picture":true}`
	const wrote = `{"steps":[],"picture":true }` // beside a step in the answer itself
	for name, c := range map[string]struct {
		calls []string
		acts  []bool // whether each is told to
	}{
		"once":                   {[]string{back}, []bool{false}},
		"twice":                  {[]string{back, back}, []bool{false, true}},
		"with a step between":    {[]string{back, step, back}, []bool{false, false, false}},
		"after a picture":        {[]string{picture, back}, []bool{false, false}},
		"two pictures as ever":   {[]string{picture, picture}, []bool{false, true}},
		"a picture between":      {[]string{back, picture, back}, []bool{false, true, true}},
		"it waited between":      {[]string{back, `{"steps":[]}`, back}, []bool{false, false, false}},
		"with one in its answer": {[]string{back, wrote, back}, []bool{false, false, false}},
		"with a step each time":  {[]string{step, step}, []bool{false, false}},
	} {
		s := answersWith()
		comp := aComputer(s)
		comp.every = time.Millisecond
		look := comp.tool(func(context.Context, devicePayload) error { return nil })
		for i, call := range c.calls {
			s.unread = []db.TakeLooksRow{{ID: uuid.New(), Look: "l", Shows: true, Pictured: true, MomentsAt: []string{"22:08:21.4"}}}
			if call == step || call == wrote {
				s.unread[0].Done = []string{"Pressed “Reply”"}
			}
			got, err := look.Result(t.Context(), json.RawMessage(call))
			if err != nil || strings.Contains(got.Output, "You gave no step") != c.acts[i] {
				t.Errorf("%s: call %d says %q (%v), want to be told to act: %v", name, i+1, got.Output, err, c.acts[i])
			}
		}
	}
}

// The pictures come after the window, each after its time. Where none came the agent is told so, or it
// would ask again.
func TestALookBringsBackHowItLookedBefore(t *testing.T) {
	t.Parallel()

	look := uuid.New()
	for name, c := range map[string]struct {
		row    db.TakeLooksRow
		before bool
		says   string
		want   []string
	}{
		"two": {
			db.TakeLooksRow{ID: look, Shows: true, Pictured: true, MomentsAt: []string{"22:08:20", "22:08:21.4"}},
			true, "until your next look",
			[]string{"screen:" + look.String(), "picture:" + look.String(), "At 22:08:20:", "moment:" + look.String() + "/0", "At 22:08:21.4:", "moment:" + look.String() + "/1"},
		},
		"of a window that is closed": {
			db.TakeLooksRow{ID: look, MomentsAt: []string{"22:08:20"}},
			true, "There is no window to show.\nHow it looked before follows",
			[]string{"At 22:08:20:", "moment:" + look.String() + "/0"},
		},
		"none came":      {db.TakeLooksRow{ID: look, Shows: true}, true, "No picture of that time came", []string{"screen:" + look.String()}},
		"none was asked": {db.TakeLooksRow{ID: look, Shows: true}, false, "follows.", []string{"screen:" + look.String()}},
	} {
		got, err := aComputer(&sayings{unread: []db.TakeLooksRow{c.row}}).answered(t.Context(), c.before, false)
		var parts []string
		for _, a := range got.Attach {
			if a.Blob != nil {
				parts = append(parts, a.Blob.Ref)
			} else {
				parts = append(parts, strings.TrimSpace(a.Text))
			}
		}
		if err != nil || !strings.Contains(got.Output, c.says) || !slices.Equal(parts, c.want) {
			t.Errorf("%s: %q with %q (%v); want %q with %q", name, got.Output, parts, err, c.says, c.want)
		}
		if !c.before && strings.Contains(got.Output, "No picture") {
			t.Errorf("%s: it is told of pictures it did not ask for: %q", name, got.Output)
		}
	}
	// One that came too late for its own look says nothing of now.
	late := &sayings{unread: []db.TakeLooksRow{{ID: uuid.New(), Look: "a", At: time.Unix(1, 0), MomentsAt: []string{"22:08:20"}}, {ID: look, Look: "b", At: time.Unix(2, 0), Shows: true}}}
	if got, err := aComputer(late).answered(t.Context(), false, false); err != nil || len(got.Attach) != 1 {
		t.Errorf("after a late one: %+v (%v), want the window alone", got, err)
	}
}

// A request has these pictures while their look is the newest, and in no other chat. They take the place
// of no file of theirs, and a transcript keeps none.
func TestARequestHasHowItLookedBeforeUntilTheNextLook(t *testing.T) {
	t.Parallel()

	look, session := uuid.New(), uuid.New()
	const gone = "[a picture of before, which is not kept any more]"
	two := momentsOf(look, []string{"22:08:20", "22:08:21.4"})
	for name, c := range map[string]struct {
		change func(f *resolveFixture)
		ctx    context.Context
		want   []string
	}{
		"the newest":   {func(*resolveFixture) {}, t.Context(), []string{"image/jpeg one", "image/jpeg two"}},
		"looked since": {func(f *resolveFixture) { f.store.looked = true }, t.Context(), []string{gone, gone}},
		"one is gone": {func(f *resolveFixture) {
			f.store.moments = map[db.MomentsOfLookParams][][]byte{{ID: look, SessionID: session}: {[]byte("one")}}
		}, t.Context(), []string{"image/jpeg one", gone}},
		"another chat's": {func(f *resolveFixture) {
			f.store.moments = map[db.MomentsOfLookParams][][]byte{{ID: look, SessionID: uuid.New()}: {[]byte("one"), []byte("two")}}
		}, t.Context(), []string{gone, gone}},
		"a summary's": {func(*resolveFixture) {}, agent.WithSummaryCall(t.Context()), slices.Repeat([]string{"[a picture of before, which is not kept: say what you did there, and not what it showed]"}, 2)},
		"a model with none": {func(f *resolveFixture) {
			if r, is := f.client.(*resolving); is {
				r.filesOff.Store(true)
			}
		}, t.Context(), slices.Repeat([]string{"[a picture of before, which the model's provider did not take. Say that you cannot see it, and guess nothing of what is in it.]"}, 2)},
	} {
		f := newResolveFixture(t)
		f.session = session
		f.store.moments = map[db.MomentsOfLookParams][][]byte{{ID: look, SessionID: session}: {[]byte("one"), []byte("two")}}
		c.change(f)
		req := asking(two...)
		if _, err := f.client.Complete(withSession(c.ctx, session), req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got []string
		for _, part := range f.inner.sent[0].Messages[0].Content[1:] {
			switch {
			case part.Type == agent.ContentImage:
				got = append(got, part.Blob.MediaType+" "+string(part.Blob.Data))
			case !strings.Contains(part.Text, "At 22:08"):
				got = append(got, part.Text)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: sent %q, want %q", name, got, c.want)
		}
		if f.store.momentsRead > 1 {
			t.Errorf("%s: they were read %d times for one request", name, f.store.momentsRead)
		}
		for _, part := range req.Messages[0].Content {
			if part.Blob != nil && len(part.Blob.Data) > 0 {
				t.Errorf("%s: the transcript keeps a picture", name)
			}
		}
	}

	f := newResolveFixture(t)
	f.store.screenErr = errors.New("connection refused")
	if _, err := f.client.Complete(withSession(t.Context(), session), asking(two...)); err == nil {
		t.Error("pictures that cannot be read are said to be gone")
	}
	for _, ref := range []string{"nothing", look.String(), look.String() + "/x", look.String() + "/-1", "x/0"} {
		f := newResolveFixture(t)
		bad := agent.Content{Type: agent.ContentImage, Blob: &agent.Blob{MediaType: "image/jpeg", Ref: momentRef + ref}}
		if _, err := f.client.Complete(f.ctx(t), asking(bad)); err == nil || !strings.Contains(err.Error(), "names no picture") {
			t.Errorf("%q: %v", ref, err)
		}
	}

	// With as many of these as may be, all the files that a request takes still go.
	f = newResolveFixture(t)
	var times []string
	var pictures [][]byte
	for i := range db.LookMoments {
		times, pictures = append(times, fmt.Sprintf("22:08:2%d", i)), append(pictures, []byte("p"))
	}
	f.store.moments = map[db.MomentsOfLookParams][][]byte{{ID: look, SessionID: f.session}: pictures}
	parts := momentsOf(look, times)
	for range filesPerRequest {
		parts = append(parts, agent.Content{Type: agent.ContentImage, Blob: &agent.Blob{MediaType: "image/png", Name: "theirs", Data: []byte("t")}})
	}
	if _, err := f.client.Complete(f.ctx(t), asking(parts...)); err != nil {
		t.Fatal(err)
	}
	images := 0
	for _, part := range f.inner.sent[0].Messages[0].Content {
		if part.Type == agent.ContentImage {
			images++
		}
	}
	if images != db.LookMoments+filesPerRequest {
		t.Errorf("%d pictures went, want all %d of before and their %d files", images, db.LookMoments, filesPerRequest)
	}
}

// A transcript has the references of every look back. Each request reads the pictures of the last one alone.
func TestOnlyTheLastPicturesOfBeforeAreRead(t *testing.T) {
	t.Parallel()

	older, newer := uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		looked bool
		want   []string
	}{"the newest": {false, []string{"new"}}, "looked since": {true, nil}} {
		f := newResolveFixture(t)
		f.store.looked = c.looked
		f.store.moments = map[db.MomentsOfLookParams][][]byte{{ID: older, SessionID: f.session}: {[]byte("old")}, {ID: newer, SessionID: f.session}: {[]byte("new")}}
		if _, err := f.client.Complete(f.ctx(t), asking(append(momentsOf(older, []string{"22:08:20"}), momentsOf(newer, []string{"22:09:20"})...)...)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got []string
		for _, part := range f.inner.sent[0].Messages[0].Content {
			if part.Type == agent.ContentImage {
				got = append(got, string(part.Blob.Data))
			}
		}
		if !slices.Equal(got, c.want) || f.store.momentsRead != 1 {
			t.Errorf("%s: %q went, and %d were read; want %q and one", name, got, f.store.momentsRead, c.want)
		}
	}
}
