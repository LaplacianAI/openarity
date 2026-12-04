package rooms

import (
	"errors"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/sandbox/internal/docker"
)

// started is a room whose command was started, in a service on e.
func started(t *testing.T) (*Service, *fakeEngine, string) {
	t.Helper()
	s, e, _ := service(DefaultLimits())
	id, err := s.Create(t.Context(), Spec{Image: "room:1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), id, []string{"sandbox", "shim"}); err != nil {
		t.Fatal(err)
	}
	return s, e, id
}

func TestARoomWhoseCommandRunsSaysSo(t *testing.T) {
	t.Parallel()
	s, _, id := started(t)
	st, err := s.State(t.Context(), id)
	if err != nil || st != (State{Status: StateRunning}) {
		t.Fatalf("State = %+v, %v; want running and nothing else", st, err)
	}
}

func TestAnExitedCommandSaysItsCodeAndItsLastOutput(t *testing.T) {
	t.Parallel()
	s, e, id := started(t)
	e.mu.Lock()
	e.exits = map[string]docker.Exit{containerName(id): {Started: true, Code: 1}}
	e.logs = map[string][]byte{containerName(id): []byte("resolving\nNo solution found for linkedin-api-mcp\n")}
	e.mu.Unlock()

	st, err := s.State(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := State{Status: StateExited, ExitCode: 1, Output: "resolving\nNo solution found for linkedin-api-mcp"}
	if st != want {
		t.Fatalf("State = %+v, want %+v", st, want)
	}
}

func TestACommandKilledForItsMemorySaysSo(t *testing.T) {
	t.Parallel()
	s, e, id := started(t)
	e.mu.Lock()
	e.exits = map[string]docker.Exit{containerName(id): {Started: true, Code: 137, OOMKilled: true}}
	e.mu.Unlock()
	if st, _ := s.State(t.Context(), id); !st.OutOfMemory || st.ExitCode != 137 || st.Status != StateExited {
		t.Fatalf("State = %+v, want exited out of memory with 137", st)
	}
}

// Its output is the end of it, never invalid UTF-8, and when the cut had to
// shorten it, without the line the cut landed in: a secret split there would
// be past the brain's blanking.
func TestAnExitedCommandsOutputIsItsEndAndValidText(t *testing.T) {
	t.Parallel()
	s, e, id := started(t)
	long := "TOKEN=" + strings.Repeat("s", outputBytes) + "\nnext \xffthe reason"
	e.mu.Lock()
	e.exits = map[string]docker.Exit{containerName(id): {Started: true, Code: 2}}
	e.logs = map[string][]byte{containerName(id): []byte(long)}
	e.mu.Unlock()
	st, _ := s.State(t.Context(), id)
	if st.Output != "next \uFFFDthe reason" {
		t.Fatalf("output is %d bytes ending %q, want the last line alone", len(st.Output), st.Output[max(0, len(st.Output)-30):])
	}
}

// When the cut lands in a line, that line goes, unless it is the only one:
// then its end stays, whatever line break or blank lines end the log.
func TestTheCutDropsItsLineUnlessItIsTheOnlyOne(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", outputBytes)
	cases := map[string]struct{ log, want string }{
		"one line":                 {long + "the reason", long[10:] + "the reason"},
		"one line and a newline":   {long + "the reason\n", long[11:] + "the reason"},
		"one line and a CRLF":      {long + "the reason\r\n", long[12:] + "the reason"},
		"one line and blank lines": {long + "the reason\n\n \n", long[14:] + "the reason"},
		"a short line, then long":  {"first\n" + long + "the reason\n", long[11:] + "the reason"},
		"a long line, then short":  {long + "\nthe reason\n", "the reason"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, e, id := started(t)
			e.mu.Lock()
			e.exits = map[string]docker.Exit{containerName(id): {Started: true, Code: 1}}
			e.logs = map[string][]byte{containerName(id): []byte(c.log)}
			e.mu.Unlock()
			st, _ := s.State(t.Context(), id)
			if st.Output != c.want {
				t.Fatalf("output is %d bytes ending %q, want %d ending %q",
					len(st.Output), st.Output[max(0, len(st.Output)-20):], len(c.want), c.want[max(0, len(c.want)-20):])
			}
		})
	}
}

// Output short of the cut keeps its first line.
func TestShortOutputKeepsEveryLine(t *testing.T) {
	t.Parallel()
	s, e, id := started(t)
	e.mu.Lock()
	e.exits = map[string]docker.Exit{containerName(id): {Started: true, Code: 1}}
	e.logs = map[string][]byte{containerName(id): []byte("first\nsecond\n")}
	e.mu.Unlock()
	if st, _ := s.State(t.Context(), id); st.Output != "first\nsecond" {
		t.Fatalf("output = %q", st.Output)
	}
}

func TestAnExitIsToldEvenWhenItsOutputCannotBeRead(t *testing.T) {
	t.Parallel()
	s, e, id := started(t)
	e.mu.Lock()
	e.exits = map[string]docker.Exit{containerName(id): {Started: true, Code: 3}}
	e.logsErr = errors.New("daemon busy")
	e.mu.Unlock()
	st, err := s.State(t.Context(), id)
	if err != nil || st.Status != StateExited || st.ExitCode != 3 || st.Output != "" {
		t.Fatalf("State = %+v, %v; want exited with 3 and no output", st, err)
	}
}

func TestARoomNeverStartedIsNotStarted(t *testing.T) {
	t.Parallel()
	s, _, _ := service(DefaultLimits())
	id, err := s.Create(t.Context(), Spec{Image: "room:1"})
	if err != nil {
		t.Fatal(err)
	}
	if st, err := s.State(t.Context(), id); err != nil || st.Status != StateNotStarted {
		t.Fatalf("State = %+v, %v; want not started", st, err)
	}
}

func TestTheStateOfAnUnknownRoomIsNotFound(t *testing.T) {
	t.Parallel()
	s, _, _ := service(DefaultLimits())
	if _, err := s.State(t.Context(), "nosuchroom"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("State = %v, want ErrNotFound", err)
	}
}

// A container made and never run (its start failed after the create) has
// exited nothing: its code is the daemon's zero, not the command's.
func TestAContainerNeverRunIsNotStarted(t *testing.T) {
	t.Parallel()
	s, e, id := started(t)
	e.mu.Lock()
	e.exits = map[string]docker.Exit{containerName(id): {}}
	e.mu.Unlock()
	if st, err := s.State(t.Context(), id); err != nil || st.Status != StateNotStarted {
		t.Fatalf("State = %+v, %v; want not started", st, err)
	}
}
