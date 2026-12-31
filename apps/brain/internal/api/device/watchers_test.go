package device

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

func (f *fake) DeviceWatchers(_ context.Context, device uuid.UUID) ([]triggers.DeviceWatcher, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if device != f.row.Device.ID {
		return nil, nil
	}
	return f.watches, f.timesErr
}

func (f *fake) ItFound(_ context.Context, is triggers.DeviceFind) (triggers.Begun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finds = append(f.finds, is)
	return f.begun, f.dueErr
}

func (f *fake) SwitchWatcherOnDevice(ctx context.Context, team, user, device, watcher uuid.UUID, on bool) error {
	return f.SwitchOnDevice(ctx, team, user, device, watcher, on)
}

// A device reads what to look for, where, how often, and when a find begins something again.
func TestADeviceReadsWhatItIsToLookFor(t *testing.T) {
	t.Parallel()

	f, id, ran, why := newFake(), uuid.New(), time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC), triggers.Found
	srv := f.serve(t)
	f.watches = []triggers.DeviceWatcher{
		{ID: id, Name: "Export", Objective: "Tell me when it is done", Source: "window", Place: "Video editor", EverySeconds: 30, Once: true, Status: "active", AgentName: "Max", CooldownSeconds: 3600},
		{ID: id, Name: "Invoices", Objective: "Tell me of each", Source: "folder", Place: "~/Downloads", EverySeconds: 600, Status: "paused", PausedReason: &why, LastRunAt: &ran, CooldownSeconds: 3600},
	}
	want := `{"items":[{"id":"` + id.String() + `","name":"Export","agent":"Max","source":"window","place":"Video editor","objective":"Tell me when it is done","every_seconds":30,"once":true,"paused":false,"paused_reason":null,"ready_at":null},` +
		`{"id":"` + id.String() + `","name":"Invoices","agent":"","source":"folder","place":"~/Downloads","objective":"Tell me of each","every_seconds":600,"once":false,"paused":true,"paused_reason":"found","ready_at":"2027-01-01T10:00:00Z"}]}`
	if got := call(t, srv, "Bearer "+f.key, "GET", "/device/watchers", ""); got.status != 200 || strings.TrimSpace(got.body) != want {
		t.Errorf("read %d %s\nwant %s", got.status, got.body, want)
	}
	f.timesErr = errDown
	if got := call(t, srv, "Bearer "+f.key, "GET", "/device/watchers", ""); got.status != 500 {
		t.Errorf("with the store away: %d", got.status)
	}
}

// What a device found goes on as it said it, for the device that its key is of. What an agent cannot be
// shown, or nobody could name again, is refused before anything begins.
func TestADeviceSaysWhatItFound(t *testing.T) {
	t.Parallel()

	run := uuid.New()
	for name, c := range map[string]struct {
		body   string
		err    error
		status int
		says   string
	}{
		"it begins":           {`{"key":"k","what":"came “Done”","computer":{"screen":"App: Video editor."}}`, nil, 200, run.String()},
		"it looks no more":    {`{"key":"k","what":"x","computer":{}}`, &triggers.Error{Kind: triggers.Conflict, Msg: "read the list again"}, 409, "read the list"},
		"its agent is busy":   {`{"key":"k","what":"x","computer":{}}`, &triggers.Error{Kind: triggers.Unavailable, Msg: "at work"}, 503, "at work"},
		"with no key":         {`{"what":"x","computer":{}}`, nil, 400, "key"},
		"with a long key":     {`{"key":"` + strings.Repeat("k", 101) + `","what":"x","computer":{}}`, nil, 400, "key"},
		"with nothing":        {`{"key":"k","what":"  ","computer":{}}`, nil, 400, "what"},
		"with too much":       {`{"key":"k","what":"` + strings.Repeat("a", 4<<10+1) + `","computer":{}}`, nil, 400, "4 KiB"},
		"with a NUL":          {`{"key":"k","what":"a\u0000b","computer":{}}`, nil, 400, "NUL"},
		"with no leave":       {`{"key":"k","what":"x"}`, nil, 400, "computer"},
		"with a long window":  {`{"key":"k","what":"x","computer":{"screen":"` + strings.Repeat("a", 64<<10+1) + `"}}`, nil, 400, "64 KiB"},
		"with something else": {`{"key":"k","what":"x","computer":{},"team":"x"}`, nil, 400, "invalid"},
	} {
		f, id := newFake(), uuid.New()
		f.begun, f.dueErr = triggers.Begun{Run: run, Outcome: "changed"}, c.err
		got := answers(t, f, f.serve(t), "/device/watchers/"+id.String()+"/found", c.body)
		if got.status != c.status || !strings.Contains(got.body, c.says) || (len(f.finds) == 1) != (c.status != 400) {
			t.Errorf("%s: %d %.120q, %d finds; want %d saying %q", name, got.status, got.body, len(f.finds), c.status, c.says)
		}
		if name == "it begins" && (f.finds[0].Device != f.row.Device.ID || f.finds[0].Team != f.row.Device.TeamID || f.finds[0].Watcher != id ||
			f.finds[0].What != "came “Done”" || f.finds[0].Key != "k" || f.finds[0].Screen != "App: Video editor.") {
			t.Errorf("it found %+v", f.finds[0])
		}
	}
	f, id := newFake(), uuid.New()
	srv := f.serve(t)
	if got := call(t, srv, "Bearer "+f.key, "PUT", "/device/watchers/"+id.String()+"/paused", `{"paused":true}`); got.status != 204 || !slices.Equal(f.switched, []string{fmt.Sprint(id, " false")}) {
		t.Errorf("paused: %d %q", got.status, f.switched)
	}
	if got := answers(t, f, srv, "/device/watchers/export/found", `{"key":"k","what":"x","computer":{}}`); got.status != 400 {
		t.Errorf("one by its name: %d", got.status)
	}
}
