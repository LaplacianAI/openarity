package device

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// waiting is the fake with a run of its device waiting for the look c1.
func waiting(t *testing.T) (f *fake, srv *httptest.Server, run uuid.UUID) {
	t.Helper()
	f, run = newFake(), uuid.New()
	f.looks = map[db.LookAnsweredParams]bool{{RunID: run, Look: "c1", DeviceID: f.row.Device.ID}: false}
	return f, f.serve(t), run
}

// A computer says to a look that it is still at work, or asking its person,
// until it has the answer. That is taken once. The same one sent again after a
// lost connection is no fault of the app, which has nothing else to do with it.
func TestAComputerAnswersALook(t *testing.T) {
	t.Parallel()

	f, srv, run := waiting(t)
	say := func(call, body string, want int) string {
		t.Helper()
		got := answers(t, f, srv, "/device/looks/"+call, `{"run_id":"`+run.String()+`"`+body+`}`)
		if got.status != want {
			t.Errorf("%s to %s: %d %q, want %d", body, call, got.status, got.body, want)
		}
		return got.body
	}
	say("c1", `,"still":"working"`, 204)
	say("c1", `,"still":"asking"`, 204)
	answer := `,"done":["Pressed “Reply”","They said yes. Pressed “Send”"],"problem":"“Close” is greyed out","screen":"App: Mail."`
	say("c1", answer, 204)
	say("c1", answer, 204)
	if body := say("c2", answer, 404); !strings.Contains(body, "waits for that look") {
		t.Errorf("a look nobody waits for: %q", body)
	}

	if len(f.lookSaid) != 3 {
		t.Fatalf("%d things were kept, want 3: %+v", len(f.lookSaid), f.lookSaid)
	}
	for i, state := range []string{db.LookWorking, db.LookAsking, db.LookAnswered} {
		got := f.lookSaid[i]
		if got.State != state || got.RunID != run || got.Look != "c1" || got.DeviceID != f.row.Device.ID || got.Done == nil {
			t.Errorf("%d: %+v, want %s of this device for its run's look", i, got, state)
		}
		if state != db.LookAnswered && (len(got.Done) > 0 || got.Problem != "" || got.Screen != nil) {
			t.Errorf("%s came with an answer: %+v", state, got)
		}
	}
	if got := f.lookSaid[2]; !slices.Equal(got.Done, []string{"Pressed “Reply”", "They said yes. Pressed “Send”"}) ||
		got.Problem != "“Close” is greyed out" || got.Screen == nil || *got.Screen != "App: Mail." {
		t.Errorf("kept %+v, want all that was sent", got)
	}
}

func answers(t *testing.T, f *fake, srv *httptest.Server, path, body string) answer {
	t.Helper()
	return call(t, srv, "Bearer "+f.key, "POST", path, body)
}

// What is no answer is refused before anything of it is kept, and each limit is
// what an app may send up to.
func TestWhatIsNoAnswerToALookIsRefused(t *testing.T) {
	t.Parallel()

	lines := func(n int, line string) string {
		return `"done":["` + strings.Join(slices.Repeat([]string{line}, n), `","`) + `"]`
	}
	for name, c := range map[string]struct {
		body string
		want int
		says string
	}{
		"nothing at all": {``, 204, ""},
		// Every letter of it takes six on its way, and it fits all the same.
		"as much as there may be":  {`,"screen":"` + strings.Repeat(`\u003c`, 64<<10) + `","problem":"` + strings.Repeat(`\u003c`, 2<<10) + `",` + lines(200, strings.Repeat(`\u003c`, 2<<10)), 204, ""},
		"more than anything needs": {strings.Repeat(" ", maxAnswer), 400, "invalid"},
		"a line as long as may be": {`,` + lines(1, strings.Repeat("a", 2<<10)), 204, ""},
		"still something else":     {`,"still":"answered"`, 400, "still"},
		"still, with what is done": {`,"still":"working","done":["Pressed a"]`, 400, "alone"},
		"still, with a problem":    {`,"still":"asking","problem":"no"`, 400, "alone"},
		"still, with a window":     {`,"still":"working","screen":""`, 400, "alone"},
		"too much window":          {`,"screen":"` + strings.Repeat("a", 64<<10+1) + `"`, 400, "64 KiB"},
		"a NUL in the window":      {`,"screen":"a\u0000b"`, 400, "NUL"},
		"too many lines":           {`,` + lines(201, "Pressed a"), 400, "200 lines"},
		"a line too long":          {`,` + lines(1, strings.Repeat("a", 2<<10+1)), 400, "2 KiB"},
		"a NUL in a line":          {`,"done":["a\u0000b"]`, 400, "NUL"},
		"a problem too long":       {`,"problem":"` + strings.Repeat("a", 2<<10+1) + `"`, 400, "2 KiB"},
		"a NUL in the problem":     {`,"problem":"a\u0000b"`, 400, "NUL"},
		"a field of none":          {`,"approve":true`, 400, "invalid"},
	} {
		f, srv, run := waiting(t)
		got := answers(t, f, srv, "/device/looks/c1", `{"run_id":"`+run.String()+`"`+c.body+`}`)
		if got.status != c.want || !strings.Contains(got.body, c.says) || (len(f.lookSaid) == 1) != (c.want == 204) {
			t.Errorf("%s: %d %.90q, %d kept; want %d saying %q", name, got.status, got.body, len(f.lookSaid), c.want, c.says)
		}
	}
}

// What cannot be kept, or cannot be told from an answer kept before, is no
// answer given: the app has to send it again.
func TestALookThatCannotBeKeptIsSentAgain(t *testing.T) {
	t.Parallel()

	for name, breaks := range map[string]func(*fake){
		"it cannot be kept":             func(f *fake) { f.lookErr = errDown },
		"whether it was cannot be read": func(f *fake) { clear(f.looks); f.answeredErr = errDown },
	} {
		f, srv, run := waiting(t)
		breaks(f)
		if got := answers(t, f, srv, "/device/looks/c1", `{"run_id":"`+run.String()+`"}`); got.status != 500 || strings.Contains(got.body, errDown.Error()) {
			t.Errorf("%s: %d %q, want a 500 that does not say why", name, got.status, got.body)
		}
	}
}
