package codebox

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// The names of the errors the sandbox gives a script, beside JavaScript's.
const (
	timeoutErrorName = "TimeoutError"
	runtimeErrorName = "RuntimeError"
	limitErrorName   = "LimitError"
	sandboxErrorName = "SandboxError"
)

// cellFile is the name the script runs under, so its frames are found.
const cellFile = "cell.js"

var (
	errCompute = errors.New("compute")
	errStopped = errors.New("stopped")
)

// caller makes one of a script's calls through the brain: what it
// returned, or false when the cell was told to stop while it waited.
type caller func(tool string, args json.RawMessage) (message, bool)

// runCell runs one script in a VM of its own and says how it ended. stop is
// closed when the brain says the cell's time or run is over.
func runCell(m message, call caller, stop <-chan struct{}) message {
	done := message{Kind: kindDone, Cell: m.Cell}
	vm := goja.New()
	start := time.UnixMilli(m.Start)
	vm.SetTimeSource(func() time.Time { return start })
	vm.SetRandSource(rand.New(rand.NewSource(m.Seed)).Float64) //nolint:gosec // a script's Math.random, seeded so a replay is the same
	vm.SetMaxCallStackSize(5000)

	// Taken before the script runs, so a script that replaces JSON.stringify
	// changes only what it sends, never how the sandbox reads it.
	stringify, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	var logs logBuffer

	b := newBudget(m.Compute, func() { vm.Interrupt(errCompute) })
	defer b.stop()
	ended := make(chan struct{})
	defer close(ended)
	go func() {
		select {
		case <-stop:
			vm.Interrupt(errStopped)
		case <-ended:
		}
	}()

	_ = vm.Set("__call", func(c goja.FunctionCall) goja.Value {
		tool := c.Argument(0).String()
		if len(tool) > maxTool {
			return answer(vm, message{Err: fmt.Sprintf("a tool's name was %d bytes; a name is %d at most", len(tool), maxTool)})
		}
		args, err := jsonOf(stringify, c.Argument(1))
		switch {
		case err != nil:
			return answer(vm, message{Err: "the arguments could not be written as JSON: " + err.Error()})
		case len(args) == 0:
			args = "{}"
		case len(args) > maxArgs:
			return answer(vm, message{Err: fmt.Sprintf("the arguments were %d bytes; a call sends %d at most", len(args), maxArgs)})
		}
		b.pause()
		r, ok := call(tool, json.RawMessage(args))
		b.resume()
		if !ok {
			vm.Interrupt(errStopped)
			return goja.Undefined()
		}
		return answer(vm, r)
	})
	console := vm.NewObject()
	logLine := func(c goja.FunctionCall) goja.Value {
		parts := make([]string, len(c.Arguments))
		for i, a := range c.Arguments {
			parts[i] = textOf(stringify, a)
		}
		logs.write(strings.Join(parts, " ") + "\n")
		return goja.Undefined()
	}
	// The ones models write; each is a line in the logs, as log is.
	for _, name := range []string{"log", "info", "warn", "error", "debug"} {
		_ = console.Set(name, logLine)
	}
	_ = vm.Set("console", console)
	_ = vm.Set("print", logLine)

	finish := func(status agent.CellStatus, e *agent.ScriptError) message {
		if e != nil {
			e.Name, e.Message, e.Frame = clipText(e.Name, maxName), clipText(e.Message, maxText), clipText(e.Frame, maxName)
		}
		done.Status, done.Error, done.Logs = status, e, logs.String()
		return done
	}

	if _, err := vm.RunScript("prelude.js", m.Prelude); err != nil {
		var interrupted *goja.InterruptedError
		if errors.As(err, &interrupted) {
			return finish(uncaught(err, m.Compute)) // stopped before the script began
		}
		return finish(agent.CellError, &agent.ScriptError{Name: runtimeErrorName, Message: "the sandbox's prelude did not run: " + err.Error()})
	}
	prg, err := goja.Compile(cellFile, "(async () => {\n"+m.Source+"\n})()", false)
	if err != nil {
		return finish(agent.CellError, syntaxError(err))
	}
	v, err := vm.RunProgram(prg)
	if err != nil {
		return finish(uncaught(err, m.Compute))
	}
	p, ok := v.Export().(*goja.Promise)
	if !ok {
		return finish(agent.CellError, &agent.ScriptError{Name: runtimeErrorName, Message: "the script did not run as a function"})
	}
	switch p.State() {
	case goja.PromiseStatePending:
		return finish(agent.CellError, &agent.ScriptError{Name: runtimeErrorName, Message: "the script waited on something that never came"})
	case goja.PromiseStateRejected:
		return finish(agent.CellError, thrown(p.Result()))
	case goja.PromiseStateFulfilled:
		// its value, below
	default:
		// goja has no other state
	}
	value, err := jsonOf(stringify, p.Result())
	switch {
	case err != nil:
		return finish(agent.CellError, &agent.ScriptError{Name: "TypeError", Message: "the returned value could not be written as JSON: " + err.Error()})
	case len(value) > maxValue:
		return finish(agent.CellLimit, &agent.ScriptError{Name: limitErrorName, Message: fmt.Sprintf("the returned value was %d bytes; a script returns %d at most", len(value), maxValue)})
	}
	if value != "" {
		done.Value = json.RawMessage(value)
	}
	return finish(agent.CellOK, nil)
}

// answer is a call's result as the prelude reads it.
func answer(vm *goja.Runtime, r message) goja.Value {
	o := vm.NewObject()
	_ = o.Set("ok", r.Err == "" && r.OK)
	_ = o.Set("text", r.Text)
	_ = o.Set("error", r.Err)
	return o
}

// jsonOf is JSON.stringify of v: empty for what has no JSON, as undefined.
func jsonOf(stringify goja.Callable, v goja.Value) (string, error) {
	s, err := stringify(goja.Undefined(), v)
	if err != nil {
		return "", err
	}
	if goja.IsUndefined(s) {
		return "", nil
	}
	return s.String(), nil
}

// textOf is how console.log writes a value: a string as it is, else its
// JSON, else what String makes of it.
func textOf(stringify goja.Callable, v goja.Value) string {
	if s, ok := v.Export().(string); ok {
		return s
	}
	if s, err := jsonOf(stringify, v); err == nil && s != "" {
		return s
	}
	return v.String()
}

// syntaxError is a script that did not parse, at its own line.
func syntaxError(err error) *agent.ScriptError {
	var se *goja.CompilerSyntaxError
	if !errors.As(err, &se) {
		return &agent.ScriptError{Name: "SyntaxError", Message: err.Error()}
	}
	e := &agent.ScriptError{Name: "SyntaxError", Message: se.Message}
	if se.File != nil {
		pos := se.File.Position(se.Offset)
		e.Frame = frameAt(pos.Line, pos.Column)
	}
	return e
}

// uncaught is what no try can catch: the script's time, its stop, or a
// stack that ran out.
func uncaught(err error, compute time.Duration) (agent.CellStatus, *agent.ScriptError) {
	var (
		interrupted *goja.InterruptedError
		overflow    *goja.StackOverflowError
	)
	switch {
	case errors.As(err, &interrupted) && errors.Is(interrupted, errStopped):
		return agent.CellTimeout, &agent.ScriptError{Name: timeoutErrorName, Message: "the script was stopped"}
	case errors.As(err, &interrupted):
		return agent.CellTimeout, &agent.ScriptError{Name: timeoutErrorName, Message: fmt.Sprintf("the script ran past its %s of compute", compute)}
	case errors.As(err, &overflow):
		return agent.CellError, &agent.ScriptError{Name: "RangeError", Message: "Maximum call stack size exceeded", Frame: topFrame(overflow.String())}
	}
	return agent.CellError, &agent.ScriptError{Name: runtimeErrorName, Message: err.Error()}
}

// thrown is what the script threw: an error's name, message and frame, or
// any other value as text. Each read can run the script's own code (a
// getter, a Proxy, a toString) outside the VM's try, where a throw is a Go
// panic, so each is attempted alone.
func thrown(v goja.Value) *agent.ScriptError {
	e := &agent.ScriptError{Name: "Error", Message: "the script threw something that cannot be read"}
	attempt(func() { e.Message = v.String() })
	o, ok := v.(*goja.Object)
	if !ok {
		return e
	}
	attempt(func() {
		if n := o.Get("name"); n != nil && !goja.IsUndefined(n) {
			e.Name = n.String()
		}
	})
	attempt(func() {
		if msg := o.Get("message"); msg != nil && !goja.IsUndefined(msg) {
			e.Message = msg.String()
		}
	})
	attempt(func() {
		if s := o.Get("stack"); s != nil && !goja.IsUndefined(s) {
			e.Frame = topFrame(clipText(s.String(), 8<<10))
		}
	})
	return e
}

// attempt runs f, and a panic in it is as if it had not run.
func attempt(f func()) {
	defer func() { _ = recover() }()
	f()
}

// clipText keeps s to n bytes, at a rune.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cellPos is a position in the script as goja writes it in a stack.
var cellPos = regexp.MustCompile(regexp.QuoteMeta(cellFile) + `:(\d+):(\d+)`)

// topFrame is the first place in the script a stack names, at the script's
// own line: the wrapper adds one above it.
func topFrame(stack string) string {
	m := cellPos.FindStringSubmatch(stack)
	if m == nil {
		return ""
	}
	line, _ := strconv.Atoi(m[1])
	col, _ := strconv.Atoi(m[2])
	return frameAt(line, col)
}

func frameAt(line, col int) string {
	return fmt.Sprintf("line %d, column %d", max(line-1, 1), col)
}

// logBuffer keeps a script's logs to maxLogs: the head, and the latest of
// the rest.
type logBuffer struct {
	head, tail []byte
	cut        bool
}

func (l *logBuffer) write(s string) {
	half := maxLogs / 2
	if room := half - len(l.head); room > 0 {
		n := min(room, len(s))
		l.head = append(l.head, s[:n]...)
		s = s[n:]
	}
	l.tail = append(l.tail, s...)
	if len(l.tail) > 2*half {
		l.tail = append(l.tail[:0], l.tail[len(l.tail)-half:]...)
		l.cut = true
	}
}

func (l *logBuffer) String() string {
	half := maxLogs / 2
	tail := l.tail
	if len(tail) > half {
		tail, l.cut = tail[len(tail)-half:], true
	}
	if !l.cut {
		return string(l.head) + string(tail)
	}
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return strings.ToValidUTF8(string(l.head), "") + "\n…\n" + string(tail)
}
