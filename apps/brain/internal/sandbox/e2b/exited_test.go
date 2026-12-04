package e2b

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// envdRoom is envd as Exited meets it: its processes, how it answers a
// Connect to the tagged one, and the shim's exit file, none when empty, or
// how it answers a read of it.
type envdRoom struct {
	processes func(w http.ResponseWriter)
	connect   func(w http.ResponseWriter)
	exitFile  string
	files     func(w http.ResponseWriter)
}

func listed(body string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func exitedWith(t *testing.T, e envdRoom) (*sandbox.Exit, *fake, error) {
	t.Helper()
	f := &fake{
		api: func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				getOK(w, r)
				return
			}
			okCreate(w, r)
		},
		envd: func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/process.Process/List":
				e.processes(w)
			case "/process.Process/Connect":
				e.connect(w)
			case "/files":
				if e.files != nil {
					e.files(w)
					return
				}
				if e.exitFile == "" {
					writeJSON(w, 404, map[string]any{"code": 404, "message": "path not found"})
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte(e.exitFile))
			default:
				t.Errorf("unexpected envd call %s", r.URL.Path)
			}
		},
	}
	c, room := createRoom(t, f)
	exit, err := c.Exited(t.Context(), room)
	return exit, f, err
}

func endEvent(code int) []byte {
	return envelope(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": code, "exited": true, "status": "exit status 1"}}})
}

func exitFileOf(code int, output string) string {
	b, _ := json.Marshal(shimExit{ExitCode: code, Output: output})
	return string(b)
}

var noProcesses = listed(`{"processes":[]}`)

// forgot is envd past the time it keeps an exit, as an HTTP error.
func forgot(w http.ResponseWriter) {
	writeJSON(w, 404, map[string]any{"code": "not_found", "message": "process with tag openarity not found"})
}

// exampleExitFile is the exit file as the shim writes it: the shim's test
// writes this same example, so the two sides keep to one JSON.
const exampleExitFile = `{"exit_code":1,"output":"error: no such package mail-mcp-typo\n"}`

// A room whose envd still runs a process has not exited, tagged or not: a
// room an older brain started has no tag.
func TestExitedIsNothingWhileAProcessRuns(t *testing.T) {
	for name, list := range map[string]string{
		"tagged":   `{"processes":[{"config":{"cmd":"/bin/bash"},"pid":7,"tag":"openarity"}]}`,
		"untagged": `{"processes":[{"config":{"cmd":"/bin/bash"},"pid":7}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			// An exit file a run before left is never read while one runs.
			exit, _, err := exitedWith(t, envdRoom{
				processes: listed(list),
				connect:   func(http.ResponseWriter) { t.Error("connected to a running room's process") },
				files:     func(http.ResponseWriter) { t.Error("read the exit file of a running room") },
			})
			if exit != nil || err != nil {
				t.Fatalf("Exited = %+v, %v; want nil, nil", exit, err)
			}
		})
	}
}

// An ended process is the code envd keeps and the output the shim left.
func TestExitedIsEnvdsCodeAndTheShimsOutput(t *testing.T) {
	exit, f, err := exitedWith(t, envdRoom{
		processes: noProcesses,
		connect:   func(w http.ResponseWriter) { connectStream(w, endEvent(1)) },
		exitFile:  exitFileOf(1, "error: no such package\nsandbox: the MCP server exited"),
	})
	if err != nil || exit == nil || exit.Code != 1 || exit.NoCode || exit.Output != "error: no such package\nsandbox: the MCP server exited" {
		t.Fatalf("Exited = %+v, %v", exit, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if !strings.HasPrefix(c.Host, "49983-") {
			continue
		}
		if c.Header.Get("X-Access-Token") != envdToken {
			t.Errorf("%s without the envd token", c.Path)
		}
		switch c.Path {
		case "/process.Process/Connect":
			if string(c.Body[5:]) != `{"process":{"tag":"openarity"}}` {
				t.Errorf("connect asked for %s", c.Body[5:])
			}
		case "/files":
			// The path the brain tells the shim, as the brain's default user.
			if c.Header.Get("Authorization") == "" {
				t.Error("files read without the user")
			}
		}
	}
}

// Past the time envd keeps an exit, the shim's file has the code; with no
// file either, the exit is told without one.
func TestExitedAfterEnvdForgotIt(t *testing.T) {
	exit, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: forgot, exitFile: exitFileOf(1, "the reason")})
	if err != nil || exit == nil || exit.Code != 1 || exit.NoCode || exit.Output != "the reason" {
		t.Fatalf("with the file: Exited = %+v, %v", exit, err)
	}
	endForgot := func(w http.ResponseWriter) {
		connectStream(w, envelope(flagEndStream, map[string]any{"error": map[string]any{"code": "not_found", "message": "gone"}}))
	}
	exit, _, err = exitedWith(t, envdRoom{processes: noProcesses, connect: endForgot})
	if err != nil || exit == nil || !exit.NoCode || exit.Output != "" {
		t.Fatalf("with nothing: Exited = %+v, %v; want an exit with no code", exit, err)
	}
}

// A process started again between List and Connect is running.
func TestExitedIsNothingWhenTheProcessStartedAgain(t *testing.T) {
	exit, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: func(w http.ResponseWriter) { connectStream(w, startEvent(9)) }})
	if exit != nil || err != nil {
		t.Fatalf("Exited = %+v, %v; want nil, nil", exit, err)
	}
}

// envd failing is an error, and never carries a token.
func TestExitedSaysAnEnvdThatFails(t *testing.T) {
	failing := func(w http.ResponseWriter) {
		writeJSON(w, 503, map[string]any{"code": "unavailable", "message": "token " + envdToken})
	}
	_, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: failing})
	if err == nil || strings.Contains(err.Error(), envdToken) || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err = %v", err)
	}
}

func TestExitedOfAGoneSandboxIsErrNotFound(t *testing.T) {
	f := &fake{api: func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			writeJSON(w, 404, map[string]any{"code": 404, "message": "sandbox not found"})
			return
		}
		okCreate(w, r)
	}}
	c, room := createRoom(t, f)
	if _, err := c.Exited(t.Context(), room); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// The exit file as the shim writes it reads as the shim meant it.
func TestTheExitFileIsReadAsTheShimWritesIt(t *testing.T) {
	exit, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: forgot, exitFile: exampleExitFile})
	if err != nil || exit == nil || exit.Code != 1 || exit.NoCode || exit.Output != "error: no such package mail-mcp-typo" {
		t.Fatalf("Exited = %+v, %v", exit, err)
	}
}

// envd's code is the one told, when it has one; the output is still the
// file's, and with no file there is none.
func TestEnvdsCodeIsTheOneTold(t *testing.T) {
	killed := func(w http.ResponseWriter) { connectStream(w, endEvent(137)) }
	exit, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: killed, exitFile: exitFileOf(1, "the reason")})
	if err != nil || exit == nil || exit.Code != 137 || exit.Output != "the reason" {
		t.Fatalf("with a file: Exited = %+v, %v; want 137 and the file's output", exit, err)
	}
	exit, _, err = exitedWith(t, envdRoom{processes: noProcesses, connect: killed})
	if err != nil || exit == nil || exit.Code != 137 || exit.NoCode || exit.Output != "" {
		t.Fatalf("with none: Exited = %+v, %v; want 137 and no output", exit, err)
	}
	exit, _, err = exitedWith(t, envdRoom{processes: noProcesses, connect: forgot})
	if err != nil || exit == nil || !exit.NoCode {
		t.Fatalf("forgotten, with none: Exited = %+v, %v; want no code", exit, err)
	}
}

// The exit file at its largest, every byte escaped as JSON writes it, is
// read whole.
func TestTheLargestExitFileIsReadWhole(t *testing.T) {
	output := strings.Repeat("\x1b", sandbox.ExitOutputBytes-len("the reason")) + "the reason"
	file := exitFileOf(1, output)
	if len(file) < 6*(sandbox.ExitOutputBytes-len("the reason")) {
		t.Fatalf("the file is %d bytes, not the worst case", len(file))
	}
	exit, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: forgot, exitFile: file})
	if err != nil || exit == nil || exit.NoCode || !strings.HasSuffix(exit.Output, "the reason") {
		t.Fatalf("Exited = %+v, %v; want the file's code and output", exit, err)
	}
}

// An exit file that cannot be read leaves the exit told without it.
func TestAnExitFileThatCannotBeReadLeavesTheExit(t *testing.T) {
	for name, files := range map[string]func(http.ResponseWriter){
		"500":      func(w http.ResponseWriter) { writeJSON(w, 500, map[string]any{"message": "disk"}) },
		"not JSON": func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>")) },
		"empty":    func(w http.ResponseWriter) { w.WriteHeader(200) },
	} {
		t.Run(name, func(t *testing.T) {
			ended := func(w http.ResponseWriter) { connectStream(w, endEvent(2)) }
			exit, _, err := exitedWith(t, envdRoom{processes: noProcesses, connect: ended, files: files})
			if err != nil || exit == nil || exit.Code != 2 || exit.Output != "" {
				t.Fatalf("Exited = %+v, %v; want code 2 and no output", exit, err)
			}
		})
	}
}

// A List that fails is an error, which never carries a token, and no exit.
func TestAListThatFailsIsAnError(t *testing.T) {
	for name, list := range map[string]func(http.ResponseWriter){
		"401": func(w http.ResponseWriter) {
			writeJSON(w, 401, map[string]any{"code": "unauthenticated", "message": "bad " + envdToken})
		},
		"not JSON": func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>")) },
	} {
		t.Run(name, func(t *testing.T) {
			exit, _, err := exitedWith(t, envdRoom{processes: list, connect: forgot})
			if err == nil || exit != nil || strings.Contains(err.Error(), envdToken) {
				t.Fatalf("Exited = %+v, %v; want an error without the token", exit, err)
			}
		})
	}
}
