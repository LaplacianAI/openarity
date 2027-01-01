---
title: Agents and delegation
---

An agent is a model, a pattern for working through a task, instructions, and
the MCP servers and skills it is granted. Grants stay inside the team: an
agent cannot be given another team's server or skill.

## Defining one

An agent is a YAML or JSON file — the fields are the API's `AgentRequest` —
written with its grants in one step, so it never exists without what it was
meant to have:

```yaml
# triage.yaml
name: triage
# what it does and when to use it: this is how other agents find it
description: Sorts incoming issues and labels them
instructions: Read the issue. Label it. Say why.
model: {name: anthropic/claude-sonnet-5-5, max_tokens: 200000}
pattern: react
max_steps: 5
delegation: listed      # none (the default), team, or listed
delegates: [billing]    # read only with listed
web: true               # web_search and web_fetch; off unless set
browser: false          # the team's browser, to drive pages with; off unless set
workspace: false        # a shell and files in the conversation's sandbox; off unless set
schedule: false         # proposes schedules and watchers from a chat; off unless set
code: false             # writes scripts that call its tools (experimental); off unless set
```

```sh
oa agents create platform -f triage.yaml \
    --mcp-server github=search_code --skill pdf-processing
oa runs start platform triage 'Sort the issues opened today.' --follow
```

`--mcp-server github` grants every tool the server offers;
`github=search_code,create_issue` grants only those.

| Field | What it is |
| --------------- | -------------------------------------------------------------- |
| `description`   | What it is for. The graph indexes it, so it is how the hub and other agents find this one |
| `pattern`       | The loop it works through a task with: `react`, `plan`, `rewoo` or `reflection` — `GET /teams/{id}/loops` lists what the brain runs. See [Patterns](../agent-sdk/patterns.md) |
| `max_steps`     | How many model turns one run may take                           |
| `token_budget`  | What one run may spend, input and output together, a token the provider read from its cache counting as a tenth of one. With a tenth left the run compacts its context; when one more call would not fit it is asked to answer with what it has. Past it the run fails, naming the budget, and keeps its latest summary as its output. A run's page and `oa runs get` show what it spent of it, counted this way, so it reads less than the run's tokens whenever the cache was read |
| `output_schema` | A JSON Schema the answer has to fit; `parser: true` has a second model fit it — see [Structured output](../agent-sdk/structured-output.md) |
| `steer_continuations` | How many times a run may carry on for a message that arrived as it finished |
| `delegation`    | Whom it may delegate to: `none`, any agent in the `team`, or the `listed` `delegates` |
| `web`           | Gives it `web_search` and `web_fetch` — see [Web tools](web.md)  |
| `browser`       | Lets it drive the team's browser — see [A browser](web.md#a-browser) |
| `workspace`     | Gives it `Bash`, `Read`, `Write`, `Edit`, `Glob` and `Grep` in a sandbox room of the conversation's — see [Workspaces](workspaces.md) |
| `schedule`      | Gives it `schedule` and `watch` in a chat: it proposes a schedule or a watcher that runs as the person, answering in that chat, or in their direct messages on a chat channel. On the dashboard it answers in a conversation of its own. Nothing it asks (a new one, a change, a delete, a resume or a run now) happens until the person replies, in the same conversation and after the agent has answered, with `yes` and the code the agent gives them, which is then done before the agent is asked; a yes in other words the agent must confirm before it reads anything else in that turn, and an ask left unanswered lapses in an hour. Only a pause acts at once, and so does deleting a proposal that never ran. The hub has them whatever this says; the team's settings can turn them off for every agent, and a person without `schedule:write` never has them |
| `code`          | Code mode, an experiment: its runs offer `run_code` and keep `delegate`, `reply`, `ask`, `show`, `send_file`, `history`, `attachments`, `read_attachment`, `plan`, `browser_screenshot`, `graph` and its skills beside it (a script finds tools with `graph` too, as `tools.search`); every other tool is reached from a short JavaScript script it writes, which loops and filters there and returns only what it needs. An agent that calls one of those tools directly anyway, as models do with `Bash` and `Read`, has that call run as one tool call, under the same grants and approval policy as a script's, and is told how a script calls it. Each call a script makes is its own, through the same grants and the team's approval policy: a call that asks is refused to the script with the reason, the run waits for the answer once its turn ends, and the approved call is made then and told to the agent. A channel shows one line, *Working it out in code…*, for a script. The conversation shows the script as one call too. The dashboard's run view shows it as one card: how it ended, the script (coloured when opened), each call it made with any approval it waited for, what it logged and what it returned; a request in the approvals queue opens the run at its call. `oa runs events` prints each of its calls indented under it, then how it ended. If the worker stops during a script, the script is not run again: the run that carries on is told which of its calls finished, which failed, which asked to wait and which may or may not have happened, and the agent decides what is left. The record keeps each call's tool, how far it got and a short failure, never its arguments or result. The worker runs scripts in a code sandbox of its own and needs at least 640 MiB of memory for it; an agent in code mode on a worker without one fails with a message. An agent's own proposals cannot turn it on |

A `rewoo` agent plans every call before making one, so it cannot search for
tools midway. When its granted tools are too many to send, it plans with the
tools the team's [graph](../concepts/why-a-graph.md) picks for the task, at most
15, within what the agent can reach. When the team has no embedding model, or
the graph picks none of them, it is sent every tool. The other patterns search
instead.

## Changing one

A replace is whole: a grant the new definition does not name is revoked, and a
field it leaves out goes back to its default. To change one thing, start from
what is there:

```sh
oa agents get platform triage -o yaml > triage.yaml
# edit triage.yaml
oa agents replace platform triage -f triage.yaml
```

Seeing a team's agents needs only to be in the team; defining, replacing or
deleting one needs `agent:write`. Deleting an agent takes its grants with it;
the servers and skills it was granted stay.

## Delegation

An agent whose `delegation` is `team`, or `listed` with at least one delegate,
has a `delegate` tool; one set to `none` has not. It hands a task to another
agent as a child run, built from that agent's own definition, so delegation
never widens what an agent can reach. Delegation stops three levels down: a
run that deep is given no `delegate`. The team's [hub](hub.md) may delegate to
any agent it finds in the graph. In a chat where the other agent can answer
too, agents are told to [hand the work over](channels.md#handing-work-to-another-agent)
instead, unless it is private.

A child starts from nothing, on its own agent's `token_budget`, with its own
context and its own compaction; the parent spends only what it takes to read
the child's report. Tokens are not shared across a task. What a task does
share is a limit for a runaway: at most 50 runs and six hours, not counting
time spent waiting for a person.

### In the background

The agent a person is talking to can hand a task to the background:
`delegate` with `background: true` answers at once, and the agent keeps
working while the delegate runs. The delegate's report reaches the agent
as a message before its next step. An agent with nothing left to do ends its
turn and waits, holding no worker, and the next report wakes it. So does a
person writing to it meanwhile, and it answers them first. At most four of a
task's delegates work in the background at once, inside the task's 50 runs
and six hours. A delegate's own delegates cannot use the background.

A delegate in the background works the way Claude Code's background agents
do. A call that needs a person's approval asks them at once, and only that
call waits: the agent the person is talking to never waits for it. The
request shows in the conversation and the approvals queue like any other,
with a line saying which agent asks. It gets no `ask` tool, as nobody reads
its turn. If its worker stops, the agent it works for carries it on, still in
the background.

A few things follow from that:

- **"For the rest of the run" covers only the delegate that asked.** An
  approval given that way lets the background delegate, and the delegates it
  starts, make the call again. It doesn't reach the agent the person is
  talking to.
- **The wait counts against the task's six hours.** If the task's time runs
  out before a person answers, the request is taken back and the task ends
  for its time.
- **When the task ends, so do its requests.** If the agent the person is
  talking to finishes, fails or is cancelled while a delegate waits, the
  delegate's request is taken back with the rest of the task's.
- **A message goes to the agent the person is talking to.** A person writing
  while a delegate works in the background is read by that agent, never by
  the delegate. If a delegate is also working in the foreground, the
  message is still read at the top.

## Not built

- **A run's tools are its agent's grants**, not chosen per task by walking the
  graph; see [Why a graph](../concepts/why-a-graph.md).
- **A new agent cannot be found for up to a minute**, until the graph's drain
  takes it in.
- **The `code` pattern** is a name the runner refuses: code mode is the
  `code` setting above, which works beside any pattern.
