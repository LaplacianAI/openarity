package device

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

func (f *fake) DeviceSchedules(_ context.Context, device uuid.UUID) ([]triggers.DeviceSchedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if device != f.row.Device.ID {
		return nil, nil
	}
	return f.times, f.timesErr
}

func (f *fake) ItIsTime(_ context.Context, c triggers.DeviceCall) (triggers.Begun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.due = append(f.due, c)
	return f.begun, f.dueErr
}

func (f *fake) SwitchOnDevice(_ context.Context, team, user, device, schedule uuid.UUID, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if team != f.row.Device.TeamID || user != f.row.Device.UserID || device != f.row.Device.ID {
		return errDown
	}
	f.switched = append(f.switched, fmt.Sprint(schedule, " ", on))
	return f.dueErr
}

// A device reads what it is to begin, with the time to say it for, and nothing more of a schedule: what
// it asks is its agent's to read.
func TestADeviceReadsWhatItIsToBegin(t *testing.T) {
	t.Parallel()

	f := newFake()
	srv := f.serve(t)
	if got := answers(t, f, srv, "/device/schedules/"+uuid.NewString()+"/due", `{}`); got.status != 400 {
		t.Errorf("with no time: %d", got.status)
	}
	read := func() answer { return call(t, srv, "Bearer "+f.key, "GET", "/device/schedules", "") }
	if got := read(); got.status != 200 || strings.TrimSpace(got.body) != `{"items":[]}` {
		t.Errorf("with none: %d %s", got.status, got.body)
	}
	id := uuid.New()
	next, still := time.Date(2027, 1, 4, 3, 30, 0, 123456000, time.UTC), uuid.New()
	f.times = []triggers.DeviceSchedule{{ID: id, Name: "Weekly report", AgentName: "Max", Status: "active", NextFireAt: &next}, {ID: still, Name: "Backup", Status: "paused"}}
	if got := read(); got.status != 200 || strings.TrimSpace(got.body) != `{"items":[{"id":"`+id.String()+`","name":"Weekly report","agent":"Max","next_at":"2027-01-04T03:30:00.123456Z","paused":false},{"id":"`+still.String()+`","name":"Backup","agent":"","next_at":null,"paused":true}]}` {
		t.Errorf("read %d %s", got.status, got.body)
	}
	f.timesErr = errDown
	if got := read(); got.status != 500 || strings.Contains(got.body, errDown.Error()) {
		t.Errorf("with the store away: %d %s", got.status, got.body)
	}
	if got := call(t, srv, "Bearer nobody", "GET", "/device/schedules", ""); got.status != 401 {
		t.Errorf("with no key: %d", got.status)
	}
}

// A device says that it is time as the device that its key is of, whatever it sends. What cannot be shown to
// an agent is refused before anything begins.
func TestADeviceSaysThatItIsTime(t *testing.T) {
	t.Parallel()

	at := time.Date(2027, 1, 4, 3, 30, 0, 123456000, time.UTC)
	picture := aPicture(t, 8, 8, 0)
	shown := `"for":"2027-01-04T03:30:00.123456Z","computer":{"screen":"App: Mail.","picture":"` + base64.StdEncoding.EncodeToString(picture) + `"}`
	run := uuid.New()
	for name, c := range map[string]struct {
		body   string
		begun  triggers.Begun
		err    error
		status int
		says   string
		asked  bool
	}{
		"it begins":                   {shown, triggers.Begun{Run: run, Outcome: "started"}, nil, 200, `{"run_id":"` + run.String() + `","outcome":"started"}`, true},
		"nothing begins":              {shown, triggers.Begun{Outcome: "skipped_cap"}, nil, 200, `{"outcome":"skipped_cap"}`, true},
		"with no window":              {`"for":"2027-01-04T03:30:00Z","computer":{}`, triggers.Begun{Run: run, Outcome: "late"}, nil, 200, `"late"`, true},
		"not due":                     {shown, triggers.Begun{}, &triggers.Error{Kind: triggers.Conflict, Msg: "read the list again"}, 409, "read the list again", true},
		"another device's":            {shown, triggers.Begun{}, &triggers.Error{Kind: triggers.NotFound, Msg: "no such schedule"}, 404, "no such schedule", true},
		"its agent is at work":        {shown, triggers.Begun{}, &triggers.Error{Kind: triggers.Unavailable, Msg: "at work"}, 503, "at work", true},
		"the store is away":           {shown, triggers.Begun{}, errDown, 500, "internal server error", true},
		"with no time":                {`"computer":{}`, triggers.Begun{}, nil, 400, "for is", false},
		"with no leave":               {`"for":"2027-01-04T03:30:00Z"`, triggers.Begun{}, nil, 400, "computer is needed", false},
		"not this time":               {`"for":"2027-01-04T03:30:00Z","skip":true`, triggers.Begun{Outcome: "missed"}, nil, 200, `{"outcome":"missed"}`, true},
		"both":                        {shown + `,"skip":true`, triggers.Begun{}, nil, 400, "not both", false},
		"with no words for a picture": {`"for":"2027-01-04T03:30:00Z","computer":{"picture":"` + base64.StdEncoding.EncodeToString(picture) + `"}`, triggers.Begun{}, nil, 400, "picture must", false},
		"with a NUL":                  {`"for":"2027-01-04T03:30:00Z","computer":{"screen":"a\u0000b"}`, triggers.Begun{}, nil, 400, "NUL", false},
		"with something else":         {shown + `,"device_id":"` + uuid.NewString() + `"`, triggers.Begun{}, nil, 400, "invalid", false},
	} {
		f, id := newFake(), uuid.New()
		f.begun, f.dueErr = c.begun, c.err
		srv := f.serve(t)
		got := answers(t, f, srv, "/device/schedules/"+id.String()+"/due", `{`+c.body+`}`)
		if got.status != c.status || !strings.Contains(got.body, c.says) || (len(f.due) == 1) != c.asked {
			t.Errorf("%s: %d %.120q, asked %d times; want %d saying %q", name, got.status, got.body, len(f.due), c.status, c.says)
		}
		if (got.header.Get("Retry-After") == "60") != (c.status == 503 || c.status == 409) {
			t.Errorf("%s: it is told to say it again after %q", name, got.header.Get("Retry-After"))
		}
		if name == "it begins" && (f.due[0].Device != f.row.Device.ID || f.due[0].Team != f.row.Device.TeamID || f.due[0].Schedule != id ||
			!f.due[0].For.Equal(at) || f.due[0].Screen != "App: Mail." || !bytes.Equal(f.due[0].Picture, picture)) {
			t.Errorf("it is asked for %+v", f.due[0])
		}
	}
	f := newFake()
	if got := answers(t, f, f.serve(t), "/device/schedules/weekly/due", `{`+shown+`}`); got.status != 400 || len(f.due) != 0 {
		t.Errorf("one by its name: %d", got.status)
	}
}

// Its person switches one off and on there, as themselves. Why it cannot go on is told as it is.
func TestTheirPersonPausesOneOnTheDevice(t *testing.T) {
	t.Parallel()

	f, id := newFake(), uuid.New()
	srv := f.serve(t)
	put := func(id, body string) answer {
		return call(t, srv, "Bearer "+f.key, "PUT", "/device/schedules/"+id+"/paused", body)
	}
	for _, body := range []string{`{"paused":true}`, `{"paused":false}`} {
		if got := put(id.String(), body); got.status != 204 {
			t.Errorf("%s: %d %s", body, got.status, got.body)
		}
	}
	if want := []string{id.String() + " false", id.String() + " true"}; !slices.Equal(f.switched, want) {
		t.Errorf("switched %q, want %q", f.switched, want)
	}
	for name, got := range map[string]answer{"with nothing": put(id.String(), `{}`), "by its name": put("weekly", `{"paused":true}`), "with more": put(id.String(), `{"paused":true,"team":"x"}`)} {
		if got.status != 400 || len(f.switched) != 2 {
			t.Errorf("%s: %d", name, got.status)
		}
	}
	f.dueErr = &triggers.Error{Kind: triggers.Conflict, Msg: "this schedule's time has passed"}
	if got := put(id.String(), `{"paused":false}`); got.status != 409 || !strings.Contains(got.body, "has passed") {
		t.Errorf("one whose time passed: %d %s", got.status, got.body)
	}
}
