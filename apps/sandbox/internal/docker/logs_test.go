package docker_test

import (
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/sandbox/internal/docker"
)

// frame is one frame of the daemon's log stream: stream 1 is stdout, 2 stderr.
func frame(stream byte, s string) string {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return string(h) + s
}

func TestContainerExitReportsHowItEnded(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body string
		want docker.Exit
	}{
		"running":       {`{"State":{"Running":true,"StartedAt":"2026-12-04T10:00:00Z"}}`, docker.Exit{Running: true, Started: true}},
		"exited":        {`{"State":{"ExitCode":1,"StartedAt":"2026-12-04T10:00:00Z"}}`, docker.Exit{Started: true, Code: 1}},
		"out of memory": {`{"State":{"ExitCode":137,"OOMKilled":true,"StartedAt":"2026-12-04T10:00:00Z"}}`, docker.Exit{Started: true, Code: 137, OOMKilled: true}},
		"never started": {`{"State":{"StartedAt":"0001-01-01T00:00:00Z"}}`, docker.Exit{}},
	} {
		c, _ := daemon(t, func(call) (int, string) { return 200, tc.body })
		got, err := c.ContainerExit(t.Context(), "room-a")
		if err != nil || got != tc.want {
			t.Errorf("%s: ContainerExit = %+v, %v; want %+v", name, got, err, tc.want)
		}
	}
}

func TestContainerLogsJoinsBothStreamsAndKeepsTheEnd(t *testing.T) {
	t.Parallel()
	body := frame(1, "starting\n") + frame(2, "uv: No solution found\n") + frame(2, "exit\n")
	c, calls := daemon(t, func(call) (int, string) { return 200, body })
	got, err := c.ContainerLogs(t.Context(), "room-a", 20, 1<<10)
	if err != nil || string(got) != "starting\nuv: No solution found\nexit\n" {
		t.Fatalf("ContainerLogs = %q, %v", got, err)
	}
	q, _ := url.ParseQuery(calls()[0].Query)
	if calls()[0].Path != "/v1.44/containers/room-a/logs" || q.Get("stdout") != "1" || q.Get("stderr") != "1" || q.Get("tail") != "20" {
		t.Fatalf("asked %+v", calls()[0])
	}

	got, _ = c.ContainerLogs(t.Context(), "room-a", 20, 10)
	if string(got) != "ound\nexit\n" {
		t.Fatalf("with a 10-byte limit = %q, want the last 10 bytes", got)
	}
}

func TestContainerLogsRefusesAFrameItCannotRead(t *testing.T) {
	t.Parallel()
	h := make([]byte, 8)
	h[0] = 1
	binary.BigEndian.PutUint32(h[4:], 1<<30)
	c, _ := daemon(t, func(call) (int, string) { return 200, string(h) + "x" })
	if _, err := c.ContainerLogs(t.Context(), "room-a", 20, 1<<10); err == nil || !strings.Contains(err.Error(), "frame") {
		t.Fatalf("ContainerLogs = %v, want a refused frame", err)
	}
}

func TestContainerLogsOfAMissingContainerIsNotFound(t *testing.T) {
	t.Parallel()
	c, _ := daemon(t, func(call) (int, string) { return 404, `{"message":"No such container: room-a"}` })
	if _, err := c.ContainerLogs(t.Context(), "room-a", 20, 1<<10); !docker.IsNotFound(err) {
		t.Fatalf("ContainerLogs = %v, want not found", err)
	}
}

// A frame the read limit cut short is kept as far as it goes.
func TestContainerLogsKeepsAFrameCutShort(t *testing.T) {
	t.Parallel()
	whole := frame(2, "uv: No solution found\n")
	c, _ := daemon(t, func(call) (int, string) { return 200, frame(1, "starting\n") + whole[:len(whole)-6] })
	got, err := c.ContainerLogs(t.Context(), "room-a", 20, 1<<10)
	if err != nil || string(got) != "starting\nuv: No solution " {
		t.Fatalf("ContainerLogs = %q, %v; want what arrived", got, err)
	}
}

// A container with a terminal sends its output raw, not in frames.
func TestContainerLogsReadsARawStreamAsItIs(t *testing.T) {
	t.Parallel()
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		_, _ = io.WriteString(w, "plain output\nthe reason\n")
	}))
	got, err := c.ContainerLogs(t.Context(), "room-a", 20, 11)
	if err != nil || string(got) != "the reason\n" {
		t.Fatalf("ContainerLogs = %q, %v; want the last 11 bytes as written", got, err)
	}
}

// An answer that is not frames is refused, not read as garbage.
func TestContainerLogsRefusesWhatIsNotFrames(t *testing.T) {
	t.Parallel()
	c, _ := daemon(t, func(call) (int, string) { return 200, "this is not a frame header" })
	if _, err := c.ContainerLogs(t.Context(), "room-a", 20, 1<<10); err == nil || !strings.Contains(err.Error(), "not a stream of frames") {
		t.Fatalf("ContainerLogs = %v, want it refused", err)
	}
}
