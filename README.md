<img src="assets/logo.svg" alt="" width="72">

# Openarity

[![ci](https://github.com/LaplacianAI/openarity/actions/workflows/ci.yml/badge.svg)](https://github.com/LaplacianAI/openarity/actions/workflows/ci.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![go](https://img.shields.io/badge/go-1.26-00ADD8.svg)](go.work)

An open-source agent platform where agents, tools and skills are a knowledge
graph, not a list, and each agent's harness improves from its own runs.

**[laplacianai.github.io/openarity](https://laplacianai.github.io/openarity)** —
the argument for a graph, the harness around a run, and the docs.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/mark/intro-dark.gif">
  <img src="assets/mark/intro-light.gif" alt="A swarm of agents joined by edges converges into the openarity mark, a rounded-square O; it splits on the diagonal into two halves, a visor opens, a signal runs down the cut from one node to the other, and the name openarity arrives beside it" width="720">
</picture>

> **Early.** There is no release and no stable API yet. The brain runs agents,
> a hub that delegates through a team's graph, and a dashboard; what it does
> not do yet is listed below. The design is still moving — open an issue before
> building anything substantial on top of it.

## The idea

Most agent frameworks pick tools by ranking a flat list. Openarity picks by
traversing relationships.

The flat list is measurably failing. [RAG-MCP](https://arxiv.org/abs/2505.03275)
watched tool-selection accuracy fall to **13.62%** as the pool grew; retrieving
tools by embedding first lifted it to **43.13%** and halved prompt tokens. That
is the fix the field has settled on, and the same paper reports its precision
degrading as the registry scales into the thousands — because what separates two
similar tools is not in their descriptions. It is what they connect to: the
skills that use them, the agents that hold them, the team whose credential
they spend.

So agents, tools and skills are a graph, and selection is a walk. This is **graph engineering** rather than GraphRAG: a knowledge graph
models what a system knows, and this one models what it *is* — with edges of
authority and provenance, so asking what a run *may* do and what it *can* do is
the same traversal.

Around the run sits the harness an organisation needs to allow it near anything
real: identity, roles that are rows rather than constants, spend counted where
the calls happen, and deletion that destroys a team's key before its bytes. The
boundaries are structural — the agent loop is a separate Go module, so it
*cannot* import the brain's internals, and a CI check fails if it links a
provider SDK at all.

The harness improves itself, and a person decides. With improvement switched
on for a team, an agent proposes changes to its own harness from how its runs
went: its instructions and description, the skills it holds and their
references and scripts, its tools and servers, its limits, whom it delegates
to and how it loops. The main signal is not a failure but a run that finished
and still missed the task. Each proposal carries the runs it came from and
what it expects to change; nothing changes until someone who may approve it
does, and an approved change can be reverted. Built so far: every finished
run is judged in the background on whether the task was done (a team member's
👍/👎 outranks the judge; what people type in a channel never decides on its
own), the runs worth learning from are digested, and when one weakness recurs
for an agent in three runs, or once a day, an improver pass reads those runs
and the agent's record and proposes the smallest change that addresses it.
Every proposal is screened for one conversation's details before a person sees
it, and a proposal from a conversation an outsider spoke in never widens what
the agent can reach.

A planner turns a request into a workflow with branches, loops and retries.
Channels — Slack, Discord, Telegram, webhooks — are pluggable and all normalise
into one message format, so every channel works with every part of the system
without special cases.

The graph is what makes more than one surface worth building on it: Code, Work,
Knowledge, Design and a mobile client are views onto the same nodes, so a
skill an agent sharpens in one is capability in every other with nothing to
integrate.
**None of that is built** — see what is, below.

## What works today

Three things run: the `brain` service, `oa`, the CLI that talks to it, and
`sdk/agent`, the reasoning patterns a run happens inside.

Beside running agents (below), the brain is production-shaped:

- Two HTTP listeners, one for the API and one for webhooks, with full timeouts
  and graceful shutdown on `SIGINT`/`SIGTERM`
- Liveness (`/healthz`) and readiness (`/readyz`) probes — readiness checks
  Postgres and returns 503 when it cannot reach it
- Structured logging, text with source in development and JSON elsewhere
- Environment-only configuration, validated at startup, with credentials
  redacted whenever config is printed
- A Postgres connection pool and versioned migrations behind an advisory lock,
  applied with `brain migrate up`
- Type-safe queries generated from SQL by sqlc, and a transaction helper that
  rolls back on error or panic
- Authentication against an OIDC provider, or a shared token for development.
  A verified caller becomes a user row on first sight, so nobody is
  pre-provisioned
- Role-based authorisation. Roles and their permissions are rows, so adding a
  role is a migration rather than a release
- A teams API — create a team, list them, manage membership, and delete one,
  which can be restored until it is purged a week later
- An inbound gateway. A channel is a team's connection to one platform; its
  webhook arrives on the public listener, is verified against that channel's
  own signing secret, and becomes a normalised message whatever sent it
- A generic webhook adapter anyone can integrate against today, and a
  conformance suite a new adapter has to pass before it is trusted
- Approval before anything is stored. A message from a sender nobody has linked
  to a user is dropped; only their id and name are queued, so a stranger cannot
  put text into your database by finding your URL
- A web dashboard, served by the brain itself at `/ui` and compiled into the
  same binary — no second process, no second origin, nothing to deploy
  separately. It signs in with authorization code and PKCE against whichever
  provider the brain names, and shows teams, members, channels, sessions and
  the sender approval queue

`oa` is early too, but it is real:

- `oa login` — a browser device flow against whichever identity provider the
  brain uses. The brain publishes its issuer, so a client is configured with one
  address rather than with a copy of the server's own settings
- Credentials in the OS keychain, falling back to a `0600` file on a machine
  that has none. Never in the config file, which is the one meant to be
  readable, synced and pasted into an issue
- Logins renew themselves. An expired access token is exchanged silently before
  the request, and only the provider saying the login is dead discards it — a
  provider having a bad minute does not log you out
- Named contexts — a brain, and the credential it issued, under the same name
  because a token is only valid where it came from. Create, rename, switch,
  delete
- Settings that say where they came from, so "I set it and it did not take" is
  answerable. A flag beats an environment variable beats the config file beats
  the built-in
- `--output table|json|yaml` on every command, so output is readable or
  parseable without a second tool
- Teams and membership from the terminal — list, create, delete and restore a
  team, and add or remove a member, instead of a `psql` session against the brain's database
- Channels — connect one, list them, disconnect it. The signing secret is
  generated for you and shown once, or read from stdin if you have one already;
  there is no `--secret` flag, because a command line is world-readable
- Against a development brain it needs no setup: it finds the shared token in
  your shell, and only ever sends it to a loopback address

`sdk/agent` is the agent loop, as a library. It receives a fully resolved spec and
decides nothing:

- ReAct, plan-then-act, ReWOO and reflection, streaming or not, behind a
  registry so a deployment can add its own pattern — or wrap a shipped one in
  its own policy — without changing the library. ReWOO plans every tool call
  before any of them runs, so it costs two model calls whatever the plan holds,
  and a tool's output cannot change what the agent set out to do. Reflection
  answers, then asks whether the answer holds, and rewrites only when the
  critique says it should
- Any gateway speaking OpenAI chat completions — LiteLLM, OmniRoute, or a
  provider directly. The brain passes a base URL and a key per run; nothing
  about a provider reaches the pattern
- Tools whose implementation is a closure the brain built, so an MCP server and
  a team's credential stay on the brain's side of the boundary
- Skills, loaded the way Claude Code loads them: every skill spends its
  description in the prompt, and only the one the model asks for spends its
  body. All of them arrive through a single tool, so offering sixty skills
  costs one entry in the tool list
- Text, images and files as input, and a `cache_control` breakpoint on the
  parts of a prompt that do not change between turns

Which tools and skills a run may see is decided by the brain against its graph.
That is an authorisation decision, and a separate Go module is what stops it
leaking into the library: `sdk/agent` *cannot* import `apps/brain/internal`.

The brain runs agents through it: a run starts from `oa runs start` or the HTTP
API, and executes inside `sdk/agent` against the team's model. A long run
compacts its context as it goes, reads a large tool result back in parts, and
is asked to answer with what it has before its token budget is gone.
Each team has a hub, the built-in orchestrator or an agent it names, which
plans, finds an agent in the team's graph and delegates to it, and can search
the web and read a page. The graph holds the team's agents, MCP servers, tools
and skills, projected from Postgres into FalkorDB. The dashboard is served at
`/ui`.

A team's MCP servers, skills and agents can be written as one file, a
blueprint: `oa plan` shows what applying it would change and `oa apply` makes
the team match it, in one transaction, writing only what changed. `oa export`
prints the team as one, and `oa setup skills` teaches a coding agent (Claude
Code, Codex, Cursor and others) to build a team that way, showing you the plan
before it applies anything. Each team also has a built-in builder: `oa build`
asks it in plain words, it proposes a blueprint and writes nothing, and
`oa proposals apply` applies the proposal as you.

A message on a channel starts a run of the agent the channel names, or steers
the one already answering its conversation, and the answer goes back to the channel: into the chat for
Telegram and Slack, to a signed reply URL for `custom`, a generic webhook.

Not built yet: a Discord adapter; the seam it plugs into is.
A change an agent proposes to itself waits on the dashboard's Improvements
screen and in `oa improvements` for someone who may approve it, and is applied
and reverted through the same write as a person's edit. Nothing yet watches an
applied change for whether the agent's runs went better or worse after it.
There is no sandbox for model-written code.
A run whose granted tools are too many to send finds them instead: it searches
the graph, reads a found tool's schema with `describe_tools` and runs it with
`call_tool`, and an MCP server is reached only when one of its tools is called.

## Quick start

Two ways in, and they are for different jobs.

**The whole thing, in one command.** Postgres, a secret store, an identity
provider, the brain and the dashboard, with every secret and key generated for
you. Needs Docker and nothing else — not Go, not Node:

```sh
git clone https://github.com/LaplacianAI/openarity
cd openarity/deployment
make start-docker
```

It asks which identity provider you want, brings the stack up, waits until the
brain answers, and prints the address and the sign-in. See
[deployment/README.md](deployment/README.md).

**The brain on its own**, which is what you want while writing code — no
identity provider to configure, no container to rebuild.

Requires Go 1.27.5 and a Postgres 14 or newer you can reach — 14 is where
SQL-standard function bodies (`RETURN …`) arrived, which `run_spent` uses. Running
the *tests* needs 18; see [CONTRIBUTING.md](CONTRIBUTING.md). CI runs the tests
against Postgres 18, and the migrations against 14 as well.

```sh
git clone https://github.com/LaplacianAI/openarity
cd openarity/apps/brain

go run ./cmd/brain migrate up    # create the schema

# Serving needs a way to authenticate callers. For a local run, a shared token
# is enough; name yourself a super admin to get past authorisation as well.
export OPENARITY_DEV_TOKEN=letmein
export OPENARITY_SUPER_ADMINS=dev

go run ./cmd/brain               # serve; Ctrl-C to shut down
```

`brain reap` is the third command, and a deployment needs it on a schedule.
Purging a deleted team, or deleting a channel or a person, removes their rows; it cannot remove the
attachment bytes in the object store or the secrets in the vault, because
Postgres has no transaction that spans them. Each deletion records what it owes
instead, and `reap` completes it — destroying a purged team's key first, which
makes every one of its attachments unreadable immediately. It is idempotent and
safe to run twice at once, exits non-zero when an erasure has been outstanding
for a day, and a deployment that never runs it never erases anything outside
Postgres.

`brain worker` is the fourth command, and it is what normally runs the third. It
hosts the background work — the reaper on a fifteen-minute schedule, the graph
projector once a minute, agent runs later — replays the reaper's ticks it
missed while it was down, sweeps once at startup so a fresh deployment is not
idle for an interval, and refuses to start if the secret store cannot delete.
See [deployment/SCHEDULING.md](deployment/SCHEDULING.md).

`brain graph rebuild [--team <id>]` is the fifth. Agents, MCP tools and skills
are copied into FalkorDB so they can be found by meaning, one graph per team,
and Postgres stays the truth: every change leaves a row saying the graph is
behind, in the same transaction, and the worker catches it up. A rebuild drops
a team's graph and builds it again from Postgres, which is what changing the
embedding model requires. It is off until `OPENARITY_EMBEDDING_MODEL` is set;
[deployment/README.md](deployment/README.md#the-graph) has the settings and a
model that runs on your machine.

Every other setting has a working default. The service refuses to start with no
authentication configured rather than serving an open API — set
`OPENARITY_DEV_TOKEN` for development, or `OPENARITY_OIDC_ENABLED` and
`OPENARITY_OIDC_ISSUER` against a real provider.

In another shell:

```sh
curl -s 127.0.0.1:21120/healthz    # ok
curl -s 127.0.0.1:21120/readyz     # ready, or 503 if Postgres is unreachable

# Everything else needs a token. Without one: 401.
curl -s -H 'Authorization: Bearer letmein' 127.0.0.1:21120/whoami
# {"kind":"dev","issuer":"dev","subject":"dev","teams":[]}

curl -s -H 'Authorization: Bearer letmein' \
     -d '{"name":"platform"}' 127.0.0.1:21120/teams
```

Or open <http://127.0.0.1:21120/ui> — the dashboard is served by the brain
itself, and `/` redirects there. A binary built without it says so and explains
how; released images always carry it.

Reach it at `127.0.0.1` rather than a LAN address. Signing in against an
identity provider needs Web Crypto, which browsers provide only in a secure
context, and plain HTTP to anything but loopback is not one.

`brain migrate down` rolls the last migration back.

## Using the agent library

`sdk/agent` is a separate Go module and depends on nothing else in this
repository. Install it into your own project without the brain, the CLI or a
database:

```sh
go get github.com/LaplacianAI/openarity/sdk/agent
```

Needs Go 1.26.12. The core links one dependency, `github.com/openai/openai-go/v3`.
Importing `tools/mcp` adds the official MCP SDK; nothing else does.

A whole agent, against any gateway speaking OpenAI chat completions:

```go
runner, err := agent.New(openaicompat.Factory(), patterns.ReAct())
if err != nil {
	return err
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

result, err := runner.Run(ctx, spec, msgs, endpoint, nil)
```

`Run` takes the conversation so far and returns it extended, so multi-turn
memory is the caller's slice — the library persists nothing. The last argument
is a `chan<- agent.Event`; pass `nil` if you do not want to watch the run.

`go get` resolves to `v0.3.0`. It is a `v0`, so nothing about the API is
promised yet — pin the version rather than tracking `@latest`, and read what
changed before moving.

Reference documentation is on
[pkg.go.dev](https://pkg.go.dev/github.com/LaplacianAI/openarity/sdk/agent).
Runnable programs are in [`sdk/agent/examples/`](sdk/agent/examples/) — they
run against a stub gateway with no credentials, or against a real one if you
set `OPENARITY_MODELS_BASE_URL`.

## Using the stream library

`sdk/stream` is a conversation as a stream of events, served as server-sent
events, each with a sequence number so a client that loses its connection picks
up after the last one it saw. Its event names follow AG-UI's. It is a separate
module too, and its core links only the standard library:

```sh
go get github.com/LaplacianAI/openarity/sdk/stream
```

`agentstream` pipes an `sdk/agent` run into it. See
[`sdk/stream/README.md`](sdk/stream/README.md).

## The CLI

`oa` talks to a brain over the same HTTP API. Against a development brain it
needs no setup — it finds `OPENARITY_DEV_TOKEN` in your shell:

```sh
cd openarity/apps/cli
make install                     # puts oa on your PATH, at $(go env GOPATH)/bin

oa whoami                        # the brain at 127.0.0.1:21120, unconfigured
```

More than one brain is a context — an address, and the credential that brain
issued under the same name, because a token is only valid where it came from:

```sh
oa context create staging --server https://brain.staging.example.com
oa context use local
oa context list
# * local    http://127.0.0.1:21120             no token
#   staging  https://brain.staging.example.com  no token
```

Anywhere that is not a development brain, log in. `oa` asks the brain which
identity provider it trusts, prints a code and an address, and waits:

```sh
oa context use staging
oa login
# open  https://auth.example.com/device
# code  WXYZ-ABCD
# or open https://auth.example.com/device?code=WXYZ-ABCD — the code is already in it
# waiting for approval, up to 5m0s…
# logged in  staging  https://brain.staging.example.com

oa logout          # this context only; the others keep theirs
```

The browser does not have to be on the same machine as the terminal — the code
is what proves it is you approving, which is what makes this work over SSH.

After that, nothing else needs doing: an expired token is renewed in the
background on the next command. `oa login` comes back when the provider says the
login itself is over, not when it merely had a bad minute.

Teams and membership are reachable without a database session, by name rather
than by uuid:

```sh
oa teams list
oa teams create platform                      # super admins only
oa teams delete platform                      # super admins only; restorable for a week
oa teams list --deleted
oa teams restore platform

oa teams members list platform
oa teams members add platform alice --role member
oa teams members remove platform alice
```

Every argument still accepts an id, so existing scripts keep working and pay no
lookup. `alice` is the subject she signs in as — she has to have logged in once,
because a user row is created on first sight and never synced from the provider:

```sh
oa users list                                 # everyone who has logged in
oa users list alice                           # one exact subject, with her id
```

`add` sends the subject to the brain rather than looking it up, so naming
somebody needs `membership:write` in that team and nothing more. `oa users list`
is for the other question — who is there at all — and needs `user:read` in some
team. `oa people list platform` is a team's own: its members, each with their
accounts on its channels and when they last spoke, and needs `channel:read`.

A channel is a team's connection to one platform, and names the agent that
answers it (`--agent`, by name or id; `oa channels update --agent` gives it
another). Creating one generates a signing secret and prints it once — it is
written to the secret store and no endpoint can read it back:

```sh
oa channels create platform support --provider custom --agent triage
oa channels list platform
oa channels delete platform support
```

The brain then serves `POST /hooks/custom/<channel-id>` on its webhook
listener, and accepts a delivery only if it carries a fresh timestamp and an
HMAC of the raw body under that secret. Nothing is stored until a sender has
been approved.

When the provider issues its own secret rather than accepting ours, such as
Meta's App Secret, pipe it in. There is deliberately no `--secret` flag:
arguments are readable by every process on the machine through `ps`, and they
land in shell history.

```sh
printf %s "$APP_SECRET" |
    oa channels create platform hooks --provider custom --agent triage --secret-stdin
```

A channel's provider is `custom`, `slack` or `telegram`. A Telegram channel takes the
bot token from `@BotFather`, checks it with Telegram, and keeps it in the secret
store. Its replies go back into the chat itself, so it takes no reply URL. The
token is a credential, so it arrives on stdin and never as a flag:

```sh
printf %s "$BOT_TOKEN" |
    oa channels create platform bot --provider telegram --agent triage \
        --credential-stdin bot_token
```

The brain then points the bot at the channel itself (Telegram's `setWebhook`)
and deleting the channel lets it go, so there is nothing more to run. A brain
with no public https webhook address (`OPENARITY_WEBHOOK_PUBLIC_URL`) has
nowhere to point it; `create` then prints the step, with the hook URL and
signing secret filled in and your bot token left for you to put in place of
`<bot token>`:

```sh
curl https://api.telegram.org/bot<bot token>/setWebhook \
  -d url=<hook url> -d secret_token=<signing secret> -d 'allowed_updates=["message"]'
```

A Slack channel is a Slack app of your own, made from a manifest. The
dashboard's Connect sheet has a button that opens Slack with it filled in;
install the app, then give the brain its Bot User OAuth Token (`xoxb-…`) and
its Signing Secret. The brain checks the token with Slack (`auth.test`). Slack
has no API to set where it posts, so the last step is yours: paste the hook URL
into the app's Event Subscriptions as the Request URL, and Slack verifies it at
once. From the CLI, the token comes on stdin and the signing secret from a file:

```sh
printf %s "$SLACK_BOT_TOKEN" |
    oa channels create platform acme --provider slack --agent triage --credential-stdin bot_token \
        --secret-file <(printf %s "$SLACK_SIGNING_SECRET")
```

The bot answers a direct message in place, and a mention at the top of a
channel in a thread under it. A reply in that thread from someone let in is
kept for the agent to read, and asks it again only when it mentions the bot.
Chatter at the top of a channel that names no bot is never stored.

Who may speak through a channel is a separate decision from connecting it, and
a separate permission: an `approver` may let senders in without being able to
change the channel. A sender nobody has approved who asks the bot (any direct
message, or a group message that names it) gets their provider-side id
recorded and their message dropped; someone talking in a group without asking
the bot is not queued:

```sh
oa channels senders pending platform support
oa channels senders approve platform support U01ABC alice
oa channels senders remove platform support U01ABC
```

What they say lands in a session — one conversation, whichever channel it
arrived on, and the thing an agent will later work inside:

```sh
oa sessions list platform
oa sessions list platform --channel support
oa sessions read platform 6f1b8f4e-6d2a-4d1e-9a1e-2b8f4e6d2a4d
```

Being in the team is the whole qualification to read one. Text and refs are
quoted on their way to a terminal, because the hook URL is public and a
terminal reads an escape sequence as an instruction; `-o json` carries them
exactly as they arrived.

An approved sender is answered by the team's hub: every direct message, and a
message in a group when it mentions the bot. The answer is posted back to the
channel's reply URL, signed as a webhook is, in order within the conversation
and retried for a couple of hours. A channel with no reply URL keeps the
answer in the conversation and sends nothing:

```sh
oa channels update platform support --reply-url https://support.example.com/openarity/replies
oa channels update platform support --no-reply-url
```

On a Telegram or Slack channel a sender nobody has approved is told so, once, the first
time they ask the bot: "I can't answer you yet, someone on the team has to let
you in first". When they are let in it says so, and asks them to send their
message again. In a group both messages tag them by name. It is on by default;
`--no-notify-strangers` turns it off:

```sh
oa channels update platform bot --no-notify-strangers
```

A list is one page per call. When more remain the response carries a cursor,
and the table says how to use it:

```sh
oa teams list --limit 20
oa teams list --cursor eyJjIjoiMjAyNi0wOC0xNFQwMDowMDowMFoifQ
```

Every command takes `--output table|json|yaml`, and `oa config` makes a choice
stick:

```sh
oa context list -o json | jq -r '.[].server'
oa config set output json        # or OPENARITY_OUTPUT=json for one shell
```

`oa config show` reports every setting and where it came from, which is the
answer to "I set it and it did not take":

```text
context  local                   (~/.config/openarity/config.yaml)
server   http://127.0.0.1:21120  (~/.config/openarity/config.yaml)
theme    auto                    (default)
output   table                   (default)
token    set (1174 characters)   (the macOS keychain)
```

A flag beats an environment variable, which beats the config file, which beats
the built-in. The token value is never printed — not truncated, not masked; only
its length and where it was found.

That last source is the whole of the credential design. A login is written to
the OS keychain — the macOS keychain, Windows Credential Manager, or whatever
`libsecret` is fronting on Linux — and never to `config.yaml`. Where there is no
keychain, or the token is too large for one, it lands in `credentials.yaml`
beside the config file at `0600`. Reads try the keychain first and fall through,
so the two never disagree about which is current.

## API

Everything except the probes requires `Authorization: Bearer <token>`.

| Endpoint                              | Who may call it                     |
| ------------------------------------- | ----------------------------------- |
| `GET /healthz`, `GET /readyz`         | anyone, unauthenticated             |
| `GET /auth/config`                    | anyone, unauthenticated             |
| `GET /whoami`                         | any authenticated caller            |
| `PATCH /whoami`                       | the caller, for their own name      |
| `GET /users`                          | `user:read` in **some** team        |
| `POST /teams`                         | super admins                        |
| `GET /teams`                          | every team, or your own             |
| `GET /teams/{id}`                     | members, and super admins           |
| `GET /teams/{id}/members`             | members, and super admins           |
| `POST /teams/{id}/members`            | `membership:write` in **that** team |
| `DELETE /teams/{id}/members/{userID}` | `membership:write` in **that** team |

A team you are not in is a 404, never a 403 — a 403 would confirm the id exists.

`GET /users` is the only route whose check is "somewhere" rather than "here",
because a caller looking somebody up has no team in mind yet. It is restricted
at all because the directory is every subject and email the deployment has seen:
open to anyone, `?subject=` becomes a way to test whether a username exists.

Adding a member does **not** go through it. `POST /teams/{id}/members` takes
`user_id` **or** `subject` — exactly one — and resolves the subject itself, so
naming somebody needs no permission to read the directory. A subject nobody has
is a 404; one that matches two people, which needs two issuers, is a 409 listing
the ids.

Listings are paged and take `?limit=` (default 50, maximum 100) and `?cursor=`:

```json
{"items": [], "next_cursor": "eyJjIjoiMjAyNi0wOC0xMVQxNToxNToyNi4uLiJ9"}
```

`next_cursor` is present only while more rows remain; its absence is the end of
the collection. Pass it back as `?cursor=` to fetch the next page.

## Configuration

The brain is configured by environment only — no files, no flags — every
variable prefixed `OPENARITY_`:

| Variable                         | Default                     | What it does                     |
| -------------------------------- | --------------------------- | -------------------------------- |
| `OPENARITY_ENVIRONMENT`          | `development`               | Selects the log format           |
| `OPENARITY_LOG_LEVEL`            | `info`                      | `debug`, `info`, `warn`, `error` |
| `OPENARITY_API_BIND`             | `127.0.0.1:21120`           | API listener address             |
| `OPENARITY_WEBHOOK_BIND`         | `127.0.0.1:21121`           | Webhook listener address         |
| `OPENARITY_POSTGRES_DSN`         | see below                   | Relational store                 |
| `OPENARITY_FALKOR_DB_URL`        | `redis://127.0.0.1:6380`    | Graph store, once a model is set |
| `OPENARITY_REDIS_URL`            | `redis://127.0.0.1:6379`    | Cache and queues — not used yet  |
| `OPENARITY_OMNI_ROUTE_URL`       | `http://localhost:20128/v1` | Model router, for embeddings     |
| `OPENARITY_OIDC_ENABLED`         | `false`                     | Verify tokens against an IdP     |
| `OPENARITY_OIDC_ISSUER`          | empty                       | Issuer URL, required if enabled  |
| `OPENARITY_OIDC_AUDIENCE`        | `openarity`                 | Audience the token must carry    |
| `OPENARITY_DEV_TOKEN`            | empty                       | Shared token — development only  |
| `OPENARITY_SUPER_ADMINS`         | empty                       | Comma-separated token subjects   |
| `OPENARITY_BOOTSTRAP_FIRST_USER` | `false`                     | First login becomes super admin  |

The Postgres default is:

```text
postgres://postgres:postgres@localhost:5432/openarity?sslmode=disable
```

Secrets are never stored in Postgres or the graph. Rows hold secret-store path
references only.

### Skills, MCP servers and embeddings

Each can stay at its default.

| Variable                                  | Default | What it does                                                   |
| ----------------------------------------- | ------- | -------------------------------------------------------------- |
| `OPENARITY_SKILL_IMPORT_HOSTS`            | empty   | Hosts a skill zip may be imported from, besides GitHub         |
| `OPENARITY_SKILL_IMPORT_GITHUB_TOKEN_REF` | empty   | `path#key` of a GitHub token, to raise the rate limit          |
| `OPENARITY_MCP_PRIVATE_NETWORKS`          | empty   | CIDRs MCP discovery may reach, besides public addresses        |
| `OPENARITY_BROWSER_PROXY_BIND`            | empty   | Where the worker serves a self-hosted browser's one way out    |
| `OPENARITY_MCP_REGISTRY_URL`              | official | Where a team's builder looks MCP servers up; `none` turns it off |
| `OPENARITY_EMBEDDING_MODEL`               | empty   | The model that embeds agents, tools and skills for the graph   |
| `OPENARITY_EMBEDDING_DIMENSIONS`          | `0`     | The width of its vectors, `1` to `4096`; set with the model    |
| `OPENARITY_EMBEDDING_KEY_REF`             | empty   | `path#key` of the embedding key, when the model router needs it |

Discovering an MCP server's tools reaches public addresses only, so a team's
self-hosted server needs its range listed. A range touching link-local
(`169.254.0.0/16`, `fe80::/10`), where cloud metadata answers, is refused at
startup whatever is listed.

With no embedding model the worker runs no projector and says so when it
starts. The index is built for one model's width, so the two are set together,
and changing the model means `brain graph rebuild`.

The two `path#key` settings name a secret, never hold one. The shipped OpenBao
policy lets the brain read under `platform/` for exactly these.

### Teams

| Variable                     | Default | What it does                                                 |
| ---------------------------- | ------- | ------------------------------------------------------------ |
| `OPENARITY_TEAM_PURGE_AFTER` | `168h`  | How long a deleted team can be restored before it is erased  |

A Go duration, so it is written in hours: `168h` is a week, and `7d` is
refused. Anything outside `1h` to `2160h` (90 days) fails the start. A deleted
team's purge date is computed from it rather than stored, so changing it and
restarting moves every pending purge at once.

### Sandbox rooms

A team's command MCP servers (`npx`, `uvx`) run in rooms of the sandbox the team
chose in Settings. The brain makes a room on the first call to a server and
keeps it while it is used.

| Variable                           | Default | What it does                                                            |
| ---------------------------------- | ------- | ----------------------------------------------------------------------- |
| `OPENARITY_SANDBOX_IDLE`           | `30m`   | How long a room may go unused before the reaper stops or deletes it     |
| `OPENARITY_SANDBOX_IMAGE`          | empty   | The lite room image, in place of the one published with this brain      |
| `OPENARITY_SANDBOX_IMAGE_STANDARD` | empty   | The standard room image, in place of the one published with this brain  |

`OPENARITY_SANDBOX_IDLE` is a Go duration longer than zero; the reaper sweeps
every fifteen minutes, so a room goes at the first sweep after it has been idle
that long. A command server's room is deleted; a conversation's workspace is
stopped, keeping its files, and a team may set its own idle minutes in
Settings. A workspace also stops when its conversation's last run ends, and a
stopped one is deleted after the team's keep hours (24 by default).

Each team chooses its **room image** beside its provider, in Settings, through
the API or `oa teams settings set --room-image`:
`lite` (Node, Python and uv; every team's default), `standard` (lite with
Chromium, the office and PDF tools and Go), or `own`: an image the team builds
FROM one of these with the programs its skills call, named by
`--own-image`, so any tool that is skills plus a program runs. A brain refuses
a room whose image speaks an older room contract than it does, and says which
image to rebuild from; on sandboxd the image's repository must be under
`SANDBOXD_IMAGES`. How to build
one is in
[deployment/sandbox/examples/own-image](deployment/sandbox/examples/own-image/README.md).
Standard needs a workspace of at least 768 MB; operators who cap room memory
in sandboxd should leave at least that.
Changing it gives the team's rooms new ones on their next use, without their
files.
Empty `OPENARITY_SANDBOX_IMAGE` means the lite image published with this
brain, `ghcr.io/laplacianai/openarity-sandbox:sha-<commit>`, or `:latest` when
the brain was built without knowing its commit; standard is the same tag with
`-standard` added, unless `OPENARITY_SANDBOX_IMAGE_STANDARD` names another. An
operator who mirrors the images sets both. E2B runs no image by name: the brain
builds the team's image into each E2B team's account as a template,
`openarity-sandbox-<commit>` or `openarity-sandbox-standard-<commit>`, when the
sandbox is saved or its first room starts, at 2 vCPUs and 2 GiB, unless the
team names a template of its own. The image build passes the commit as
`REVISION`.

### Secrets and object storage

Both pick an implementation by name. Nothing is inferred from which other
settings happen to be set — a typo fails at startup listing the valid values,
rather than falling back to a store that holds nothing and losing everything
quietly.

| Variable                           | Default                 | What it does                             |
| ---------------------------------- | ----------------------- | ---------------------------------------- |
| `OPENARITY_SECRETS_BACKEND`        | `static`                | `static`, `openbao`, `vault`             |
| `OPENARITY_SECRETS_ADDR`           | `http://localhost:8200` | Where the secret store listens           |
| `OPENARITY_SECRETS_APPROLE_ID`     | empty                   | AppRole id, required outside `static`    |
| `OPENARITY_SECRETS_APPROLE_SECRET` | empty                   | AppRole secret                           |
| `OPENARITY_SECRETS_KV_MOUNT`       | `secret`                | The KV v2 mount to read and write        |
| `OPENARITY_OBJECTS_BACKEND`        | `memory`                | `memory`, `filesystem`, `s3`, `seaweedfs` |
| `OPENARITY_OBJECTS_PATH`           | see below               | Where `filesystem` writes                |
| `OPENARITY_OBJECTS_ENDPOINT`       | empty                   | Required by `s3` and `seaweedfs`         |
| `OPENARITY_OBJECTS_REGION`         | `us-east-1`             | Sent by `s3`, ignored by most clones     |
| `OPENARITY_OBJECTS_BUCKET`         | `openarity`             | The one bucket the brain uses            |
| `OPENARITY_OBJECTS_ACCESS_KEY`     | empty                   | `s3` credential                          |
| `OPENARITY_OBJECTS_SECRET_KEY`     | empty                   | `s3` credential                          |

`OPENARITY_OBJECTS_PATH` defaults to `/var/lib/openarity/objects`.

`static` and `memory` hold their contents in the process and lose them on
restart. That is the point in development; outside it both are refused at
startup, because a brain that starts and silently loses every attachment is
worse than one that does not start.

`openbao` and `vault` name the same adapter today — OpenBao is the fork of the
last MPL-2.0 Vault, so the API and the KV v2 semantics are unchanged. They are
two names because the two are developed separately now, and what sits behind
one should be able to change without anybody editing their configuration.

`seaweedfs` is the S3 adapter under its own name, for the same reason:
SeaweedFS is reached through its S3 gateway today, and naming it means a
difference found later is a change behind the name, not to everyone's
configuration. It is what `make objects` starts for local development.

`s3` speaks the S3 API, which is a de-facto interface rather than a standard.
MinIO, Garage, Ceph, SeaweedFS, Cloudflare R2, Backblaze B2 and Google Cloud
Storage all serve it; only put, get, delete and multipart upload are used,
which is the part every implementation actually serves. A file over 8 MiB is
written as a multipart upload, aborted if the write fails; set the bucket to
abort incomplete multipart uploads after a day too, where the store has such a
lifecycle rule, for a brain stopped in the middle of one: its parts are stored
until something aborts them.

A webhook carrying a file writes here: the gateway fetches it, decides its type
from the bytes rather than from what the sender claimed, encrypts it under a
per-team AES-256-GCM key held in the secret store, and writes a row naming the
object. A file is sealed in 64 KiB chunks under a key of its own derived from
the team's, so one of any size is written and read without being held whole. The store never holds a key and never holds a plaintext, so reading one
team's attachments needs the bucket *and* that team's key.

Reading one back goes through the brain rather than through a URL to the
bucket, because the bucket holds ciphertext under a key it does not have. The
response carries the type recorded when the file arrived, under
`X-Content-Type-Options: nosniff` — never a type guessed from the filename.

`OPENARITY_DEV_TOKEN` is a single shared secret compared in constant time. It
exists so a development machine does not need an identity provider, and it has
no place in a deployment — use OIDC there. `OPENARITY_SUPER_ADMINS` lists token
subjects, not email addresses, and a super admin bypasses every team-scoped
check.

The CLI reads its own variables, and unlike the brain it also has a config
file. Each one overrides the file for one shell:

| Variable                 | Default           | What it does                     |
| ------------------------ | ----------------- | -------------------------------- |
| `OPENARITY_SERVER`       | `127.0.0.1:21120` | Which brain to talk to           |
| `OPENARITY_TOKEN`        | empty             | The credential to send           |
| `OPENARITY_OUTPUT`       | `table`           | `table`, `json`, `yaml`          |
| `OPENARITY_THEME`        | `auto`            | `auto`, `dark`, `light`          |
| `OPENARITY_DEV_TOKEN`    | empty             | Sent only to a loopback address  |
| `OPENARITY_CONFIG_DIR`   | see below         | Where the config file lives      |
| `OPENARITY_NO_KEYCHAIN`  | empty             | Any value: use the file, not it  |

`oa` sends `OPENARITY_DEV_TOKEN` only when the resolved server is loopback.
Letting the server decide would mean any host reached by a typo could claim to
be in development and collect the secret from your shell.

`OPENARITY_TOKEN` is for CI, where there is no browser to complete a login. It
overrides whatever is stored, and it is not renewed — there is no refresh token
behind a value pasted into a shell.

The config file lives at `oa config path` — `~/.config/openarity/config.yaml`
on Linux, `~/Library/Application Support/openarity/config.yaml` on macOS, and
under `OPENARITY_CONFIG_DIR` when that is set. It is written with `oa config`
and `oa context`, so it never needs a text editor, and it holds no credential:
`oa login` writes to the OS keychain, or to `credentials.yaml` in the same
directory at `0600` where there is none. `OPENARITY_NO_KEYCHAIN` forces the
file — useful on a headless box where unlocking a keyring is its own problem.

## Repository layout

```text
apps/brain/     the Go backend
  cmd/brain/    entrypoint, argument parsing, the serve and migrate commands
  internal/     config, server, middleware, store
  api/          openapi.yaml — the contract, hand-written
apps/cli/       oa, the command-line client
  cmd/oa/       the commands
  internal/     config, contexts, credentials, output formats
  internal/client/  generated from the brain's spec by oapi-codegen
apps/device/    the app for people's own computers — not released yet
  internal/     what every system shares; each system's own part gets a folder beside it
apps/dashboard/ the web dashboard, embedded into the brain's binary
  src/api/      the only place it performs HTTP, typed from the brain's schemas
  src/routes/   one file per screen, TanStack Router
  src/components/ui/  shadcn components, vendored from upstream
sdk/agent/      the agent loop, as a library
  patterns/     the reasoning patterns — ReAct, plan-then-act, ReWOO, reflection
  models/       clients for anything speaking OpenAI chat completions
  examples/     runnable agents, against a stub gateway or a real one
site/           the documentation site, built with Zensical
deployment/     manifests
go.work         ties every Go module in the repository together
```

A monorepo, because every app sits on one contract —
`apps/brain/api/openapi.yaml`.
It is hand-written and reviewed as a diff rather than generated from code, so a
change to what callers may rely on is as hard to sneak past review as a
migration. The CLI's client is generated *from* it, and CI fails if the
committed client and the spec disagree.

Each app is its own Go module, so `apps/brain/internal/` is unreachable from
`apps/cli/` by construction. Nothing is shared but the spec.

`sdk/agent` is a module for the same reason and a stronger one: it runs an
agent's loop and must never persist, authorise or select anything. Being a
separate module means it *cannot* import `apps/brain/internal`, so that is the
compiler's rule rather than a convention someone relaxes under deadline. It is
not under `apps/` because that directory means "has a main, ships as a
container", and a library has neither.

`apps/dashboard` is the exception that proves the rule: it has no main and
ships as no container, because it ships *inside* the brain's. It lives under
`apps/` anyway — it is a deployable surface rather than something another
program imports, and `//go:embed` cannot reach outside the module that embeds
it, so its build output has to land in `apps/brain`. Channel clients that ship
through an app store get their own repositories.

## Development

Each module has its own Makefile and its own CI job.

```sh
cd apps/brain
make            # list targets
make tools      # golangci-lint, govulncheck, gopls, goose
make check      # everything CI runs: tidy, generate, format, vet, lint, build, cover, vuln
make generate   # regenerate the sqlc query code after changing a .sql file
```

```sh
cd apps/cli
make check      # the same gate, no database needed
make generate   # regenerate the client after the brain's spec changes
make install    # put oa on your PATH
```

```sh
cd apps/dashboard
make check      # format, lint, types, tests, build
make dev        # hot reload, proxying the API to a brain on 127.0.0.1:21120
```

The dashboard is compiled into the brain's binary, so it has no CI job of its
own — its checks run inside the brain's. `go build ./...` works without Node
installed and produces a binary that serves a page explaining how to build the
dashboard; `cd apps/brain && make ui` puts the real one in.

Tests that need Postgres skip unless a database is named, so the brain's
`make check` works with nothing running. Point them at one with
`make check db=postgres`; CI does the same against a service container.

See [CONTRIBUTING.md](CONTRIBUTING.md) for the full workflow.

## Contributing

Pull requests are welcome. For anything larger than a bug fix, open an issue
first — the design still moves.

- [Contributing guidelines](CONTRIBUTING.md)
- [Code of conduct](CODE_OF_CONDUCT.md)
- [Security policy](SECURITY.md) — never report a vulnerability as a public issue

## License

[MIT](LICENSE).
