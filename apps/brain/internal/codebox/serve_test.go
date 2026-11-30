package codebox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A child says it is ready, runs cells routed by number, and stops when
// its input closes, stopping what it runs.
func TestAChildServesUntilItsInputCloses(t *testing.T) {
	t.Parallel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan struct{})
	go func() {
		serve(inR, outW, io.Discard, runCell)
		_ = outW.Close()
		close(served)
	}()
	got := make(chan message, 8)
	go func() {
		lines := bufio.NewScanner(outR)
		for lines.Scan() {
			var m message
			_ = json.Unmarshal(lines.Bytes(), &m)
			got <- m
		}
	}()
	read := func() message {
		t.Helper()
		select {
		case m := <-got:
			return m
		case <-time.After(5 * time.Second):
			t.Fatal("the child said nothing")
			return message{}
		}
	}
	write := func(m message) {
		b, _ := json.Marshal(m)
		_, _ = inW.Write(append(b, '\n'))
	}
	if m := read(); m.Kind != kindReady {
		t.Fatalf("first = %+v", m)
	}
	c := cellOf(`return (await tools.echo({a: 1})).a + 1`)
	c.Cell = 9
	write(c)
	if m := read(); m.Kind != kindCall || m.Cell != 9 || m.Tool != "echo" {
		t.Fatalf("call = %+v", m)
	}
	write(message{Kind: kindResult, Cell: 8, OK: true, Text: `{"a":100}`}) // another cell's: ignored
	write(message{Kind: kindResult, Cell: 9, OK: true, Text: `{"a":41}`})
	if m := read(); m.Kind != kindDone || m.Cell != 9 || string(m.Value) != "42" {
		t.Fatalf("done = %+v", m)
	}

	// A cell left running is stopped when the input closes.
	loop := cellOf(`while (true) {}`)
	loop.Cell, loop.Compute = 10, time.Minute
	write(loop)
	write(message{Kind: "nonsense"})
	_, _ = inW.Write([]byte("not json\n"))
	_ = inW.Close()
	if m := read(); m.Kind != kindDone || m.Status != agent.CellTimeout {
		t.Fatalf("the running cell = %+v", m)
	}
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the child did not stop")
	}
}

func TestAStopReachesItsCell(t *testing.T) {
	t.Parallel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go serve(inR, outW, io.Discard, runCell)
	lines := bufio.NewScanner(outR)
	lines.Scan() // ready
	loop := cellOf(`while (true) {}`)
	loop.Cell, loop.Compute = 3, time.Minute
	b, _ := json.Marshal(loop)
	_, _ = inW.Write(append(b, '\n'))
	b, _ = json.Marshal(message{Kind: kindStop, Cell: 3})
	_, _ = inW.Write(append(b, '\n'))
	lines.Scan()
	var m message
	_ = json.Unmarshal(lines.Bytes(), &m)
	if m.Cell != 3 || m.Status != agent.CellTimeout || m.Error.Message != "the script was stopped" {
		t.Errorf("got %+v", m)
	}
	_ = inW.Close()
}

func TestMainRefusesWhatCannotWork(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no memory", nil},
		{"too little", []string{"--memory", "1024"}},
		{"bad flag", []string{"--nope"}},
	} {
		var errOut bytes.Buffer
		if code := Main(tc.args, strings.NewReader(""), io.Discard, &errOut); code != exitUsage {
			t.Errorf("%s: exit %d, %s", tc.name, code, errOut.String())
		}
	}
	// Past its flags Main limits its whole process, so it runs as the
	// child it is, never in the test binary.
	out, err := exec.CommandContext(t.Context(), os.Args[0], Role, "--memory", "268435456").Output()
	if err != nil || !strings.Contains(string(out), `"k":"ready"`) {
		t.Errorf("a child whose input is empty: %v, %q", err, out)
	}
}

// A script the stop cannot reach is not waited for once the brain is gone:
// the child ends within the grace.
func TestAChildDoesNotWaitOnARunawayOnceItsInputCloses(t *testing.T) {
	t.Parallel()

	inR, inW := io.Pipe()
	started := make(chan struct{})
	var once sync.Once
	run := func(m message, _ caller, stop <-chan struct{}) message {
		return runCell(m, func(string, json.RawMessage) (message, bool) {
			once.Do(func() { close(started) })
			return message{OK: true, Text: "{}"}, true
		}, stop)
	}
	served := make(chan struct{})
	go func() {
		serve(inR, io.Discard, io.Discard, run)
		close(served)
	}()
	regex := cellOf(`await tools.echo({}); /(a+)+$/.test("a".repeat(40) + "b")`)
	regex.Compute = time.Minute
	b, _ := encode(regex)
	_, _ = inW.Write(b)
	select {
	case <-started: // the next thing the cell does is its regular expression
	case <-time.After(5 * time.Second):
		t.Fatal("the cell never reached its call")
	}
	_ = inW.Close()
	select {
	case <-served:
	case <-time.After(hardGrace + 5*time.Second):
		t.Fatal("the child waited on its runaway")
	}
}

// A line too large for the wire is never written: a done becomes a short
// limit, and a call the script's own error.
func TestNothingTooLargeForTheWireIsWritten(t *testing.T) {
	t.Parallel()

	if _, err := encode(message{Kind: kindDone, Logs: strings.Repeat("x", maxMessage)}); !errors.Is(err, errTooLong) {
		t.Errorf("a done past the limit = %v", err)
	}
	// No HTML escaping: 4 MiB of "<" stays 4 MiB.
	b, err := encode(message{Kind: kindCall, Args: json.RawMessage(`"` + strings.Repeat("<", maxArgs-2) + `"`)})
	if err != nil || len(b) > maxArgs+64 {
		t.Errorf("4 MiB of < = %d bytes, %v", len(b), err)
	}
	if m := faulted(6); m.Cell != 6 || m.Error.Name != sandboxErrorName {
		t.Errorf("faulted = %+v", m)
	}
}

// A cell that panics the sandbox ends alone: its neighbour goes on.
func TestACellThatPanicsEndsAlone(t *testing.T) {
	t.Parallel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	run := func(m message, call caller, stop <-chan struct{}) message {
		if m.Source == "panic" {
			panic("a bug in the sandbox")
		}
		return runCell(m, call, stop)
	}
	go serve(inR, outW, io.Discard, run)
	lines := bufio.NewScanner(outR)
	lines.Scan() // ready
	bad := cellOf("panic")
	bad.Cell = 1
	good := cellOf("return 2")
	good.Cell = 2
	for _, m := range []message{bad, good} {
		b, _ := encode(m)
		_, _ = inW.Write(b)
	}
	got := map[uint64]message{}
	for len(got) < 2 && lines.Scan() {
		var m message
		_ = json.Unmarshal(lines.Bytes(), &m)
		got[m.Cell] = m
	}
	if got[1].Error == nil || got[1].Error.Name != sandboxErrorName || got[2].Status != agent.CellOK {
		t.Errorf("the panicking cell = %+v, its neighbour = %+v", got[1], got[2])
	}
	_ = inW.Close()
}
