# Examples

Each runs end to end with nothing installed: with no `OPENARITY_LLM_BASE_URL`
set they start a stub gateway in-process that speaks the OpenAI streaming
protocol, so the pattern, the accumulator and the tool dispatch are all real.

```sh
go run ./examples/tools
go run ./examples/skills
go run ./examples/custom
go run ./examples/rewoo
go run ./examples/mcp
go run ./examples/reflection
go run ./examples/steering
go run ./examples/steering-typed
go run ./examples/steering-limits
go run ./examples/sessions
go run ./examples/compaction
go run ./examples/discovery
go run ./examples/approval
go run ./examples/code
```

Or run every one of them:

```sh
make example
```

| Example    | What it shows                                                        |
| ---------- | -------------------------------------------------------------------- |
| `tools`    | one turn, one tool, streaming — read this first                       |
| `skills`   | two skills offered, one opened, and the body of the other never read  |
| `custom`   | a wrapper pattern written outside the SDK, enforcing a token ceiling     |
| `rewoo`    | the same dependent chain under ReAct and under ReWOO, side by side    |
| `mcp`      | an MCP server, in process, its tools reaching the loop as any other   |
| `reflection` | a wrong first draft, and what catching it costs                     |
| `steering` | a message sent to a run already in progress, and where it lands in the conversation |
| `steering-typed` | typing at an agent while it works — `STEER_FROM_STDIN=1` to use your own keys |
| `steering-limits` | where steering stops: a plan already fixed, and a steer with no request left |
| `structured` | a schema the model answers in, and a parser model turning prose into one |
| `sessions`   | a steer that reaches a run nothing is holding, and a resume in a runner that produced none of it |
| `discovery`  | forty tools, sent whole and then found by search: what each request reads, side by side |
| `compaction` | a review that outgrows its budget: a 280 KiB result previewed and read back in parts, old turns cleared and folded into a summary, and a wrap-up that gets an answer before the budget is gone |
| `approval`   | a run that stops on a tool call until a person says yes, then carries on from the same transcript |
| `code`       | code mode: one script makes three tool calls in one turn, told beneath it, and the model reads back a number |
| `gateway`  | not an example: the stub and the printing the others share            |

## Against a real gateway

Both take the same three variables, so the same command works for LiteLLM,
OmniRoute, or a provider directly:

```sh
OPENARITY_LLM_BASE_URL=http://127.0.0.1:20128/v1 \
OPENARITY_LLM_API_KEY=sk-… \
OPENARITY_MODEL=cc/claude-opus-4-8 \
go run ./examples/skills
```

`deployment/` has a compose file for each gateway; see the deployment README for
which port each one listens on.

## Reading the output

```text
[step 2]
  [90 in, 12 out]                     what this step cost
  → Skill({"name":"commit-style"})    the model asked for a skill
  ← Skill: # Commit style…            the body arrived
...
tokens   270 in (0 cached), 36 out
bodies   commit-style read 1 time(s), pdf-forms read 0 time(s)
```

`rewoo` runs one task twice. The task is a chain — find the latest release, then
count what was filed since it — because that is the case where the two patterns
differ. Independent calls are not: a current model asks for those together in
one turn, so ReAct pays one model call for all of them and ReWOO saves nothing.

```text
         turns  tools  tokens
react    3      2      939 in, 36 out
rewoo    2      2      819 in, 24 out

input tokens on the last turn: react 378, rewoo 295.
```

The stub prices a request by its size, so those numbers measure the context each
turn carried rather than a flat rate. ReWOO pays for its tool catalogue up front
and still comes out ahead, because ReAct re-sends everything before it on every
turn.

`compaction` prints what the model was actually sent, measured from the
requests rather than asserted:

```text
input per call   405 → 3.8k → 3.9k → 18.6k → 14.9k → 15.0k → 29.3k → 29.4k
the large result 280 KiB in the transcript; the model was shown 12 KiB of it,
                 and read back only the line it needed
compacted        tokens: 0 message(s) folded, 2 result(s) cleared, about 32.5k → 14.4k tokens
compacted        messages: 8 message(s) folded, 1 result(s) cleared, about 29.1k → 14.6k tokens
wrap-up          asked at 86.2k tokens spent
refused          1 tool call(s) after the wrap-up
in the transcript a summary, at message 9 of 17
resumed from it  1 model call(s), 0 of them a summary; its first request opened
                 with the task and the summary it carried: true
```

Without compaction every call resends every result before it, so the input
line only climbs. The first compaction needs no model call: clearing two old
results to `read_output` handles is enough. The second folds eight messages
into a summary written by the run's own model, with the run's own prefix, so a
real provider's cache covers all but its instruction. The summary is written
into the transcript, so a new run handed it carries on from it.

`custom` wraps `patterns.Plan()` in a deployment's own spending rule. The ceiling
is enforced by watching `UsageEvent` as the run happens rather than by adding
up afterwards, when the tokens are already spent — so it cuts the run mid-flight
and overshoots by at most one step.

The last line is the point of the `skills` example. Both skills spent their
description in the prompt; only the one the model asked for spent its body, and
the other was never read at all.

`0 cached` against a real gateway usually means the prefix was too short rather
than that caching failed. Anthropic's minimum is 512 tokens for Opus 4.7 and
newer, 1,024 for Sonnet, and a request under it is served without caching and
without an error. A one-sentence system prompt and two skill descriptions do not
reach it.
