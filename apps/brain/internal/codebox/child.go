package codebox

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"sync"
)

// Role is the argument the brain's binary is started with to be a child.
const Role = "codebox"

// How a child ends.
const (
	exitOK     = 0
	exitUsage  = 2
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
	served := make(chan struct{})
	go func() {
		serve(in, out)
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

// serve reads messages until in closes: a cell starts its own goroutine, a
// result or a stop goes to its cell. Every line written goes out whole.
func serve(in io.Reader, out io.Writer) {
	var wmu sync.Mutex
	send := func(m message) {
		b, _ := json.Marshal(m)
		wmu.Lock()
		defer wmu.Unlock()
		_, _ = out.Write(append(b, '\n'))
	}
	send(message{Kind: kindReady})

	var (
		mu    sync.Mutex
		cells = map[uint64]*cellIO{}
		wg    sync.WaitGroup
	)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), maxMessage)
	for sc.Scan() {
		var m message
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		mu.Lock()
		c := cells[m.Cell]
		mu.Unlock()
		switch m.Kind {
		case kindCell:
			if c != nil {
				continue
			}
			c = &cellIO{results: make(chan message, 1), stop: make(chan struct{})}
			mu.Lock()
			cells[m.Cell] = c
			mu.Unlock()
			wg.Go(func() {
				done := runCell(m, func(tool string, args json.RawMessage) (message, bool) {
					send(message{Kind: kindCall, Cell: m.Cell, Tool: tool, Args: args})
					select {
					case r := <-c.results:
						return r, true
					case <-c.stop:
						return message{}, false
					}
				}, c.stop)
				mu.Lock()
				delete(cells, m.Cell)
				mu.Unlock()
				send(done)
			})
		case kindResult:
			if c != nil {
				select {
				case c.results <- m:
				default: // a result nobody asked for
				}
			}
		case kindStop:
			if c != nil {
				c.halt()
			}
		case kindReady, kindCall, kindDone:
			// a child's own words, never sent to it
		default:
		}
	}
	mu.Lock()
	for _, c := range cells {
		c.halt()
	}
	mu.Unlock()
	wg.Wait()
}
