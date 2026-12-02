package codebox

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"runtime/debug"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// Role is the argument the brain's binary is started with to be a child.
const Role = "codebox"

// How a child ends.
const (
	exitOK     = 0
	exitUsage  = 2 // a bad flag, or limits that could not be set: its stderr says which
	exitMemory = 3 // past its memory cap: the brain tells every cell in it
)

const pastMemory = "past the memory cap"

// Main is `brain codebox`: it holds itself to its memory, says it is ready,
// and runs the cells it reads on in until in closes. It returns the exit
// code; main exits with it.
func Main(args []string, in io.Reader, out, errOut io.Writer) int {
	fs := flag.NewFlagSet(Role, flag.ContinueOnError)
	fs.SetOutput(errOut)
	memory := fs.Int64("memory", 0, "the most bytes this process holds")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *memory < minMemory {
		fmt.Fprintf(errOut, "codebox: --memory is %d; a child needs %d at least\n", *memory, minMemory)
		return exitUsage
	}
	over, err := protect(*memory)
	if err != nil {
		fmt.Fprintf(errOut, "codebox: %v\n", err)
		return exitUsage
	}
	// The collector works harder as the cap nears, so garbage is freed
	// before the watch counts it as the script's.
	debug.SetMemoryLimit(*memory * 9 / 10)

	served := make(chan struct{})
	go func() {
		serve(in, out, errOut, runCell)
		close(served)
	}()
	select {
	case <-served:
		return exitOK
	case <-over:
		fmt.Fprintln(errOut, pastMemory)
		return exitMemory
	}
}

// cellIO is what the loop routes to one running cell.
type cellIO struct {
	results  chan message
	stop     chan struct{}
	stopOnce sync.Once
}

func (c *cellIO) halt() { c.stopOnce.Do(func() { close(c.stop) }) }

// cellRunner runs one cell: runCell, or a test's.
type cellRunner func(m message, call caller, stop <-chan struct{}) message

// serve reads messages until in closes: a cell starts its own goroutine, a
// result or a stop goes to its cell. Every line written goes out whole.
func serve(in io.Reader, out, errOut io.Writer, run cellRunner) {
	var wmu sync.Mutex
	send := func(m message) error {
		b, err := encode(m)
		if err != nil {
			return err
		}
		wmu.Lock()
		defer wmu.Unlock()
		_, err = out.Write(b)
		return err
	}
	_ = send(message{Kind: kindReady})

	var (
		mu    sync.Mutex
		cells = map[uint64]*cellIO{}
		wg    sync.WaitGroup
	)
	sc := newScanner(in)
	for sc.Scan() {
		var m message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			fmt.Fprintf(errOut, "codebox: a line from the brain is not a message: %v\n", err)
			continue
		}
		mu.Lock()
		c := cells[m.Cell]
		mu.Unlock()
		switch m.Kind {
		case kindCell:
			if c != nil {
				fmt.Fprintf(errOut, "codebox: cell %d was sent twice\n", m.Cell)
				continue
			}
			c = &cellIO{results: make(chan message, 1), stop: make(chan struct{})}
			mu.Lock()
			cells[m.Cell] = c
			mu.Unlock()
			wg.Go(func() {
				done := message{Kind: kindDone, Cell: m.Cell}
				defer func() {
					mu.Lock()
					delete(cells, m.Cell)
					mu.Unlock()
					if r := recover(); r != nil {
						// Only this cell: its neighbours in the process go on.
						fmt.Fprintf(errOut, "codebox: a cell panicked: %T\n%s\n", r, debug.Stack())
						done = faulted(m.Cell)
					}
					_ = send(done) // its value, logs and error are each capped well under a line
				}()
				done = run(m, func(tool string, args json.RawMessage) (message, bool) {
					if err := send(message{Kind: kindCall, Cell: m.Cell, Tool: tool, Args: args}); err != nil {
						return message{Err: "the call could not be sent: " + err.Error()}, true
					}
					select {
					case r := <-c.results:
						return r, true
					case <-c.stop:
						return message{}, false
					}
				}, c.stop)
			})
		case kindResult:
			if c != nil {
				select {
				case c.results <- m:
				default:
					fmt.Fprintf(errOut, "codebox: cell %d was sent a result it did not ask for\n", m.Cell)
				}
			}
		case kindStop:
			if c != nil {
				c.halt()
			}
		case kindReady, kindCall, kindDone:
			fmt.Fprintf(errOut, "codebox: the brain sent a %s, which only a child sends\n", m.Kind)
		default:
			fmt.Fprintf(errOut, "codebox: the brain sent a %q, which is no kind of message\n", m.Kind)
		}
	}
	mu.Lock()
	for _, c := range cells {
		c.halt()
	}
	mu.Unlock()
	// A cell the stop cannot reach (a regular expression mid-match) is not
	// waited for: with the brain gone, the process ends anyway.
	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()
	t := time.NewTimer(hardGrace)
	defer t.Stop()
	select {
	case <-drained:
	case <-t.C:
	}
}

// faultMessage is what a cell that broke the sandbox itself is told, and
// what the brain logs it by.
const faultMessage = "the sandbox failed while running the script"

// faulted is what a cell that broke the sandbox itself is told.
func faulted(cell uint64) message {
	return message{Kind: kindDone, Cell: cell, Status: agent.CellError, Error: &agent.ScriptError{Name: sandboxErrorName, Message: faultMessage}}
}
