package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain runs this binary as a minimal stdio MCP server when asked: it
// answers initialize, then either waits for stdin to close or exits.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "fake-mcp-server" && os.Args[2] == "fail-at-start" {
		os.Stderr.WriteString(strings.Repeat("noise\n", 4000) + "error: no such package mail-mcp-typo\n")
		os.Exit(3)
	}
	if len(os.Args) > 1 && os.Args[1] == "fake-mcp-server" {
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(in.Bytes(), &msg)
			if msg.Method == "initialize" {
				os.Stdout.WriteString(`{"jsonrpc":"2.0","id":` + string(msg.ID) +
					`,"result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"f","version":"1"}}}` + "\n")
				if len(os.Args) > 2 && os.Args[2] == "then-exit" {
					os.Exit(4)
				}
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestParse(t *testing.T) {
	withToken := env(map[string]string{"SHIM_TOKEN": "t"})
	c, err := parse([]string{"shim", "--listen", "127.0.0.1:9", "--", "npx", "--offline", "pkg"}, withToken)
	if err != nil {
		t.Fatal(err)
	}
	if c.role != roleShim || c.listen != "127.0.0.1:9" || c.token != "t" || strings.Join(c.argv, " ") != "npx --offline pkg" {
		t.Errorf("parsed %+v", c)
	}
	if c, _ := parse([]string{"shim", "--", "x"}, withToken); c.listen != ":8080" {
		t.Errorf("default listen = %q", c.listen)
	}

	for _, bad := range []struct {
		name string
		args []string
		env  func(string) string
		says string
	}{
		{"no role", nil, withToken, "usage"},
		{"an unknown role", []string{"launch"}, withToken, "unknown role"},
		{"no command", []string{"shim"}, withToken, "command after --"},
		{"an unknown flag", []string{"shim", "--nope", "--", "x"}, withToken, "nope"},
		{"no token", []string{"shim", "--", "x"}, env(nil), "SHIM_TOKEN"},
		{"relative exit file", []string{"shim", "--", "x"}, env(map[string]string{"SHIM_TOKEN": "t", ShimExitFileEnv: "exit.json"}), ShimExitFileEnv},
	} {
		t.Run(bad.name, func(t *testing.T) {
			_, err := parse(bad.args, bad.env)
			if err == nil || !strings.Contains(err.Error(), bad.says) {
				t.Errorf("error = %v, want one saying %q", err, bad.says)
			}
		})
	}
}

// freeAddr reserves an ephemeral port, as the brain's tests do.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func TestTheShimServesUntilToldToStop(t *testing.T) {
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"shim", "--listen", addr, "--", os.Args[0], "fake-mcp-server"},
			env(map[string]string{"SHIM_TOKEN": "t"}), &bytes.Buffer{})
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/healthz", nil)
		if res, err := http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the shim never became healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Errorf("a shim told to stop returned %v", err)
	}
}

func TestTheShimFailsWhenItsServerExits(t *testing.T) {
	err := run(t.Context(), []string{"shim", "--listen", freeAddr(t), "--", os.Args[0], "fake-mcp-server", "then-exit"},
		env(map[string]string{"SHIM_TOKEN": "t"}), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "exited") {
		t.Errorf("error = %v, want the server's exit", err)
	}
}

// A shim given an exit file leaves its code and the end of its output there
// when it fails, the server's own last line and its own reason among it.
func TestAFailingShimLeavesItsExitFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exit.json")
	if err := os.WriteFile(path, []byte(`{"exit_code":9,"output":"an earlier start"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(t.Context(), []string{"shim", "--listen", freeAddr(t), "--", os.Args[0], "fake-mcp-server", "fail-at-start"},
		env(map[string]string{"SHIM_TOKEN": "t", ShimExitFileEnv: path}), &bytes.Buffer{})
	if err == nil {
		t.Fatal("the shim did not fail")
	}
	raw, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatal(rerr)
	}
	var got exitRecord
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.ExitCode != exitCode || len(got.Output) > exitOutputBytes ||
		!strings.Contains(got.Output, "error: no such package mail-mcp-typo") ||
		!strings.HasSuffix(got.Output, "sandbox: "+err.Error()+"\n") {
		t.Errorf("exit file = code %d, %d bytes ending %q", got.ExitCode, len(got.Output), got.Output[max(0, len(got.Output)-120):])
	}
}

// A shim told to stop leaves no exit file, and none from before.
func TestAShimToldToStopLeavesNoExitFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exit.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := run(ctx, []string{"shim", "--listen", freeAddr(t), "--", os.Args[0], "fake-mcp-server"},
		env(map[string]string{"SHIM_TOKEN": "t", ShimExitFileEnv: path}), &bytes.Buffer{}); err != nil {
		t.Fatalf("a shim told to stop returned %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("exit file: %v, want none", err)
	}
}

func TestTheShimFailsWhenItsServerCannotStart(t *testing.T) {
	err := run(t.Context(), []string{"shim", "--", "/no/such/server"},
		env(map[string]string{"SHIM_TOKEN": "t"}), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "starting the MCP server") {
		t.Errorf("error = %v", err)
	}
}

// exampleExitFile is the exit file the brain's test reads (apps/brain,
// internal/sandbox/e2b, exampleExitFile): the two sides keep to one JSON.
const exampleExitFile = `{"exit_code":1,"output":"error: no such package mail-mcp-typo\n"}`

func TestTheExitFileIsTheJSONTheBrainReads(t *testing.T) {
	b, err := json.Marshal(exitRecord{ExitCode: 1, Output: "error: no such package mail-mcp-typo\n"})
	if err != nil || string(b) != exampleExitFile {
		t.Fatalf("exit file = %s, %v; want %s", b, err, exampleExitFile)
	}
}

// The kept output is its end, without the line the cut lands in unless it is
// the only one.
func TestTheTailKeepsItsEndInWholeLines(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"short":         {"a\nb\n", "a\nb\n"},
		"cut in a line": {strings.Repeat("x", 20) + "\nthe reason\n", "the reason\n"},
		"one line":      {strings.Repeat("x", 20) + "the reason\n", strings.Repeat("x", 5) + "the reason\n"},
	} {
		t.Run(name, func(t *testing.T) {
			tl := &tail{limit: 16}
			for _, b := range []byte(c.in) {
				_, _ = tl.Write([]byte{b})
			}
			if got := tl.String(); got != c.want {
				t.Fatalf("tail = %q, want %q", got, c.want)
			}
		})
	}
}

// An old exit file that cannot be removed is emptied, which the brain reads
// as none, and the shim serves; one that can be neither removed nor emptied
// fails the start, rather than be read as this start's.
func TestAnOldExitFileIsRemovedOrEmptiedOrTheStartFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes a file from a directory it may not write")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "exit.json")
	if err := os.WriteFile(path, []byte(`{"exit_code":9,"output":"an earlier start"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil { // the file stays writable; removing it is refused
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := run(ctx, []string{"shim", "--listen", freeAddr(t), "--", os.Args[0], "fake-mcp-server"},
		env(map[string]string{"SHIM_TOKEN": "t", ShimExitFileEnv: path}), &bytes.Buffer{}); err != nil {
		t.Fatalf("the shim did not serve: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || len(b) != 0 {
		t.Errorf("old exit file = %q, %v; want it emptied", b, err)
	}

	stuck := filepath.Join(t.TempDir(), "exit.json")
	if err := os.Mkdir(stuck, 0o700); err != nil { // a directory with a file in it: neither works
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stuck, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Bounded, so a shim that serves anyway ends the test, which then fails.
	ctx2, cancel2 := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel2()
	err := run(ctx2, []string{"shim", "--listen", freeAddr(t), "--", os.Args[0], "fake-mcp-server"},
		env(map[string]string{"SHIM_TOKEN": "t", ShimExitFileEnv: stuck}), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "neither removed") {
		t.Fatalf("err = %v, want the start refused", err)
	}
}

// A file that cannot be removed and is not there to empty, as a read-only
// filesystem may answer, is no reason to refuse the start.
func TestAnExitFileGoneWhenItIsEmptiedIsCleared(t *testing.T) {
	readOnly := func(string) error { return syscall.EROFS }
	gone := func(string, int64) error { return fs.ErrNotExist }
	if err := clearWith("/tmp/x", readOnly, gone); err != nil {
		t.Fatalf("clear = %v, want nothing to clear", err)
	}
	stuck := func(string, int64) error { return syscall.EROFS }
	if err := clearWith("/tmp/x", readOnly, stuck); err == nil {
		t.Fatal("a file neither removed nor emptied was cleared")
	}
}
