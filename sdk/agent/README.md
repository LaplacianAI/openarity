# `sdk/agent`

The agent loop, as a Go library. It receives a fully resolved spec — a model, a
pattern, a system prompt, tools and skills — runs the loop, and returns the
conversation it produced.

It decides nothing. It does not choose a model, authorise a tool, or persist a
message — every one of those is the caller's, handed in per run. So it drops
into any Go program: a web service, a CLI, a worker, a test.

## Install

```sh
go get github.com/LaplacianAI/openarity/sdk/agent
```

Needs Go 1.26.12. Nothing else from this repository comes with it, and there is
no database, no server and no configuration file to set up.

Two direct dependencies, and which of them you build depends on what you
import: `github.com/openai/openai-go/v3` behind the model client, and the
official MCP SDK behind `tools/mcp`. The core and the patterns link neither —
a `make check` step fails if they ever do.

`go get` resolves to `v0.3.0`. It is a `v0`, so nothing about the API is
promised yet — pin the version rather than tracking `@latest`, and read what
changed before moving.

## A whole agent

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/models/openaicompat"
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
)

func main() {
	runner, err := agent.New(openaicompat.Factory(), patterns.ReAct())
	if err != nil {
		panic(err)
	}

	spec := agent.Spec{
		Model:    agent.ModelRef{Name: "gpt-4o-mini"},
		Pattern:  agent.PatternReAct,
		System:   agent.System("You are a helpful assistant. Answer in a sentence or two."),
		MaxSteps: 4,
		Tools: []agent.Tool{{
			Name:        "clock",
			Description: "The current time, as an RFC 3339 timestamp.",
			Schema:      json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			Invoke: func(context.Context, json.RawMessage) (string, error) {
				return time.Now().Format(time.RFC3339), nil
			},
		}},
	}

	msgs := []agent.Message{{
		Role:    agent.RoleUser,
		Content: []agent.Content{{Type: agent.ContentText, Text: "What time is it?"}},
	}}

	endpoint := agent.Endpoint{
		BaseURL: os.Getenv("OPENAI_BASE_URL"),
		APIKey:  os.Getenv("OPENAI_API_KEY"),
	}

	result, err := runner.Run(context.Background(), spec, msgs, endpoint, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Output)
}
```

## The pieces

**`Runner`** is built once and shared. `New` takes a `ClientFactory` and the
patterns your program offers; a pattern name the runner does not hold is refused
by name rather than silently defaulted.

**`Endpoint`** is per call, not per runner — a base URL and a key. One runner
serves callers on different gateways, or on one gateway with a credential each,
and the factory caches a client per endpoint so this costs nothing.

**`Result.Messages`** is the conversation the run produced: what you passed in,
extended. Hand it back on the next turn and the agent has memory. The library
stores nothing, so where that slice lives is yours to decide.

**`Result.Usage`** is counted at the model client, not by the pattern. A pattern
written outside this module gets the right number without knowing to try, and a
run that failed half way still reports what it spent.

`Usage.InputTokens` is everything the model read. `CachedInputTokens` is the
part read from the provider's cache, and `CacheWriteTokens` the part written to
it on that call. Some gateways, OmniRoute among them, report cache writes
outside `prompt_tokens`; the OpenAI-compatible client adds them back, so a call
that missed the cache is not counted as a handful of tokens. It adds them only
when the gateway says they are outside, or when `prompt_tokens` is too small to
hold them, so a gateway that counts them inside is never counted twice.

**`events chan<- Event`** is optional; pass `nil` to ignore it. `TextEvent`,
`ReasoningEvent`, `ToolCallEvent`, `ToolResultEvent`, `UsageEvent`, `StepEvent`
and `SteerEvent` arrive as the run happens.

## Steering a run

`Run` waits. `Start` hands you a handle while it works, so you can say
something to a run already in progress:

```go
run := runner.Start(ctx, spec, msgs, endpoint, events)

go func() {
    for ev := range events {
        if call, ok := ev.(agent.ToolCallEvent); ok && wrongDirection(call) {
            run.Steer("the bug is in vault.go — stop reading tests")
        }
    }
}()

result, err := run.Wait()
```

Nothing is interrupted. The model is not listening while a pattern works — it
is called, it answers, and between those two moments it has no ears. So a steer
waits, and rides the next request out.

It lands as a user message of its own, at the index in the conversation where
it arrived — not appended to a tool result, and not moved to the end of every
later request. The provider only forbids a user message *between* a tool call
and its result; after the results it is legal. A steer kept permanently last
reads to the model as a fresh instruction every turn, and the run never
concludes.

**No pattern implements this.** Patterns reach the model through
`ModelClient`, so the runner wraps that — the same seam it already uses to
total usage. ReAct, Plan, ReWOO, Reflection and any pattern you write yourself
are steerable without a line of change, and a pattern cannot forget to support
it.

Two things follow from the model having no ears, and both are visible rather
than silent:

- `Steer` returns `ErrRunFinished` once there is no further request to carry it.
- A steer sent during what turns out to be the last call comes back on
  `Result.UnappliedSteers` rather than disappearing. A steer that silently
  vanishes is indistinguishable from one the model read and ignored.

Set `Spec.SteerContinuations` above zero and a steer left pending at the end
does not have to stop there: it becomes an ordinary user message and the pattern
runs again on the extended conversation, up to that many extra turns. Zero, the
default, is the behaviour above. The count is a bound rather than a switch
because each continuation gets a fresh `MaxSteps`, so nothing else limits a run
that is steered over and over. One `Result` comes back either way, with `Steps`
and `Usage` summed across every turn.

`Spec.Stays` keeps a run open for what is still to come. It is asked each time
the run would end well, may wait, and says whether there is another turn, whose
first request reads the steers and notes that came by then. Each such turn has
`MaxSteps` of its own. `Spec.Around` is given each tool that the model calls
itself and returns the one that runs instead. Together they let a slow call
answer at once and its result come later, as a note.

`Run` is unchanged and still the right call when you only want the answer — it
is `Start(...).Wait()`.

Three examples run it end to end: [`steering`](examples/steering) for the
mechanism, [`steering-typed`](examples/steering-typed) for a person typing at a
working agent, and [`steering-limits`](examples/steering-limits) for the two
places it stops doing what you might hope.

## Sessions

`Run.Steer` is a method on a handle, so it cannot serve a steer that arrives at
a different replica, and it cannot serve a run whose process has gone.
`Spec.Session` can:

```go
store, err := sqlite.Open("sessions.db")
session, err := agent.Open("conversation-1", store)

spec := agent.Spec{
    ...
    Session: session,
}
```

Now anything holding the same session can steer the run without holding the
run:

```go
session.Steer(ctx, "check the lease expiry, not the token")
```

The loop collects whatever is waiting immediately before every model request,
and puts it in the same place `Run.Steer` does — so it lands where the run had
got to rather than at the end, which is what stops the model re-reading it as a
fresh instruction every turn.

The transcript is written before every request and once more when the pattern
returns, so resuming needs no new entry point — `Runner.Run` has always taken
messages:

```go
msgs, err := store.Messages(ctx, "conversation-1")
result, err := runner.Run(ctx, spec, msgs, endpoint, events)
```

That granularity has a cost worth stating: a run that dies mid-step resumes
from the step before and **redoes the one it was in, tool calls included**. A
tool with a side effect can therefore run twice.

A tool can also stop a run on purpose: returning `agent.Suspend("why")` ends
it after the results it already has, with an error matching
`agent.ErrSuspended` and the transcript ending in the turn whose call is
still open. Run that transcript again and the open calls are made first, in
order, with the call ids they had (`agent.ToolCallID`), so the tool can see
what changed — a person approved it, a job finished — before the model is
asked anything. The same goes for any transcript that ends with calls left
unanswered: they are made, not refused, so a caller that does not want a
call cut off by a crash made again closes it with a result of its own before
resuming. ReAct, Plan and Reflection wait; ReWOO cannot, and returns
`patterns.ErrCannotWait`.

Five stores ship — `memory`, `sqlite`, `postgres`, `mysql`, `mongodb` — and
each takes the connection you already have rather than a DSN. The drivers live
in subpackages so the core cannot link them, so importing `agent` still costs
you no database driver. `stores/postgres` and `stores/mysql` export their DDL
and run none of it; migrating a shared database is the caller's decision.

A save writes only what changed since the last one: a session hashes what it
saved or read, and every shipped store implements `agent.SavingFrom`, so the
store keeps the unchanged messages and writes the rest. A store of your own
needs only `Save`.

A store can also hold notes for a run: text for the model that is not the
user's, left by something that holds no handle to the run, such as work the
run handed off reporting back. A store that implements `agent.NoteTaking` has
them taken before every request, after the steers, and each goes out as
`run.Note`'s do: word for word, with no `SteerEvent`, once, and at the same
place in the transcript on every request after. Taking a note forgets it, so
delivery is at most once, as a steer's is. `TakeNotes` may be called by more
than one run at once; a session it does not know has no notes and no error,
and one that fails hands over none. A `Session` of your own hands notes over
by implementing `agent.NoteTakingSession`. The loop finds either by a type
assertion, so a store that wraps another must forward `TakeNotes`, as it
forwards `SaveFrom`:

```go
type NoteTaking interface {
	TakeNotes(ctx context.Context, session string) ([]string, error)
}

var _ agent.NoteTaking = (*MyStore)(nil)
```

No shipped store holds notes, and a store without them is asked for none.

Every store passes the same conformance suite, `stores/storetest`, which is
what caught MySQL's `JSON` column and Postgres's `jsonb` silently reordering a
model's tool arguments and dropping a duplicate key — on those backends only.

`Spec.Session` is nil by default and costs nothing when it is.
[`sessions`](examples/sessions) runs three replicas over one SQLite file and
nothing else.

## Compaction

A long run resends every earlier step on every step. `Spec.Compaction` keeps
the request small: past a message count or an estimated input size, old tool
results become `read_output` handles, and if that is not enough the older turns
are folded into a summary the run's own model writes. The transcript keeps
every message, and the summary is written into it as one more, so a run handed
the transcript again — through a `Store` or `Result.Messages` — carries on from
it without summarising again. Only the model sees the shorter form.

```go
spec.Compaction = &agent.Compaction{AfterMessages: 100, AfterInputTokens: 100_000}

run := runner.Start(ctx, spec, msgs, endpoint, events)
run.WrapUp("Your token budget is nearly spent. Stop calling tools and answer now with what you have.")
```

A tool result past 48 KiB is shown as its first 4 KiB and last 2 KiB, under a
line saying it is only a part, with `read_output` for the rest; one turn's
results are held to 192 KiB as near as previews can, the result a preview
shortens most going first (a `read_output` result or a skill never is).
`Compaction.Preview` and `Compaction.TurnResults` set the run's sizes, and a
tool's own `Preview` sets its.

`run.WrapUp` asks a run to finish, and every tool refuses from then on.
`run.Note` sends a line of yours with the next request, word for word: not
the user's words, as `run.Steer`'s are, with no `SteerEvent`, and every tool
still works; a finished run returns `ErrRunFinished`. `run.CompactNow`
compacts before the next request; `run.Summary` is the latest summary.
[`compaction`](examples/compaction) runs all of it.

## Structured output

`Spec.OutputSchema` puts a JSON Schema on every request the run makes, as
`response_format` — a feature of the OpenAI-compatible API, so it reaches
whatever your gateway reaches. No pattern implements it: the runner wraps
`ModelClient`, the same seam it already uses to total usage.

```go
spec.OutputSchema = &agent.OutputSchema{Name: "finding", JSON: schema}
...
var found finding
if result.Structured != nil {
	json.Unmarshal(result.Structured, &found)
}
```

`Result` carries three forms of the answer. `Plain` is what the model said and
is always set; `Structured` is that parsed, or nil; `Output` is the structured
one when there is one and `Plain` when there is not — so a caller that does not
care which mode produced the answer reads `Output`.

`Parser: true` moves the schema off the loop: the run answers in prose, and one
further call — to `ParserModel`, or the run's own model if that is empty — turns
the transcript into the schema. One ordinary model call, counted in
`Result.Usage` like any other.

**`Structured` can be nil even when the gateway accepted the schema**, because
`response_format` is not enforced everywhere; roughly one run in three came back
as prose against OmniRoute. That is not an error — an unmet schema leaves
`Structured` nil and `Plain` intact, and the caller decides whether it can
proceed. A model that answered correctly but
wrapped it in a markdown code fence is unwrapped, including when a sentence
comes first.

[`examples/structured`](examples/structured) runs both modes and prints how many
requests carried the schema, which is the whole difference between them.

## Patterns

| Constructor             | Streaming variant       | What it does                                    |
| ----------------------- | ----------------------- | ----------------------------------------------- |
| `patterns.ReAct()`      | `ReActStreaming()`      | think, call a tool, look, repeat                |
| `patterns.Plan()`       | `PlanStreaming()`       | one planning call with no tools, then ReAct     |
| `patterns.ReWOO()`      | `ReWOOStreaming()`      | plan every call up front, run them, then answer |
| `patterns.Reflection(n)`| `ReflectionStreaming(n)`| answer, critique it, rewrite — up to n times    |

ReWOO costs two model calls whatever the plan holds (three when an unreadable
plan is asked for again), and no tool's output can
change what the agent set out to do. That only *saves* tokens on a dependent
chain: a current model asks for independent calls together in one turn, so ReAct
pays one call for all of them.

A pattern's own step never costs the answer. When Reflection's review comes
back without a readable critique (the model answered in text, the arguments
were not JSON, the call failed or was cut off), or a rewrite fails or comes
back with no text, the answer it was working on is returned and a
`SkippedEvent` says what was skipped and why. ReWOO answers without a plan
when the plan it was given cannot be read, is longer than `MaxSteps` or was
cut off. Only a cancelled run stops.

Reflection's rewrite has no tools, so it can only rework what the run already
found. The review is told so, and asks only for changes a rewrite can make;
the rewrite is told it cannot look anything up, and says what is unverified
rather than promising to check it. Every review's verdict is emitted as a
`ReasoningEvent` ("Review: the answer stands." or "Review: asks for changes.
…"), so a trace shows why an answer was rewritten.

The review asks for its critique by name, `Request.MustCall`, which the
OpenAI-compatible client sends as `tool_choice`. It is a hint: Claude refuses
to be told which tool to call while it thinks, so a request refused as a bad
request for naming one is asked once more without it.

`Pattern` is an interface, so you can register your own — or wrap a shipped one
in your own policy — without changing the library. See
[`examples/custom`](examples/custom) for one enforcing a token ceiling. A
pattern with a loop of its own makes each turn's calls with
`patterns.CallTools`, as the shipped ones do, so a tool marked `Concurrent`
runs the same way in it.

## Tools and skills

A `Tool` carries its own `Invoke` closure, so an MCP server, a credential and a
network call all stay on the caller's side of the boundary. The library only
ever calls the function.

A `Skill` spends its `Description` in the system prompt and its `Body` only when
the model asks for it. Every skill arrives through one `Skill` tool, so offering
sixty of them costs one entry in the tool list — which matters because the tool
array is the front of the cached prefix, and a tool per skill would give every
caller a different one.

What differs from run to run, such as notes about one conversation, goes in
`Spec.Tail` rather than `Spec.System`. It is sent after everything else in the
system prompt, the skills and discovery listings included, so the cached prefix
before it is the same for every run. Leave its blocks not `Cacheable` unless you
have a cache breakpoint to spare.

A skill may also carry `Resources`: named closures, like `Body`, that the
model reads one at a time through a second tool, `SkillResource`. Their names
are listed only once the body has been loaded, a resource is refused until its
skill has been, and the second tool is offered only when some skill has
resources — so a run without them sends exactly the tools it always did.

```go
agent.Skill{
	Name:        "review",
	Description: "Review a pull request. Use when asked to review a diff.",
	Body:        readBody,
	Resources:   []agent.Resource{{Name: "checklist", Read: readChecklist}},
}
```

Nothing runs a skill's scripts. Where a resource comes from — a file, a row, a
bucket — is the caller's, as a tool's credentials are.

### Tools found by search

Forty tools' schemas can cost more than the task. `Spec.Discovery` holds tools
the model finds rather than is sent, with the tool it finds them with:

```go
spec.Tools = []agent.Tool{graph}
spec.Discovery = &agent.Discovery{
	Search: "graph",
	Tools:  githubTools,
	Groups: []agent.Group{{Name: "github", About: "issues and pull requests", Tools: githubNames}},
}
```

While the deferred schemas and the skills' descriptions come to
`DiscoverAbove` tokens or less, they are all sent as usual. Past it the run
gets two tools in their place, and the prompt says what there is to search:

| Tool             | What it does |
| ---------------- | ------------ |
| `describe_tools` | a found tool's description and argument schema, at most five at a time |
| `call_tool`      | runs one by name, once its arguments match its schema |

The tools list never changes during the run, so a provider's cached prefix
survives every tool the model finds; a tool loaded into the list instead would
end it. Arguments are checked against the tool's schema before it runs, and a
schema that does not compile, such as one with a remote `$ref`, which is never
fetched, is left to the tool's server to check. Events name the tool the model
meant, not `call_tool`; the transcript keeps the call as the model made it.

Skills are found the same way: no listing in the prompt, no enumeration of
names in `Skill`'s schema, and the model opens one by the name the search
returned.

ReWOO plans every call before making one, so it cannot search midway. Past
`DiscoverAbove` it plans with the tools `Select` picks for the last thing the
user said, at most `SelectLimit` of them, best first:

```go
spec.Discovery.Select = func(ctx context.Context, task string, limit int) ([]string, error) {
	return index.Closest(ctx, task, limit) // names from Discovery.Tools
}
```

Without `Select`, or when it fails or names none of the tools, ReWOO is sent
every one, so a broken index costs tokens rather than tools. Other patterns
never call it.

### Tools called from a script

`Spec.Code` puts a run's tools behind one tool, `run_code`: the model writes a
JavaScript script that calls them as `tools.<name>(args)`, filters and
combines what they return, and reads back only what the script returns. Any
pattern runs with it. The engine is given to the runner once; the limits have
no defaults:

```go
runner = runner.WithCode(engine) // codetest.Runtime in tests; a sandbox in production
spec.Code = &agent.CodeMode{Limits: agent.CodeLimits{
	Wall: time.Minute, Compute: 10 * time.Second, Memory: 64 << 20,
	Source: 32 << 10, Output: 16 << 10, Bridge: 1 << 20, CallsPerCell: 50, CallsPerRun: 500,
}}
```

Each call a script makes reaches the same wrapped tool the model's would, is
told as a `ToolCallEvent` whose `ParentID` is the script's call, and, with a
`CallJournal` in the context (`agent.WithCallJournal`), is recorded: a script
whose call suspended the run is run again on resume, and the calls it already
made return what they returned without running. `Skill`, `SkillResource`,
`read_output` and the tools named in `CodeMode.Direct` stay beside `run_code`.
A `Discovery.Search` tool named in `Direct` is, in a run that finds tools by
search, the model's and a script's both: the model finds tools as it would
without code mode, a script still finds them as `tools.search`, and the
tool's description says a tool it finds is called from a script
(`tools.call(name, args)`). Not named, it is a script's alone. In a run that
sends every tool, it is a direct tool like any other.

Models call the tools they know by name, such as `Bash` and `Read`, directly,
whatever the prompt says. So a direct call to one of a script's tools runs that
tool rather than being refused. It runs as the run wrapped it, so the client's
grants and approvals hold as they do for a script's call. A script's own limits
do not: the call is not counted in `CallsPerCell` or `CallsPerRun`, and the
bridge's size and the cell's time don't apply. It is one tool call of its turn,
under its own name. Its result, or its failure, ends with a line on how a
script calls it, so the model still learns the script form.

The shipped patterns do this, except ReWOO, whose plan names only the tools it
was offered. A pattern of your own finds the tool with `Spec.ScriptTool`, which
is false in a step without `run_code`. A call to `describe_tools`, `call_tool`
or a tool found by search, or to a name no script has, is told how a script
calls it (`Spec.NoSuchTool`), not just that there is none.
Without a journal a script cannot wait: a call that asks to fails the script
rather than being made twice on a resume, so a gated tool parks the run from a
script only when there is one; name it in `Direct` otherwise. The JavaScript that defines `tools`
is the SDK's, the same for every engine; `codetest.Runtime` runs Go in its
place, so the prelude itself is tested by a JavaScript engine's own tests.

### Tools that run together

A model often asks for several calls in one turn. They run one at a time, in
order, unless their tools are marked `Concurrent`: calls next to each other
whose tools are all marked start together, four at most
(`patterns.CallsAtOnce`), and their results come back in the order they were
asked for. Any other call waits for the calls before it and keeps its place, so
a tool with side effects never runs beside one that may depend on them. The
model decides what depends on what: it asks for a call that needs another's
result in a later turn. Mark only a tool that is safe to run beside itself,
such as one that hands a task to another agent. The four are per turn: an agent
whose tool runs another agent can have four running, each with four of its own.

Every pattern makes its calls this way, and a resume puts a turn's results back
in call order. Calls are said to start in call order, and each result is said
as its call ends, so a batch's call and result events interleave. A tool that
panics beside others panics in the pattern once the rest of its batch has
ended, with the stack it panicked on. ReWOO runs its planned steps by the same
rule, except that a step reading `#E` of a step in its own batch waits for that
step; a step that suspends ends the run with `ErrCannotWait` after the rest of
its batch has run, so running the plan again makes those steps again. A tool
found by search keeps its mark when it is called through `call_tool`, and its
events name it rather than `call_tool`.

### Tools that return files

A tool that hands the model a file, such as an image it read, sets `Result`
instead of `Invoke`:

```go
agent.Tool{
	Name:   "read_attachment",
	Result: func(ctx context.Context, args json.RawMessage) (agent.ToolResult, error) {
		return agent.ToolResult{Output: "screen.png, 300 KB", Attach: []agent.Content{shot}}, nil
	},
}
```

`Output` answers the call. `Attach` reaches the model in a user message right
after the turn's tool results, each file named by the call that attached it:
the chat completions API takes only text in a tool message, and a provider
wants every call answered before anything else is said.

### Files kept elsewhere

A `Blob` may carry a `Ref` in place of its bytes, so a saved transcript holds a
name rather than the file: an attachment encrypted in an object store stays
there. Fill `Data` before each request, typically with a `ModelClient` that
wraps the real one and resolves each `Ref`. The model client refuses a blob
with no bytes, so a file nobody loaded never reaches a model as an empty one.

## Models

`models/openaicompat` speaks OpenAI chat completions, so it reaches LiteLLM,
OmniRoute, or a provider directly. Anything satisfying `agent.ModelClient` works
as well; `ClientFactory` is the seam.

### Reasoning

A model's thinking arrives as `ReasoningEvent`, apart from what it says, which
arrives as `TextEvent`. Each provider puts it somewhere else, and the client
reads all of them:

| Field               | Sent by                     |
| ------------------- | --------------------------- |
| `reasoning_content` | DeepSeek, Qwen, vLLM        |
| `reasoning`         | OpenRouter, Ollama          |
| `reasoning_details` | OpenRouter, signed or encrypted, in parts |

A model that sends none, such as OpenAI's over chat completions, sends no
`ReasoningEvent`. A pattern's own calls — Plan's checklist, ReWOO's plan,
Reflection's critique — are reasoning too: the pattern's working, not what the
agent says.

The turn keeps its reasoning in `Message.Reasoning`, the fields exactly as they
arrived, and the next call sends them back under the same names. That is not
optional everywhere: DeepSeek refuses a request with tools whose history leaves
its reasoning out, and an encrypted block only means anything returned
untouched. They go back only to the model that wrote them, since another
provider may refuse a field it does not know.

## Examples

```sh
go run ./examples/tools
```

Each runs with nothing installed — with no `OPENARITY_LLM_BASE_URL` set they
start a stub gateway in-process that speaks the streaming protocol, so the
pattern, the accumulator and the tool dispatch are all real. See
[`examples/README.md`](examples/README.md).

## Development

```sh
make check
```

Runs tidy, format, vet, lint, the module boundary check, the build, coverage and
`govulncheck`. Coverage sits at 100% and `make check` fails below 95%. See the
repository's [CONTRIBUTING.md](../../CONTRIBUTING.md).
