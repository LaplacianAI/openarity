# brain

The Openarity backend. One Go module, one binary, five packages drawn exactly
as services. Design lives in the
[openarity-ideation](https://github.com/LaplacianAI/openarity-ideation) repo,
under `Tech Design/HLD-V1/HLD.md`.

## Working agreement

Two tiers. The rules an agent needs are all in this section; Claude Code users
also have them as the `working-agreement` skill from the openarity-practices
plugin. **Tier 1, the user's:**
`internal/auth`, `authz`, `secrets`, `objects`, `runtime`, `gateway`, `purge`,
`reaper`, the store's Go and `cmd/brain`, and the decisions in any handler: who
may see what, which status a failure gets. The agent tests and attacks that
code, explains and reviews; it does not write it. **Tier 2, the agent's:**
generated code (`internal/store/db`), wire-shape plumbing in `internal/api/*`
(schema fields, view mappers, ripples of a signature), migrations, SQL
queries, `sqlc.yaml`, `api/openapi.yaml`, `rbac.json`, tests, docs and
Makefiles. Design first in both: a high-level design (the user flow first, then
the UML diagrams the change has: sequence, state, component, entity) and a
low-level design with its sequence diagram, approved before code. Diagrams in
a reply are ASCII, never Mermaid; every edit handed over with a link to
its file and line.

- "Make the change yourself, be like me" is a *style* instruction (sparse
  comments, only where the why is not obvious), not permission to write tier 1
  code.
- For tier 1, guide step by step, one file per reply. Do not scaffold files or
  finish a function unless explicitly asked.
- When tier 1 code is pasted: review it, list what is missing or wrong, then
  write tests that attack it — not tests that confirm it works.
- Explanations stay short and plain, and always include a small snippet.
  Functions in snippets stay small: one job, few lines, no cleverness.
- Verify library behaviour with a throwaway probe under the scratchpad rather
  than asserting it from memory. Both `net.SplitHostPort` and `url.Parse`
  turned out far more lenient than they look.

## Skills

Read the skill before the work it names. Full
descriptions are in [DECISIONS.md](DECISIONS.md#skills-full-descriptions).

- **`add-env-var`** — any new environment variable (struct field, enum, validation, redaction, three test files).
- **`add-middleware`** — anything wrapping an `http.Handler`; chain order and wiring.
- **`authorise-a-route`** — permissions, scopes, roles, a 403 or 404; read before `internal/authz`.
- **`add-a-backend`** — a new secret or object store behind a port.
- **`update-api-spec`** — `api/openapi.yaml` on every endpoint change; use with `add-route`.
- **`add-route`** — every API endpoint and every new package under `internal/api`.
- **`add-a-background-job`** — scheduled or queued work; read before touching `brain worker`.
- **`write-migration`** — every schema change.
- **`write-query`** — every Postgres query; never hand-write the Go that runs SQL.
- **`write-tests`** — every test; read before a concurrency test.
- **`fix-lint`** — golangci-lint or gofumpt failures; the fix is almost never a `nolint`.
- **`test-with-postgres`** — any test needing a real database; read step 5 before a concurrency test.

## Layout

```text
apps/brain/
  cmd/brain/
    main.go            main(), run(), execute(); `brain codebox`, the code sandbox's child, dispatched before any config
    command.go         argument parsing — pure, no dependencies
    serve.go           the serve role
    migrate.go         the migrate role
    reap.go            the reap role, and newEffects for both it and the worker
    worker.go          the worker role, and newJobs: every job it runs
    whatsapp.go        the whatsapp role: holds WhatsApp channels' connections and sends their replies
    graph.go           the graph role: rebuild one team, or every team
    backfill.go        the backfill role: number what sessions held before they had a stream
    projector.go       newProjector, for the worker and the graph role
    importer.go        newImporter: where a skill may be imported from
    discoverer.go      newDiscoverer: what MCP discovery may reach
    runtime.go         newRunJob: the builder, the runner and the executor, for the worker
    replies.go         newReplyJob and the reply client: what a reply URL may reach
    websearch.go       newSearchers: a team's search provider, built from its settings
    webfetch.go        newFetch: the plain fetch, a team's Firecrawl, and the public-host check
    browser.go         newBrowsers: a team's browser, its session API and its websocket on the guarded dialer
    logger.go          newLogger()
  internal/config/     configuration: load, validate, redact
  internal/server/     the two listeners: build, run, shut down; mounts Routers
  internal/middleware/ request logging, authentication, user resolution
  internal/auth/       token in, Principal out — no database; devicekey.go makes and hashes a linked device's pass and key
  internal/authz/      Can, CanInAnyTeam, the five scopes, the route table
  internal/api/        Router, WriteJSON, DecodeJSON, Page
    authorize.go       the Guard: one check per route, chosen by its scope
    <domain>/          one package per domain, each its own Router
      <domain>.go      handler, New, the handlers
      schema.go        request and response structs — the wire contract (an agent's request shape is harness.Request)
    runs/              start, read, cancel and follow a run; list a team's runs; events.go is the stream; feedback.go a member's 👍/👎 and a run's judged outcome
    sessions/          read a conversation; start one and write in it on the dashboard; follow its stream; an MCP App's page, and its calls for the conversation's person (apps.go)
    device/            the team's app: what a linked device's key opens (claim, say, approvals, looks, stop, events), mounted beside the guard; and a person's app channels. Linking, listing and signing out are channels/devices.go
    people/            a team's people: its members, their accounts on the team's channels, when each last spoke
    loops/             the loops an agent may choose, which are the runner's
    blueprints/        a team's servers, skills, agents and approval rules (ask or deny, only ever stricter) in one document: export, plan (pure), apply in one tx; the builder's proposals
    teamsettings/      a team's model, web search, self-improvement and compaction
    approvals/         what agents asked a person: list, read, answer (through the runtime's Decide); a team's approval settings and rules
    improvements/      the routes for changes a team's agents propose to their own harness: list, read, approve, reject, revert, and the improver's passes
    teamsummary/       the Home counts: one statement, one snapshot
    appsproxy/         the apps host (APPS_ORIGIN, a name of its own): the MCP Apps proxy page at /proxy, under the CSP the app's page declared and framed by the dashboard alone; nothing else, the API least of all, is served on it. Every app shares that origin (the spec keeps allow-same-origin), so nothing secret ever lives there, apps are not isolated from one another, and the dashboard treats everything an apps frame sends as the app's, the proxy's sandbox-* notifications included; see the package's trust model
    memories/          what a team's agents remember, by hand: the team's, an agent's, a group conversation's and what is known of someone in a chat; and each person's own under /me, which nobody else reads; waiting.go: what was found in their private chats and waits for their yes, and their own switch for it
  internal/gateway/    a provider's webhook in, normalised messages out; replies back out; a message to a root parked for its delegates in the background wakes it (Supersede)
    providertest/      the conformance suite every adapter runs
    <provider>/        one package per platform; custom is the reference
  internal/secrets/    the port: Store, Writer, Creator, Prober, secret paths
    datakeys.go        a team's data key, generated once and never replaced
    openbao/           the AppRole client — the only thing that reaches OpenBao
    static/            the in-process fallback, for a brain with no OpenBao
  internal/objects/    the port: Store, Writer, object keys and team prefixes
    encrypt.go         AES-256-GCM over any backend — a layer, not a backend
    stream.go          v2, the format every object is written in: a file sealed in 64 KiB chunks, streamed both ways
    sniff.go           what a file is, and whether it may be stored
    s3/                the S3 API — SeaweedFS, MinIO, Ceph, R2, GCS, AWS; also built for seaweedfs
    filesystem/        a volume, for a single-host deployment with no S3
    inmemory/          the in-process fallback; attachments die with the process
  internal/skill/      a skill as the Agent Skills specification lays it out
    hub/               importing one: GitHub, or a zip from an allowed host
  internal/harness/    an agent's harness as stored: its spec and the rules it is held to, its row and grants, a skill's files reserved and written
  internal/proposals/  a change to a harness, or a memory a run asked for: the kinds and their rules, before/after snapshots, create, apply and revert in one transaction (a memory's through internal/memory's rules), the change list
  internal/approval/   the approval policy, pure: a call's class, allow, ask or deny, and the summary a person reads
  internal/discovery/  asking an MCP server for its tools (and each tool's MCP Apps page and visibility), and what it may reach
  internal/mcpregistry/ looking MCP servers up in a registry with the official registry's API
  internal/graph/      FalkorDB as an index over Postgres: agents, tools, skills, and an agent's and the team's memories (a person's and a conversation's are embedded into Postgres, never the graph)
    falkor.go          the client: one graph per team, nodes, edges, indexes
    params.go          query parameters, written here rather than by the library
    embed.go           vectors from the model router
    search.go          the read side: what a caller may reach, ranked, with paths
    projector.go       the outbox in, the graph out
    rebuild.go         a team's graph from nothing
    job.go             the drain as background work
  internal/reaper/     the sweep: one loop, one Effect per outside system
    job.go             the reaper as background work: SweepAll, and its Job
    rooms.go           the room effect: idle rooms expired, rooms deleted with the key that made them
  internal/improve/    with improvement on: each finished run judged in the background, the ones worth learning from digested into signatures; and the improver: patterns over the bar, a pass per agent that proposes changes, each screened before it is stored; a pass is one workflow, begun once, one running an agent, held to the team's tokens a pass and minutes a try, and failed when its worker goes silent; and the watch: each applied change's next ten judged runs against the ones before, flagged when worse than the agent's own noise or costlier; a model that asks to be left (a 429 or 503 that is not about quota) is waited out by a pass, as it asks (5 s to 10 min a wait, 2 min if it says nothing) with a durable sleep, up to 30 minutes, and leaves a check or digest for the next hour without spending its retries
  internal/memory/     what a team's agents remember: the rules every write is held to in one transaction, its own or an approval's (the owner's lock, its count and always block, an edit a new row replacing the old, a person's own deleted rather than kept), and the blocks a run's prompt carries
    requests/          what runs ask to remember, sorted off a queue and a sweep: screened, made clear and compared with the owner's memories by one model call, then a person's own, and what was said of someone in a chat (about.go: who said it is checked), kept, and the rest proposed
                       found.go: a fact found by reading a conversation: held while only a guess, suggested when it comes up on another day, never kept unasked; waiting.go: its person's yes or no
    learn/             in a team with memory_learn on (off until an admin turns it on), each conversation read once nobody has written for three hours, and only what was not read before: stretch.go what is due and its text, reader.go the one model call with no tools and the save, job.go the ten-minute sweep and a workflow per stretch
  internal/mention/    a message's mentions as a model is shown them: by name, with a handle to name them back by, and never a phone number
  internal/surface/    what show takes: an A2UI 1.0 surface checked against a closed catalogue (no HTML, script or address), its text for any channel, the blocks a chat draws, and the createSurface message a client draws and FromMessage reads back
    chartpng/          a Chart drawn as a PNG for a chat, in IBM Plex Sans (embedded, OFL); refused for a script the font lacks; raster.go its shapes and text, axis.go its numbers
  internal/purge/      erasing deleted teams once TEAM_PURGE_AFTER has passed
  internal/triggers/   runs nobody asked for just then: a person's schedules, their rules (limits, the minimum interval, confirming an agent's proposal, and taking a plain "yes <code>" as its message comes, or where a chat is read live before the agent is asked (yes.go)), fired on a minute tick in the chat they answer in (its agent busy there: waited for within the grace, then skipped), or a conversation of their own
    when/              a schedule's time rules, with no database: the next fire, what is due after a gap, the grace, the hour the clocks repeat
  internal/retention/  deletes DBOS's record of finished scheduled work, and of the batches a job names, after a week
  internal/whatsapp/   WhatsApp numbers linked as devices: leases, connections, pairing, paced sending, a reply's handles tagged as the group's members
  internal/runtime/    a run: the agent built from its row, executed, recorded
    build.go           the Spec, its granted MCP tools as discovery recorded them, and skills, the one settings read; Patterns and Loops
    servers.go         a run's MCP servers, each opened by the first call to one of its tools
    attachments.go     attachments() and read_attachment(id): a conversation's files, handed over by reference
    resolve.go         Resolving: the model client that fetches those files' bytes for each request
    fast.go            FastFirst: the channel's fast model, asked before a run's agent at a person's computer when the run begins with a short order (shortOrder) or with half a sentence, with the window alone; its steps stand in the transcript as the agent's, and what is no quick step is the agent's from there on
    keep.go            a tool's file kept as its conversation's attachment: reserved, sealed, its call recorded
    sendfile.go        send_file(id, caption): a conversation's file handed to its person, a file_sent event and, on a channel, a reply
    reply.go           reply(text): telling the person something mid-run, a said event and, on a channel, a step; a delegate's too, under its name
    show.go            show(components, dataModel?): a table, chart, list, choice or field shown to the person, a ui event (A2UI 1.0), which the dashboard draws, and, on a channel, a reply carrying its text and the surface a provider may draw; counted with reply
    picture.go         a chart's picture for a chat that shows pictures: drawn, kept as the conversation's file, queued as a file reply marked a picture before the words; best effort
    apps.go            a tool's own page (MCP Apps), on a server whose apps are on: read after the call (2 MB, 10 s), kept by its SHA-256, an app event with its CSP (64 KiB at most) and as much of its input and result as one stream line holds, NULs written U+FFFD; best effort
    apppages.go        the daily job deleting pages no app event has named, kept or read, for 30 days
    appcall.go         an app's call for its conversation's person: the app's own server, a tool offered to pages, the team's approval rules, the person's yes (once, or kept for the conversation), 20 at once then one a second and 4 in progress, checked first, a connection of its own (capped as a run's), the whole call held to its window (5 min 30 s, the API holds its answer that long), an app_called event; answered even when not recorded. Modelled again in api/sessions, which cannot import runtime: cmd/brain/apps.go maps the two, and its test pins what they share
    ask.go             ask(question): a question kept and the run parked until the person's next message answers it, or the team's approval time passes
    aside.go           a side answer: a root busy in a long call answers what its person writes meanwhile, with one request of its own (no tools, up to its agent's max_tokens, 30 s)
    computer.go        a person's computer, worked by a run where they let it: what its agent is told of it, and look(), which waits for that computer's answer
    rounds.go          looks at that computer that come to nothing, over and over, and waits for what does not come: counted, and after a few the run is asked to say where it stands
    stepping.go        the steps for that computer told from the words of an answer, as it comes and once it is whole: a fast model's, and those of an older chat, as an agent gives its own to look
    written.go         the steps that an agent wrote in the answers of an older chat, shown to it in the look beside them
    idle.go            the looks that did nothing, left out of what the agent is shown
    keepfile.go        keep_file(path, server?): a file a tool wrote in the workspace or a command server's room, kept as F2 keeps a returned one
    putfile.go         put_file(id, path?): a file of the conversation, streamed from the store into the workspace (PUT /file)
    capped.go          an MCP client's answers capped at 40 MiB, one large one read at a time per worker, an event stream judged on each event
    history.go         history(before, limit): the conversation read back, its people and the top-level runs' answers
    catchup.go         the catch-up every top-level run starts with: who is here, what was said since its agent last worked here, newest kept, the rest named for history; the fixed sentence that says to read it
    compaction.go      when a run compacts, and the budget's soft lines (compact, then wrap up)
    gate.go            tool-call approvals: each MCP and built-in tool's verdict when the run is built; a call that asks makes nothing, and the model says so in its own words
    gate_inplace.go    a run in the background asks in place: its request kept under its background run, put to the conversation at once, and only the call waits
    answers.go         a resume's catch-up: waiting children carried on, each answer acted on (an approved call made then) and told to the model; children a stopped worker left carried on, each report its open call's result, one in the background carried on in the background (carryInBackground)
    approvals.go       answering a request: one transaction, the session taken first, the root queued again when nothing waits
    decide.go          Decide: the one way a request is answered, from the API or the chat; who may answer
    park.go            a turn that ended waiting for a person or for sandbox room, parked with what it said in one transaction: its conversation asked or told, a root queued again if its answer came first, a delegate left for its parent's resume; a root parked for its delegates in the background, queued again at once if a report is in
    roomwait.go        a workspace call the sandbox had no room for: the run's wait kept, the sweep making the room and queuing the root, or giving up after an hour
    delegate.go        delegate(agent, objective, output, boundaries, background?): the checks, then a child run (started under the lock, at most 4 in the background); one that waits reported as waiting; background a root's only, its schema derived from the delegate's
    background.go      a root's delegate in the background: run in a goroutine on the worker's life (refused without one), its end waking a root parked for it (Queries.WakeParked), its report read as a note and given back if it cannot be recorded
    behind.go          a run at a person's computer hears them while it works: a call not done as they speak, or after 3 seconds, is answered with that it goes on and goes on behind the run (run_behind, at most 4), its result a note before a later request; those that may change something keep their order, what asks the person or works the computer is waited for as ever, and a turn that ends with work behind it leaves the run open (agent.Spec.Around and Stays); a delegate of such a run is in the background by itself
    events.go          what a run does, as run_events, within its token budget; its text and reasoning, gathered, or written as each line ends where someone hears it (Lineage.Live)
    execute.go         one run: claim, heartbeat, run to the end, finish; a root woken with nothing new parks again quietly
    cancel_steers.go   the session store a run reads between steps: its steers, unless it is being cancelled, and a root's reports as notes (TakeNotes)
    transcript.go      where a run starts in its agent's transcript in the session, or resumes, and its open calls closed, a script's with its record
    takers.go          who is in the chat, after a message: the agents that can take work, the people and other bots with what is known of each; said again only when it changed
    graphtool.go       graph(query, kinds, hops, server), bound to every run; how the run finds its MCP tools
    remembertool.go    remember(text, scope or about, always?, correction?): who may ask for whose memory, or say what someone in the chat does, at most 10 a run and as long as the team allows, which its description says, queued for the memory job and kicked
    remember.go        a run's always memories in its system prompt, built every turn and never kept: its agent's and the team's, one cacheable block, then the person's (a run for them alone) or the conversation's, not cached; each says when there is more to search for
    hub.go             the hub: the built-in orchestrator, or the team's chosen agent, reaching every agent and its own tools
    builder.go         the builder: team(), find_mcp_servers(), list_mcp_tools() and propose(), nothing that writes; its prompt and its turns
    job.go             the run queue and the one for answers at someone's computer (LiveQueue), the sweep that takes over stale runs, expires unanswered requests and wakes a root whose background delegates were lost, the Enqueuer; Drain, the background delegates stopped and waited for as the worker stops
    narrow.go          a child built with fewer than its grants, for the outfitter
    plan.go            plan(items), the hub's checklist, each change a run event
    report.go          a child's answer, wrapped as data for the parent to read
    websearch.go       web_search(query, limit) and webTools, from the settings Build read
    webfetch.go        web_fetch(url), the page in an envelope, kept whole and previewed like any result
    browser.go         browser_open, _snapshot, _click, _type, _screenshot: one page a run, opened by its first call
    workspace.go       Bash, Read, Write, Edit, Glob, Grep in the session's room: started by the first call, never retried when gone
    code.go            code mode for an agent with code on: its limits, the tools kept beside run_code, refused on a worker with no code sandbox
    journal.go         a run's scripts and their calls, kept as each call begins and ends; what the model is told of a script its worker stopped during
  internal/codebox/    code mode's sandbox, an agent.CodeRuntime: a few children of this binary (`brain codebox`, only TZ=UTC in its environment), many cells each, every cell a fresh goja VM; doc.go says what holds a script in and what does not
    pool.go            the pool: Run, a slot's child replaced off the lock with a backoff, a runaway's child killed 2 s past its compute
    process.go         one child as the brain sees it: its lines read and routed, its writes bounded, how it died told to each of its cells
    serve.go           `brain codebox`: Main and the child's loop, dispatched by main before config, so it holds nothing
    vm.go              one script in one VM: a frozen Date, a seeded Math.random, __call the only door out, what it threw read safely
    wire.go            the messages, and the sizes either side refuses to write
    budget.go          a script's own time, paused while a call runs
    memory.go          the pool's size: half of the tightest of the cgroups that hold the worker and its memory
    limit.go           the watch over a child's memory, every 5 ms; limit_linux.go: OOM score 1000 and RLIMIT_DATA a quarter above the cap
  internal/websearch/  the port: Provider, Hit, Searcher, and the one guarded client
    <provider>/        searxng, brave, tavily, firecrawl: each exports New
  internal/webfetch/   the port: Page, Fetcher, and a client that dials public addresses only
    plain/             the brain's own read: readability, then markdown
    firecrawl/         a team's Firecrawl: /v2/scrape
  internal/browser/    the port: Provider, Opener, Session; where a run's browser is, over CDP
                       fixed.go: browserless, lightpanda, cdp, brightdata, one address each
                       sessions.go: steel, browserbase, hyperbrowser, anchor, kernel, a session each
                       conn.go: the websocket, dialed over the guarded client; guard.go: every request judged
                       page.go: open, read, click, type, screenshot; snapshot.js: the page as numbered text
                       proxy.go: the worker's forward proxy, a self-hosted browser's one way out, to public addresses on web ports only
  internal/sandbox/    the port: Rooms, Spec (a listed or a public network), Endpoint; where command MCP servers and workspaces run
    <provider>/        e2b, daytona, sandboxd: each exports New
    keeper/            a team's rooms, for any owner: the lock, the spec hash, the health wait, the token; Ensure, and Find, which starts nothing
    roomfile/          one file read out of a room's /file, the room's refusal told from a room gone
    mcproom/           a command MCP server's Want for the keeper: the shim, npx's settings
    workroom/          a session's workspace: the room running the workspace role, public and sized for work, and a client for its API
    contract/          what every provider must do for a workspace, as a test each provider's integration test runs
    sandboxtest/       a provider for tests whose rooms are HTTP servers that answer as the shim does
  internal/worker/     the background process: a registry of Jobs, and Run; a Drainer job's own work stopped and waited for after the workflows
  internal/store/      Postgres: pool, migrations, queries
    migrations/        goose .sql files, embedded into the binary
    rbac.json          the permissions, roles and route mappings we ship
  Makefile             build and code quality targets
  .golangci.yml        linters and formatters
```

One binary. If a worker or another role appears it becomes an argument
(`brain worker`), not a second `cmd/`. Same config, same dependencies, one
image, one version — two binaries means every dependency bump is two images
that can drift.

`cmd/brain` is the composition root and the only place that knows every
dependency. `internal/server` never learns what Postgres is; `internal/api`
will never learn what a port is.

Each app in the monorepo is a separate Go module. `apps/brain/internal/` is
unreachable from `apps/cli/` by construction — Go's `internal` rule is scoped
to the module root. Nothing is shared between apps; the only thing crossing an
app boundary is `api/openapi.yaml`, and it is a spec, not code.

If brain and another app appear to need the same Go code, that is the signal
they should be talking over HTTP instead.

## Conventions

Each rule's full reasoning is in [DECISIONS.md](DECISIONS.md#conventions-with-their-reasons).

- **Initialisms keep one case**: `URL`, `DSN`, `API`, `ID`, `DB`; unexported starts all-lowercase (`redactURL`, `urlParser`).
- **File names match content**: singular for one type, plural for several. Split by job, not by size.
- **A type, its constants and its methods stay together** in one file.
- **Interfaces only where a second implementation exists.** Accept interfaces, return structs.
- **No package until it has an occupant.** No `util`; name packages after what they do.
- **Tests mirror source files**: `validate.go` has `validate_test.go`.
- **Tests inject configuration, never mutate process env**: `load(map[...])`, not `t.Setenv`.
- **`os.Exit` appears only in `main`, and `main` holds no defers.** Cleanup lives in `run(ctx, out)`.
- **Take the context and the writer as parameters.**
- **Tests reserve a real ephemeral port**: bind `127.0.0.1:0`, read `l.Addr()`, close, reuse. Never hardcode, never port 0.
- **`noctx` bans context-free constructors**: use `httptest.NewRequestWithContext`, `(*net.ListenConfig).Listen`, `exec.CommandContext`; the context is `t.Context()`.
- **Lifecycle tests poll, they do not sleep.**
- **Use the stdlib type when it encodes the constraint** (`slog.Level`). Probe the stdlib before writing an enum.
- **The logger is a parameter, never a global.** A nil one panics rather than defaulting.
- **Log fields, not sentences.** Never log a whole struct.
- **Log `r.URL.Path`, never `r.URL.String()`.**
- **Middleware returns a `Middleware`, it does not take `next` directly.**
- **An exported identifier that nothing calls is invisible.** Only a test that drives the wired object catches it.
- **Validate what comes from outside; trust the composition root.** A nil logger is a panic, not a fallback.
- **Cheapest failure first.** Parse arguments, then load config, then dial Postgres.
- **Parsing is separate from execution.** `parse` is pure; `execute` validates nothing.
- **A fixed set of strings is a defined type.** Keep the `default:` arm, and `default-signifies-exhaustive: false`.
- **Never put a DSN in an error message.**
- **Never delete error handling to raise a coverage number.** Pin the assumption with a test; see `TestTheSessionLockerWeBuildCannotFail`.

## Commands

```sh
make                    # list targets
make check db=postgres  # everything CI runs — see the note below about db=
make run                # run the server; sources .env if present, Ctrl-C to stop
make cover              # coverage, fails below the threshold
make cover-html db=postgres      # the annotated HTML report
make testdb db=openarity_test    # create a test database — once per machine
make generate           # regenerate everything generated (today: sqlc)
make bench-code models=a,b   # code mode against ReAct on a real model; spends tokens (dry=1 first),
                             # needs OPENARITY_LLM_BASE_URL; resumes from codebench/runs.jsonl
make fmt                # apply gofumpt and fix import order
make tools              # reinstall tooling — rerun after a Go upgrade
```

`make check` is the real gate; run it before saying anything is done.

**Always pass `db=` when measuring coverage.** Database tests skip when
`BRAIN_TEST_POSTGRES_DSN` is empty, and `db=name` is what sets it — `host`,
`port`, `user` and `sslmode` default around it. Without it `serve`, `migrateUp`
and every query read 0% and the total drops from 97.6% to 77.8%, which looks
like a coverage problem and is not one. `make cover` warns when the variable is
unset for exactly this reason. Never read a coverage report that was produced
without a database.

**`db=postgres` leaves `port` at 5432, which is rarely the compose database.**
On a machine with Postgres installed as well as running in compose, `make check
db=postgres` reaches the installed one. `internal/store` now refuses a server
below 18 and names the address it reached, so this fails loudly instead of
producing one baffling assertion — but pass `port=` and it never comes up.

**After a Go toolchain upgrade, run `make tools`.** Anything installed with
`go install` is compiled against the Go present at the time, and both
`golangci-lint` and `gopls` break with a version-mismatch error until
reinstalled.

## Decisions

The decisions worth not relitigating, each with its reason, are in [DECISIONS.md](DECISIONS.md). Read it before changing a design, a boundary, or anything a convention above protects.
Topics: team deletion, config, the graph, runs and the hub, web tools, secrets, attachments, tombstones, jobs, permissions, logging, Postgres.
