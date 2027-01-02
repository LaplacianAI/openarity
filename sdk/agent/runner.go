package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type Runner struct {
	clientFor ClientFactory
	patterns  map[PatternName]Pattern
	code      CodeRuntime
}

func New(clientFor ClientFactory, patterns ...Pattern) (*Runner, error) {
	if clientFor == nil {
		return nil, errors.New("no ClientFactory was given, so no run could ever reach a model")
	}
	if len(patterns) == 0 {
		return nil, errors.New("no patterns were registered, so every run would be refused")
	}

	byName := make(map[PatternName]Pattern, len(patterns))
	for _, l := range patterns {
		if l == nil {
			return nil, errors.New("a nil Pattern was registered")
		}
		name := l.Name()
		if name == "" {
			return nil, fmt.Errorf("a %T registered under an empty name", l)
		}
		if existing, taken := byName[name]; taken {
			return nil, fmt.Errorf("%T and %T both claim the pattern name %q", existing, l, name)
		}
		byName[name] = l
	}

	return &Runner{clientFor: clientFor, patterns: byName}, nil
}

// ErrRunEnded is what Wait returns for a run whose goroutine was ended under
// it, by runtime.Goexit, before it finished: it neither answered nor
// panicked. A Run that ended so then refuses steers with ErrRunFinished, as
// any finished run does.
var ErrRunEnded = errors.New("the run's goroutine was ended before the run finished")

// Start runs the spec on a goroutine of its own and returns at once; Wait
// returns what the run came to. A panic in the model client, the pattern or a
// tool ends the run and not the process: Wait returns a *PanicError, and of
// the Result only UnappliedSteers, as nothing else of a run cut short is
// known, and no transcript is saved past what its requests already saved. A
// run whose goroutine is ended by runtime.Goexit returns ErrRunEnded the same
// way. Either way the run then takes no steer, note or wrap-up.
func (r *Runner) Start(ctx context.Context, spec Spec, msgs []Message,
	endpoint Endpoint, events chan<- Event,
) *Run {
	run := &Run{box: &steerBox{}, compact: &compactHandle{}, done: make(chan struct{})}

	go func() {
		defer close(run.done)
		// A panic in the model client, the pattern or a tool ends this run,
		// not the process every other run shares; a Goexit ends it too, and
		// is not read as an answer.
		completed := false
		defer func() {
			p := recover()
			switch {
			case p != nil:
				run.result = Result{UnappliedSteers: run.box.close()}
				run.err = NewPanicError(p)
			case !completed:
				run.result = Result{UnappliedSteers: run.box.close()}
				run.err = ErrRunEnded
			}
		}()
		result, err := r.run(ctx, spec, msgs, endpoint, events, run.box, run.compact)
		result.UnappliedSteers = run.box.close()
		run.result, run.err = result, err
		completed = true
	}()

	return run
}

type Run struct {
	box     *steerBox
	compact *compactHandle
	done    chan struct{}

	result Result
	err    error
}

func (run *Run) Steer(text string) error { return run.box.add(text) }

// WrapUp asks the run to finish: text reaches the model on its next request,
// as the caller's words rather than the user's, and from now on every tool
// refuses with it. Asking twice keeps the first.
func (run *Run) WrapUp(text string) error { return run.box.wrap(text) }

// Note sends text to the model with its next request, word for word, as the
// caller's own and not the user's; an empty one sends nothing. Unlike WrapUp,
// every tool still works.
// No SteerEvent announces it. It stays in the run's messages, as a steer
// does, so a resumed conversation shows it as history. A finished run
// returns ErrRunFinished.
func (run *Run) Note(text string) error { return run.box.note(text) }

// CompactNow asks a compacting run to compact before its next request,
// whatever its thresholds. Without Spec.Compaction it does nothing.
func (run *Run) CompactNow() { run.compact.force.Store(true) }

// Summary is the latest summary the run's compaction wrote, or the one it
// carried on from, and empty when there is none.
func (run *Run) Summary() string { return run.compact.current().Summary }

// Wait blocks until the run ends and returns what it came to: see Start for a
// run that panicked or whose goroutine was ended.
func (run *Run) Wait() (Result, error) {
	<-run.done
	return run.result, run.err
}

func (r *Runner) Run(ctx context.Context, spec Spec, msgs []Message,
	endpoint Endpoint, events chan<- Event,
) (Result, error) {
	return r.Start(ctx, spec, msgs, endpoint, events).Wait()
}

func (r *Runner) run(ctx context.Context, spec Spec, msgs []Message,
	endpoint Endpoint, events chan<- Event, box *steerBox, compact *compactHandle,
) (Result, error) {
	if spec.Pattern == "" {
		return Result{}, fmt.Errorf("the spec names no pattern; set Spec.Pattern to one of: %s",
			strings.Join(r.registered(), ", "))
	}

	pattern, ok := r.patterns[spec.Pattern]
	if !ok {
		return Result{}, fmt.Errorf("no pattern named %q is registered; this runner has %s",
			spec.Pattern, strings.Join(r.registered(), ", "))
	}

	spec, search, err := withDiscovery(ctx, spec, msgs)
	if err != nil {
		return Result{}, err
	}
	spec, err = withSkills(spec, search)
	if err != nil {
		return Result{}, err
	}

	if err := checkOutput(spec); err != nil {
		return Result{}, err
	}
	if err := checkCompaction(spec.Compaction, spec.Tools); err != nil {
		return Result{}, err
	}
	if spec.Compaction != nil {
		if spec, err = withReadOutput(spec, compact); err != nil {
			return Result{}, err
		}
	}
	spec.Tools = refusingAfterWrapUp(spec.Tools, box)
	spec, err = withCode(spec, search, r.code, func(e Event) { emit(ctx, events, e) },
		func(tools []Tool) []Tool { return refusingAfterWrapUp(tools, box) })
	if err != nil {
		return Result{}, err
	}
	spec = spec.around()

	client, err := r.clientFor(endpoint)
	if err != nil {
		return Result{}, fmt.Errorf("connecting to %s: %w", endpoint.BaseURL, err)
	}

	var counter *countingClient
	sending := client
	// Either way the marks are held out of the pattern's turns and spliced
	// back into what is saved: a summary or a clearing a compacting run
	// resumes from, or a clearing alone that a run without Compaction keeps.
	splice := compact.splice
	if spec.Compaction == nil {
		msgs = compact.holdClearings(msgs)
	} else {
		msgs = compact.resume(msgs)
		sending = newCompactingClient(client, *spec.Compaction, compact,
			func(u Usage) { counter.add(u) },
			func(e Event) { emit(ctx, events, e) })
	}
	if spec.Session != nil {
		sending = &savingClient{inner: sending, session: spec.Session, splice: splice, calls: spec.SaveCalls}
	}

	steering := &steeringClient{
		inner:   sending,
		box:     box,
		session: spec.Session,
		emit:    func(e Event) { emit(ctx, events, e) },
	}

	var beneath ModelClient = steering
	if spec.OutputSchema != nil && !spec.Parser {
		beneath = &outputClient{inner: steering, schema: spec.OutputSchema}
	}

	counter = &countingClient{inner: beneath}

	// The pattern's requests alone: the parser asks counter itself, below.
	var model ModelClient = counter
	if len(spec.Tail) > 0 {
		model = &tailClient{inner: counter, tail: slices.Clone(spec.Tail)}
	}

	if spec.SteerContinuations < 0 {
		return Result{}, fmt.Errorf(
			"Spec.SteerContinuations is %d; a run cannot continue a negative number of times",
			spec.SteerContinuations)
	}

	var result Result
	for steered := 0; ; {
		this, err := pattern.Run(ctx, Input{
			Spec:     spec,
			Messages: msgs,
			Model:    model,
			Events:   events,
		})

		result.Output = this.Output
		result.Steps += this.Steps
		result.Usage = counter.spent()
		held := recordSteers(this.Messages, box.applied())
		result.Messages = splice(held)

		if spec.Session != nil {
			if err := spec.Session.Save(ctx, result.Messages); err != nil {
				return result, fmt.Errorf("saving the transcript: %w", err)
			}
		}
		if err != nil {
			return result, err
		}
		var pending []string
		if steered < spec.SteerContinuations {
			pending = box.restart()
		}
		if len(pending) > 0 {
			steered++
			msgs = append(slices.Clone(held), steerMessages(pending)...)
			continue
		}
		if spec.Stays == nil {
			return r.finish(ctx, spec, counter, result)
		}
		stays, err := spec.Stays(ctx, result)
		if err != nil {
			return result, err
		}
		if !stays {
			return r.finish(ctx, spec, counter, result)
		}
		// What was carried is in held by now; what came since is kept for the
		// next turn's first request.
		box.settled()
		msgs = held
	}
}

func (r *Runner) finish(ctx context.Context, spec Spec, counter *countingClient,
	result Result,
) (Result, error) {
	if spec.OutputSchema == nil {
		return answered(result), nil
	}

	if !spec.Parser {
		result.Structured = structured(result.Output)
		return answered(result), nil
	}

	model := spec.ParserModel
	if model.Name == "" {
		model = spec.Model
	}

	raw, err := parseIntoSchema(ctx, counter, model, spec.OutputSchema, transcript(result.Messages))
	result.Usage = counter.spent()
	if err != nil {
		return answered(result), err
	}
	result.Structured = raw

	return answered(result), nil
}

func transcript(msgs []Message) string {
	var b strings.Builder
	for _, m := range msgs {
		said := strings.TrimSpace(m.Text())
		if said == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(string(m.Role))
		b.WriteString(": ")
		b.WriteString(said)
	}
	return b.String()
}

// withSkills offers the skills through the Skill tool: listed in the prompt,
// or, when search names the tool a run finds them with, found through it.
func withSkills(spec Spec, search string) (Spec, error) {
	if len(spec.Skills) == 0 {
		return spec, nil
	}

	for _, t := range spec.Tools {
		if t.Name == SkillToolName || t.Name == SkillResourceToolName {
			return Spec{}, fmt.Errorf("a tool is already named %q, which is a name skills arrive under", t.Name)
		}
	}

	loaded := newLoadedSkills()

	tool, listing, err := skillTool(spec.Skills, loaded, search)
	if err != nil {
		return Spec{}, err
	}

	spec.Tools = append(slices.Clone(spec.Tools), tool)
	if rt, ok := resourceTool(spec.Skills, loaded); ok {
		spec.Tools = append(spec.Tools, rt)
	}
	if search == "" {
		spec.System = append(slices.Clone(spec.System), listing)
	}

	return spec, nil
}

func withReadOutput(spec Spec, h *compactHandle) (Spec, error) {
	for _, t := range spec.Tools {
		if t.Name == ReadOutputToolName {
			return Spec{}, fmt.Errorf("a tool is already named %q, which is the name a compacting run reads outputs back under", t.Name)
		}
	}
	spec.Tools = append(slices.Clone(spec.Tools), readOutputTool(h))
	return spec, nil
}

// refusingAfterWrapUp makes every tool refuse once the run is asked to wrap
// up. The tools stay listed, because a provider may reject a conversation
// holding tool calls when no tools are defined.
func refusingAfterWrapUp(tools []Tool, box *steerBox) []Tool {
	if len(tools) == 0 {
		return tools
	}
	out := make([]Tool, len(tools))
	for i, t := range tools {
		invoke, result := t.Invoke, t.Result
		if invoke != nil {
			t.Invoke = func(ctx context.Context, args json.RawMessage) (string, error) {
				if text, wrapped := box.refusal(); wrapped {
					return "", errors.New(text)
				}
				return invoke(ctx, args)
			}
		}
		if result != nil {
			t.Result = func(ctx context.Context, args json.RawMessage) (ToolResult, error) {
				if text, wrapped := box.refusal(); wrapped {
					return ToolResult{}, errors.New(text)
				}
				return result(ctx, args)
			}
		}
		out[i] = t
	}
	return out
}

func (r *Runner) registered() []string {
	names := make([]string, 0, len(r.patterns))
	for name := range r.patterns {
		names = append(names, string(name))
	}
	slices.Sort(names)
	return names
}
