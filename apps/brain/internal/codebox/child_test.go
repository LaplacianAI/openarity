package codebox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"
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
		serve(inR, outW)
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
	go serve(inR, outW)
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

	for name, args := range map[string][]string{
		"no memory":  nil,
		"too little": {"--memory", "1024"},
		"bad flag":   {"--nope"},
	} {
		var errOut bytes.Buffer
		if code := Main(args, strings.NewReader(""), io.Discard, &errOut); code != exitUsage {
			t.Errorf("%s: exit %d, %s", name, code, errOut.String())
		}
	}
	var out bytes.Buffer
	if code := Main([]string{"--memory", "268435456"}, strings.NewReader(""), &out, io.Discard); code != exitOK || !strings.Contains(out.String(), `"k":"ready"`) {
		t.Errorf("a child whose input is empty: exit %d, %q", code, out.String())
	}
}
