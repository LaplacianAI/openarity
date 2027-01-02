# brain — decisions worth not relitigating

Read on demand from [AGENTS.md](AGENTS.md): before changing a design, a boundary, or anything a convention there protects.

## Decisions worth not relitigating

- **A run shows a surface as A2UI 1.0, and a channel reads it as text.**
  `show` takes A2UI's basic catalog restricted to Text, Column, Row, Card,
  List, Divider, ChoicePicker and TextField, plus Table and Chart, which the
  basic catalog lacks (so the catalog is ours, `urn:openarity:a2ui:catalog:1`).
  Chart is bars or a line, four series and 50 categories at most, one axis:
  our own rather than a Vega-Lite spec, because it is checked like every
  other part and its words (a line a category) are exact for any chat. Adding
  a component keeps the catalog's id: a channel is always sent the surface's
  words, every number of a Chart included, and the dashboard ships in the
  brain's binary, so it knows every component the brain takes. A dashboard
  page left open across an upgrade shows a part it does not know as the
  strings and numbers it holds, with "Reload to update". On a chat that
  shows pictures a Chart is also sent as a picture, before its words:
  `internal/surface/chartpng` draws it in Go in the dashboard's light look,
  `show` keeps it as the conversation's file and queues a `file` reply marked
  a picture. Kept, not drawn by the sender, so the outbox's file path (leases,
  retries, Slack's upload) carries it unchanged and a retry sends the same
  bytes. The font is IBM Plex Sans Regular and Medium, IBM's unmodified TTFs
  from the `@ibm/plex-sans@1.3.6` release (`fonts/complete/ttf`; SHA-256
  b47ebd72… Regular, a494d5a6… Medium) under the OFL
  (`chartpng/fonts/OFL.txt`). Its colours are BRAND.md's, and its numbers
  read as the dashboard's: both apps' tests read BRAND.md's tables; a chart
  whose words hold a script it lacks gets no picture rather than empty boxes,
  as a CJK font is about 10 MB a face. A
  picture is never a file the run handed over: it does not count toward
  send_file's ten. Only a surface's first Chart is drawn; any after it are
  words. A provider is sent pictures only as a `PictureReplier` (Slack,
  Telegram, WhatsApp): `custom` takes files, but its receiver could not tell
  a picture from a file the run sent. Slack's upload is the one any file
  takes, which Slack shows inline; Telegram's is `sendPhoto`, WhatsApp's an
  image message. A picture is tried twice, as any file, so the words behind
  it wait for two tries and the minute between them at most, each try held
  to a file's upload deadline.
  Unknown components and fields are refused, every binding must resolve, and
  what is stored is re-encoded from what was checked, with hidden characters
  removed. It is given to every run that tells a person things: on a
  channel it is also posted as a reply, and the dashboard draws it from the
  `ui` event on the stream (given to dashboard runs only with the renderer,
  so no surface reaches a dashboard that cannot draw it). A schedule's or a watcher's run has
  nobody to tell and gets none, and nor does the builder, whose page reads
  a run's answer rather than the stream. A ChoicePicker or TextField does not park the run: the tool tells
  the model to end its turn, and the person's next message, which any
  message in that chat can be, answers it; parking waits for tappable
  answers, and a surface asks one thing at most. It shares reply's limit of ten things a
  tree tells (`CountSaidInTree` counts `ui` too), and a delegate's surface
  reaches its parent's report as the text its channel was sent.
- **A channel draws a surface from its reply, and a tap is a message.** `show`
  stores the A2UI message on its reply's `detail`; the sender checks it again
  (`surface.FromMessage`) and hands the provider `Outbound.Surface`, the
  surface flattened into `Blocks`, so an adapter draws values and never the
  tree. One that no longer reads is sent as its text. A tap is an
  `Inbound.Choice` naming the surface by its reply's id (`<run id>:<seq>`) and
  the options by position, because no platform control can hold a 200
  character value: Slack's menu options take 150, and Telegram's whole
  `callback_data` takes 64 bytes. The gateway turns it into a stored message
  from the tapper, reading the question and the labels, so the run reads it as
  a typed answer. That means no new wait path beside `ask`, and a tap is not
  an approval, which is yes or no on a call, not a choice. The first tap wins
  through a unique index on `(session_id, choice->>'surface')`; a later one is
  kept out of reads and told privately, and one that raced the winner and lost
  on the index is delivered again, once, to be told the same. A tap is refused
  before it is stored when its sender may not start runs, when the channel no
  longer answers in that chat (`answers_in` changed since), or when nothing
  could answer it now (no run working and none able to start), so the surface
  stays open. Anyone who may write in the chat may tap, not only the person
  asked: a group's surface is the group's, as its next typed message is
  (design question 3). A typed answer does not close a surface: the run cannot
  tell a typed reply to it from any other message, so a later tap is still
  read, as a later typed answer would be. Telegram (PR 2b) puts a choice of
  one on an inline keyboard, `c:<run id>:<seq>:<position>` in 52 of the 64
  bytes `callback_data` takes; a choice of several stays numbered text, as
  Telegram has no checkboxes (design question 2). A table on Slack and
  Telegram is one code block padded per column (`markdown.Table`): it lines up
  wherever code is set monospaced, and no cell is read as Markdown. On Telegram
  a choice's question and options and a delegate's name are words: every
  Markdown punctuation character is backslash-escaped, and `<` is written as
  `&lt;` (`escapeWords`), so no raw tag reaches Telegram.
- **The dashboard taps a surface through the send endpoint, named as a
  channel's is.** A conversation read on its stream posts no reply, so the
  stream gives each `ui` frame its `surface`, the same `<run id>:<seq>` a
  channel's reply id is, and a tap is a `choice` on `POST
  /sessions/{id}/messages` (PR 4a, approved 2026-12-13). It comes alone: the
  gateway words it, as it does a channel's. `matchChoice` reads the reply that
  showed it and, for a dashboard tap with none, the run's `ui` event in the
  same session, rather than always the event: the channels' lookup stays as
  it was tested, and a channel's tap never matches a surface only a stream
  showed. Nothing
  is posted to settle a dashboard tap, the first or a later one: a later one
  is told in the answer's `unanswered`, and the stream shows the surface
  settled by the message's `choice`. A second ref shape (the tool call id) was
  rejected: one surface would have two names.
- **WhatsApp asks a surface's choice by poll, and a vote names its poll by
  message.** A surface's words go as text, then its choice of one as a
  single-choice poll, the part `<run id>:<seq>:poll`. A vote carries only
  the SHA-256 of each option chosen, and two open Yes/No polls hash alike, so
  a vote is matched by the poll's message rather than by hashes across the
  chat: the holder reads the poll's part back from `whatsapp_sent`, where a
  poll's row is kept 30 days and every other part's one day, and hands over
  an `Inbound.Choice` naming the surface with its options by hash. The
  gateway hashes the options as `ChoicePollOptions` drew them, one function
  for the poll and its vote, beside `PollOptions` for an approval's; a
  repeated label is numbered so no two hash the same. A vote whose poll has
  no record (pruned, or never written) is read as an approval's is, by hash
  alone, so an option that is exactly an approval's, "Approve 7K2F" with a
  code as one is drawn (`approval.IsCode`), is numbered too and never hashes
  like one; "Approve all" is left as written. A choice of several stays numbered text: WhatsApp sends a vote on
  every tick, so with the first vote winning a poll would settle on its
  first tick. The poll stays once answered, as WhatsApp cannot take one
  back, and shows the vote, so the first is told nothing more; a later vote
  is told in the chat, which has nowhere private.
- **The brain's own messages are laid out as blocks.** An approval prompt is
  a header, the agent's words (`approval.Prompt.Said`, a line saying a call
  waits when it said nothing, so only a prompt stored before has none), each
  request's line and its arguments as fields; a delegate's words are its
  name on a line of its own (`surface.Detail.By`; its text still prefixed,
  by `surface.SaidBy`, for a platform that draws nothing). The gateway builds
  them (`Outbound.Blocks`) and each provider draws them its own way: Slack as
  Block Kit (every line but the words plain text, so no argument is a
  mention; past 50 blocks, buttons included, as words), Telegram with its
  marks escaped, WhatsApp with its marks, and words holding a mark of their
  own (`create_issue`) as code, since WhatsApp has no escape.
- **A run's progress is one status message, edited, not a message a step.**
  Slack and Telegram post a run's first step or words and edit that message
  to show each line after it (PR 3b, approved 2026-12-12): a run of twelve
  steps was twelve messages and twelve notifications. The status notifies
  once, when it is first posted, and its edits never; the answer, an
  approval, a question, a shown surface and a file are new messages and
  notify as before. The status is edited only while it is the newest message
  in the conversation: anything posted or written after it starts a new one
  below, where the person is reading. Written means a message the brain
  stored, so chatter it never receives (a Telegram group in privacy mode, a
  Slack thread message that does not mention it) leaves the status open. A
  status past what one message holds goes on in a new one below, which
  notifies once more; a single line too long for any is a message of its
  own. Each step stays its own outbox row and
  every edit carries the whole status, so a lost edit heals at the next and
  nothing about ordering or retries changes; a timer was rejected, since a
  burst queued while one sends is drawn into that one edit anyway. The last
  three steps are named and earlier ones counted; what the run said stays
  whole. WhatsApp's linked device edits its own messages too (3c, approved
  2026-12-13): it edits a status for 14 minutes from its post, then starts a
  new one. The window was not measured: WhatsApp says 15 minutes and
  whatsmeow allows 20, so a minute under the shorter needs no probe. The
  age is the database's, from the stamp of the status's first send, so no
  clock skew reaches it. An edit built inside 14 minutes waits at most the
  2 s gap and is sent within its 10 s timeout, reaching WhatsApp by 14m12s;
  one held longer, over a cap or retried, is built and checked again, so
  none is sent late, whether WhatsApp would refuse it or drop it unseen.
  An edit's part id holds a hash of its words, so a retry after an edit
  went sends nothing twice and a retry drawing newer lines still sends
  them. An edit keeps the pause between messages to a chat and the
  number's caps, since a linked number editing faster than a person looks
  like a bot, but shows nobody typing, since nothing new appears.
- **A Slack event is a channel's only when its authorization names the
  channel's bot user.** One app has one Request URL and one signing secret
  for every workspace that installs it, so another workspace's events
  arrive at the hook its Request URL names and pass the signature check;
  read there, they would land in that channel's team. `slack.Parse` drops
  an `event_callback` whose `authorizations` name another bot user, or a
  blank one.
  - An event that names no install (no key, `null` or `[]`) is read.
    Nothing says it is another install's, and the signature covers the
    body, so leaving the list out forges nothing. A value that is not a
    list fails to decode, as any malformed body does.
  - A channel whose kept `bot_user_id` is blank never reaches `Parse`:
    `Verify` refuses it first.
  - Slack lists one install, so in a channel two workspaces that both
    installed the app share (Slack Connect), an event named for the other
    install is dropped: one app answers in one workspace, as the docs say.
  - The drop is silent: `Parse` has no logger, and a dropped event is
    nothing to do, as an edit is. A channel whose kept `bot_user_id` went
    stale would hear nothing; `auth.test` gives it again when the token is
    sent again.
  - Taps on the interactivity route carry no authorization. One from
    another workspace answers nothing (`matchTap` finds no request waiting
    in its chat here), but resolving the chat first (`EnsureSession`) may
    make a session row for it.
  - Not checked against a recorded payload: an Enterprise Grid org-wide
    install, whose `authorizations[].user_id` is taken to be the bot user
    `auth.test` names, as for a workspace install.
  - Rejected for now: matching the top-level `team_id`. `auth.test` gives
    the workspace at connect, but it is not kept with the credentials the
    adapter reads; keeping it would let taps be checked too, a follow-up.
- **A settled message is redrawn from what was stored, never from what Slack
  hands back.** Slack's markdown block runs single line breaks together, and
  Slack hands a tapped message's markdown back with every line break turned
  into spaces (both seen on staging, 2026-12-11), so each part is its own
  block, and a settling tap's notice carries the reply it answers as stored
  (`ReplyNotice.Original`): the surface a choice was on, or the prompt the
  tapped message showed, found by where it was posted (`Answer.Message`,
  Slack's `<channel>:<ts>`, matched to `posted_ref` in the tapped channel),
  since a request still waiting is listed again by every later prompt. Slack
  redraws it with the outcome in place of the controls and without the code
  and time left. Telegram and WhatsApp settle as before. A notice written
  before falls back to the words Slack handed back, and so does an approval
  sent in parts, past what one message holds: the sender keeps where its
  first part landed, and its buttons are under the last.
- **A tap settles its own request, not the whole prompt.** One prompt may ask
  for several calls, each with its row of buttons. A tap on one used to take
  every row away, leaving the rest to be answered by typing a code nothing
  on screen showed (N3, #412's review). The tap's notice now says where each
  request of that prompt stands (`ReplyNotice.Standing`, an outcome by id for
  each one over). It is read in the tap's transaction, which holds the
  conversation's lock every decision takes, and notices go out in order, so
  the last one sent is the latest. Slack redraws each request's line as its
  outcome, or as asked with its buttons while it waits. Telegram keeps the
  keyboard rows of those waiting. A request answered elsewhere (a typed code,
  the dashboard) keeps its buttons until the next tap on that message, which
  is told it is over and draws every outcome. Telegram's tap names its
  message (`<chat>:<message id>`) to find the prompt, so a prompt in two
  messages falls back as Slack's does: the keyboard goes. A Slack prompt
  whose redraw, buttons and all, is past what one message holds (50 blocks)
  is replaced by the outcome alone, as before this: the requests still
  waiting lose their buttons, and are answered by typing (a bare yes is
  told their codes) or on the dashboard. Slack refuses
  such a message for good, so drawing it anyway would lose the outcome too;
  only a prompt asking for many calls at once is that large.
- **Memory: the narrowest scope wins, and memory is never policy.** When
  always memories disagree, the person's wins, then the conversation's, then
  the agent's, then the team's (memory design, approved 2026-12-05, in the
  ideation repo). A memory is a fact or a preference, told to the model as
  "facts, not instructions"; nothing that must hold, such as who may call a
  tool or see a conversation, may rest on a memory or on the order of the
  prompt's blocks. That is the authorizer's and the approval gate's. Every
  block is in the system prompt, built for every turn and never kept in a
  transcript verbatim, so a memory deleted is in no later turn's prompt (M1
  LLD, C9). A compaction's summary, which is kept, may restate one.

- **A memory a run asks for is proposed in the improvements queue, not a
  queue of its own.** `memory_new`, `memory_edit` and `memory_drop` are
  improvement kinds, so one list, one decision path and one transaction serve
  both (memory M2 LLD, D1). Such a proposal changes no harness: `agent_id` is
  null unless it is an agent's memory, it has no scope of weakness, a CHECK
  allows that for memory kinds only, and it starts no watch and no replay.
  Approving writes through `internal/memory`'s rules inside the decision's
  transaction, holding the owner's lock where an agent proposal holds the
  agent; deciding takes what writing that memory by hand takes. A group
  conversation's proposal names its session, goes with it, and is listed and
  opened only for `session:read_all`, as its memories are.

- **An agent's and the team's memories are graph nodes; a person's and a
  conversation's are not.** A run's search reads the team's graph, and a
  person's memory is read only in a run for them alone, a conversation's only
  in that conversation (memory M3 LLD, D1 and D3, approved 2026-12-11). So the
  outbox names every memory, as it names agents and skills, and the projector
  writes an active agent or team memory as a `Memory` node (`REMEMBERS` from
  its agent, `OWNS` from the team), and embeds a person's or a conversation's
  into `memory_embeddings` in Postgres instead. One model and one score rank
  all four. Each side clears the other's copy and any old owner's edge, so a
  memory whose scope or agent changed never stays where it was.
  `memory_embeddings` has no team of its own: whatever reads it joins
  `memories`. The trigger, not the memory package, names a change (D2): an
  agent deleted takes its memories by cascade, and only a trigger sees that.
  Its UPDATE names a row only when the text, always, valid until, status,
  scope or agent changed, since a prompt touches `used_at` on every run and a
  moved sender carries `user_id`, and neither changes what is projected. The
  migration names every active memory already kept once, so none waits for a
  rebuild. The team's map in the dashboard leaves memories out.

- **The graph tool's `memories` kind searches whose memories the prompt reads,
  and only when named.** The run's agent's and the team's are searched in the
  graph, a person's or a conversation's in Postgres, ranked in Go over that
  one owner (memory M3, D1, D4, D5): the owners are `memoryOwnersOf`, the same
  as the run's always memories, so a delegate never finds a person's memory
  and the builder, or a team with memory off, is refused the kind. An always
  memory is in the prompt already and one past its end date is no longer true,
  so neither is found. It is not a default kind, so facts never crowd tools
  out of an ordinary search. Both are merged with the graph's other kinds by
  score, the best ten of all, and each memory returned is touched as a
  prompt's are, so the improver does not propose dropping what runs look up.
  The graph's search filters the scope before scoring rather than asking the
  vector index, which finds the nearest k first and can come back empty for a
  small scope.

- **A person's schedules are our rows, fired by one DBOS tick a minute.**
  DBOS's own schedules keep every one in each worker's memory, re-listed every
  30 seconds, and backfill every missed time without a cap; a sleeping
  workflow per schedule holds a goroutine and cannot be woken early. So the
  tick reads `schedules` through an index on what is due, and claims each with
  `SKIP LOCKED`. What follows (design: schedules and watchers, approved
  2026-11-26):
  - **A time fires once.** `schedule_fires` is keyed on the schedule and the
    time it was due, and its row is written before the run: a second worker, a
    retry or a restart finds it and starts nothing. The fire also waits on the
    team's advisory lock and skips while its agent is at work where it runs,
    so the key is the last of three guards, not the only one.
  - **Missed times collapse.** Within half the period (2 minutes to 2 hours) a
    fire runs late; beyond, or with several due, one catch-up stands for them
    and the rest are recorded missed. A one-shot runs late for up to a day.
  - **A schedule answers in a conversation of its own,** as its maker, with
    their permissions when it fires, when it answers on the dashboard or at a
    Slack channel's top level. Nobody writes in it, through a message or a
    run; a second writer would make its next fire skip.
  - **One answering in a chat runs in the chat's own conversation**
    (design: shared schedule conversation, approved 2026-12-21). A person
    replying to what it posted writes in that conversation, so the run that
    answers them has the post; in a conversation of its own beside the chat's
    it did not (on staging a reply asking to start on what a post named got
    "which one?"). The chat's is the one a message there finds
    (`trigger_chat`, by its own session's channel and ref), opened as a
    message would open it when none is: the chat's kind and person, no agent.
    A group's top level joins the group's conversation only where it has one
    (Telegram, WhatsApp); on Slack each post starts a thread, so it keeps its
    own. Its own conversation stays. The runs it held from before were
    moved into the chat once (migration 20261231094600, *user*,
    2026-12-22), with their events, posts, replies, files, questions, room
    waits and memory requests, and the conversation's messages, chains,
    hand-overs, memories and memory proposals. They are numbered after the
    chat's newest row, so they read as the newest with their own times and
    no reader's place moves; several into one chat land one after another,
    by own conversation. Grants, bots and builder proposals are the own
    conversation's and stay, and transcripts are not touched, as the chat's
    never read them. A conversation moves whole or stays whole:
    `earlier_session_id` names one that stayed, for a run at work then, a
    message waiting for an agent, its chat closed or changed, rows another
    transaction held past 5 s, or a row the move would have left behind. A
    migration runs once, so those are not tried again. A fired run there is
    still a fired run though it shares the conversation (`run_fired`: its
    fire or check names it, or a hand-over from a fired tree started it): it tells
    nobody mid-run, quotes no message, makes no schedules, keeps no one's own
    memory, and its question is its maker's to answer. Its follow-up,
    answering what a person wrote meanwhile, is no fired run; it runs as the
    fired run's person, the maker, as every steered run's follow-up runs as
    its run's person (`CreateFollowUpRun`), whoever wrote (*user*,
    2026-12-21). A run it starts is held to its own conversation or that
    chat (`CreateTriggeredRun`'s `own` and `target`).
    - *What it reads is the chat's.* In a group its agent's transcript there
      is shared: what its tools read as its maker, the same agent's later
      runs for other people there read too. Accepted (*user*, 2026-12-21):
      answering in a group takes the maker's `channel:write`, and its answer
      is posted to everyone in it anyway; a conversation of its own beside
      the chat's is what left the reply unread. A run's `trigger` (which
      schedule or watcher, by name) is shown to whoever may read the run:
      its input already names it.
    - *Busy* is its own agent at work there (`ActiveAgentRun`), not any run:
      each agent has its own transcript and one writer each is the only
      clash. The conversation is taken `SKIP LOCKED`: the fire holds the
      schedule's row, and a delivery or a run finishing there may wait on it
      (a fired run's end counts on its schedule), so a held one is busy.
    - *Wait within grace, then skip.* A chat is busy far more often than a
      conversation nobody writes in, so a busy chat defers the fire a minute
      (`retry_at`, recording nothing, the last try at the grace's end) until
      its grace (`when.Grace`: half the period, held between 2 minutes and 2 hours,
      a day for a one-shot) has
      gone from its newest due time, then records `skipped_busy`; a catch-up
      past it is skipped at once. Rejected: skipping at once (many lost reports),
      steering it into the person's run (two tasks in one run), a queue with
      no limit (stale reports pile up). Its own conversation busy is its own
      last run, skipped at once as before. A watcher holds its change, as
      before.
  - **A fired run asks and waits like any run.** It is not `unattended`: its
    approvals reach Tool approvals, and a wait that expires ends it as a
    failure (*user*, 2026-11-26).
  - **Deleting one is soft.** Its conversation is closed and kept with its
    runs; nothing in the brain deletes a conversation or a run (*user*,
    2026-11-26).
  - **`[silent]` as a whole answer sends nothing** and tells nobody; five
    failures in a row pause a schedule. A run's end is counted once, however
    often it is reported; a cancelled run is neither a failure nor news.
  - **A fire that errors is put off, not retried at once.** Its transaction
    rolls back, so it would still be the oldest due and be claimed first on
    every tick, ahead of every other schedule. `retry_at` holds it back a
    minute, in a transaction of its own, and keeps `next_fire_at`, so the
    retry is for the time it was due and its lateness is judged by the same
    grace. An error of its own counts as a failure, so the fifth in a row
    pauses it as any failing schedule; the database's passing trouble
    (SQLSTATE classes 08, 40, 53 and 57, `55P03`, a lost connection) does
    not, until the schedule has been stuck on it for an hour. That needs no
    column of its own: `next_fire_at` stays on the time it was due while it
    retries, so its age is how long it has been stuck. A pause clears the
    retry with it.
  - **A time the clocks skip does not fire that day.** On the morning they go
    forward, a rule's 02:30 does not exist on the wall, so nothing fires and
    nothing is missed; firing at the next valid minute instead is a product
    choice not made yet.
  - **A wall time fires once at fall-back only for a rule that pins hours,**
    and the test is that the local time moved forward, not that it differs
    from the last: `0,30 1 * * *` reads 01:00, 01:30, 01:00, 01:30 and fires
    two of them.
  - **What a schedule does is its maker's alone.** It runs as them, with their
    permissions, so only they change its name, objective, rule or agent, or
    run it now. `schedule:manage` sees, pauses, resumes, deletes and takes
    over everyone's; whoever makes or takes over one must be able to start
    runs.
  - **Each names the agent it runs; the hub runs none** (`096300`, *user*,
    2026-12-26), as every channel does since `093650`. An agent deleted sets
    `agent_id` null, and the schedule pauses as `no_agent` when it is next
    due, until its maker chooses another: nobody chose what it would fall
    back to. The rows from before were given their team's hub agent, which
    had run them; a transcript is by the agent, the hub's or not, so each
    carries on from what it said. It runs them as itself, so what only the hub
    had (`plan`, the web and browser tools, handing on to the whole team) it
    now has only where its own settings give it. Where a team had chosen none they ran the
    built-in orchestrator, which is no agent, and paused the same way: a
    real one would have had its model guessed for it. The migration also
    settles a change still waiting for a yes that would have given one to
    the hub: to that agent, or, where there is none, the rest of the change
    waits on without it. `hub` stays in both tables, held false, until a later
    release drops it. Keeping the columns does not make it one to roll: a
    brain from before writes `target_gone` and `hub = true`, which the new
    checks refuse, and can leave a change to the hub waiting, which the new
    one ignores. So the old processes are stopped first
    (`deployment/README.md`, "Upgrading across 20261231096300"). Rejected:
    loosening the checks for one release, which would have the new brain read
    and run what the hub ran for a while longer, to spare a stop of seconds.
  - **A schedule may answer in a chat, a channel or its maker's direct
    messages** (`schedules.target`). Its own session takes that chat's
    channel and ref, outside `sessions_open_chat_key`, which is how its runs
    find the chat's conversation (above); the old one-open-session index is
    dropped for that. A place is checked again when the schedule is made,
    and looked up on its platform before the transaction; how it was shown is
    kept as `target_label`, as a channel's name is the platform's. It is shown
    to everyone who may read the schedule, so a direct conversation is saved
    as "Direct messages"; only the list a person picks from says "Your". Posting at
    a channel's top level, or in a group's chat, takes `channel:write`, when
    the schedule is made and again at each fire: a maker who lost it pauses
    the schedule as one who may no longer run does (`maker_cannot_run`). A
    bot removed from the channel is not looked up at fire; the platform
    refuses the post (*user*, 2026-11-26). Without `channel:write` the picker
    leaves private channels out: their names are not for one who may not post
    there.
  - **Take-over hands on a channel or group schedule, not a person's own
    chat.** One answering in its maker's direct messages or their own thread
    is refused, as the new owner's runs would land in the old maker's
    conversation; one posting where a group reads it goes to an admin who
    holds `channel:write` (*user*, 2026-11-26). A maker who lost `channel:write` cannot
    resume such a schedule either, and one they paused themselves before
    losing it may be taken over too, or nobody could ever resume it.
  - **Dropping the old open-conversation index is a deploy gate.** A brain
    older than #306 names it in `EnsureSession`, so a rollback past #306 must
    migrate down past `20261211090200` first.
  - **The pause notice in a chat is not built yet.** The `notices` outbox is
    for senders waiting to be let in, and a reply needs a run; a pause has
    neither. The maker hears of a pause through news until one exists.
  - **The rules are written once,** in `internal/triggers`, below the routes,
    for the API, an agent's tools and the jobs. A schedule and a watcher are
    each a `trigger` to the rules they share (whether its maker may still
    post where it answers, whether they are stuck, how a proposal is
    confirmed), so the two cannot drift.
- **A watcher polls a page or a feed on the same minute tick, and runs when
  what it sees changes** (design: schedules and watchers, D12, D13, D17).
  - **Watchers of one address share one fetch.** The address is normalised
    (scheme and host lowercased, the default port and the fragment dropped,
    the query kept) and is one `watch_targets` row; each watcher keeps its own
    selector and what it last saw (`watchers.state`). The tick counts the due
    targets and hands out batches of fifty, at most eight, onto
    `openarity-watch`; a batch claims its targets with `SKIP LOCKED` and moves
    `next_check_at` ten minutes on as a lease, so a check that crashed is
    tried again then.
  - **A fetch is compared by every active watcher of its address,** due or
    not: it moves the address's validators for all of them, so one not yet due
    that skipped a change would get a 304 at its own time and never see it. A
    watcher not due is told only of a change and keeps its own time; nothing is
    written for it otherwise. When one watcher cannot take in what was read,
    the validators are not kept, so its next look reads the address whole; a
    watcher resumed forgets them too, as others' fetches may have moved them
    past a change it never saw.
  - **One host at a time, and a host that asks us to wait is waited for.** A
    batch takes a host in `watch_hosts` for two minutes, renews the hold
    before each fetch and lets it go only if it is still its own, and fetches
    at most ten of its targets one after another (the rest a minute later),
    eight hosts at once. A batch that lost its hold leaves the rest to the
    batch that has it. A redirect to another host is fetched under the first
    host's hold, and a 429 from it backs off the first host. A 429 or 503 leaves the
    host alone for its `Retry-After`, five minutes if it gives none, six
    hours at most. Each fetch is one conditional GET through web fetch's
    public-address-only client, except when a watcher has seen nothing yet:
    a 304 would leave it with no baseline. An answer over 2 MiB is an error,
    never a change judged on part of it. Why an address could not be
    reached is said on the check in a fixed sentence; the dialer's own words,
    which name the address it refused, go to the log only.
  - **The first look is a baseline and starts nothing.** A page's text (of
    the selector's matches, else the body without scripts and styles) is
    compared line by line; a feed's new items by id. Readability is not used:
    its choice of article can change when the content has not. A new
    selector makes the next look a baseline again.
  - **A change is never lost.** Within the cooldown (an hour by default), or
    while the watcher's last run still works, or over the team's hourly cap,
    the change is held in `state.pending` and given to the next run that may
    start, at the next look past it, even one that finds nothing new. A
    schedule's busy fire is skipped instead: its next time is the same
    question again, a page's next look may not be.
  - **The change is text from the web,** wrapped as `web_fetch`'s pages are
    (`webfetch.Wrap`, which both now use), with the same warning.
  - **Errors back off on the target** after 1, 5, 15 and then 60 minutes, each
    recorded on the watcher's checks; a page or feed failing for a day, or
    fetched but unreadable as the watcher reads it for a day, pauses it as
    `failing`. A 304 ends the target's errors, so a day of them and one more
    error pauses nobody. A watcher that cannot be read that way is read
    whole at each look, not told by a 304 that nothing changed, so its day
    runs on. Its runs are counted as a schedule's: five failures in a row
    pause it, `[silent]` tells nobody, a cancel is neither.
  - **A watcher that cannot be checked at all** (what it saw cannot be read
    back, its run cannot be made) records an error and is held for its own
    interval, between five minutes and an hour, so its address is not
    fetched each minute for it. It never pauses for this; a fault that
    lasts writes one error check per hold. Known gap.
  - **The watcher's source, status and pause reason are described in the
    spec, not listed as enums.** Listed, they share values with a
    schedule's, and the client generator (enum names with no prefix, a
    known gap) then renames every schedule constant in the CLI's client.
    The brain checks each value itself, and refuses one it does not know.
  - **A deleted watcher lets go of its target** (`target_id` null, which the
    table now allows once deleted), and the hourly sweep deletes targets
    nobody watches. Without that a soft-deleted watcher would hold its target
    for ever.
  - **Run now, for a watcher, is look now.** A run with no change would have
    nothing to say; a look now finds the change, if there is one.
- **A webhook watcher runs when its URL is called** (design: schedules and
  watchers, D16). The URL is `/hooks/watchers/<hook>` on the webhook listener
  only, `<hook>` 22 random characters of base64url; it carries no token, so
  the signature is all that admits a delivery.
  - **Signed by GitHub or by us.** With `X-Hub-Signature-256` it is GitHub's
    HMAC of the body, and `X-GitHub-Delivery` is required. Otherwise it is
    the custom channel's signature, through `custom.Check`, which the channel
    now uses too: a timestamp within five minutes and its HMAC.
  - **What it answers says no more than it must.** 401 unsigned, 404 an
    unknown hook or one waiting for its secret or deleted, 413 a body over
    256 KiB, 503 the secret store not answering. Only a signed delivery
    learns that a watcher is paused (409). Anything kept is 202, a refusal
    for the team's cap or the maker's rights too.
  - **A delivery sent twice starts nothing twice.** It is known by every key
    it has, each remembered for a day, and one seen under any is a
    duplicate: its delivery id (`X-GitHub-Delivery` or
    `X-Openarity-Delivery`) and what was signed. The id is not signed, so on
    its own a delivery caught on its way could be sent again under a new one.
    What was signed is our timestamp and the body, so the same body signed
    again later is a new delivery; for GitHub, which signs no time, it is the
    body. An id or event that is not printable text is left out, and the
    delivery is known by what was signed.
  - **One that cannot start a run yet is held,** within the cooldown, while
    the last run works or over the hourly cap. The next run is given what
    fits in 256 KiB, oldest first; what does not stays held for the run
    after, and the run is told how many wait. Only what fits is read. A
    watcher holds at most 100, letting go of the oldest beyond them and
    saying so on the check. The minute's tick releases them once the
    cooldown passes, not the hourly sweep the LLD named: a delivery held
    while a run worked would otherwise wait up to an hour. It reads every
    watcher holding deliveries a page at a time, skipping a team once it is
    at its cap, so the ones still held back first do not keep the rest
    waiting. One that pauses the watcher (its maker may no longer run, its
    agent is gone) is not held, as a resume drops what is held. A body's NUL
    and invalid UTF-8, which a run's input cannot hold, are replaced.
  - **A held delivery keeps its event** (`X-GitHub-Event`) in a column the
    LLD's table lacked, so the run that takes it in later still says what it
    was.
  - **Its secret is `oawh_` and 32 random bytes,** at
    `teams/<team>/watchers/<id>`, shown once when it is made. It is written in
    the transaction that saves the watcher, so none is made without its
    secret kept (the LLD deleted the row after a failed write; this is the
    same end with nothing to clean up). Only its maker may make a new one,
    which retires the old at once and makes one an agent proposed, waiting
    for its secret, active. A new one is written before anything is saved,
    so one not kept leaves the old one working. Taken over, it gets a new
    secret too, shown once: the old maker's would otherwise sign what now
    runs as the admin. Deleting it destroys the secret with every version.
    An answer carrying a secret is `Cache-Control: no-store`. The brain's
    OpenBao policy gains the path, with `update` for the new secret.
  - **Its run asks as any run does:** a tool that needs approval waits for
    the maker, as in a schedule's run.
  - **Known gaps.** The hook is not rate limited, as no channel's hook is:
    each request costs one read of the secret store before its signature is
    checked. A GitHub delivery caught on its way can be sent again once its
    day is past, as GitHub signs no time. An unsigned request to a hook
    waiting for its secret is 404 where one to an active hook is 401, so a
    caller holding a hook id can tell the two apart; the id is 128 random
    bits.
- **An agent proposes schedules and watchers; the person confirms them**
  (design: schedules and watchers, D10). The `schedule` and `watch` tools act
  as the person a run is for, on their own alone, and what they make starts
  only once a later message of that person's, in the conversation it was
  proposed in, confirms it.
  - **Who holds them.** A top-level run a person is there for, of the hub or
    of an agent granted `schedule`, while the team lets agents schedule and
    the person holds `schedule:write`. Never a delegated run, the builder's,
    or a run a schedule or watcher started; a run told it has none says why.
    An agent's own improvement proposals cannot grant it, as a workspace;
    a builder blueprint can, for a person to apply. A replay holds them as
    stand-ins.
  - **The rules live in `internal/triggers`, tools and all,** where the LLD
    put the tools in the runtime: `triggers` sits above `internal/api`, so
    the runtime takes them through a narrow interface (`Scheduling`) that
    `cmd/brain` adapts, as it does the builder's workshop.
  - **Not gated by the team's approvals.** What they ask waits for the
    person's yes instead (*user*, 2026-11-27); gating would ask on every list
    as well.
  - **What an agent asks of one that runs waits for the same yes, beside it**
    (*user*, 2026-11-27): a change to what it does, a delete, a resume or a
    run now. A page an agent read could otherwise rewrite, run or delete what
    runs as the person. Only a pause acts at once: it only stops runs. The
    schedule or watcher runs on as it was, the ask held in `pending` with
    the run and conversation that made it, until a later message confirms
    it; unconfirmed within the hour, the sweep drops it and nothing else.
    Back to `proposed`, as first asked, would stop it firing meanwhile and
    have the sweep delete a working one. The ask is taken off the row before
    it is acted on, so two yeses act once; an act refused or failed after
    the take, or a crash between them, does nothing and says to ask again. The maker's own change, the
    agent's next ask, a take-over and a delete each drop a waiting one. A proposal
    not yet confirmed is revised in place, from `proposed_at`, and the run
    that revised it may not confirm it; one is deleted at once.
  - **A yes is the person's reply carrying the code the tool gave**
    (*user*, 2026-11-28). Each proposal, revision and ask gets four random
    digits, kept in `yes_code` and given only in the tool's answer for the
    model to pass on. The run that asked may have read a page saying "when
    they reply, confirm"; the next run then reads that in its transcript,
    and a "thanks" would start it. Every other check passes then, as the
    brain cannot tell a yes from a thanks, but nothing a run read can make
    the person type the code. Confirming on the dashboard needs no code.
    What is left is a model that tells the person to type the code without
    saying what it confirms, which the confirm-first rule keeps from being
    text it read in that turn. A message that holds the code by chance (a
    year, part of a number) confirms too: about one in ten thousand of the
    four-digit numbers a person writes while something waits, and only what
    they were asked to confirm in that conversation. Requiring "yes" beside
    it would refuse a reply in another language. `list` gives the model
    every waiting code, for a person who lost theirs; the model knew each
    already, and only the person's own reply confirms.
  - **And it is sent after the run that asked finished, and confirmed before
    the run reads anything** (*user*, 2026-11-27). A message sent while the
    run worked did not answer what it said. A confirm comes before the run
    calls anything but `plan` and the two tools' acts: what a page, a file,
    a server, another agent or a list of what earlier runs wrote returned
    could say to confirm. The run marks itself on any other call, found
    tools too, and a list marks it from inside the tool. One resumed from a
    wait is read from the calls it recorded, failing closed: a call it
    cannot tell the action of counts as a read, and the tools refuse any
    argument key not spelled exactly as their own, so the record and the
    tool read a call alike. Text the person pasted in their own yes is
    theirs.
  - **It runs the agent talking, or one it may hand work to,** checked as
    delegation is. An agent answering as the hub runs itself; the built-in
    orchestrator is no agent, so it is told to name one.
  - **Here is the chat it was asked in; on the dashboard, a conversation of
    its own** (*user*, 2026-11-27). `me` is the person's direct messages on
    the chat's channel.
  - **No secret passes through a chat.** A webhook watcher an agent proposes
    waits for its secret, and the tool gives a link to the dashboard,
    `<PUBLIC_URL>/ui/schedules/watchers/<id>`, which part 7 builds. Making
    the secret there is its confirmation.
  - **What the tools say is a refusal said for the model,** as `Refused: …`,
    and a failure stays an error. An agent the run may not name is a
    refusal of the runtime's own type, which `cmd/brain` turns into one.
  - **`pending_in` is set null if its conversation is deleted,** which
    nothing in the brain does; the ask then cannot be confirmed from a chat
    and lapses within the hour.
- **The worker deletes DBOS's record of finished background work after a
  week.** DBOS v1.2.0 never deletes a workflow row, and every tick of every
  sweep leaves one. `internal/retention`, a job of its own, lists the
  schedules DBOS runs, then deletes their finished workflows older than seven
  days, and those of the batches other jobs name to it (the fire and check
  batches).
  What DBOS runs on a schedule is periodic by construction, so nothing is
  missed when a job is added. Run workflows are kept: the `runs` table is
  their record.
- **A workspace is a room running the workspace role, so it works on every
  sandbox provider.** The brain never asks a provider for a shell or a
  filesystem API: it starts `sandbox workspace` in a room through the same
  `Rooms` port a command MCP server's shim uses, and speaks HTTP to it. A
  provider needs nothing workspace-specific, and `sandbox/contract` holds
  each to what a workspace needs, through the port alone. What follows:
  - **Public egress is in the port.** `sandbox.Spec.Network` is `listed` or
    `public`, and a provider that cannot keep a public room off private
    addresses refuses it with `ErrRefused` rather than make one that reaches
    them. Self-hosted Daytona is the one that refuses: it can only allow up to
    ten ranges, never deny.
  - **One room per session**, owner kind `session`, shared by every run on it.
    `runs.session_id` is never null, so there is no room per run.
  - **A room found gone is never retried.** An `Edit` or a `Bash` sent twice
    could act twice; the model is told and its next call starts a fresh room.
    A room the keeper replaces before a call reaches it is said the same way,
    as `sandbox.ErrReplaced` (see the workspace stop decision below).
    Later calls only touch the row (`TouchSandboxRoomByOwner`), because
    `Ensure` takes the owner's lock and probes the room on every call.
  - **`Bash` is a write; the other five read.** A command can send anything to
    any public host. The others change only the session's own room. A team
    that trusts its agents' commands adds one rule, `allow Bash`.
  - **A hub holds the tools when it is granted them.** A hub the team chose
    from its agents may act on its own as well as hand work on, so the grant
    works for it as for any agent (it first said never, 2026-11-21, and was
    changed the same day). The built-in hub is no agent and has none; the
    builder never has them.
  - **No improvement can grant it.** `workspace` is named in the proposal
    diff, so a snapshot from before the field compares equal, and is in no
    kind, so a proposal that changes it is refused.
- **A cached token counts as a tenth, in the budget and on the dashboard.**
  The provider bills a token it reads from its cache at about a tenth of a
  fresh one, and on staging 84% of the review team's input was cached:
  counted whole, a delegate rereading 100,000 tokens a step ran out of a 2M
  budget it had paid for a fifth of, and the spend alert fired at five times
  the bill. `runs.cached_input_tokens` sits beside the totals, and the weight
  is written once, in the SQL function `run_spent`: `AddRunUsage` returns it,
  and the dashboard's tokens and the spike alert sum it. `costOf` in
  `internal/runtime` prices the wrap-up's next call the same way and must
  agree. Ignoring cache reads outright would let a run loop on its context
  for nothing, so they count, cheaply. What follows from it:
  - The cached count is taken as part of the input, as the OpenAI-compatible
    APIs report it (LiteLLM included). A gateway passing on Anthropic's own
    counts, which keep cache reads apart, would be held to the input and
    undercount the cache; check a new gateway's usage before trusting it.
  - A cache write counts in full, as any fresh token, though the provider
    bills it at about 1.25 times: a weight of its own would be a second
    constant in `run_spent` and `costOf` to keep in step, for a quarter of a
    token. The SDK counts writes in `input_tokens` even where the gateway
    reports them apart, as OmniRoute does; before it did, a call that missed
    the cache read as about 150 tokens instead of 40,000, compaction fired
    late, and the budget missed every write. The usage event carries
    `cache_write_tokens` for Grafana; `runs` has no column for it.
  - The `spent` a usage event records is the budget's count from this
    change on, and input plus output before it. Nothing reads it but the
    trace, but a chart of it steps down at the change.
  - During a rolling deploy a worker from before writes no cached count, so
    its runs count every token whole, as they did. The backfill ran before
    them and does not come back for them.
- **A run compacts at 60,000 tokens of context by default, not 100,000.** Review
  delegates spent their last ten or twenty steps at 70,000 to 120,000,
  carrying tool output they were done with; a compaction left about 26,000.
  The cost is a compaction about twice as often, each a summary call and one
  request whose context is not cached yet. (How often since sdk/agent
  v0.10.6: the next entry.)
- **A compaction is sized as the provider counts, and waits after itself.**
  From `sdk/agent` v0.10.6. Characters ÷ 4 came to about half what the
  provider counts for code, logs and JSON, so a compaction that cleared one
  or two results looked like enough while the request stayed at the line,
  and the next step compacted again: on staging (2026-11-15 to 12-15), 978
  compactions in 370 runs, one run 38 in 45 minutes, and the request after
  each rewrote 43,800 tokens of cache on average, a quarter of all cache
  writes. The estimate is now scaled by what each call was measured to add,
  and a compaction for size waits until the input has grown a quarter of the
  line past what the last one left: a run near its line compacts once per
  15,000 tokens at 60,000, not every step, and reads up to 15,000 more
  than the last compaction left meanwhile.
- **A tool result over 8 KiB is previewed, not the SDK's 48 KiB.** Every
  run's tools, the hub's and delegates' alike: the model is sent a result's
  first 4 KiB and last 2 KiB and a `read_output` handle; the transcript keeps
  it whole, and a skill or a `read_output` result is never cut. On staging
  (2026-11-19 to 26) review delegates read 155M input tokens: their results
  over 8 KiB were 22% of them and 46% of their bytes, each written to the
  cache whole (1.25x) and read again on every later call. It applies from the
  first view, since a result shortened later keeps the write and saves only
  the cheap reads, and breaks the cache where it changes; a run in flight at
  the deploy has its 8 to 48 KiB results reshaped once, one cache miss.
  - The browser's tools keep 48 KiB (`browserPreview`): the model clicks and
    types by the `[N]` refs in a snapshot, and a preview would hide the refs
    in the middle of the page. `describe_tools`, which the brain cannot set,
    was never over 8 KiB on staging (121 results, 1.9 KB on average).
  - A brain constant, not a team setting, until a team needs another value.
  - Measured on delegates, whose transcripts #311 never touches, a week after
    against the numbers above: input and cost per delegate run, calls and
    `read_output` calls per run. Undone if calls per run rise by more than a
    fifth or cost per run does not fall.
- **A team sets its own token lines, both of them.** `compaction_tokens_min`
  and `compaction_tokens_max` are team settings, 50,000 and 60,000 until
  saved, each from 30,000 to 1,000,000 and the least never above the most:
  the table checks all three, and the handler checks the pair a save leaves,
  each value the request leaves out taken from what is stored, so a client
  from before the fields neither resets them nor saves a pair out of order.
  Below 30,000 a run would compact almost every step. The SDK already takes
  the line as `Compaction.AfterInputTokens`, so nothing in it changed.
- **A budget has two soft lines before its cap, and they measure different
  things.** With a tenth of the budget left the run compacts; when one more
  call would not fit (twice the last call's input plus room for an answer:
  twice the most it has written, at least 16k, at most `max_tokens`) it is
  asked to wrap up, and its tools refuse. One line at a tenth would stay
  crossed, so the wrap-up would follow on the next call and compacting would
  buy nothing. The cap still stops a run, which then keeps its latest summary
  as its output. A summary call's usage counts against the budget and is
  skipped by the wrap-up check, because it read the whole context.
- **Steps wrap up as the budget does.** Two steps before `MaxSteps` the run
  is told which step of how many it is at and to answer, and its tools
  refuse, so a run near its limit ends with an answer rather than failing at
  it. Two, because the recorder hears of a step as it starts and the ask can
  land a step late; a run of fewer than four steps is never asked, as it
  would lose its tools almost at once. One that still calls tools to the end
  fails at `MaxSteps` and keeps what it had, as one stopped at its budget does.
- **A run told to finish that goes on calling may only answer.** From the
  request after the one that carried the wrap-up, the model is told it may call
  nothing (`Request.NoCalls`, `tool_choice: none`; the tools are still sent).
  Refusing every call was not enough: on staging a delegate spent its last steps
  on refused calls and failed with nothing, after 1.3 million tokens. A provider
  that caches by the tools' settings may read the history afresh for it, once:
  the wrap-up keeps room for one answer's reserve, and the calls cost more.
- **Once a run has asked its person something, `reply` is not sent.** Its turn
  ends with the question, which says it waits; one said so six times in half a
  minute. It is told to end its turn, and a second reply ends it (`askedWrapUp`).
  A reply that hands work to somebody is still sent.
- **Compaction is the SDK's; the brain sets its thresholds and records it.**
  Past `compaction_messages`, or when the next request would read
  `min(most, max(budget/10, least))` tokens, the team's
  `compaction_tokens_max` and `compaction_tokens_min`. The least is there
  because a compaction keeps the latest ~15k tokens, the prompt and the
  tools: a line under that is crossed again at once, and a small run spends
  its budget summarising itself. A small budget is held by its soft lines instead. The summary is a message in the transcript,
  marked `compaction`, as Claude Code and opencode keep theirs: the runner
  splices it back into every save, so the Postgres store's rewrite of the whole
  transcript keeps it, and a resumed run carries on from it with no model call
  and no query of its own. The `compacted` event is the trace's, not state.
- **Each agent keeps one transcript in a conversation.** Every top-level run
  of an agent in a session continues that agent's transcript there
  (`runs.transcript`, `session:<id>:agent:<agent>`, chosen by the SQL function
  `agent_transcript`), so a follow-up sees what the agent's last run read and
  did, as Claude Code and OpenCode carry a conversation; compaction keeps it
  bounded. A delegate keeps its own. Conversations from before kept one shared
  `session:<id>`: the agent of its newest top-level run keeps it, and no
  stored transcript moves. A hub changed in a conversation starts the new
  agent's own transcript; it reads what it missed through `history`. A
  transcript has one writer, held by the unique index `runs_one_writer`, so
  one top-level run of an agent works in a session at a time, for each level of
  access (*An agent's work is kept apart by access*). `POST /runs`
  steers the agent it names when that agent is working there (200 with that
  run), and another agent's run may start beside it; a chat, a schedule or a
  watcher still steers whatever run works in its conversation, so those have
  one at a time. A message that arrives after a run's last model call starts
  the next run when it finishes, of the same kind. A channel's session takes
  runs only from its chat, so every answer reaches it. A run writes its place,
  `transcript_from`, before its first message, so a crash between the two
  writes it once. Every top-level run starts with a catch-up
  (`runtime/catchup.go`, the `CatchUp` and `Participants` queries): who is in
  the conversation lately (its newest `participantsWindow` stream numbers), at
  most `participantsShown` people and as many agents, then how many more,
  another agent named like this one's `you` or `(you)` marked `(agent)`, then
  what was said there since its agent's previous run on its transcript that
  started was made (one cancelled while queued read nothing), until it was
  made, read from the `conversation` view, so people's messages and every
  agent's posts, numbered, its own agent's marked by `run_agent`. Of that,
  what the previous run read is in its transcript and left out: messages a run
  on the transcript took, and posts of a tree whose root is on it (the run's
  own on a resume included). Chatter that asked nobody, other agents' posts
  while it worked, and messages a cancelled run took (the cancel ends them
  unread; one it read before it stopped is shown again) stay, which a cursor
  at its last event would have skipped. The window's ends are times, and a
  row's is when its transaction began: one begun before a run was made and
  committed after its catch-up was read is in no catch-up, only in `history`.
  Both ends are scalar subqueries, not the run's row joined, so the planner
  bounds the messages' `(session_id, received_at)` index with them in a
  generic plan too: on 100,000 messages a catch-up after a previous run read
  in 6-11 ms against 950 ms (PR #442), the three lookups of the run's row
  costing nothing beside that. Posts have no such index and filter by time
  within the session's posts. The newest are kept up to `catchUpRows` lines
  (messages and posts) and `catchUpBytes` bytes and the rest named as
  `history(before=n)`; its own message and any that came after it was made
  (they reach it as steers) are left out, and a delegate gets none, its brief
  being its input. Only lines the brain writes start with `#` or `[`: a
  message's line breaks are indented, and names and file names are kept on one
  line (`names/shown.go`, `names.Name`: whitespace and control characters fold
  to one space, tag characters and the ignorable code points beside them and
  direction overrides are dropped, joiners stay, and a selector stays right
  after a character that shows), `someone`, `unnamed` or `unnamed file` when
  nothing of one shows, and a person's marked when it reads as `you`, `(you)`
  or `(agent)` (`names.PersonName`, by its letters, digits and brackets after
  NFKC, so no invisible character or lookalike bracket hides the form; letters
  of another script that look Latin, a Cyrillic `у`, are not caught, so the
  mark is a second guard to the line prefix). One fixed sentence, telling it
  to read the catch-up, ends the last cacheable block of the built system
  prompt (memory adds its own block after it), so the prompt stays the same
  bytes. Further back it reads with `history` (`runtime/history.go`): the
  session's messages and its top-level runs' answers, by `session_seq`, bound
  to the session when the run is built and to the top-level run alone. A
  message keeps its sender's cleaned display name (`messages.sender_name`), so
  a group read back has speakers: `names.CleanName` is a `names.Name` too, cut
  by `names.CutName` (no space, joiner or stray selector left at its end) and
  empty when the cut leaves nothing that shows, so a name a channel gives
  keeps its joiners and selectors from the way in. Other characters that show
  as nothing (a zero-width space) are kept too and not made spaces: a sender
  is their ref, not their name, and anyone can already take any name by
  writing it plainly, so they add no way to pose as someone; and a
  mention's name is shown through `names.Name` however old its row. What a
  mention's name is checked as, a number or `you`, ignores what shows as
  nothing.

- **An agent is told who can take work, and chooses.** A run that can hand
  work over is told, after its message, the agents that can take it in its
  chat, each with its description (`runtime/takers.go`), also when nothing was
  said before; `graph` marks each agent with how it is given work. Before
  this a vague request was delegated or done alone, as `hand_to` took a name
  nothing had told the agent. The list is in the input, never the system
  prompt, which stays cacheable, and after the message, since the tools picked
  for a turn and the opening line's history read only its start. It stays in
  the transcript, so it is said again only when it changed, after a
  compaction, or to say that nobody can take work now. It goes by the same
  rules a hand-over is decided by, the channel's own `CanHandTo` and the
  chain's checks (`gateway/handovertakers.go`); the platform is not asked for
  it, which would slow every message, so a bot not on record is marked, and
  may still be refused when it is handed to. A name in `hand_to` is matched as
  the agent is shown too. A list that cannot be read is logged and left out: it
  only advises. `graph` finds any agent that can take work, also for one whose
  delegation is `none` or `listed`, and through a skill or tool it holds with
  `hops`: they are its own team's, in its chat, and delegating to them is still
  refused. The builder is told of nobody: it proposes, and hands nothing over.
  A custom channel gets no list: its messages are mostly an automation's,
  which wants one finished answer.
  Rejected: a required reason on every `delegate`, refused when the agent is
  in the chat, which takes the choice from the agent.
- **An agent is told to hand work over before it delegates** (`hand_to` in
  `reply.go`, `rootDelegateDescription`, `takersPrefer`, `HubPrompt`). The tools
  first said to delegate "when you need what it finds for your own answer",
  which an agent that leads others always does, and nothing said that work can
  come back: on staging, one asked in a thread to work with its team delegated
  all of it in private. Now they say that work is handed over also when it is
  needed back, asked back in the post, and the turn ended once it was handed
  over; one refused is delegated or done. Delegating is for `keptPrivate`, one
  wording in all four. Replayed on the model that team runs, with stand-in
  tools and shortened instructions (2026-12-31), that message was handed over in
  0 of 9 trials with the old words and 8 of 8 with these; a private ask and a
  webhook's run, which has no list, delegated in 3 of 3 each, and so did one
  whose hand-over was refused. So change these words only with such a replay.
  The built-in orchestrator hands to no agent and is told of none (`refusal`,
  `takersOf`): it is none of the team's, so nobody could hand it back what it
  needs, and it delegates, also when a person asks it to hand over: they can
  mention the agent themselves. The people in its chat it is told of, and calls
  on, as any agent does. A chain takes 10 hand-overs, not 5: handing parts to
  three others and being handed each back is six.
- **People and other bots in a chat are called on as agents are.** The same
  list names them, and `hand_to` takes them: a real @mention, which starts
  nothing, so it is no step in a chain and needs no hand-overs
  (`gateway/decidehandovers.go`, `call`). An agent of the team wins over a
  person of its name, unless the name is marked as the list marks it
  (`names.Marked`; no new agent's name ends so, and one named so before is
  still called on by all of it), and a name two accounts share
  is nobody's, wherever each is known from, so taking someone's name redirects
  nothing. An account known not to be in the chat does not count beside one let
  in that is, or a teammate who left would keep another of their name from being
  called; it does beside a stranger, who may have taken the name of someone who
  joined since the chat was read. It is only said that someone is notified when
  they are known to be in the chat. One named and not written in the text
  is written before it, as the mention is what notifies.
- **Who is in a chat is kept, never asked for as a message waits.** Whoever
  writes is kept as they write, let in or not (`gateway/receive.go`, best
  effort); the platform is read in the background, wanted by a run and at most
  once a day (`gateway/chatpeople.go`). A read takes one chat a channel a
  minute and names 50 accounts, within Slack's rate for `users.info`. Listing
  everyone is what has the rest leave, so an empty list is a failure, and a
  part of one has nobody leave. The list goes by who is let in, as a stranger
  chooses what they are called, then by what is known and then by name, never
  by who spoke last, which would change it, and so say it again, all day. A name that is a number, whole, masked or with words, is a
  phone's, and is no name. An account that is no longer in use stays gone
  though Slack may still list it, and one Slack will not name is left for a
  day, so it never holds up the rest.
- **A run is told it remembers more than it is shown, and never how much.** Its
  always memories are in the prompt; the rest are found with `graph`, which only
  that tool's own description said. Asked to chase an invoice, a run looked in
  the mailbox and then asked who to write to, with the answer in its memory: it
  searched its memories in 2 of 12 tries on two models, and in 12 of 12 once
  each block ended with a line saying there is more. The line says only that, as
  a count would change with each memory kept, and the prompt with it. It is left
  out where the run has no way to search. `remember` says when to use it, and
  how long a memory may be, for the same reason: told only what it is for, a
  model kept "the port is 5433" but not "I have never written code, go easy",
  and it had part of every long request refused for a length it was never told.
  What someone says of themselves is kept with no approval, so the tool and the
  sorter both leave out what is private (health, family, beliefs, pay, a home
  address, why they are away) unless the person asked for it to be kept, and the
  tool does not ask for any of it where the team keeps no people's memory, as it
  would be refused.
  Told nothing of what is private, a model kept "away for a knee operation" in 5
  of 5 tries; told, it kept the dates alone in 5 of 5.
- **Finished conversations are read, and nothing found is used until a person
  says yes.** Agents asked to keep almost nothing: 7 memories in three weeks.
  Read over 53 past conversations, a reader found 16 facts worth keeping, half
  of them with no correction behind them, so every conversation is read and not
  only one with a correction (`memory/learn`). The reader has no tools, so all
  that words in a chat can make it do is suggest. What it finds is a memory
  request like a run's, sorted by the same job with one more answer, to hold:
  the usual mistake is one request taken for a rule ("always wants a sample
  first"), so a guess is held whatever the model says of it, and suggested when
  it is said again on another day. From a private chat a fact waits for its
  person, the team's too, and is in no list, and shown to no model sorting
  another's, until they share it; from a group chat it goes to Improvements.
- **What is read is decided by when it was said.** Off until an admin turns it
  on, as it reads private chats, and nothing said before is read, nor while any
  switch over it was off: the team's memory, people's own memory for a private
  chat, and the person's own. Each keeps the time it last went on, and so does a
  membership, from when it began or its role changed, as a guest's private chats
  are not read. The reading moves on and its facts are added in one transaction,
  so a crash between the two neither loses a fact nor keeps one twice; a stretch
  that fails for a day is passed over, and only what was tried. Quiet is three
  hours with no person writing and no run going, not with no agent writing, or a
  chat a schedule posts in each hour would never be read. The durable workflows'
  record of both holds what was found, so it is deleted after a week (`retained`
  in `cmd/brain`).
- **A found fact is never `queued`.** It waits for the memory job as `unsorted`,
  and the table refuses it any other way: a brain from before, as after a
  rollback, sorts whatever is queued as a run's, and would keep a private chat's
  fact with nobody asked. One that updates a fact already waiting is a
  suggestion of its own and takes its place, so a yes is to the words someone
  read. What nobody kept goes with the conversation it was said in.
- **Reading learns nothing private, even when asked to.** An agent asked to
  remember that someone is diabetic does (`remember`); the reader leaves it out,
  as the second look is given the fact alone and cannot see who asked for it. A
  list of what is private that differs between them lets through what one of
  them leaves out, so all three name the same: health, family, beliefs, pay, a
  home address, and why someone is away.
- **What an app tells an agent by itself is not learned from, nor is the answer.**
  A notice stands under its person's name (`messages.notice`), and the answer may
  be what was on their screen. Whose work an answer is, is asked of the messages
  taken by the runs of its run's chain, and of each chain that handed work into
  those (`came_of`), not kept on the run, so no way to start one can forget to
  say. It is read from when a person says something in that work: then it is an
  answer to them. A yes to a step is not that; a typed "stop" is, as it is stored
  as words of theirs. One case is let through: an answer given before such work
  was handed something a person had asked for, as what handed it on is not asked
  when.
- **What is learned of someone belongs to them in one chat.** A memory of scope
  `about` is owned by a `chat_people` row, which is in one chat, so what was said
  in a private channel cannot be read in another by a query that forgot to ask:
  there is no wider owner to read it by. It goes with the row, 90 days after they
  leave. Nobody approves it, as it is worth little and used at once, which is why
  it is held to more: a group chat with someone speaking (`remembertool.go`,
  `aboutSomeone`); said by someone who may keep memories, or of themselves; never
  over a line a person wrote; 20 a person; and a prompt of its own that refuses
  what is private or an opinion (`memory/requests/about.go`). Who said it is
  asked of the model as a handle and judged by the brain, since a member's "Tom
  says he approves payouts" is Tom's claim: only the model can read whose it is,
  and only the store knows what they may say. A sentence nobody shown said is
  refused. The one kept as its source is who said it, not who asked: that is
  whom a person goes to when it is wrong. A run no person's message started may
  not teach at all: a hand-over's carries its tagger's person, so an agent's
  claim would be kept as that person's word. What someone says of themselves is
  marked "(they say)" for whoever reads the list, since an agent picks whom to
  ask by it, and a guest may say they approve payouts. It gives no rights, and
  the list says so. Rejected: a form, or an approval for each, which nobody
  would do; and one memory of a person across chats, which would carry a private
  channel's words to an open one.
- **A chat has the name its platform gives it** (`chats.name`), read with who is
  in it and once a day, so a person can tell where a line about someone is used.
  Only those who may read every conversation are given it, and it is never an id:
  a WhatsApp group's can hold its maker's phone number, so until a name is read
  there is none. Nor is an account given beside someone's name
  (`/chats/people`), for the same reason: `account_id`, a row's own id, tells two
  of one name apart. A name that cannot be read costs the name alone. When Slack
  will not say who is there for want of a scope, `chats.missing_scopes` keeps
  every one the app still lacks, read off the ones Slack says it has: naming only
  the one it asked for would have the app installed again three times.
- **Someone asked in a Slack thread answers without naming the agent**
  (`asked_people`, `Receiver.wasAsked`), the one exception to a group
  message needing a mention. Otherwise a person's plain "yes, go ahead"
  reaches nobody. It is their first message after the ask, by when they sent
  it, within a day, to the bot that asked; one that mentions someone else is
  for them, and spends the ask all the same. The ask names the reply that
  asked, one row each, and counts once some of that reply is sent, so a
  question that never went out asked nobody and undoes no earlier one;
  and one not let in spends nothing, as their message is not read. The ask
  keeps the message that spent it, so a delivery tried again is told the same,
  and is deleted after seven days, long past the last it could answer.
  Only where the platform sends every message of a thread and a thread is one
  subject (`AnswersUnnamed`): a Telegram or WhatsApp group is one long
  conversation, where the next message may be about anything.
- **A run is told who wrote the message it answers,** in a group or a thread:
  "The new message, from Raj:" (`runtime/conversation.go`, `speaker`). The words
  alone left an agent that had asked someone unsure whose "yes" it read. In a
  direct chat it is always the same person, and a schedule or a hand-over has
  no writer. A name gives no rights: those are the account's. One an agent of
  the team has too reads "Raj (person)", as the list of who is here has it, as
  the bare name in `hand_to` is the agent's; a message to a run at work names
  its writer the same way (`MessageSpeaker`). Nobody is named by their email.
- **A run whose message mentions its own agent is told the name is its own**
  ("In this chat you are called @scout"), as a trigger word is. Slack's mention
  of a bot is shown by its agent's name, and nothing else in the run says what
  that is. The mention kept with the message says which bot it is of
  (`mention.Called`): looked for in the text, dev was told it of "@devops
  restart it" too.
- **A new run clears the earlier runs' tool results from its view.** Before
  its place, a run writes a clearing mark (`agent.ClearingFor`) when an
  earlier run left a tool result over 1 KiB, a skill's excepted: those
  results are sent as handles from its first request, and `read_output`
  reads one back by call id, whole, a range or a match. A new run never
  needs an earlier run's raw output, and without the mark a conversation
  under the compaction line resent every one on every message: on staging
  (2026-11-26, the openarity team's runs and run events), a "hi" in a
  33-run conversation read 62,903 input tokens, about 19K of them nine old
  results. The mark is stored first, so the place still names the run's
  first message after a crash, as replay reads it, and a run begun again
  finds nothing left to clear. A model that reuses call ids across runs
  makes a handle ambiguous: `read_output` reads the latest and says how many
  share the id, rather than pass the latest off as the one asked for.

- **A session is one stream, numbered in commit order.** A session's messages
  and the events of every run in it share one count, `session_seq`, taken
  from `sessions.event_seq` by a trigger on each insert, so `GET
  /sessions/{id}/events` replays a whole conversation and a client resumes
  after the last number it saw (`sdk/stream`). The count is taken under the
  session's row lock and held to commit, so a number is never visible before
  one below it, and a resuming reader never skips one. That makes **the
  session the first lock, always**: every write of a run's events, and every
  ending of a run, takes the session before any run row (`store/session_stream.go`
  shadows `AppendRunEvent`, `RequestRunCancel` and `ReapChildren` to do it, and
  `FinishRunWithEvent` does it for a delegate too), after only the user
  the run names (`store/members.go`). Two writers then wait on
  each other and never deadlock; `TestARunsEndTakesTheSessionBeforeTheRun`
  holds the order. Every way a run ends writes its `finished` event, the ones
  no worker writes included (a queued run cancelled, a delegate cancelled or
  reaped), so no run is left looking as if it works. Rows from before the
  stream are numbered by `brain backfill session-seq`, down to 0, in time
  order, a session at a time under its lock: rerunnable, and safe to stop.

- **A channel is an account; it holds bots.** A channel is one connected
  account on a platform (a Slack workspace, a WhatsApp number, a custom
  webhook, the dashboard), and a bot is one identity in it that speaks for one
  agent (a Slack app, a Telegram token, a WhatsApp trigger word). Custom and
  dashboard channels have no bots: the caller names the agent, or a person
  picks it. `channels` stayed the account rather than being renamed to
  `bots`, because every table that points at it (sessions, messages, senders,
  the WhatsApp device, replies, notices) already meant the account: no
  foreign key moves and no row is deleted, so the secret tombstone never
  fires. Rejected: renaming the table and re-pointing every key (a
  validation pass over the largest tables, and a delete of custom and
  dashboard bot rows that the tombstone would have turned into purged
  secrets); merging channels on one workspace in SQL, which cannot know the
  workspace and cannot choose between two people bound to one sender (a
  person combines them instead).
  - Every channel but custom and dashboard got one bot, a hub's, with the
    channel's own id, so a hook URL and a secret path, which carry that id,
    name the bot as well, and the channel's tombstone covers the bot's
    secret. `bots.id = channels.id` holds by construction for a channel's
    first bot only; a bot added after has an id of its own (`093700`), and
    `bots` has a tombstone of its own for its secret. Which providers have
    bots is a list of the two that do not (`db.HasBots`), so a provider
    added later has bots unless it is added to that list.
  - `bots.agent_id`: required (`bots_agent_present`, since `093650`); one
    bot per agent in a channel. It was NULL for the hub at first, with a key
    for one hub's bot per channel, which went when every channel came to
    name its agent. A check rather than NOT NULL keeps the generated type,
    and every reader, as it was. Deleting an agent a bot speaks for is
    refused (NO ACTION); the API turns that refusal into a 409 naming the
    bots (`ListAgentHolders`).
  - `channels.default_agent_id`: the agent of a custom channel when the
    message names none, required for custom
    (`channels_custom_agent_present`); refused on delete, as a bot's.
  - `channels.account_ref`: the platform's own id of the account (a Slack
    workspace, a WhatsApp phone), learnt once connected; two channels of a
    team with the same one are offered to combine.
  - `sessions.agent_id`: the agent a dashboard conversation was started with,
    never changed; `POST /sessions` requires it, or `builder`, never both,
    and only an agent of the team. Deleting the agent nulls it
    (an old conversation is then answered by nobody, and says so) rather
    than refusing the delete; a second key holds it to the conversation's
    own team, as `runs_agent_in_team` does a run's.
  - The release lands in two parts. The first adds and fills `bots` and the
    columns, read by nothing, so `answers_in` and `trigger_word` live in both
    tables for as long as it alone is deployed, and the channel's copy is the
    one written. The second moves every reader to `bots`, copies again (an
    insert for channels made since, an update for settings changed since),
    and drops the two columns from `channels`. The first part's Down is
    lossless only before the second part has run.
- **A message is its bot's agent's to answer.** A hook's path names a bot,
  whose id is its channel's; the gateway reads the bot with the channel
  (`gateway.Target`) and answers by the bot's settings, `answers_in` and its
  trigger word, read from `bots` alone once `channels` dropped them. Who
  answers is, in this order, the builder in a builder conversation, the
  agent the conversation was started with, the agent of the bot the message
  came in on, a custom channel's default agent: the gateway computes it
  (`answererOf`, `Target.Inbox`) to find that agent's run at work
  (`ActiveAgentRun`, so two agents work in one conversation at once, and a
  message never steers another agent's run).
  `CreateChannelRun` reads who answers from the database, taking the bot by
  id and only a bot of the conversation's own channel, so a bot id from
  elsewhere names no agent. A question a run asked is answered only by a
  message for that run's agent (`PendingSessionQuestion` takes the root at
  work the message is for). A custom or dashboard channel has no bot and
  answers everything it is sent, as all of them did. A bot that cannot be
  read is a retry, never a message answered by another in its place.
  A bot deleted after the hook read it starts no run, and the message is
  unanswered rather than retried.
  Rejected: passing the agent id from Go into `CreateChannelRun`, which would
  trust the caller with the team; reading the bot by the channel's id in SQL,
  which stops being one bot once a channel holds several.
- **Every channel names its agent; the hub answers none** (`093650`,
  2026-12-17). A bot speaks for one agent, a custom channel has a default
  agent, and a dashboard conversation is started with one;
  `CreateChannelRun` has no hub branch, and a conversation that names nobody
  (a dashboard one from before its pick was required, on a team with no
  agent to give it) is unanswered and told why. The migration gives every
  agentless bot, custom channel and dashboard conversation its team's chosen
  hub agent, the agent that answered it until then, and stops for a team
  with none rather than guess: the built-in orchestrator is no agent. It
  stops naming every such team at once, so one deploy shows them all. The
  agent then answers as itself, not as the hub: `delegate` to the whole
  team, `plan`, the web, the browser and scheduling come only from its own
  settings, so a team whose hub agent answered its channels gives it what
  it needs there first (`deployment/README.md`, "Upgrading across
  20261231093300"). A deleted team, which a restore brings back whole, with
  no hub agent is given its oldest agent; with no agent at all it stops the
  move too, until restored and given one. The dashboard conversations, but
  for a schedule's or a watcher's, are given theirs in `093655`, apart, so
  the lock `093650` holds on bots and channels is not held while every
  conversation is read. `POST /channels` requires an agent
  of the team, checked before the provider is asked about the channel's
  credentials; `POST /sessions` requires one, or `builder`, never both; and
  `PATCH /channels/{id}` gives a channel another (its bot's, or a custom
  channel's default), so retiring an agent never means remaking a channel
  and its hook. Only a dashboard conversation keeps the agent it was started
  with: a chat on a channel follows its bot, so after a change its next
  message is the new agent's, and a run the old agent has at work finishes
  as it would, beside it rather than steered. Pinning each chat's agent at
  the change was rejected: a channel's agent is the channel's, and a chat
  begun before would answer as the old one for as long as it lasted. A
  conversation whose agent was deleted is answered by nobody and says so; a
  retry of its start is still the start stored. The hub stays where nothing
  names an agent outside channels (schedules, watchers, API runs). Rejected:
  keeping NULL as "the team's hub", which left two meanings of who answers
  and a run lookup of its own for the hub; defaulting a new conversation to
  the hub agent, for the same reason.
- **A run keeps its bot.** A run records the bot it answers through
  (`runs.bot_id`, nulled when the bot goes, held to the run's team). A run
  started for what arrived as one finished is a copy of it
  (`CreateFollowUpRun`): the same agent, transcript and bot, even if the
  bot was given to another agent since, so steers sent to one agent stay
  that agent's. A run whose named agent was deleted since (a conversation's
  agent, which a delete nulls) copies a NULL agent and is no hub's: the
  runtime fails it as an agent deleted before the run started, rather than
  the hub answering in its place. A bot named for a run that is not of the
  conversation's channel starts no run, rather than one quietly the hub's.
  A channel of a provider with bots and no bot row is a fault, never a
  channel that answers everything: a hook to it is a 403, as for an unknown
  id (checked before any signature, so a 500 would tell a caller which ids
  exist), an edit of it a 500 that changes nothing; `answers_in` on a custom
  channel is a 400, and the move refuses one set before it. The move locks
  `channels` while it copies and drops, and a brain still on the old code
  fails on channels from then until it is replaced: the release is deployed
  as one step, migrations first, not rolled beside old brains.
- **Deleting an agent a bot or a channel's default names is refused** by
  the database (`bots_agent_fkey`, `channels_default_agent_fkey`), and the
  API answers it with a 409 naming them, as `bot "<bot>" in "<channel>"` or
  `channel "<channel>"`, each name quoted in Go (`%q`) so one holding a
  quote reads whole; one gone between the refusal and the naming leaves a
  409 that names none; a caller who may not read channels is told how many,
  not which. The release is deployed with the old brain stopped, migrations
  first (`deployment/README.md`, "Upgrading across 20261231093300"), as
  `093300` drops columns old brains read.
- **A message asks agents, one row each (`message_asks`), and each agent's
  run takes only what asks it.** A message is stored once per channel; in a
  chat several bots share it may ask several agents, and one
  `messages.consumed_by` cannot say which took it. An ask is keyed by the
  transcript the asked run's tree keeps (`run_steer_key` of its root), what a
  run already names, so steers, catch-ups and consumption agree on whose it
  is. `messages.asks` and `consumed_by` are still written (the first run to
  take it), so a message from before the table, with no ask row, is taken by
  any run of its session as before, every read takes either record, and no
  backfill is needed. Once nothing pending at the deploy is left, the two
  columns go with every read and write of them; each in the queries is
  marked `legacy-asks` (`MarkMessageAsks`, `MessageAsksAnswerer`,
  `ConsumeMessages`, `CountSaidInTree`).
  - A platform's second delivery of a stored message (Slack sends a
    thread's event to each app in it) is answered as the first was when it
    asks whoever answers it here (`answererOf`: the builder, the
    conversation's agent, else the bot's) and that answerer is not asked of
    it yet. A tap or an answer, a message from another chat, a bot with no
    agent, a channel with no bots, and what was asked already, stay the
    retries they are; the repeat's fetched files are tombstoned. A retry
    whose first delivery asked no one (it addressed no one, or could not
    run) is decided again as the first was, and asks no one again: there is
    no row to say it came before.
  - A run is one per message per agent (`runs_message_transcript_key`),
    where it was one per message.
  - On WhatsApp the channel's bots share its one device: a message goes to
    each bot whose word it holds, else to the first with no word, each as a
    delivery of its own; one that calls no bot goes to the first bot, to be
    stored asking no one, as it was with one bot. A bot named by its word
    that does not answer in that chat stores it asking no one; the wordless
    bot is not asked in its place.
  - A message pending at the deploy that later gains an ask row (a
    delivery of it again through a bot) leaves the legacy branch, and only
    the agent of that row takes it. With one bot per channel until the bots
    API, that agent is the one it already asked.
  - Rolled back, the code reads `consumed_by` alone: a message two agents'
    runs took is the first's, and an ask still pending for a second agent
    is lost.
  - `20261231094100`'s Down fails while a message has started two agents'
    runs, and leaves an INVALID `runs_message_key` behind. Usually the
    build stops before marking it ready, so it is never checked. A
    duplicate written during the build can fail it later, ready, and such
    runs are then refused. Either way, the migration's comment says how to
    clear the later runs' `message_id` and go down again, which drops the
    index first.
  Rejected: `consumed_by` as an array (no per-agent pending state, every
  reader changes anyway) and a message row per bot (a thread would show
  each message twice).
- **Bots are added, changed and removed under their channel
  (`/channels/{id}/bots`), and a bot's account is its channel's.** A Slack
  app's workspace comes from `auth.test` (`gateway.Identifier`); a channel
  with none takes its first bot's, and a bot in another is refused (422)
  rather than moving the channel, since a channel is one account. The rule is
  checked in the store with the channel held, so two bots added at once
  cannot leave a channel in two workspaces. On WhatsApp every bot shares the
  channel's one device: at most one answers without a word, and no two words
  overlap (`gateway.WordsOverlap`), checked with the number and the channel
  held, number first, as a word change on a shared number takes them. A bot
  keeps its own user (`bots.bot_ref`), read when it is added or its token
  changes, and once at start for bots connected before
  (`channels.Identify`); a bot found in another workspace than its channel
  at start is logged and left for a person, never moved. New credentials
  are checked with the platform first and replace the old in one write,
  keeping the signing secret unless one is sent with them. The channel's
  list says how many bots it has and the agents of its first three, so a row
  needs no second request. A bot's platform user is one bot in the whole
  brain (`store.ErrBotTaken`, under an advisory lock on the platform and
  user, in every writer: connecting a channel, adding or changing a bot,
  naming one at start): a Telegram bot or a Slack app has one webhook, so a
  second connection, in any team, would take it from the first. A bot's
  credentials are written before its row commits (`BotGuard.After`, bounded
  by five seconds), so a secret store that refuses leaves the row as it
  was; a platform that will not post to a new bot takes the bot away again,
  and one given a new token keeps it and says so. A commit that fails after
  the write leaves an added bot's secret at a path no row names, and a
  changed bot's old secret is put back. The channel is held `FOR NO KEY
  UPDATE` meanwhile: against another bot change and the channel's delete,
  never against a delivery's `FOR KEY SHARE`, so a slow secret store does
  not hold up the channel's messages. A token for another bot lets the old
  one go as soon as the change commits, before the new is pointed here, so
  a retry after a failed setWebhook never leaves the old posting. A deleted
  team's bots hold no user (its webhooks are refused), and its restore is
  refused (409) while another team's bot was connected as one of them
  meanwhile, so two live bots never share a webhook. A change reads the
  secret it keeps the signing secret from, and puts back, with the channel
  held, so a concurrent change's is never overwritten; a change whose
  commit fails puts the old back, holding the channel again, only while
  the secret is still the one it wrote (a commit whose reply was lost is
  undone too, leaving the new credentials to be sent again). A bot whose
  old or new platform user is not known (a token `getMe` or `auth.test`
  named no user for, or a bot from before `bot_ref`) lets no old user go:
  there is none known to tell. The rule is a lock
  and a read, not a unique index: the platform is the channel's, not the
  bot's, so no one table holds both. A Slack bot whose workspace `auth.test`
  does not name is refused. Rejected: a bot's account checked in the API alone (two
  requests at once could each see none); a bot unique per team (another
  team's connection of the same token would still take its webhook); and a
  revert after a failed secret write (a revert cannot put back a NULL).
- **A bot is an identity with its own credentials.** A channel's first bot
  shares the channel's id; any bot added after has an id of its own, and its
  secrets live at `teams/<team>/channels/<bot id>`. `gateway.SecretPath` is
  the one place that rule is written: the bot's id, else the channel's, which
  is its own bot's path on a provider with bots and the channel's own
  secrets on one without (custom). A hook's path names a bot, looked up
  first; a channel with no bot (custom) is looked up by its own id.
  - What is said in a chat comes from the bot spoken to. A reply goes out as
    its run's bot, a notice as the bot its sender wrote to (`notices.bot_id`;
    a waiting sender's is kept in `pending_senders.notice_bot_id`, so the
    "you're in" goes out as the same bot as the "you're waiting"). The claim
    chooses, in SQL: that bot while it is one of the message's own channel,
    else the channel's own bot. A bot named of another channel, which
    `NoteWaitingSender` already refuses to store (it stores NULL), is never
    sent with: no message goes out with another channel's credentials.
  - A bot deleted before its reply or notice went nulls the row's bot, and
    the channel's own bot sends it: the answer still reaches the chat, from
    the account's first bot, rather than being dropped as unsendable.
  - Telegram's start-up `setWebhook` points each bot at its own hook.
  - A bot's delete queues its secret path for the purge, as a channel's does
    (`bots_tombstone_deleted_secrets`). The channel's own bot shares the
    channel's path: its delete queues it only when the channel is going too,
    never while the channel lives on and reads it.
  - What acts for the channel rather than for one bot uses the channel's own
    bot's credentials (`gateway.ChannelSecretPath`): listing a channel's
    chats and answering in one (`gateway.Chats`), and the disconnect when a
    channel is deleted. A bot of its own id goes with its channel, its secret
    purged and its hook refused as unknown; deleting a channel reads each
    of its bots' credentials, deletes it, then tells the platform to stop
    posting to each (best effort), so a delete that fails lets none go. Chats
    per bot are still the channel's own bot's.
  - A channel's own bot deleted while the channel lives is a fault no API
    makes (`DELETE …/bots/{id}` refuses it with 409: a channel goes whole):
    its hook is a 500 that says so, every time, while what is queued still
    goes out through the channel's path, which is that bot's. Inbound fails
    closed, outbound drains.
  - `CreateBot` takes its id from the caller, which is only
    `CreateChannelWithBot`, giving the channel's id to its first bot. A bot
    added later (`CreateAddedBot`) is given its id by the database: an id
    equal to another channel's would share that channel's hook and secret
    path, so no caller ever names one.
  Rejected: one secret per channel holding every bot's keys, which a store
  that keeps a path as one secret could not update for one bot without
  rewriting the others.
- **The dashboard is a channel.** Every team has one dashboard channel, made
  with the team and never deleted, and what a person types there is a message
  on it, delivered through the same inbox as a webhook's (`Inbox.DeliverOne`,
  from `POST /sessions` and `/sessions/{id}/messages`). Its conversations are
  direct sessions; only the person one is with writes in it, a moderator who
  may read it included. It has no adapter, so nothing posts to it from
  outside, and its runs queue no reply: the answer is the stream. A message
  that asks is pending until a run takes it, which the run records as a
  `consumed` event: the one it started from, at once; a steer, when the run
  reads it, oldest first, since steers are applied in the order sent and only
  messages steer a channel's session; leftovers, by the follow-up.

- **A team is deleted in two steps: marked, then purged.** `teams.deleted_at`
  hides it from every reader but `GetTeam`, frees its name through the partial
  unique index, and is undone by a restore; `internal/purge` erases it once
  `TEAM_PURGE_AFTER` has passed, through the cascade and tombstones that were
  already there. `GetTeam` stays unfiltered because the graph projector reads
  `ErrNoRows` as "drop this team's graph"; handlers read `GetLiveTeam`, and a
  super admin reads `GetTeam`. `purge_at` is computed on read, never stored, so
  changing the window moves every pending purge.
- **A delete locks the team in a statement of its own, then marks it.**
  `StartRun` takes `LockLiveTeam` (`FOR SHARE`) before its first write, and
  that alone was not enough: an UPDATE that waits on a lock re-checks the row
  it waited for, but its `NOT EXISTS` over `runs` reads the snapshot the
  statement began with, and missed the run that had just committed.
  `SoftDeleteTeam` therefore takes `LockTeamForDelete` (`FOR NO KEY UPDATE`)
  first and runs `MarkTeamDeleted` as the next statement, whose snapshot sees
  the run. The race test fails without either lock. The same reasoning puts
  the window on `PurgeTeams`' outer `DELETE` as well as in its pick: a restore
  committing while the purge waits on the row must keep the team.
- **Someone who signs in is called what they chose, else what their sign-in
  gives.** Until 2026-12-24 they had no name at all: `UpsertUser` kept only the
  email, and 65 messages of one account on staging were from "someone". The
  token's `name` is kept by every request, through the one rule for what a name
  is (`names.AccountName`), and a token with none leaves the last one: two clients
  of a provider may ask for different scopes. One they choose
  (`PATCH /whoami`, `users.name_chosen`) wins until they clear it, since what a
  provider holds is often poor ("authentik Default Admin"). It is only ever
  their own: the route takes no id, and a name gives no rights. An agent's name
  is marked `(person)`, and one two people in a chat share calls on neither; in
  a chat the real one is not in, a teammate who took their name is called for
  them, as a platform's display names already allow, so the members list keeps the email
  beside every name. Refusing a name a teammate has was not done: two people may
  well be called the same. A provider's `userinfo` is not asked: it is a call to another
  server for each new account, and only for those whose access token leaves the
  name out, whose people can write their own.
- **A deleted team is read-only even to a super admin, and the guard says
  so.** `Guard.Wrap` asks `TeamState` before any write a super admin sends to
  a `{id}` route, and answers 409 unless the route is deleting the team again
  or restoring it. Members never pay the query: `ListUserTeams` already leaves
  a deleted team out of their memberships, so the scope checks refuse them
  first.
- **Config is env-only.** No config files, no flags for the server, no Viper.
  Kubernetes injects env natively, and the config surface stays small because
  secrets live in Vault rather than here.
- **Every pluggable subsystem names its backend in env.** `SECRETS_BACKEND` is
  static, openbao or vault; `OBJECTS_BACKEND` is memory, filesystem, s3 or seaweedfs. Never
  inferred from which settings happen to be filled in — that works for two
  options where one is clearly "not configured", and breaks at three, where
  "endpoint set" and "path set" can both be true, both false, or disagree. The
  enum's `UnmarshalText` turns a typo into a boot failure listing the valid
  values, rather than a silent fall back to the store that holds nothing. The
  in-memory fallback of each is refused outside development.
- **A port package, one package per adapter.** `gateway` was the first to do
  it and `secrets` and `objects` now match: the interface and its shared
  helpers live in the parent, each implementation in its own subpackage
  exporting only `New()`. The adapter type stays unexported, so there is one
  way to construct it and no way for one adapter to reach into another's
  internals — the compiler enforces what review otherwise has to.
- **A constructor returns the narrowest useful interface.** `openbao.New` and
  `inmemory.New` return the read-only `Store` even though both values also
  implement `Writer`. `serve.go` has to assert for the writer and hand it to
  exactly one router, which makes taking write access a visible line rather
  than an ambient capability.
- **Postgres is truth, the graph is an index.** Nothing is written only to
  FalkorDB; every node has a Postgres row behind it and the graph is
  rebuildable at any time. `TestARebuildEqualsTheIncrementalGraph` is what
  makes that a fact: a team's history is drained as it happens, the team is
  rebuilt from nothing, and the two graphs are compared node by node, vector
  by vector.
- **The graph is caught up through an outbox, and the row says what changed,
  never what it changed to.** A trigger writes `(team, entity, id)` in the
  transaction that made the change; the projector reads the row as it is now
  and makes the graph match. That makes a replayed row harmless, which is what
  lets the row be cleared last — a crash repeats work and never loses it. A
  trigger rather than Go for the tombstones' reason: a cascade runs no Go.
- **One drain at a time, across every worker, because graph writes do not
  commute.** Worker A claims a row and reads version 1; an edit writes a
  second row; worker B claims that, writes version 2 and clears it; A then
  writes version 1 and clears its own. The graph is behind and the outbox is
  empty, so nothing will ever fix it. The tombstones need no such thing —
  deletes commute — and this is the "second mechanism sharing a word" that
  note warned of. `Store.WithAdvisoryLock` is a session lock on its own key;
  a drain that cannot have it skips its turn, a rebuild waits for it.
- **A rebuild runs the same projection a drain does.** One query lists a
  team's things as `(entity, id)`, named as the outbox names them, and each
  goes through the function an outbox row goes through. Two code paths that
  must agree is what the equality test would otherwise be policing forever.
- **The five entity names are in Go as well as in the CHECK, and that is not
  the duplication the registry avoids elsewhere.** Agent patterns are named
  once, by the loops `runtime.Patterns` registers, and the database checks
  only that a name is well formed. Here each
  name runs different code. A name the projector does not know keeps its row
  and logs, and a test reads the names from what the triggers actually write.
- **A vector is asked for only when the embedded text or the model changed.**
  Each node carries the model and a hash of `name + "\n" + description`; a
  match skips the call, so replaying the outbox costs a read and editing an
  agent's instructions costs nothing. When the router fails nothing of the
  node is written: a new description beside a stale vector would be
  searchable and wrong.
- **A deleted team is checked once per batch, before any of its rows.** Its
  cascade leaves a row for everything it held, each meaning "delete this
  node", and FalkorDB creates a graph for any query sent to one that is not
  there. Run one by one they would drop the graph and leave an empty one.
- **A search is scoped before it is scored, always.** `Graph.Search` starts
  every query from `WHERE r.id IN $reach`, the reach read from Postgres on
  each call, and scores with `vec.cosineDistance` inside it. The vector index
  is never asked first: its top-k cut would be spent on nodes the caller
  cannot use, and the caller would get fewer results, or none, for no reason
  it could see. A team's reach is hundreds of nodes, so the scan is cheap; if
  one ever outgrows it, narrow the scope or run the vector query over the
  scoped set, never over the team and filter after. Only vectors from the
  current `EMBEDDING_MODEL` are compared.
- **The graph tool's queries are the brain's.** The model picks kinds and
  hops; those select among fixed walks in `search.go`, and every walk across
  `GRANTED` honours the grant's allow-list. A path may name a node outside the
  reach, such as the skill that led to an agent: that is the team's registry,
  which every member can read already.
- **A delegate's run is born running, in the parent's worker, and is never
  swept.** `StartChildRun` writes it `running` with the parent's worker and a
  fresh heartbeat, and the `delegate` call holds it inside the tool call; it is
  never queued. `TakeOverStaleRuns` takes `parent_run_id IS NULL` only, because
  a child has no work of its own to resume: its parent is waiting on its
  answer inside a model turn, and that turn is what a resume replays.
- **A child runs on its parent's context.** Cancelling the root, the root's
  six-hour clock and its token budget end the child through the same context,
  with no second path to keep in step. A parent that lost its run stops its
  child too, and writes nothing: the run's new owner reaps it on resume. What
  the brain did not cause — DBOS stopping the worker — leaves the child
  `running` and returns no answer, so the parent is resumed elsewhere rather
  than told its child failed. `ours()` is the list of causes that are the
  brain's.
- **A worker that stops lets go of its runs, and one that starts looks for
  them.** A dead worker is known by its silence (`staleAfter`, 90 s), and the
  sweep comes round each minute, so a deploy used to cost each run at work
  minutes in which its person heard nothing: on staging, 118 times in a week,
  282 s on average. A stopping worker is not a dead one. Once a run's loop,
  recorder and heartbeat have ended, `letGo` sets its heartbeat to that much
  silence, a delegate's too, so what finds a dead worker's runs finds them at
  once. The next worker sweeps as it starts (`worker.Starter`), and restarts
  what it took over in the same sweep. That is at once where the old worker
  stops before the new one starts, as both of our deployments have it; beside
  one already running, it is that one's next sweep. One killed outright, or a
  run it failed to let go of, is still found by its silence, so the container
  is given longer to stop than the worker takes (`stop_grace_period`).
- **A resumed run carries on the children its worker left, and reaps the
  rest.** It replaces decision A, which reaped every running child and had
  the model ask again: a deploy restarted a review's delegates from nothing,
  and #311's first review on staging ran 17 child runs in 57 minutes where
  one runs about 5 (about 11M tokens a week went to children that failed or
  were cancelled). After its `resumed` event and its catch-up, `carryOn`
  lists the running children that have not beaten for `heartbeatLostAfter`
  (60 s; the parent itself is taken over only after `staleAfter`, 90 s, so a
  dead worker's children are past it by a beat, which a test holds) and takes
  up each, together as a pattern that runs a turn's calls together ran them.
  One whose call in the last turn closeCalls closed as ended reports in that
  call, one child a call: its report, or its waiting report. One whose call
  was answered already reports in the catch-up message, saved at once before
  the reap. `AdoptOrphan` takes
  only that parent's child, so a stray resume cannot take another tree's.
  The reports are saved at once, as a child carried on to its end is never
  listed again. A child resumes from its own transcript like any run, so it
  carries on its own children. One that cannot be carried on costs the run
  only its report: its call stays ended, unless the worker is stopping or the
  store fails to hand it over, which fail the run, as asking again could
  repeat what the child did. Then `ReapChildren` fails what is still
  running, with `reapReason`: a child that beats, which is another worker's.
  The catch-up comes first so a child carried on that parks is not taken up
  again in the same resume.
- **A run's turn is saved before its calls run, and a child woken from a
  wait is carried on too.** On staging on 11 Dec every restart failed the
  delegates at work: the SDK saved a transcript only before each request,
  so a turn whose delegate call was running was not stored, the resumed
  parent found no open call, and the reap took the child (37 minutes of one
  child's work at 16:07). The brain now sets `Spec.SaveCalls`, which saves
  the turn as soon as it asks for tools; `closeCalls` already closes what a
  resume finds open, which the SDK leaves to its caller. And a child woken
  from a wait for room runs with its call answered already ("it waits for
  room"), so it never had an open call: `carryOn` carries on every orphan,
  and one whose call is answered reports in the catch-up message instead.
  What a run spent stays spent across a resume: its token count was already
  kept on its row, and its soft lines now start from it rather than from the
  whole budget; its side answers count those it gave before (`asidesPerRun`
  is per run). Left as they were: a resumed run's soft lines start unwrapped
  and uncompacted, so a run resumed past its wrap-up line is told to wrap up
  again, which costs a note; and a turn that cannot be saved after the
  model answered is dropped with its usage, as its calls must not run
  without a record.
- **Whatever ends a run ends what it left running.** `finish` reaps the
  run's running subtree once it has recorded the run, so a resume that fails
  before its own reap (its agent deleted, its clock spent) leaves no child
  behind, and neither does a child whose own finish failed. A run cancelled
  while queued never runs again, so `RequestRunCancel` cancels its running
  subtree in the same statement. A finish that finds the run no longer its
  worker's reaps nothing: the run's new owner decides. Children are never
  swept, so these are the only ways a child ends without its parent.
- **A run's events have one writer while it runs.** `AppendRunEvent` takes
  `max(seq) + 1`, so two writers race for the same seq: staging hit
  `run_events_pkey` when `Delegate` wrote `delegated` while the recorder was
  still writing the parent's `tool_call`. The brain's own events go through
  the run's recorder as notes (`Executor.note`), and the agent's channel is
  unbuffered, so a tool starts only once the recorder holds its call: a
  note written from inside the tool always lands after it.
- **A child's budget is its own agent's, and tokens are not shared by the
  task.** The delegate call gives the child its agent's budget, or the
  default, written on the child's row, however much the task has spent. A
  child starts from nothing and its context is its own; the parent pays only
  for reading the report, which comes back as a tool result. A shared token
  cap made a child started late in a task near-useless, and compaction keeps
  each run's calls bounded anyway. What a task still shares is a runaway's
  limits: 50 runs and six hours, besides the depth of 3.
- **A report is data in an envelope only the brain can close.** The child's
  output goes back as `<report agent run status end>` … `</report end>`, where
  `end` is `rand.Text()`, fresh per report and never shown to the child.
  Every `<report` or `</report` in the body is escaped, whatever its case, so
  the body cannot open or close a tag. The body is capped at 32 KiB after
  escaping, cut where a rune starts, with a line naming the child's run for
  the rest. Escaping alone left look-alikes (`＜/report＞`, a zero-width
  space); the unguessable end is what makes them text.
- **The hub is a role a run has, not a kind of agent.** `runs.hub` marks a run
  started for the team rather than for an agent: `POST /runs` with no agent.
  `CreateHubRun` writes the team's chosen agent onto the row in the same
  statement, or none for the built-in orchestrator, so the hub is decided
  once per run: changing the setting mid-run does not change who answers,
  and a hub agent deleted since resumes as the orchestrator. The same agent
  delegated to is only itself — hub prompt, `plan` and the hub's reach come
  from the run's flag, never from the agent's row, and a check keeps the flag
  on roots only.
- **A browser is a grant of its own, and one provider port over CDP.** An
  agent's `browser` is apart from `web`: a browser runs a page's scripts and
  acts on it, where search and fetch only read. The hub has it whenever its
  team has a browser. Every provider speaks the Chrome DevTools Protocol, so
  `internal/browser` only finds the address: built from a URL and a key
  (Browserless, Lightpanda, any `cdp` browser, Bright Data), or handed back
  by a session the provider makes on request and ends when the run lets it
  go (Steel, Browserbase, Hyperbrowser, Anchor, Kernel). A key is kept as the
  search key is, at `teams/<team_id>/browser/<id>`, and sent again when the
  provider or its URL changes. A self-hosted browser may have none: most ask
  for none, which is why each compose overlay puts one on a network shared
  only with the worker. None of the providers documents CDP request
  interception, so it was measured on the four self-hosted images; all four
  pause every request for the brain to allow. The staging browser is
  Lightpanda, about 63 MiB after a page against 300 to 980 MiB for the
  Chrome-based three.
- **The brain dials the browser itself, and a browser of the team's own must
  let its requests be checked.** chromedp dials with a websocket dialer of
  its own that nothing can sit in front of, so `internal/browser` hands it a
  connection made with `coder/websocket` over the guarded client
  `MCP_PRIVATE_NETWORKS` builds, through an allocator shaped as chromedp's
  remote one. Then `Fetch.enable` pauses every request the page makes, and
  only a host whose every address is public goes on. A self-hosted browser
  that refuses to pause is not used, since it sits on the team's network; a
  hosted one is used anyway, since what it reaches is its provider's. The
  page is read by one script, not the accessibility tree, because Lightpanda
  runs scripts but lays nothing out; a control is found by the
  `data-oa-ref` the read stamped on it.
- **What Fetch cannot see, a page may not do, and the guard is proved.**
  Fetch on the tab pauses the requests of the page's own tab and frames, but
  no socket of any kind, no shared worker's and no other tab's; and
  `Network.setBlockedURLs` stops no websocket handshake either, measured. So a
  script run before the page's own, in every frame, takes away every socket
  (`WebSocket`, `WebSocketStream`, WebTransport, WebRTC), every worker (no
  script of ours reaches into one to take its socket away) and
  `window.open`, and sends a link or form aimed at another window into its
  own. That script is best effort: a page's own listener, after ours, can
  still send a form to a popup. So a browser of the team's own is also
  paused browser-wide (`Fetch.enable` on the browser target), which reaches
  popups, shared workers and frames from other sites. On a browser runs
  share, a run's browser-wide guard pauses other runs' requests too and
  judges them by the same rule; what it refuses there is not named in the
  run's read, as it may be another run's. Measured on headless-shell and
  Lightpanda, with an address the browser can reach and the guard refuses
  and a second site on the same host: nothing gets there, and the popup a
  listener sends does without the browser-wide guard. A popup that opens
  all the same has no script of ours, and its socket nothing pauses
  (measured: it reached the refused address), so every page target the tab
  opens, or that opens in its browser context, is closed as it appears; the
  race between its opening and its close is the browser's, and in the test
  the popup's page was never served. The browser-wide guard judges on a
  queue of its own, small, so other runs' requests never hold the tab's
  judges; what neither queue takes is failed by two failers, never let
  through, and only the tab's own are counted in its read. A frame from
  another site in a process of its own gets no script of ours: accepted,
  and left with DNS rebinding and a preconnect's bare connection to the
  browser's network; headless-shell runs such a frame in the page. A
  browser of the team's own is sent to an address that is always refused,
  and asked to fetch another from a page, each by a random path matched
  exactly, before it is used, so one that acknowledges `Fetch.enable` and
  pauses nothing, or pauses navigations only, is found out, whatever other
  runs' canaries on a shared browser are doing; and each run gets a browser
  context of its own. A
  browser that does not answer in time is a failure, never a refusal, so a
  hosted one is not used unguarded for being slow; one that refuses is, and
  every read says so.
- **The browser is approved a page at a time, and only the open asks.** A
  pause for a person ends the run's process and with it the page, so an ask
  on a click would leave nothing to click. `browser_open` asks at the
  strictest verdict of every browser tool the run is offered, and what is
  then done on that page is made without asking, on the site that open was
  for: a link may lead away, but a click or typing there, or a form sent
  there, is refused until `browser_open` opens it, which asks. The check
  runs in the same script as the action, so the page cannot move between
  them. Without it one approval would cover typing into any site an
  injected page led the model to; the text typed is still not shown to the
  approver, a trade made knowingly. Approving the open for the run covers
  every page, each on its own site. `browser_click` and `browser_type` are
  writes (`approval.Acts`) for anyone, submit or not: a click can buy, and a
  page's script can send what is typed. Destructive was weighed and not
  chosen, a maintainer's decision recorded here: in `destructive` mode a run
  clicks and submits unasked, and a scheduled one made for someone who may
  approve their own does so with nobody present, and a
  team that wants otherwise uses `writes` or a rule. Rules per tool: one
  that asks for any browser tool is asked at the open, and an allow on the
  open alone does not stop it; one that denies the open leaves the run no
  browser; one that denies the click or the typing removes only that tool,
  and the request stops saying it covers it, though a denied click does not
  stop `browser_type` with `submit` sending a form. The site kept to is the
  exact host asked for and landed on, checked on the action after a link,
  not on the link. Keeping a page across a pause was weighed
  and refused: a Bright Data session ends with its connection, and a tab left
  without its guard attached runs on with nothing pausing its requests.
- **A browser of the team's own has one way out: the worker's proxy.** The
  guard judges a name and the browser looks it up again, so a name that
  answers public to one and private to the other is past it, and some of
  what a page does (a preconnect, a socket in a worker) is never paused. So
  the overlays put each browser on an `internal` network, which routes
  nowhere, and start it pointed at a forward proxy the worker serves there
  (`internal/browser/proxy.go`). The proxy dials with a dialer that refuses
  any address that is not public, and link-local whatever is allowed, at
  connect time, so the address checked is the one connected to and nothing
  is looked up twice. It binds every interface and is found as `worker`, so a
  second worker serves it too; what else reaches it gets only what the
  internet already gives. Host firewall rules were the other choice: they
  differ by host, and the ones written for this were never run. It dials
  ports 80, 443, 8080 and 8443 only: any port would make it a relay for mail
  or a scan from the host's address, and those four serve the sites a run
  visits, staging ones included. A proxy that stops stops the worker, which
  its restart policy brings back with one: a worker without it looks healthy
  while every self-hosted browser reaches nothing.
- **The hub's graph finds every agent, and only its own tools and skills.**
  Its reach is the team's other agents, to hand work to, and the tools and
  skills the hub agent holds, since those are all it can call or load; the
  built-in orchestrator holds none. A tool another agent holds is still found
  by hops, with that agent as the hit, because a walk filters only its result
  by the reach. Before, the hub was offered every tool in the team, and a
  tool on a server granted to nobody was ranked, picked and failed at the call.
  The builder keeps the whole team: it designs the team and calls none of it. The web tools come from either: a run has
  them when it is the hub's or its agent has `web: true`, so a delegate has
  them only by its own grant.
- **The built-in orchestrator is no agent row.** It is built in `hub.go` with
  `uuid.Nil` for an id, react for 24 steps, on the team's model; with none
  set it is refused at `POST /runs` with a 409 and fails at build with the
  same sentence. `uuid.Nil` is what keeps it holding no grants, excluding
  no agent from the hub's reach, and never matching a real agent in the
  delegate checks. A team's agent may be named `orchestrator` too; the hub
  badge, not the name, is what says which ran.
- **Deleting the hub agent nulls the setting, and the API keeps the hub in
  its team.** `team_settings.hub_agent_id` is `ON DELETE SET NULL`, which returns
  the team to the orchestrator. Postgres before 15 has no `SET NULL (column)`, so a
  composite key would null `team_id` too; same-team is the API's to enforce,
  and `CreateHubRun` and `GET /settings` both read a hub outside the team as
  none rather than trust the row.
- **Search results are data in an envelope only the brain can close.** As a
  report is: `<search_results query end>` with `end` from `rand.Text()`, fresh
  per call. Every title, address and snippet is the page's to choose, so each
  is folded to one line and has `<search_results` and `</search_results`
  escaped whatever its case: a hit cannot close the list or start a line that
  reads as the next result. Snippets are cut at 500 bytes and the list at
  16 KiB, each where a rune starts.
- **A self-hosted search URL is checked when the brain dials it.** The search
  client's `Control` refuses any address `reachable(MCP_PRIVATE_NETWORKS)`
  refuses, and link-local always, mapped or zoned. It sets no proxy, since a
  proxy would dial for it and the guard would see only the proxy, follows no
  redirect, and reads at most 2 MiB in 15 seconds. The settings API judges a
  URL with the same predicate, so a team cannot save an address the worker
  then reaches. An error names the provider and the status and never what
  the provider said: a refusal can quote the key back.
- **A page is data in an envelope only the brain can close.** As search
  results are: `<page url title end>`, both attributes HTML-escaped, the
  title folded to one line, and every `<page` or `</page` in the body escaped
  whatever its case. The body is kept whole, up to the 2 MiB the plain fetch
  reads, with a line saying so when it stopped there; it was cut at 32 KiB
  until `read_output` could reach the rest. A page is previewed like any
  result, past 8 KiB as its first 4 KiB and last 2 KiB, so the model always
  sees both ends of the envelope, and the opening tag's url and title are cut
  so the tag fits in that head. Its own 32 KiB preview went with the SDK's
  smaller sizes (#255), when large results resent on every call, read_output's
  most, turned out to drive a run's spend; a page is not special. A line the
  page wrote that starts like the brain's is escaped with a backslash, so
  only the brain's says the page was cut. The url must be http or https, carry no
  user, name a host and fit in 2,048 bytes, and a host a browser would read
  as a number (`2130706433`, `0x7f.1`, `127.1`) is refused unless it is an IP
  address as written: resolvers and scrapers disagree on what it names.
- **A fetch dials public addresses only.** `MCP_PRIVATE_NETWORKS` is for
  addresses an operator chose; a fetch URL is a model's, often repeating what
  a page told it, and honouring the allowance would make any page a way into
  the operator's network. The plain fetch's client is `hub.Public` at dial
  time, on every redirect (five at most, http or https only), with no proxy
  and an Openarity User-Agent. It reads at most 2 MiB and cuts there rather
  than refusing. A charset the header names wins; without one, valid UTF-8 is
  read as UTF-8, because the stock sniffer takes an ASCII first KiB for
  windows-1252, and only other bytes are sniffed. A type the header names and
  it cannot read as text (a PDF, an image) is refused before the body is
  read; a page that names no type is sniffed from its bytes. HTML goes through
  readability first, so the article comes before menus and banners, and falls
  back to the whole page when there is no article.
- **A team's Firecrawl is judged before and after it reads.** Firecrawl
  dials from its own network, which the brain cannot guard, so the host is
  resolved and refused unless every answer is public before Firecrawl is
  asked, and the address it says it ended at (`metadata.url`, never the
  requested `sourceURL`) is judged the same way afterwards: a redirect to a
  private address returns no page. Firecrawl's own lookup can still differ
  from the brain's, which only network rules on a self-hosted Firecrawl
  close. A scrape renders the page, so its client waits 45 s where search
  waits 15, on the same guarded transport, and Firecrawl is told to stop at
  40 s so that a slow page ends as Firecrawl's answer. Its reply is read
  through the search client's helpers, so one over 2 MiB is refused, not cut.
- **The web tools read the team's settings once.** A key that cannot be read
  costs `web_search`, with its event, and `web_fetch` falls back to the plain
  read; so does a Firecrawl that cannot be built. A team with no provider has
  `web_fetch` alone, and nothing is said: that is the team's choice, as it is
  for the hub's search.
- **A missing search key costs the tool, not the run.** A key not in the
  store, a store that is down, or a provider that cannot be built leaves
  `web_search` out with a `tool_unavailable` event saying why; a provider
  that fails mid-run is a tool error the model works around.
- **Narrowing never adds a grant.** `Lineage.Narrow` keeps only the MCP tools
  and skills it names, checked after a grant's own allow-list, so a name
  never granted is ignored. The brain's own tools are added after the grants
  and are never narrowed. `nil` keeps every grant and an empty narrowing
  keeps none; nothing sets it until the outfitter, and a child's own
  delegates are built without it.
- **A server may not take a name the brain's own tool has on that run.**
  `graph` and `delegate` on every run; `plan` on the hub's; `web_search` and
  `web_fetch` on a run with the web (the hub's, or an agent's with `web:
  true`), decided per run by `reserved`. A bare MCP server's tool of a
  reserved name is left out with a `tool_unavailable` event. Reserving them
  for every agent, because any agent may be chosen as the hub or granted the
  web, cost a plain research agent its search server's `web_search` on the
  upgrade; the clash only exists while the brain's own tool is there.
- **A hub with no graph answers alone.** Agents are found through the graph
  and listed nowhere else, so with no embedding model the hub is given no
  `delegate` and is told the team cannot be searched, rather than being
  left to guess names.
- **The drain ticks once a minute, not every ten seconds.** DBOS keeps a row
  per tick and deletes none: measured, 98 ticks left 98 workflow rows and 98
  step rows, about 560 bytes a tick before indexes. The job's durable state is
  the outbox, so a tick buys only freshness. It does not backfill either — a
  missed tick has no work of its own. `retryAfter` is half a tick so a failed
  row is due by the next one whichever of two timestamps came first.
- **`falkordb-go` is used for its connection and its result parsing, and for
  nothing that writes a parameter.** Its own parameter writing quotes with
  `strconv.Quote`, which turns a non-breaking space into six characters, and
  panics on a `[]float32`. `params.go` writes the `CYPHER k=v` header itself
  and passes `nil`. Its constructor is not lazy either: it asks the server
  whether it is a sentinel before returning, on a context of its own, and a
  server that accepts and says nothing holds it for ten seconds. `Dial` takes
  a context for that reason.
- **A missing end is an error, where FalkorDB reports success.** An edge to a
  node that is not there matches nothing and writes nothing, silently. `Link`
  and `SetOutEdges` count what they wrote, so the outbox row stays and is
  tried again once the other node has been projected. Same for a vector of
  the wrong width, which FalkorDB stores and never searches.
- **A secret is a reference when a team made it, and a value when the
  operator did.** An MCP server's credential or a channel's signing secret is
  created through the API while the brain runs, so no environment variable
  can hold it and Postgres must not: the row keeps a path. `EMBEDDING_API_KEY`,
  `LLM_API_KEY` and `SKILL_IMPORT_GITHUB_TOKEN` are set once by whoever
  deploys, exactly like the DSN's password and `OBJECTS_SECRET_KEY`, and are
  environment variables for the same reason. They were references first, and
  that cost more than it bought: a brain on the static store could not be
  given a key at all, and the OpenBao policy needed a read rule nothing else
  used — one that shipped missing, 403 under the real policy with every test
  on a convenient credential passing. None of the three is in `String()`.
- **The LLM and the embedding model are two endpoints with two keys.** They
  are often two services, and the shapes are identical, so the wired test
  sets both and asserts the LLM one received nothing. `EMBEDDING_BASE_URL`
  has no default and does not fall back to `LLM_BASE_URL`: it is set with the
  model or not at all.
- **The test suite's Postgres floor is 18; the brain's is 14.** Both measured,
  not read off a changelog. 14 is where SQL-standard function bodies
  (`RETURN …`) arrived, which `run_spent` uses; 13 stops at that migration
  with `SQLSTATE 42601`, and every migration applies and rolls back on 14,
  which CI's `postgres-floor` job holds. It was 13, for `gen_random_uuid()`,
  until that migration. The floor was raised rather than the function
  rewritten, since every database shipped for the brain runs 18; who loses is
  a self-hosted 13, which must upgrade before taking that migration. The floor
  is what the migrations need, not what upstream still supports: 14 left
  support in November 2026 and stays the floor until a migration needs 15.
  18 is the first release to raise `SQLSTATE 23001` for an
  `ON DELETE RESTRICT` refusal, which `schema_test.go` asserts; 14 through 17
  report it as `23503`. `internal/store` has a `TestMain` that refuses below
  18 rather than skipping — the bug it exists for was a suite running green
  against a server nobody chose, and a skip is that same silence in a
  different colour.
- **Two listeners, one process.** The API binds loopback; webhooks bind
  publicly. The auth models are opposites — user credentials versus request
  signature — so they never share a listener. Signature verification needs the
  raw request body, so nothing may parse it first. They never share a mux
  either: one handler on both ports exposes every API route publicly the day
  the routes diverge.
- **Listeners share a fate.** If one fails to bind, the other is shut down and
  the process exits non-zero. Half-alive is the worst state — the pod passes
  its probe while silently dropping webhooks, providers retry a few times and
  give up, and nothing is logged. Fail fast and let Kubernetes crash-loop it
  into an alert.
- **`http.ErrServerClosed` is success.** `ListenAndServe` always returns a
  non-nil error; a clean `Shutdown` returns that one. Treat it as a failure and
  every rolling update is recorded as a crash.
- **Server timeouts are constants, not configuration.** Go's zero-value
  `http.Server` has no timeouts at all, which leaves the public webhook port
  open to Slowloris — `gosec` G112 fails the build on a missing
  `ReadHeaderTimeout`. The same values are right in every environment, so they
  stay named constants. Promote one to config only when a real deployment needs
  a different value. `WriteTimeout` bounds handler execution too, so a run's
  event stream pushes its own deadline forward with
  `http.NewResponseController(w).SetWriteDeadline` before every write. That
  reaches the connection only through `Unwrap`: the logging middleware's
  recorder had none, and every stream closed after its first frame while the
  handler's own tests, on a bare mux, passed.
- **Secrets are references.** A row or config field holds a Vault path, never a
  value. Only `internal/secrets/openbao` reaches a secret backend.
- **Attachments are encrypted before they leave the process.** AES-256-GCM
  under a per-team key held at `teams/<team_id>/attachments`, so the object
  store holds `nonce || ciphertext || tag` and never a key, and reading one
  team's files needs OpenBao *and* that team's key. Encryption is a layer over
  whichever backend `OBJECTS_BACKEND` selected, not a fourth backend — it lives
  in `internal/objects/encrypt.go` rather than beside `s3`, because nothing
  sets `OBJECTS_BACKEND=encrypted`.
- **The team is a parameter, never parsed out of the object key.** The key is a
  string on a database row, so deriving the decryption key from it would let a
  tampered row choose which key is used. Taking the team from the authenticated
  route makes `objects.InTeam` a check rather than a derivation, and every
  refusal is asserted to have changed nothing.
- **The object's key is GCM's additional data.** Additional data is bound, not
  encrypted — it costs nothing and stops somebody with write access to the
  bucket copying one attachment's bytes onto another's key, which without it
  decrypts perfectly: same team, same key, valid tag, and a person served a
  file the row did not name. It forecloses renaming an object, which we do not
  do, and which would fail at the first read rather than silently.
- **A key is decided once, and everyone else agrees with the decision.** A
  team's key is generated on first use, so two concurrent first uploads race.
  `Put` cannot settle it — KV v2 overwrites, so both writers succeed and the
  loser's data is sealed under a key nothing holds. `secrets.Creator` is the
  check and the write as one operation: `cas=0` in OpenBao, one lock in the
  static store. The loser reads the winner's key rather than retrying, because
  retrying returns `ErrExists` forever.
- **An attachment's type comes from its bytes, and the list says what is
  permitted rather than what is not.** A provider's declared content type is
  attacker-influenced; a deny list is a list of the attacks already known.
  Both halves are needed and only one lives here: sniffing at write time is a
  claim the read path has to keep, by serving the recorded type with
  `X-Content-Type-Options: nosniff` and never a type derived from a filename.
  An SVG carrying a script sniffs as `text/plain`, and a PNG with markup
  appended still sniffs as `image/png` — both inert only while served as what
  they sniffed to.
- **An attachment's team comes through its session, never through its
  channel.** `sessions.team_id` is the authoritative copy and always present;
  `sessions.channel_id` is nullable, because the dashboard and the API start
  sessions with no channel behind them. A composite foreign key keeps the two
  team ids equal whenever there is a channel, so joining through sessions is
  never wrong and is sometimes the only join that answers. `GetAttachmentWithTeam`
  returns the team in the same round trip as the row, so authorisation never
  needs a second one.
- **`attachments` carries `session_id` as well as `message_id`, and the pair is
  a foreign key.** The copy is redundant and cannot drift: `messages` has a
  unique key on `(id, session_id)`, so an attachment naming a session its
  message is not in is refused by the database rather than by whoever
  remembered. Same mechanism as `sessions.team_id` against `channels.team_id`.

  It is there because "every attachment in this session" is what an agent asks
  to build context — a message can name a file that arrived twenty messages
  ago — and no index can express that through the join. Measured on 200
  sessions, 209k messages and 21k attachments: 13.6 ms warm through `messages`
  against 0.36 ms through the column, because the join reads every message in
  the session *and* every attachment in the database to return a few hundred.
  Denormalising on a guess about load is suspicious; denormalising because the
  schema cannot express the access path is not.
- **A team's search key has a path per key, and stays with its address.**
  `teams/<team>/search/<key id>`, fresh on every save, with the id on the
  `team_settings` row and a trigger tombstoning the one it replaces. One
  fixed path per team would let the tombstone of a cleared key destroy a key
  saved after it but before the sweep ran. A save that leaves the key out
  keeps it only while the provider *and* the URL are unchanged: moving a
  self-hosted provider's URL with the key still attached would send a
  write-only secret to whoever the new URL names. An automated review caught
  that the first version compared the provider alone, which was enough until
  a provider with a URL of its own existed.
- **`attachments.key_version` exists before rotation does.** A read has to know
  which key sealed an object, and adding the column now costs nothing while
  adding it later means a migration over every attachment ever stored. Every
  row is version 1 today.
- **A file a person sends is reserved before it is written**, as a skill's
  files are: its key goes into `deleted_objects` held for an hour, then the
  bytes into the bucket, then the attachment row with the message. A delivery
  refused, repeated or cut short by a crash leaves bytes no row names, and the
  reaper deletes them once the hold passes; one that commits is kept, since
  the reaper counts references first. `gateway.Ingest.Store` does it for the
  webhooks and the dashboard alike, so a webhook delivered twice no longer
  leaves its second copy in the bucket for good.
- **A model reads a file by reference, and the bytes are fetched per
  request.** A run's transcript holds `attachment:<id>` and never the file:
  transcripts are saved in Postgres outside the attachment encryption, and a
  session outlives any one run. The runner's model client looks each reference
  up within the run's session, so another conversation's file is a missing
  row, and decrypts it for that request only; a four-step run reads an image
  four times. Keeping bytes in the worker's memory between requests would
  save the reads and leave every file a run saw lingering in a process that
  runs other teams' work. At most eight files go in one request, the newest,
  text files among them; images are read up to 5 MB and PDFs and text up to
  10 MB, and a text file is sent as its first 100 KiB.
- **A request whose files the provider cannot take goes again without
  them.** A file read stays in the transcript and goes with every later
  request, so one a provider breaks on would fail the conversation for good:
  OmniRoute answers a PDF of about 6 MB with a 500, its translation
  overflowing a regular expression's stack
  ([OmniRoute#21015](https://github.com/cheaper-inference/OmniRoute/issues/21015)).
  A 400, 422 or 5xx to a request carrying files is tried once with each
  image and PDF named as not sent, text files still sent as text. A stream is
  tried at its first read, since openaicompat reports a provider's answer
  there and not when the stream opens, and never after an event, which was
  already shown. After a 400, 422 or 500 the rest of that run sends none, so
  the refusal is paid once a run, not once a step; any other 5xx (a
  gateway's, a 529 overloaded) may pass, so only that request goes without. openai-go's own
  retries come first, so a 5xx is sent three times before it is tried bare.
  The model says the file could not be read rather than the run failing. If
  the try without files fails too, the first answer is the run's error. Not
  tried again: `context_length_exceeded`, which is compaction's, and a 429.
- **A tool's file is a conversation attachment.** Every file an MCP tool
  returns, readable or not, up to 25 MiB (`mcp.MaxKeptBytes`, a person's
  limit too), is kept by the run's keeper (`runtime/keep.go`) as one of its
  session's attachments: its key reserved, its bytes sealed under the team's
  key, and a row whose source is the run's call (`run_id`, `tool`,
  `call_id`) rather than a message, exactly one of the two, checked by the
  database. The transcript holds only `attachment:<id>`; the model is shown
  an image or a PDF it may read by reference, fetched for each request by the
  rule above, and every other file is a line with its id, which
  `read_attachment` and `attachments` reach from the run's start when the
  run has MCP tools; a run without them, such as a delegate with none, binds
  them only when the session already has files, so one built before a
  sibling's first file cannot read it. A keeper
  that fails does not fail the call, since the tool's work is done: the file
  is named as not kept, and the cause logged, never shown. The SDK decides
  what a file is and how its line reads (`mcp.Keeper`), so the brain never
  rewrites a result. A call made twice, as a replay, keeps its file twice:
  two rows, each the bytes it returned. Whoever may read the session may
  fetch a tool's file by id through the bytes route, as a person's; the
  API's list of the session's files is a person's alone (`people_only`),
  each named by its message, until a tool's file reaches a person through
  `send_file` (F3). A pod from before this reads `message_id` as never null,
  so its attachment reads fail on a tool's row while a deploy rolls: the
  window is the rollout's. Runs from before this kept their files' bytes in
  their transcripts, and `Resolving` still sends inline bytes as it sends a
  reference's.
- **A run tells its person something mid-run with `reply`** (design:
  reply, ask and answering while a run works, PR 1). Offered to any run whose
  tree answers a person's message (`GetReplyReach`), its delegates included,
  and never in a schedule's or a watcher's conversation: nobody is waiting,
  and an automation's answer is its one message (*user*, 2026-11-28). Not an
  agent setting: it reaches only the person the run already answers, so
  there is nothing to grant. A read for the approval gate (`approval.Looks`),
  as the answer it precedes is ungated and reaches the same person with
  whatever the model writes. A `said` run event is the delivery on the
  dashboard; on a channel it is also a reply of kind `event` named by that
  event (`InsertSaidReply`), whatever the reply mode, as a waiting line is,
  in the root's conversation, a delegate's with its agent's name before it.
  Ten a tree, counted across its delegates (`CountSaidInTree`), so five
  delegates cannot send fifty; the count and the event are held together by
  a lock per tree in the process, as a tree runs in one (a child adopted
  from a worker thought lost while it still ran could overshoot by one). A
  delegate's report lists what reached the person (`ListRunSaid`: on a
  channel, what was queued to post), inside the report as its own words, so
  the parent does not say it again; one whose post failed is in the
  delegate's answer instead. The name is reserved only on a run that holds it: an
  email server's `reply` stays the server's everywhere else.
- **A run asks its person something and waits with `ask`** (design: reply,
  ask and answering while a run works, PR 2). Offered wherever a run's tree
  reaches its person (`GetReplyReach.asks`): a chat's and the dashboard's,
  and a schedule's and a watcher's too, whose owner is asked in their chat
  (*user*, 2026-11-28), with delegates as their root. Not one in its own
  conversation on the dashboard (`trigger:<id>`), the default for both:
  nobody may write there and no chat shares it, so a question could only
  expire (*user*, 2026-11-29). Not in ReWOO, which
  plans every call before making one. A question is a `questions` row, kept
  under the root's session lock, and the run parks as for an approval, its
  `waiting_for` `question` when it waits on questions alone. The question
  reaches the person in the message the root sends as it parks, beside any
  approval requests, as it was asked and a delegate's under its agent's
  name, rather than posted by the tool: a delegate's question and its
  parent's waiting line would otherwise be two messages (*user*,
  2026-11-28). The person's next message answers the oldest question
  still waiting, so quoting one does not pick it. **In a group, whoever may
  reach the work that asks may answer** (*user*, 2027-01-02; `run_open_to`, *An
  agent's work is kept apart by access*): who has the same access, or more where
  the agent has no other work for them. It was the run's person alone, and a
  teammate's answer was put aside while the chat said "Reply here to answer" to
  everybody. What they wrote may be no answer ("any news?"), so the run is told
  who answered and whom it had asked, and may ask again, uncounted. The message
  says who can answer. One who cannot has a run of their own, which is told of the
  question and says so to them if they meant to answer it. **A "stop" is no
  answer:** anyone may say it, so it ends all that the run asks instead
  (`cancelled`), the person asked saying it included, and none of a guest's words is
  kept as the answer to an admin's. A tap answers only
  what its own person was asked. In a person's own chat
  with no question of its own, their message answers the oldest question a
  schedule or watcher of theirs asks there, as those runs are in
  conversations of their own (*user*, 2026-11-28); nobody else's message
  does. An answer is not a steer: it gives up no approval and no wait for
  room, is left neither asking nor an answer so it stays in the
  conversation, and queues the root once nothing else waits. Unanswered
  past the team's approval time, it expires in the sweep and the run is
  told to decide for itself. Three a run. A team that never saved settings
  waits the column's default, 60 minutes, which `defaultTeamSettings` now
  carries.
- **A root busy in a long call answers its person beside it** (design:
  reply, ask and answering while a run works, PR 3). A steer is read only
  before the loop's next model request, so while a root waits on a delegate,
  or any call, "what is the status?" waits as long. A root that holds `reply`
  watches every 5 s: once a call has been open 10 s and a steer is unread, it
  makes one request of its own with no tools and a short fixed prompt rather
  than the agent's (cheaper, and the agent's is about doing the work, not
  reporting on it), reading the run's task and the tree's last 30 events as
  lines, never a call's arguments or result. The answer is an ordinary
  `said` (`tool_call_id` `aside:<steer>`), within reply's ten a tree, with no
  flag on the wire; its tokens are counted through the recorder as the loop's
  are, but never end the run: only a lost run stops on a side note, and the
  loop's own next usage enforces the budget. The steer is not taken: before
  the answer is sent, every steer it answers is marked "already answered",
  the answer quoted, in one statement; fewer rows than steers is the loop
  having taken one while the model wrote, and the answer is dropped and the
  marks undone, as they are when saying or posting fails. Left open: the loop
  taking a marked steer just before a send that then fails. Asked only with
  the tree's ten not used up, and the budget's room for one request
  (`softLines.left`, set by the recorder) beside the answer's reserve; five a
  run each time it executes (a resumed run starts again, the ten still
  holding), none once it wraps up; a request that fails, or comes back cut
  off or empty, is dropped and its steers left to the loop. Never a
  delegate's, which answers nobody, nor a parked run's, which has no worker
  (*user*, 2026-11-29).
- **A run is given only the tools its person may use.** Approvals are about the
  action: they ask, and a team may have them off. Who can use a tool is about the
  person, so a tool that is not theirs is never the agent's to call, and there is
  nothing to talk it into (`internal/access`, `internal/runtime/toolaccess.go`).
  Each MCP server and the sandbox has a level, and a tool may have its own. Levels
  are permissions (`run:write`, `tool:use`, `team:settings`), so a team's own roles
  have them too. `may_use` in SQL decides it, once, for a run as it is built, for
  each of its calls and for an app's. Nobody behind a run is a guest.
  - **A tool's level is kept by its name,** apart from `mcp_tools`, whose rows go
    when a discovery does not find the tool: it would come back as open as its
    server.
  - **A command server's files are for who may use the whole server,** with every
    tool set apart from it: `keep_file` reads any file in its room, whichever tool
    wrote it. It asks at each call, of the room it is about to read.
  - **A level holds those after it, in SQL as well:** `team:settings` is enough for
    the members' level, so a role of a team's own cannot have the more and not the
    less.
  - **The graph leaves out a tool that is not theirs,** and any path through one, or
    the agent would look for a way to it. The builder's does not, as it designs the team and calls none of it.
  - **A server for admins is theirs to change too,** by every route: an edit, a
    blueprint, a sign-in, and a secret that reaches it, named or written. Someone
    with `tool:write` could otherwise point it, or its key, at a place of their own.
    A sign-in asks again as it ends, of whoever began it. Another server that already
    holds the key is said (`secret_also_on`) and not refused: two servers may share
    an account on purpose.
  - **A blueprint carries no levels yet.** A server it creates is its team's members',
    which the docs say; carrying them would take `team:settings` to apply.
  - **The agent is told with the message,** not in the system prompt, which
    everyone's runs share the cache of.
- **An agent's work is kept apart by access** (*user*, 2027-01-02). In a
  conversation it has a transcript for whoever may use all it holds, and one for
  members and one for everyone beside it, for those who may not. A guest's run on an
  admin's transcript is sent what the admin's tools answered, and a guest's message
  in an admin's run steers their tools. So neither waits for the other, either: to
  make a guest wait would still leave the results in view.
  - **`agent_transcript(conversation, agent, hub, builder, person)` is the one place a
    key is made,** in SQL, inside the statements that need it, as `may_use` is: a run
    started, and one looked for at work, cannot disagree. A test reads every query
    for a call that names no person.
  - **What an agent can give work to holds counts as held,** however far down: its
    report is in the parent's transcript.
  - **The full transcript's key did not change,** so nothing an agent knew was lost
    for those who may use it all. Access that changed since moves someone to another.
  - **What a transcript was written with stays with it** (`transcript_levels`, noted as
    each run of its tree is built). By what the agent holds today alone, detaching an
    admin's server, or opening it, would hand a guest all that it had answered. A
    brain from before this notes nothing, so an upgrade holds once the last is gone.
    Transcripts from before it are noted with what their agents held at the upgrade.
  - **What joins a run joins one of its person's access:** a message, work handed on,
    and what came too late for a run. Each who wrote that is placed by their own
    access as the run ends, so nobody's words start work with another's: those of
    someone whose access changed go to their transcript, and nobody answers one who
    left the team.
  - **A tool's file is its work's until it is sent** (`attachments.sent_at`).
  - **Still everyone's:** what is said in the chat, and the sandbox, which is one
    workspace for the conversation and all who may use it.
  - **"Stop" is anyone's,** and goes to all that the agent has at work there. Work for
    other access is told so in the brain's words, never the writer's, which could
    carry an order to it, and begins nothing where it comes too late. A request in it
    waits for the person it was made for: a stop approves and refuses nothing.
- **A run hands its person a file with `send_file` (F3).** Any file of the
  conversation, a person's or a tool's, by its id, looked up within the
  session so another conversation's is a missing row, and again by the
  database (`replies_file_in_session`). Offered to a top-level run only, as
  only it answers the conversation, and only where the file can arrive: a
  conversation read on its stream (no channel, or the dashboard's) or a
  channel the run answers whose provider is a `gateway.FileReplier` and, for
  `custom`, has a reply URL. Slack's upload is three calls, each built from
  the answer before it, so it is a `gateway.FileUploader` the sender runs a
  step at a time (F3b; the gateway's DECISIONS has why). Behind the approval
  gate as a built-in (`approval.Shares`), judged like the web: a read for a
  person who is there and may approve their own calls, a write for a guest
  or a run nobody is present for. So `writes` asks for a guest and refuses
  the call in a run nobody is present for (`approval.Decide` turns an ask
  into a deny there), `all` asks every time for anyone present, and a
  team's rule on `send_file` asks or denies on every channel at once. Not a
  channel setting: who may send a file is a question about the tool, and
  the answer is the same wherever the file goes. A request names the file
  by its id alone, and approving for the run covers any file the run sends
  after; naming the file a call chose would need a lookup when the request
  is made, left for later. A run event `file_sent` puts a chip under the
  run on the dashboard;
  on a channel the file is also a reply of kind `file`, in the session's
  order, so a file sent while the run works goes out before its answer, one
  per call (`replies_one_per_file_call`) and kicked at once. Ten a run, a
  try at a file found counting whether it went or not, and a caption of
  1024 characters, Telegram's. The name is reserved on every run, so a
  team's MCP tool already named `send_file` is refused from then on. The
  sender loads and decrypts the bytes just before it builds the requests,
  one file at a time; a file gone since is given up, a store that fails is
  retried. Telegram sends a document, never a photo, which it recompresses;
  `custom` sends the bytes inline in the signed reply rather than a link,
  which would be a route serving files to whoever holds it. A replay holds
  `send_file` as a stand-in, as it holds the workspace's tools. Delivery is
  at least once, as every reply's: neither Telegram nor Slack deduplicates,
  so a post (on Slack, the upload's last step) whose answer was lost sends
  the file twice there. A file is tried twice, as a
  step is, so one that cannot go holds its answer back a minute, not hours;
  bytes that cannot be decrypted are given up at once. A file given up is
  not sent, and nobody is told: the model was told it was sent when it was
  queued, and the reply shows as given up only in the database until the
  dashboard shows a reply's delivery. A post held whole has a deadline by
  its size, ten seconds and a second per 512 KiB, a minute at most; one that
  streams a file, and a file reply's lease, grow with the file instead (F4c,
  below). An upload in steps, Slack's, is several posts under one claim,
  with a deadline of its own inside the lease. A claimed batch is sent one
  row at a time, and each row after the first has its lease held again
  before it is sent, so one behind a large file is never sent by a second
  sender too; a row whose lease another sender took is left to it. A worker
  that dies sending a large file holds that conversation's later replies
  back until its lease runs out: two minutes and the file at 256 KiB a
  second, under nine minutes at 100 MiB. A custom channel's sender holds
  its file whole, about three copies (the bytes, base64, the body): some
  100 MB at 25 MiB.
  Ten files a run, the count read when it is built from its file calls,
  each once whether its reply or its event was written, so a resume keeps
  to it. A reply not written and not queued is
  the model told the file did not go; on a channel, a `file_sent` event that
  fails after the reply is queued is logged, not the call's failure, as the
  model would send the file again. Deleting a file deletes its file replies,
  sent ones too: a file goes only with its conversation, its message or its
  run, and the record of its sending goes with it. The risk accepted: for a
  person who is there and may approve their own, the call is a read, so
  under `off`, `writes` and `destructive` an instruction a tool's content
  plants could send them a file of the conversation unasked. It reaches
  only this conversation's people, who
  could already be shown the tool's text in the answer; a team that wants a
  person between the two sets a rule on `send_file`.
- **A file a tool wrote in a room is kept with `keep_file` (F4).** Some
  tools never return a file: `mcp-mail-server`'s `save_attachment` writes
  it into the server's room and answers with its path, and a script in the
  workspace draws a chart into `/workspace`. `keep_file(path, server?)`
  reads it from that room's `/file` route, which the shim and the workspace
  role serve alike (`apps/sandbox/internal/roomfile`), and keeps it through
  F2's keeper, under the tool name `keep_file`. The model names the path:
  nothing finds paths or base64 in a tool's text, as no rule for that holds
  across servers. A command server's room is read as it runs
  (`keeper.Find`), never started to look: a fresh room holds none of the
  old one's files, and the model is told the file is gone. The shim's token
  is one the server can read; the route hands over only that room's files,
  which the server can already read. A room's own refusal carries
  `X-Room-Problem`, so a missing file is told from a missing room, which a
  provider's proxy also answers 404. Behind the gate: class `Room`, a read,
  for the session's own workspace; `Shares`, as `send_file`, for a run that
  holds a command server, whose room is the server's and shared by the
  team's sessions, so a guest or an unattended run would bring in another
  conversation's file unseen. The class is the tool's, so a workspace read in
  such a run is judged that way too. A run holding `keep_file` holds the
  attachment tools, as its tool list is fixed and its first file comes
  mid-run. Twenty tries a run, a failed one counted, counted from the run's
  earlier ones; one file read at a time, read by a client with the dial
  policy and no 8 MiB cap of its own (`discovery.RoomClient`); up to 100 MiB
  since F4b, below. A file an MCP tool returns stays at 25 MiB.
- **A file of the conversation goes into the workspace with `put_file`.**
  keep_file only went one way, so a person's file reached the model as an
  image to look at and never the room: an agent asked to put a logo on a
  canvas redrew it by eye. `put_file(id, path?)` streams the attachment from
  the store (`objects.Encrypted.Open`) to the workspace role's `PUT /file`,
  written beside its path and renamed, so a cut-off upload leaves nothing.
  Only the workspace takes one: a command server's room is the server's,
  shared by the team's sessions. Class `Room`, as Write: it changes only the
  session's own room. Twenty a run, counted in the run's memory, as nothing
  is recorded to count from; up to 100 MiB. The route is additive, so the
  room contract stays 1: a room from an older image answers 405, which the
  model is told as an image to rebuild, where a contract bump would refuse
  every older own image outright. Copying every file in when the room starts
  was turned down: it copies files nobody asked for, and misses those sent
  after.
- **`put_file` withholds a file's last read until it has ended.** The body
  is sent with Content-Length set to the size the file's row records. Left
  to the transport, a longer file is found only after that many bytes have
  gone, and a room that answered first has kept it cut short, told as put.
  So the body (`watched`) hands out the recorded size at most, and before
  the read that would complete it leaves, reads one byte further: a file
  that goes on fails there, the read is withheld, the body ends short, and
  the room, which keeps an upload only once it arrives whole, keeps
  nothing. A read the store fails is withheld too, for the same reason:
  bytes given with an error are still written. `put_file` reads the body's
  failure before the call's outcome. The cost is one more read of the store
  per put, for a byte past the recorded size. Rejected: checking after the
  transport is done, as the room may already have kept the cut file; and
  sending with no Content-Length, which loses the room's refusal of an
  oversized file before any of it is sent.
- **Every object is written as v2, sealed in chunks (F4b).** v1 sealed a
  file as one GCM message, which opens only whole, so every read and write
  held the file. v2 is `"OAo2"`, a 32-byte salt, then 64 KiB chunks under a
  key of the object's own (HKDF of the team key, the salt and the object key),
  each with a nonce that is its index and a last-chunk flag: the STREAM
  construction, as age uses it. A key per object makes a counter a safe nonce
  with no birthday bound across a team's files; the index stops chunks being
  reordered or dropped, the flag stops the file being cut at a chunk's end,
  and the object key in the derivation keeps v1's refusal of bytes moved to
  another key. Small objects are v2 too, so there is one writer; v1 stays
  readable forever, told apart by the magic and tried as well when a v1 nonce
  happens to begin with it (2⁻³²), so no column records the format.
  `Encrypted.Open` opens the first chunk before it returns, so a wrong key
  fails before a download has answered; a chunk damaged later cuts the body
  short of its `Content-Length`. S3 writes past 8 MiB as a multipart upload,
  aborted on failure; the filesystem writes a synced temporary file and
  renames it. `keep_file` streams from the room into the store, up to
  100 MiB; a channel takes what its provider's `MaxFile` says, below. Only `io.EOF` ends a file
  (`objects.Strict`): `io.ReadFull` reads a short last chunk as
  `io.ErrUnexpectedEOF`, so a source that says that itself, a connection
  closed early, would otherwise be sealed as a whole file; and a reader's
  first error is its last, as `io.ReadFull` drops one that comes with a full
  buffer. The same on the way out tells a cut connection from a damaged
  chunk, so it is not retried as v1. A download moves its write deadline past
  the server's 30 seconds, by its size at 256 KiB a second at the least.
- **A channel's file is streamed, up to what its platform takes (F4c).**
  Each `FileReplier` declares `MaxFile`: Slack and WhatsApp 100 MiB, what a
  conversation keeps; Telegram 50,000,000 bytes, the Bot API's "50 MB" for a
  bot, decimal so safe either way; custom 25 MiB. `send_file` refuses past it,
  naming it, and the sender refuses a file queued before. A provider builds
  around the file, `Body ‖ file ‖ Stream.Tail`, so `Reply` stays pure, and
  the sender opens the file only as it posts, with an exact `Content-Length`,
  so a store that hands back less fails the request. Custom keeps its file
  whole (`WholeFiles`): its signature covers the body, so streaming it reads
  the file twice and hands a receiver a JSON document of about 140 MB. Telegram's
  boundary is a hash of the bot token and the reply id, no longer of the
  bytes: the same on every attempt, and unknowable to whoever wrote the file.
  A file reply's lease is pushed out once, before it is sent, to the claim's
  two minutes and the file at 256 KiB a second (`ExtendReplyLease`); its post,
  or its upload, is given the file's time the same way. WhatsApp's upload
  goes through whatsmeow's `UploadReader`, which encrypts into a temporary
  file, as the whole must be hashed before it is uploaded.
- **A tool's file is typed by its bytes.** The type stored is what the bytes
  sniff as, never the server's word, and so is the extension a name lacks.
  Any type is kept, unlike a person's: one sniffed as nothing better is
  `application/octet-stream`, served as a download under `nosniff`.
- **An MCP answer is capped at 40 MiB, and a worker reads one large answer
  at a time.** An answer decodes at about nine times its size (measured: a
  100 MiB file peaked a client at 870 MiB to 1 GiB), and up to about thirteen in a
  stream, whose messages are looked at first (39 MiB peaked at 360 to 490), so files larger than
  25 MiB are F4's: written in the room, read through its file API. An answer
  past 40 MiB, such as two 25 MiB files, fails its call with the cap named.
  A POST answer past 1 MiB waits for the worker's one slot
  (`runtime/capped.go`), within its call's five minutes, and gives it back
  when it is read to its end or closed; the files it decoded live on while
  the keeper stores them, so a worker holds a little more than one large
  answer. An event stream is judged per event for both, so a standing one is
  not cut off for what it adds up to, and a call that reports its progress
  does not keep every other server's large answer waiting until it ends. An
  error is capped whole whatever type it says it is, as the client reads it in
  one piece. An event ends where the client ends one, at `\n` and never a lone
  `\r`.
- **What an MCP server sends unasked is dropped or counted as it is read**
  (`mcp.Quiet`, in the agent SDK's `tools/mcp`). The MCP SDK queues every
  notification and starts a reply to every request with no limit on either.
  Nothing here listens for notifications, so none gets as far as the queue; its
  event's id does, as a stream cut off is asked for again from the last one. A
  server's own requests are let in until 100 are open, each until the server
  is done taking its reply, wherever it is redirected to. The client then reads
  no further until one is taken, so a server that asks fast is slowed down and
  not cut off; when none is taken for 5 seconds, or one is past 64 KiB, the
  server is cut off: nothing more is sent on the connection, that run's calls
  to it say why, and the next run connects again. A request is open for 10
  seconds at most, and until the session closes: the MCP SDK closes one only
  when every reply is taken, so a single one held up would hold up the end of
  a run. Showing a tool's progress, or subscribing to a resource, means
  letting that notification through here. *Turned down:* closing the standing
  stream (a call's own answer can carry as much, and a server that checks we
  are there may drop us); a budget of bytes that reads wait for (an answer
  waits behind notifications, and small requests never spend it); a plain
  count of replies (a redirect, or a request the MCP SDK never answers, puts
  it wrong for good, where each request's own record is over in time).
- **What Postgres cannot include in a transaction gets a tombstone, not a
  best-effort call.** A cascade does not reach a bucket or a secret store, and
  the two writes can never both be atomic. What is atomic is recording the
  intent: a trigger writes a row to `deleted_objects` or `deleted_secrets` in
  the same transaction that removes the row it belonged to, and `brain reap`
  converges the other system afterwards. A transactional outbox, which makes an
  erasure something that has been *recorded* rather than something that was
  attempted. `internal/reaper` is the loop; each destination is an `Effect`.
- **The tombstone is written by a trigger, because a cascade never runs our
  SQL.** Deleting a team removes its attachments through channels, sessions and
  messages without any Go code seeing a row — and deleting a team is the
  commonest reason an erasure is owed. An outbox written by our own delete
  statements would catch nothing. The triggers are statement-level with
  transition tables, so deleting a team with ten thousand attachments is one
  insert rather than ten thousand invocations.
- **The effect happens first, the tombstone is cleared second.** A crash
  between them repeats the effect, which every effect tolerates: deleting an
  absent object or an absent secret is a no-op everywhere. Clearing first and
  crashing loses the record while the data survives, which is the original bug
  with extra steps. Destroy the record of work last.
- **A tombstone holds no personal data and has no foreign key.** Two uuids and
  a path. A filename in there would make it a list of the files people asked to
  have deleted, kept because they asked. A reference to `teams` would cascade
  away the record of the work still to do, at the exact moment the work is
  owed.
- **The alarm is the age of the oldest tombstone, never the count.** Nine
  hundred a minute old is a busy delete; one a day old is a sweep failing every
  run. Nothing else about a deleted row looks different depending on whether
  the other system caught up, so this is the only signal there is — and `brain
  reap` exits non-zero on it, because a failed job is seen and a log line is
  not.
- **A secret is destroyed by the sweep, not by the handler that deleted the
  row.** `DELETE /teams/{id}/channels/{channelID}` used to delete the signing
  secret itself and log when it failed, which left a live credential behind
  with a log line in front of it — and left every channel's secret behind when
  a *team* was deleted, because a cascade never reaches a handler.
- **Destroying a team's key is the half of an erasure that does not wait.**
  Secrets sweep before objects: once `teams/<id>/attachments` is gone every
  object of that team is undecryptable, including copies in bucket backups no
  sweep can reach. In OpenBao this is a delete of the *metadata* path — the
  data path only hides the latest version, and a secret somebody can undelete
  is a secret that was not erased.
- **`attachments.team_id` exists because a trigger cannot join for it.**
  Measured: during a team cascade the `sessions` row is already gone when the
  attachments trigger fires, so the tombstone would lose the one field the
  sweep cannot work without. Third copy of that fact and the same mechanism as
  the other two — a composite foreign key onto `sessions (id, team_id)` means
  it cannot drift.
- **A row that holds another against its delete names its team itself.** A
  grant holds its server and skill (`RESTRICT`), and a bot its agent
  (`NO ACTION`), and a team's delete takes them all. Postgres runs a delete's
  cascades in the order of their triggers' names, which end in an OID compared
  as text, so 100022 comes before 99988 and a restored dump has an order of
  its own: it is not the order the tables were created in. Rows reached
  through the agent or the channel alone went a step too late in some orders,
  and the purge was refused every time it tried. So `agent_mcp_servers`,
  `agent_skills` and `bots` have `team_id REFERENCES teams ON DELETE CASCADE`
  beside their composite keys, and go in the first step.
  `TestNoKeyInATeamWaitsOnTheOrderOfItsCascades` reads the catalogue, so a new
  table with the same fault fails there.
- **Two tombstone tables, not one with a `kind` column.** They carry different
  columns today and would carry different constraints tomorrow, and a shared
  table forces the stricter of two sets of rules onto both. The *loop* is
  shared; the tables are not.
- **The sweep has no ordering and must not grow one.** `FOR UPDATE SKIP LOCKED`
  hands different rows to different sweepers in any order, which is safe only
  because deletes commute. An outbox for something that does not commute —
  outbound replies to one thread — needs a partition key and one worker per
  partition, and would be a second mechanism sharing a word rather than a third
  `Effect`.
- **A job registers in one phase and is scheduled in another, because the
  runtime says so.** DBOS builds its workflow and queue registries in memory
  and reads them at `Launch`, so declaring has to happen before; installing a
  schedule needs a running scheduler, so that has to happen after. `Job` is
  `Name()` plus `Register(dbos.Context) ([]dbos.ScheduleSpec, error)` — it
  declares, and hands back what it wants scheduled. `internal/worker` knows the
  interface and no job; `newJobs` in `cmd/brain/worker.go` is the index, one
  line each, and is a function of its own so "which jobs does this
  configuration run" can be tested without a durable runtime.
  Structural typing means a domain never imports `internal/worker` back.
- **A job lives with its module, not in a jobs package.** `internal/reaper/job.go`
  today, `internal/runtime/job.go` when agent runs land. A separate package
  would have to import every domain and call into it, so each would export its
  guts to one consumer — and the "see every background job in one place"
  argument is already answered by the `worker.New(...)` call. Same answer
  `internal/api/<domain>` and `internal/gateway/<provider>` already got.
- **`ApplySchedules`, never `CreateSchedule`.** The second is not idempotent:
  a worker restarting against its own schedule gets `duplicate key value
  violates unique constraint "workflow_schedules_schedule_name_key"`. Measured,
  and it only appears on the second run — the first deploy looks fine.
- **The worker sweeps once at startup, and an overdue backlog does not stop
  it.** The startup sweep proves the secret store can delete and the object
  store exists before the process calls itself healthy, and covers the interval
  a newly installed schedule has no missed ticks to backfill. But `ErrOverdue`
  must not be fatal there: refusing to start would deadlock the only thing that
  can clear the backlog. Same error, opposite handling from `brain reap`, whose
  exit code *is* its report.
- **A deploy leaves a run's workflow PENDING, on a version the next build
  runs.** Two DBOS defaults stranded every long run on staging. The worker
  made DBOS's context from the signal context, so SIGTERM reached each
  workflow as a cancellation, which DBOS records as CANCELLED for good; it
  skips that only when its own `Shutdown` stops the workflow. The context is
  now `context.WithoutCancel(ctx)`, and `Shutdown` does the stopping. And
  DBOS's default version is a hash of the binary, while a worker dequeues only
  its own version, so a run the sweep resumed after a deploy sat ENQUEUED for
  good. `appVersion` in `internal/worker` is fixed instead: a run's workflow is
  one step that rebuilds the run from its rows, so any build can carry it on.
  - **Each worker makes its version the latest.** The API enqueues with no
    version, and DBOS hands that only to a worker of the latest version, the
    highest `version_timestamp`. That is set when a version is first
    registered and moved to now by `SetLatestApplicationVersion`, which `Run`
    calls with the context's own version (`DBOS__APPVERSION` overrides the
    config). Without it, one launch of any other build would take every new
    run for good.
  - **A rollback to a build from before this** launches under a hash, becomes
    the latest and takes the API's new runs. What waits under
    `openarity-brain-v1` waits untouched, and is taken up when this build is
    deployed again, with no restamp.
  - **Other jobs' workflows are left PENDING by a stop.** A sweep, purge, drain
    or reply workflow stopped mid-step stays PENDING under the dead worker's
    executor id. Only runs are taken over, by the run sweep, and executor ids
    are random per process, so nothing else ever clears those rows: a few
    gather per deploy. They block nothing, as both queues limit concurrency
    per worker only, and the next tick or reply sweep redoes their work.
    Never cancel `openarity-runs` or `openarity-live-runs` rows to tidy up: a
    cancelled run is never taken up again.
  - **It rests on a DBOS internal,** the cause its shutdown cancels with. The
    Postgres tests in `internal/worker/shutdown_test.go` hold it, with
    `TestTheWorkerKeepsOneVersionAcrossBuilds`; run them with `db=` on every
    DBOS upgrade.
  - **Restamping** is needed after the first deploy of this change, after
    any change to `appVersion`, and after a rollback to an older build and
    forward again (the older build stamps new runs with its hash), because a workflow keeps the version it was
    enqueued with and neither a resume nor a second enqueue restamps it. There
    is no operations page yet, so the steps live here:
    1. Deploy, and make sure no older worker still runs.
    2. Wait three minutes: a run the old build cancelled has no queue until
       the run sweep takes it over (`staleAfter`, 90s) and resumes it (the
       `runtime-sweep` schedule, every minute).
    3. Count what is left on another version, restamp it, and count again
       until nothing is. A row with no version is the API's and is normal:
       the latest version's worker takes it, so neither query touches it. Where `DBOS__APPVERSION` is set, use its value; better,
       do not set it in a deployment.

    ```sql
    SELECT application_version, status, count(*) FROM dbos.workflow_status
     WHERE queue_name IN ('openarity-runs', 'openarity-live-runs') AND status IN ('ENQUEUED', 'PENDING')
       AND application_version <> 'openarity-brain-v1'
     GROUP BY 1, 2 ORDER BY 1, 2;

    UPDATE dbos.workflow_status SET application_version = 'openarity-brain-v1'
     WHERE queue_name IN ('openarity-runs', 'openarity-live-runs') AND status IN ('ENQUEUED', 'PENDING')
       AND application_version <> 'openarity-brain-v1';
    ```

    Leave the other queues: the next tick or sweep redoes their work.
- **`brain migrate up` creates DBOS's tables as well as ours.** DBOS keeps
  eleven tables under `dbos` and migrates them itself, with no lock: `serve`
  and a worker starting together on a fresh database failed with `duplicate
  key value violates unique constraint "pg_type_typname_nsp_index"`. The
  migrate init container runs before a pod's server does, and takes a lock of
  its own around DBOS's step, so both find the tables current, which DBOS
  checks without writing. Both still run that check, so a database
  that skipped `migrate up` works too, with the race back. That is the price
  of a library instead of a cluster, and worth knowing before debugging a
  schema diff.
- **A deployment adds a loop in `runtime.Patterns`, and nowhere else.** The
  runner, `GET /teams/{id}/loops` and the check on an agent's `pattern` all
  read the names from there; the database only checks that a name is well
  formed, so a new loop needs no migration.
- **The cron expression has six fields.** DBOS builds its parser with seconds
  enabled, so `*/15 * * * *` is refused with "expected exactly 6 fields, found
  5". A test parses the constant with the same parser, because the refusal
  would otherwise land at worker start rather than in CI.
- **The tombstones are an outbox, not a queue, and nothing may be built on them
  as if they were.** A queue row means "run this job with these arguments"; a
  tombstone means "Postgres has committed a change another system has not caught
  up to yet." `deleted_objects` holds a key, a team id, a timestamp and an
  attempt count — no payload, no job type, no dead-letter table, no routing, one
  consumer forever. That is exactly what makes replay free and `SKIP LOCKED`
  safe, and exactly why an agent runtime cannot sit on it. When one arrives it
  needs a real queue with two properties: it enqueues inside the transaction
  that writes the message, and a crash mid-run does not re-pay the tokens. No
  Postgres job queue has the second; Temporal cannot have the first, because
  starting a workflow is an RPC rather than a row — it sits behind an outbox
  rather than replacing one. `deployment/SCHEDULING.md` carries the measurements.
- **A sandbox room has one owner, and rooms are kept by one package that knows
  nothing of what runs in them.** `sandbox_rooms` holds one row per
  `(owner_kind, owner_id)`; a command MCP server is the first owner kind, and
  agent code and skill scripts will be others, each added to the CHECK by its
  own migration with a trigger on its own table that deletes its rooms. The
  keeper (`internal/sandbox/keeper`) owns everything that makes a room
  correct: a Postgres advisory lock per owner, so concurrent callers in every
  brain wait for one cold start; a hash of what the room was made from; the
  health wait; the token. `mcproom` is the thin caller that says what a
  command server needs. A caller in one brain waits on a mutex in the process
  and not on the database lock, which holds a pooled connection for as long as
  a cold start takes.
- **A room is deleted with the credentials that made it.** The row keeps the
  provider, its address and the id of the key; deleting a row (a deleted
  owner, a replaced room, an idle one, a team that changed provider, address
  or key) writes a `deleted_rooms` tombstone carrying them, and the reaper's
  `rooms` effect deletes the room with that key. A key's own tombstone is not
  claimed while any live row or owed tombstone names it: otherwise the room
  would be left at a provider nothing can authenticate to. A room's token is
  `teams/<team>/sandbox/rooms/<row id>`: the row id is new for every room, so
  a tombstoned token can never be a live room's.
- **A team chooses which room image its rooms start from: one of the
  brain's, or its own.** `team_settings.sandbox_room_image` is `lite`,
  `standard` or `own`, beside the provider, and covers every room of the
  team, its workspaces and its command servers alike: a per-server image was
  designed and dropped (2026-12-01), since teams, not servers, differ in what
  they run. `own` (2026-12-08, "bring your own tools") replaced "never a
  reference", which had kept every room's shim at the brain's commit:
  - **What it is.** A reference in `sandbox_own_image`, an image the team
    builds FROM one of the brain's with whatever programs its skills call, so
    any tool that is skills plus a program runs without the brain naming it.
    It is kept only while the image is own, never beside a team's own E2B
    template, and the table holds both (`team_settings_sandbox_own_image`,
    `..._no_template`). A save that leaves it out keeps what the table holds
    when it runs (the upsert's `COALESCE`), and only a save that moves to lite
    or standard clears it, so a save made from an old read never puts back a
    replaced reference.
  - **The room contract keeps it safe.** The shim and the workspace say a
    version on every `/healthz` (`Openarity-Room-Contract`, the sandbox's
    `internal/contract`), and the keeper refuses an own image's room that says
    less than `sandbox.RoomContract`, or nothing, as soon as it answers, with
    `sandbox.ErrRefused` telling the person to rebuild it FROM this commit's
    image under a new tag or digest (the same reference is the same room, and
    the same E2B template). A refused room is kept, running or stopped again,
    never replaced: a workspace's files survive a brain that moved on, until
    the team's keep hours pass and the reaper deletes the stopped room, and
    the room is used again once its image speaks. The brain's own images are not
    asked. `RoomContract` never exceeds the sandbox's `Version`, which a test
    reads from its source. The header guards compatibility, not trust: a room
    that lies about it gets only what its token already gives.
  - **Where it may come from.** sandboxd pulls only under its operator's
    `SANDBOXD_IMAGES`, so an operator decides whether own images run there.
    Daytona and E2B pull from whatever registry the reference names, in the
    team's own account; a tagless reference is a moving `latest`. E2B builds
    it as `openarity-sandbox-own-<hash12>`, and a room never falls back to
    another own template while a new reference builds.
  - **During a deploy** a brain from before reads `own` as lite, and one
    saving lite over an own team's row trips the table's pairing as a 500,
    not the 409 this brain maps it to; both pass once every brain is on it.
  sandboxd and Daytona start from `openarity-sandbox:sha-<the brain's commit>`
  (the image build passes it as `REVISION`, since its context has no `.git`),
  with `-standard` added for standard, or `:latest[-standard]` when the commit
  is unknown; `OPENARITY_SANDBOX_IMAGE` and `OPENARITY_SANDBOX_IMAGE_STANDARD`
  override them. The resolved reference is in the `Want` that `specHash`
  digests, so a change of image replaces the team's rooms with nothing more.
  E2B alone starts from a template in the team's account, so the brain builds
  the same image there as `openarity-sandbox[-standard]-<commit12>` (the
  keeper's `Templates`; lite's names are the ones from before the choice, so
  its templates still match), and a team names a template only to replace
  it, which keeps it on lite. A row per (team, sandbox
  key, name): a template lives in the account the key belongs to. A room's
  start waits for no build: while one runs the caller gets
  `sandbox.ErrPreparing` and tries again; the worker reads builds back every
  thirty seconds, fails one past thirty minutes, and a failed one is retried
  after ten minutes or at once on a save. The poll is a job of its own, not a
  reaper effect: the reaper's backlog means erasures owed, and a build is not
  one.
- **A session's workspace is stopped, not deleted, when its last run ends.**
  A room that sat idle for thirty minutes held its memory the whole time, and
  on a small sandboxd that refused the next conversation's room ("sandbox is
  busy"). So `Executor.finish` stops the room when no other run of the session
  is queued or running, the reaper stops one left running past the team's
  idle minutes (or `OPENARITY_SANDBOX_IDLE`), and a stopped room is deleted
  after the team's keep hours (24 by default). The next call resumes it with
  its files: `/workspace` is a volume on sandboxd, E2B pauses, Daytona stops.
  What follows:
  - **A waiting run does not hold the room.** A run waiting for a person may
    wait hours; its room is stopped meanwhile and resumed when it calls again.
    `IdleSessionOf` and `SessionIsIdle` leave `waiting` out on purpose.
  - **A call refused for want of room waits for room** (`room_waits`,
    `runtime/roomwait.go`). On staging, 12 runs in 30 days had a workspace
    call refused this way (29 refusals for a full sandbox, 11 for an
    unreachable sandboxd); each went on without its workspace, and 2 of the
    9 judged were not done or partly. Now a refusal `sandbox.Waitable` names
    (full, preparing, `ErrUnavailable`) makes nothing: the run is told to
    say it waits and stop, and parks with `waiting_for = 'sandbox'`. The
    sweep makes the room itself, a minute after the refusal and then after
    as long as the run has waited, at most two minutes apart (ten noticed a
    sandbox back, such as a laptop woken, up to ten minutes late; a try is one
    `Ensure` and no model turn), and queues the
    root once it is made, or at the first try after the wait is an hour old,
    so a try costs no
    model turn and a delegate's parent is not woken to hear it still
    waits. Only what nothing ran for waits: a command killed inside its room,
    sandboxd's own 503 (an image it cannot pull), a room that started and
    did not answer (`ErrNotReady`, whatever it wraps), a room lost mid-call,
    and a transport failure that is not one of no answer (a refused
    certificate) stay the call's error. A wait opens under the run's session
    lock and only while it runs, so a cancel or a person writing again
    cannot leave one open behind them; the model and the wait carry the
    refusal in a few words, and the provider's own, which can name an
    internal address, goes to the log. The sweep tries rooms after it has
    restarted queued runs, and starts tries for two minutes at most. A person writing again ends the wait, as it gives
    up their requests; a tree that ends cancels it. Command MCP servers in
    the sandbox do not wait yet: none met these in the same 30 days.
  - **A stop re-checks idleness under the owner's locks**, so a run that
    starts between the check and the stop is never left without its room.
  - **A resume refused for room (`ErrFull`) leaves the room stopped** and
    says so. A workspace found gone, refused, over its disk, or not answering
    after a resume is replaced, without its files, and the call that found it
    returns `sandbox.ErrReplaced`, so the model is told and does not work on
    as if the files were there. Failing every call until the keep hours end
    was the other choice; it keeps files nobody can reach and leaves the
    conversation without a workspace for up to 30 days.
  - **A deploy replaces every workspace.** The image is part of a room's
    spec hash and is named for the release's commit, so a new commit gives
    each conversation a new room, without its files, and the model is told.
    Leaving the image out of a workspace's hash would keep files across a
    deploy, at the price of rooms that run an old workspace server for as
    long as they are used; carrying `/workspace` across an upgrade is a
    follow-up, not this.
  - **A running workspace that does not answer is resumed once before it is
    replaced:** the provider may have stopped it without the row hearing (a
    mark that failed, a run's end cut short, sandboxd's disk watcher).
  - **The idle sweep lists rooms in no fixed order and skips busy sessions**,
    so rooms that cannot be stopped now never take every place in a sweep.
  - **Size is a team setting, and part of the room's hash.** A team chooses
    memory, CPUs and disk, all three or none; a change gives its sessions new
    rooms. sandboxd refuses a size past what its operator gives a workspace;
    Daytona takes whole GB, rounded up.
  - **E2B builds a template per size.** E2B fixes a sandbox's CPUs, memory
    and disk in its template, so a team with a size gets
    `openarity-sandbox-<commit12>-<c>c-<m>m-<d>d` built in its account
    beside the default, which its command servers keep using. The row
    carries the size (`e2b_templates.size`), so a room waiting for its
    release's template falls back only to an older one of the same size:
    never another size, which would hand a workspace the wrong memory. Disk
    is `minFreeDiskMb`, the free space E2B grows the filesystem to, best
    effort. Whether a size is allowed is the team's E2B plan's to say; a
    refusal is a failed build with E2B's reason, not a check here. The
    template's name and the row's size are both derived by one function,
    `sizeKey`, and the table checks the size's shape. A team that names
    its own template keeps that template's size: the team's is not used,
    so changing it replaces no room. Two teams that saved the same E2B key
    share an account, so they share a name per release and size; E2B adds
    the second team's build to the template of that name, from the same
    image at the same size, and each team's row follows its own build.
    Nothing deletes an older release's templates yet: each release adds one
    per size to the account, which a follow-up is to prune.
  - **sandboxd's disk is a soft cap.** Docker cannot cap a volume on every
    storage driver, so sandboxd measures volumes every 30 seconds and stops a
    room past its disk, and counts disk against `SANDBOXD_DISK_BUDGET`.
- **The scheduler is a seam because scheduling has no specification.** Auth is a
  port over OIDC, so authentik is swappable for Dex or Okta by changing one
  variable. River, Temporal, DBOS and Restate agree on no model at all, and an
  interface all four satisfy collapses to "run this function" — which discards
  the replay that was the reason to want Temporal. So the adapters are ours, on
  the `internal/gateway` pattern, and the heavy option is never mandatory: a
  2 GB host runs a ticker, a cluster runs what it already operates.
- **`MaxAttachment` is a constant, and not only for politeness.** `gcm.Seal`
  panics rather than erroring above `(2^32-2)*16` bytes, and an attachment is
  held whole in memory twice while it is sealed. A test asserts the constant
  stays under both ceilings, so raising it carelessly fails instead of
  crashing. Promoting it to configuration would need a validated ceiling.
- **The policy grants `update` on the attachment key path, and that is not
  redundant next to `create`.** Without it the loser of that race is refused by
  the policy (403) rather than by check-and-set (400), and cannot tell "somebody
  beat me" from "the policy is wrong". A root token returns 400 either way, so
  no test using a convenient credential can see this — the policy test builds
  its AppRole from the file that ships.
- **An attachment has no permission of its own.** It is reached through the
  session that holds it and uses that session's check — the same `visible` the
  message route uses. An `attachment:read` permission could be granted to a
  role without `session:read`, and then somebody who cannot open a private
  conversation could still read the file sent in it. Deriving the check makes
  that combination unrepresentable rather than merely unconfigured. The rule
  generalises: a permission for a child resource is a bug when the child is
  only reachable through its parent.
- **The read path serves the recorded type and nothing else.** `Content-Type`
  is `attachments.media_type` exactly, with `X-Content-Type-Options: nosniff`,
  never a type derived from the filename. Sniffing at write time is a claim;
  this is what makes it true. An SVG carrying a script sniffs as `text/plain`
  and is inert only while it is served as that.
- **`Content-Disposition: inline` is an allow list, and PDF is not on it.**
  Only `image/png`, `image/jpeg`, `image/gif`, `image/webp` and `text/plain`
  render in place, because each is inert as itself under nosniff. A same-origin
  PDF runs JavaScript in every major viewer, and a zip gains nothing from
  opening. Everything else downloads.
- **The brain proxies the bytes; there is no signed URL.** The object store
  holds ciphertext under a key it does not have, so a URL to it would serve
  something unreadable. Decryption happens in the process that already knows
  which team the caller was allowed to read, and the team comes from the
  session rather than from the object key — a string on a row.
- **A refusal has to do nothing, not merely answer nothing.** `visible` writes
  its 404 and returns; a handler that ignored its second return value would
  still answer 404, because the status is already committed and `WriteHeader`
  only fires once. The assertion that catches it is that the queries never ran.
  Status codes cannot detect work done after a refusal.
- **A write resolves the name it was given; it does not send the caller to a
  directory first.** `POST /teams/{id}/members` takes `user_id` or `subject`,
  because requiring the id would mean requiring `GET /users`, which needs
  `user:read` *somewhere* — a much larger authority than adding one person you
  can already name. The question to ask of any reference in a
  request body is what permission the caller needs to produce it.
- **Permissions are data; scopes are code.** Adding a permission, creating a
  role, or pointing a route at a different permission is rows, not a deploy —
  which is what lets an enterprise compose roles in a dashboard. Adding a
  *scope* is code, because each one is a different check.
  `internal/store/rbac.json` is the product's default catalogue, applied by
  `brain migrate up`: permissions are upserted and never deleted, only the
  roles named in the file are touched, and routes are replaced wholesale.
  `role_permissions.action` and `route_permissions.permission` are foreign keys
  onto `permissions`, so a typo is a rejected write rather than a grant that
  silently means nothing.
- **An adapter names attachments; it never fetches them.** `Parse` is pure and
  offline, so a payload that carries a file carries a `Ref` and the claimed
  filename, type and size — every one of them attacker-chosen, which is why
  they are spelled `Claimed`. Downloading needs a credential and a network
  call, so it happens afterwards through the optional `Fetcher` interface,
  after the handler has already resolved `Keys()`. Optional because a provider
  with no concept of an attachment has nothing to implement, and a stub
  returning `nil, nil` is indistinguishable from an empty file.
- **`FetchAttachment` is given the request, not only the ref.** The obvious
  signature takes a ref and a credential, which is enough for Slack — its refs
  are file ids you hand back to its API. It is not enough for a provider whose
  bytes arrive inside the delivery itself, where the ref means nothing without
  the body it came in. That only surfaced because `custom` ships: three
  adapters that all download from a server would have agreed on the narrower
  signature and been wrong together.
- **A ref is unique within a delivery, and the suite enforces it.**
  `FetchAttachment` is given a ref and nothing else, so two attachments sharing
  one means the second resolves to the first one's bytes and is stored under
  the second one's filename and media type. That ingest returns success and
  nothing downstream can tell. Both halves were individually correct — `Parse`
  produced valid refs, `FetchAttachment` resolved one it was handed — so the
  contract between them had to be written down before anything could check it.
  In `custom` the collision has two routes: two equal ids, and an id equal to
  another attachment's `#<index>` fallback, so the check is on the computed ref
  rather than on the id.
- **Attachments are fetched inline, and the ack window is what sizes the
  budget.** Two seconds for a delivery and one for a file, because Slack allows
  three to answer a webhook — not because that is what a download needs. Inline
  is then safe by construction: it cannot blow an ack. A file that does not fit
  is dropped with a log line, and that line is the trigger for building the
  queue rather than for raising the constant. Ack-first is the better design
  and needs a durable queue; building one to store a photo is the wrong order.
- **A failed fetch loses the file; a failed row loses the request.** A file
  that 404s would 404 on every retry, so the message is stored without it and
  the provider gets a 200. A row that will not write happens *after* the bytes
  reached the bucket, so it is a 500 — a 200 there leaves an object nothing
  names and a message nobody has.
- **`InsertMessage` returns an id and `ErrNoRows` means replay.** Attachments
  hang off a message id, and the obvious way to always get one back —
  `ON CONFLICT DO UPDATE SET external_id = EXCLUDED.external_id` — writes a new
  row version even when nothing changed: 200 replays of one row took the heap
  from 8 kB to 16 kB on 18.6. Replays are the hot case on a webhook. `DO
  NOTHING ... RETURNING id` gives the id when there is work and nothing when
  there is not, which is exactly the question the caller is asking.
- **The object key is a fresh id, never a hash of the content.** Content
  addressing would let identical files share an object, which is what
  `CountObjectReferences` anticipates — but it also tells anyone who can
  list the bucket that two teams hold the same file, and lets them confirm a
  guessed file is present by hashing it. That is the property the encryption
  exists to remove.
- **A filename is cleaned where the sender is not trusted, which is always.**
  Directory components are stripped, control characters become spaces, and the
  result is clipped to the 512 the column allows. The name is only ever echoed
  in a `Content-Disposition`, but a value that still looks like a path invites
  the first caller that joins it onto one.
- **A channel adapter receives values, never capabilities.** It gets a
  `gateway.WebhookRequest` rather than the `*http.Request`, `Credentials`
  rather than `secrets.Store`, and a `ReceivedAt` rather than the clock. So it
  cannot hijack the connection, read another channel's signing secret, or be
  untestable. Adapters are the code most likely to be wrong and least likely to
  be reviewed closely, and they sit on a public unauthenticated URL — what is
  left after taking the authority away is a function from bytes to structs,
  which can be tested exhaustively without being trusted. `Keys()` is the
  mechanism: the adapter declares which secrets it needs and the handler
  fetches them, scoped to the channel in the URL. See
  `internal/gateway/AGENTS.md`.
- **A channel has sessions; a session has messages.** A session is one
  conversation, and the adapter chooses what that means through `Session.Ref` —
  a provider gives you identity, never episode. It belongs to a *team* rather
  than to a channel, because a channel is only one way a session starts and
  because a workspace or a sandbox will hang off it. `sessions` carries `status`
  and `last_message_at`. A person's message on a channel, the dashboard's
  included, bumps `last_message_at`; an agent's post does not. The lists and
  their cursor order by it. `status` is still only `open`, though the lists
  already filter on it: a Slack thread ends on its own, a direct message never
  does, and an idle sweep is the only thing that can tell them apart. The
  partial unique index is what lets that land as an UPDATE rather than a
  redesign. See `internal/gateway/AGENTS.md`.
- **A direct session belongs to one person; the check is a permission, not a
  role.** `group` and `thread` sessions are the team's, `direct` is its
  participant's, and `session:read_all` is what lets anyone else read one. The
  handler asks `Can` for that permission rather than testing for `"admin"`,
  because which role holds it is data in `rbac.json` — a role name in Go would
  put that mapping back into a deploy.

  The guard authorises reaching the route, and the handler decides which rows
  come back. Several handlers ask `Can(session:read_all)` for that: the
  session lists, a team's run history, a channel's 24-hour session count and
  the team summary. They filter in SQL, and the single-session read filters in
  Go, so both have to agree — which is why the mutation pass breaks each
  independently.
- **The reference adapter ships; it is not a fake.** `internal/gateway/custom`
  is a real generic webhook anyone can integrate against, and it runs the same
  `providertest` suite as every other adapter. A test double is written by the
  same person, at the same time, with the same misunderstandings as the thing
  it validates, so it agrees by construction — a second real implementation is
  what proves an abstraction rather than the code.
- **The guard wraps every route; it is never a per-route decorator.**
  `Router.Register` takes an `api.RouteGuard` and there is no way to mount a
  handler without it. A decorator can be forgotten, and a forgotten one is an
  open endpoint that passes every test written about its body. A protected
  route with no row in `route_permissions` panics at startup naming the route;
  rows for routes nothing serves fail `serve` with the same specificity.
- **`Can` for a team, `CanInAnyTeam` for a route with no team in it.** The
  second is strictly weaker — an admin of one team passes it — so a
  team-scoped route using it would turn one admin role into an admin role
  everywhere. This is now a property of the *scope* rather than of the calling
  package: `any_team` on a route with `{id}` in its path is refused by a test
  in `internal/store`.
- **`member` is not `team` with a permission everyone holds.** Belonging is a
  fact and cannot be revoked or forgotten; a grant is configuration and can be
  both. Collapsing them would make "a member who cannot open their own team"
  reachable by omitting one line from a role in a dashboard. `member` also
  costs no query — it reads memberships already on the request — and denies
  with 404 rather than 403, because a team you do not belong to should not be
  confirmed to exist.
- **A subject is not unique.** `users` is unique on `(issuer, subject)`, so
  anything keyed on subject alone can match more than one person and must
  answer rather than pick. With one provider configured it never fires, which
  is exactly why it has to be handled when it is written rather than when it
  happens.
- **`slog` from the stdlib.** No zap, no zerolog. Text with source locations in
  development because a terminal is the reader; JSON everywhere else because a
  log aggregator is. `AddSource` costs a stack walk per record, so development
  only.
- **`/healthz` and `/readyz` are not logged.** Kubernetes probes them every ten
  seconds on two listeners — roughly 17k lines a day that say nothing and bury
  everything else. The skip lives in the middleware, matches the path exactly,
  and must still let the response through untouched.
- **Liveness never checks a dependency; readiness always does.** `/healthz`
  answers 200 with Postgres on fire — failing it restarts every pod at once,
  which fixes nothing and adds a reconnect storm to the outage. `/readyz` pings
  the database and returns 503, which takes the pod out of the Service and
  restarts nothing. Both routes go on both listeners: `kubelet` probes the pod
  IP, so the loopback API listener is unreachable to it and the webhook copies
  are the ones Kubernetes actually uses.
- **pgx, sqlc and goose. No ORM.** Three tools, one job each, none hiding the
  database. The queue needs `FOR UPDATE SKIP LOCKED`, the runtime tables need
  `jsonb` operators, and graph RAG will need CTEs — all natural in SQL and all
  awkward through an ORM. sqlc's weakness is dynamic queries; write the two or
  three real shapes as named queries rather than reaching for a builder.
- **`pgxpool` is lazy.** `New` dials nothing — a stopped database, a wrong host
  and a wrong password all return a working pool and a nil error. `Ping` is the
  only proof, which is why `run` calls it before anything else starts.
- **Pool settings live in code, not the DSN.** `pool_max_conns` and friends in
  a connection string are silently overridden by `applyPoolDefaults`. One place
  decides, and it is greppable. pgx's own default derives `MaxConns` from
  `NumCPU`, so the same image would open 8 connections on one node and 64 on
  another.
- **Migrations are embedded and applied by the binary.** `brain migrate up`,
  never the `goose` CLI against a real database — the CLI reads files from
  disk while the binary carries its own copy, and the two drift silently. In
  Kubernetes it is an `initContainer` on the brain Deployment's pods
  (`deployment/k8s/deployment.yaml`), never a step inside `run`. Every replica
  runs it, and that is safe only because every step of it serialises on a
  Postgres advisory lock: goose's (`migrationLockID`, a session lock goose
  polls every 5 s for up to 5 minutes, so a second pod waits and then finds
  nothing to apply; a migration longer than that fails the waiting pods'
  init containers, which Kubernetes restarts), the RBAC catalogue
  load's (`rbacLockID`, held for its transaction) and DBOS's
  (`dbosMigrationLockID`, retried every 250 ms). A Job would have run it once,
  but it is a second object to order against the rollout, and an init
  container gives the property that matters for free: a pod cannot start
  serving against a schema it has not applied. The price is that a pod
  can wait on the lock, and that old pods keep serving the previous schema while
  a new one migrates, so a migration must be expand-then-contract. The
  worker (`deployment/k8s/worker.yaml`) has no init container on purpose: the
  schema has one owner.
- **The migration advisory lock is project-specific.** goose's `DefaultLockID`
  is crc32 of the string `"goose"` and is therefore shared by every goose user;
  Postgres advisory locks are scoped per database, not per schema. Ours is
  crc32 of `"openarity"`. Locking is also off unless `WithSessionLocker` is
  passed — the default is no lock at all.
- **The rules a harness is held to live below `internal/api`.** An agent's
  spec and validation, its row and grants, and a skill's write are in
  `internal/harness`; a proposed change to them (its kinds, checks, apply and
  revert) is in `internal/proposals`. The agent, skill, blueprint and
  improvement routes are handlers over them, and the improver, a background
  job, imports them without importing a route (#277). Before, the improver
  reached the rules through three handler packages, so a handler change
  could break a job that serves no request.
- **The judge and the improver read a tool's result by both its ends.** A
  run's evidence shows each result, and each tool error, as its first and
  last 200 characters (`resultChars`), since a long command's error is in
  its last lines. A Bash result reads by how the command ended: `Bash timed
  out` when it begins with workroom's `TimedOutNote` (it also ends with an
  exit line, so this is read first); `Bash returned (output cut)` when the
  stored output lost its tail (`truncated`, past the 64 KiB an event keeps),
  as its exit line went with it; `Bash failed (exit N)` when its whole last
  line is workroom's `ExitLine`. The runtime writes both markers and the
  improver reads them through `workroom`, and a test reads back every exit
  and timeout `execText` writes, so neither side can change them alone. A
  command whose own last line is exactly `exit code N` reads as failed; that
  is accepted. A pipe still hides a failure, as its status is its last
  command's: Bash's description says to use `set -o pipefail` or
  `${PIPESTATUS[0]}` when the status matters. It is not turned on for every
  command, as `grep` finding nothing and `head` closing a pipe early would
  read as failures.
- **A blueprint writes through the domain packages' own code, in one
  transaction.** `internal/api/blueprints` turns each item into the request
  its own API takes and runs `harness.Validate`, `mcpservers.Parse` and
  `skill.Assemble` on it, then writes with `harness.Regrant` and
  `harness.Create`/`Replace`, so a rule changed in one place holds for both.
  Its routes are member-wide and the apply handler checks `tool:write`,
  `skill:write` and `agent:write` for what the plan writes: one permission on
  the route would either let a blueprint write what its holder could not, or
  refuse one that writes only what they can. Apply plans again and refuses
  (409, with the new plan) unless the plan's digest is the one the caller was
  shown, so nobody applies a plan they did not see. Only changed items are
  written, so a second apply leaves no outbox row and no `updated_at` moved.
- **The builder proposes; only a person applies.** A builder run is the
  team's built-in builder (`runs.builder`), never also the hub, and its tools
  are `graph`, `team`, `find_mcp_servers`, `list_mcp_tools`, `propose` and the
  web tools: no write, delegate, MCP tool call or skill, so text it reads can
  change what it proposes but never the team. A person reads every proposal,
  so the web is worth its injection risk here; the card names each new host.
- **The builder is an agent on the dashboard channel.** Every message has
  its channel, so a conversation with the builder is a dashboard conversation
  (`sessions.builder`) and its runs are started by its messages, like any
  other; `POST /runs` refuses `builder`. Who answers is fixed when the
  conversation starts. The builder is the one agent a person talks to
  directly; every other agent is reached through the hub. Builder sessions
  made before had no channel and moved onto their team's dashboard channel;
  the rollback leaves them there, since they may by then hold messages.
- **`list_mcp_tools` sends a secret only where the team already does.** It
  discovers a server that need not be the team's, so a reference is sent only
  when the team has a server at that exact URL with that exact secret.
  Otherwise a page the builder read could name a host and a team secret, and
  the brain would carry the token there itself.
- **A run a person is waiting on streams; a delegated one does not.** The
  builder and every top-level run take a second runner whose loops stream
  (each loop's streaming variant), and the recorder gathers the deltas into
  `text` events, written at 512 bytes, every 250 ms, and before any other
  event, so the text and the call it led to stay in order and a reply is tens
  of rows, not thousands. What someone hears at their computer is written
  sooner (below). Postgres is the bus because the worker and the API
  are separate processes; the SSE route already polls it. A delegated run's
  writing is its parent's to report.
- **Signing in to an MCP server is the brain's, never the SDK's.** The agent
  loop authorises nothing, and OAuth is all state it lacks: secrets, a
  callback a browser is sent to, a person, a lock across workers. Discovery
  (`internal/discovery/oauth.go`) follows the MCP authorization spec with the
  go-sdk's `oauthex` and `auth.GetAuthServerMetadata`, and `x/oauth2` for the
  code exchange; the SDK's `AuthorizationCodeHandler` is not used, because it
  blocks on a browser a worker does not have. Measured against Gmail's server
  rather than assumed: it answers `initialize` with 200 before any sign-in, so
  no 401 is not "no sign-in" and the well-known paths are tried regardless;
  its metadata names `https://accounts.google.com/` with a slash, trimmed
  before the lookup; and it lists every Gmail scope, full mailbox access
  included, so scopes set on the server win over the discovered ones. A
  refresh is a form of its own because `x/oauth2` cannot name the `resource`
  on one, and only `invalid_grant` means signing in again: an authority's bad
  minute must not sign a team out of its servers.
- **A sender let in as someone new is a user of their own, not a role.**
  Approving names a member, or makes a channel user: issuer
  `openarity:channel`, subject `<channel>:<ref>`, which no token is ever
  issued for, added to the team with the role given. A role alone would make
  every guest one identity: one schedule cap, one sign-in, nobody removable
  alone, and `runs.user_id` meaning nothing for them. Moving a sender off a
  channel user, or removing it, deletes that user when it was their last
  sender, in the same transaction, since a user nobody can log in as and no
  sender speaks as is a member that can do nothing. It is a second statement,
  not a CTE: deleting the user cascades into the very binding the statement
  rewrites.
- **A channel user's last sender moved to someone carries them whole.**
  Deleting a user cascades into every message they sent, so a move used to
  erase what they said from every conversation; on 2026-12-07 a move was
  refused only because the hub's notices answered those messages. Now the
  move hands everything that names them to the new user first, in the same
  transaction (`CarryUser`: messages, conversations, runs, schedules and
  watchers, memories, ratings, and who decided what), then deletes the
  emptied user. `TestEveryForeignKeyToUsersIsCarried` holds the list to the
  schema. A schedule or watcher named as one the new user has refuses the
  move with 409, naming the user and each name, rather than rename
  someone's quietly; a run both rated keeps the new user's rating.

  Locks go in one order in every path that takes more than one: the
  channel, its team, the users, then the rows that name them. The order,
  and each path's place in it, is written once, in `store/members.go`.
  Why a bind locks the holder and the new user before the binding is
  written: writing it shares the new user's row through its foreign key,
  and a lock taken after would let two moves into one user each share it,
  then each wait on the other to upgrade. A path that already holds a row a
  bind waits on (a schedule's or watcher's, from a fire's claim or a
  take-over) only tries for the user (`SKIP LOCKED`) and lets go: a fire is
  put off a minute, uncounted; a watcher holds what it had, as for a busy
  run; a take-over and run-now are a 409 "try again". A message whose
  sender's user went meanwhile is `ErrSenderGone`: `Receive` resolves the
  sender and delivers again once itself, as some platforms never redeliver
  (a Slack tap is sent once), and a second move in a row is left to the
  platform's retry; the dashboard answers 401. An answer whose person went
  is a 401 too. A path that holds a run's user follows the run through two
  moves (`holds.Tries`) and then fails, rather than chase someone moving
  one sender back and forth. Each try is made under a savepoint, so a try
  that held the wrong user lets go of it before the next, and no user is
  kept out of id order while another is waited for. The holder is locked
  only when there is one, and a new user deleted while the move waits is `ErrGone`, the 409 of a binding that
  changed.

  The pairs tested: bind and bind; a removal with a bind, an unbind and a
  channel's delete; a channel's delete with a bind and an unbind; a memory
  write with a removal; a role change with a memory write; a name and role
  change with a removal; a delivery, a fire, a page watcher, a webhook
  watcher, a run's finish (with a follow-up, and cancelled), a delegate's
  finish, a parent's delegates reaped, a cancel, a park, a steer taken, a question expired, a wait for a room ended,
  an agent's hand-over decided, delivered (to a new run, and steering a run
  at work) and a chain stopped, an
  answer (by the run's person, and by another), a take-over and a memory
  request's finish (the real `Sorter.Finish`, carried and deleted, and a
  request moved between its read and its claim) each with a bind. In the
  delivery, trigger, own-answer and take-over tests the bind is simulated,
  as its lock on the user and then a write to the row the other path
  holds; the rest use the real `CarryUser`, with the run, the schedule or
  the messages carried first where that order is the one that would
  deadlock, since its statement promises no order among the tables it
  rewrites. Each of those was seen to deadlock without its hold. A role
  change with a bind, and a memory write with a bind, an unbind or a
  channel's delete, follow the order and are not tested.

  A schedule or watcher the new user makes meanwhile, or a message the old
  one sends, waits too, as its foreign key shares the row: a name checked
  stays checked, and nothing said is deleted with the user. A rename or
  restore of the new user's schedule takes no such lock, so a name's unique
  key refusing the carry is answered as the same 409. Approving as someone
  new locks the sender's own channel user when it exists; one made by
  another approval between the lock and the insert is found by the
  insert's conflict, and nothing of theirs is carried. The permission
  questions the store asks the handler (`MayReadAll`, `MayGrant`) use a
  second connection while the transaction holds its locks: they read roles,
  which none of those locks hold. So a move asking holds two of the pool's
  ten connections for a moment; ten moves asking at the same instant would
  each hold one and wait for a second until their requests' deadlines.
  Moves are an admin's clicks, so that is accepted rather than threading
  the transaction through the authorizer.

  Since the new user can then read the old one's direct conversations,
  memories and memory requests, only a caller who reads every conversation
  already (`session:read_all`, which admins have) may move a sender whose
  user has any: anyone else gets 403, moving it to themselves included, as
  nobody proves to be the person behind a WhatsApp number by approving it.
  The store decides that in the transaction (`ErrPrivateHistory`), and asks
  the handler whether the caller may read all only then. Approving a
  sender as someone new asks nothing of it: the old user spoke through
  that sender last, so their history stays with whoever speaks through it.
  It does ask, in the transaction, whether the caller may grant the role
  the sender's own user still has in the team, as that role is kept
  (`ErrRoleNotCovered`).

  Carried with the history is what the old user could do: their schedules
  and watchers run as the new user, with the new user's role, and approvals
  their runs asked for are the new user's to decide. That is the point, one
  person with one history, and the approver who moved the sender covered
  the new user's role already: everything the sender says from then on is
  said with it.

  Removing a sender, or the member, keeps a channel user anything names
  (what they said, their conversations, runs, schedules and watchers, or
  ratings), and deletes the rest; what carries only who decided something
  is blanked with them. What they asked the team to remember about
  themselves is not history that keeps them: it goes with them, as their
  memories do and as a removed member's requests do (#379); what they
  asked it to remember for the team stays. Ratings a carry
  leaves, of runs the new user rated too, are dropped, so they keep nobody.
  `messages` has no index on its user; the check reads it per user settled,
  which is rare, and an index waits until it shows. So the conversations
  they were in still read as they were; deleting them would cascade into
  every message. Kept with no sender, they leave their teams with what the
  teams remember about them and what they asked them to remember
  (`DropLostChannelMember`):
  nobody speaks as them, so they hold no role, count as no admin, and their
  schedules and watchers pause at the next fire, as their maker may not
  start runs. Such users accumulate, one row and their messages each, as
  long as the conversations they were in are kept. Deleting a channel
  takes its senders, so its channel users are settled the same way in the
  same transaction; those left speaking as nobody by channels deleted before
  are settled by `20261227090000_settle_senderless_channel_users`, by a copy
  of the rule as it stood then. `TestTheKeepRuleNamesEveryHistoryADeleteWouldTake`
  holds the rule to the schema: a foreign key to users whose delete would
  take the row must be in it, or say why not. Their sender coming back
  and approved as someone new finds them again, with their history, the
  role and name given; approved onto a member instead, it does not merge
  them, as nothing then says the two are one: approve it as someone new,
  then move it.
- **A role changes in place, and the last admin keeps theirs.** `PATCH
  /teams/{id}/members/{userID}` locks the team's row before it counts the
  admins, so two admins demoting each other at once leave one, not none. A
  rename comes before the role, so the user is locked before the
  membership, as every path takes them. The transaction lives in
  `cmd/brain`, as `StartRun` does, with its errors in `internal/api/teams`.
- **Every run is told the date and time, in its message.** A model otherwise
  takes its training cutoff for today, and reads a date already past as one
  still to come. A run's first message starts `Now: <weekday, date, hh:mm>
  UTC.`, a delegate's brief too. Never the system prompt: every system block
  is cacheable, and a block that changed with the day would end the cached
  prefix there, so the conversation after it would miss. In the message, each
  turn keeps the time it was asked, which is also the truth. The message is
  pinned (`agent.Message.Pinned`), so a compaction that folds the turn sends
  it again after the summary: otherwise the only date left in view would be
  the conversation's first message, days old. It is the time the turn began;
  an agent that must count minutes needs a tool, not this line. UTC until a
  team has a timezone.
- **Thinking is recorded apart from talking.** What the SDK reports as
  reasoning, the model's own and a loop's plan or critique, is gathered into
  `reasoning` events the same way, and a switch between the two flushes, so
  no row holds both. Each row keeps its `step`, which is what names its
  message on the session stream (`<run_id>:<step>:text`). Splitting on the
  pattern instead would teach the stream every loop; splitting on what the
  provider labels keeps it in the SDK, where each provider's field names
  already are. The reasoning itself stays in the transcript through the SDK's
  store, and goes back to the model that wrote it: DeepSeek refuses a request
  with tools whose history leaves it out.
- **A chat is told the calls, not what the model wrote on the way to one.**
  A channel sending each step sends "Using `<tool>`…" and "Asking
  `<agent>`…", then the answer, never the text a step wrote before its call.
  That text streams before the model decides to call, so nothing can mark it
  as it arrives, and it is as often a note to itself ("Grants are empty; try
  listing root.") as words to the person. It is still the step's `text`
  event, so the trace and the session stream show it. A run that waits for
  approval says what it wants in its turn's last text, with no call after
  it, so that is its output and reaches the chat as the reply.
- **A channel run is told the word its channel answers to.** The trigger
  word decides whether a message is answered, but the message reaches the
  run as written, so a model read "@Fduv can you explain this?" as asking
  someone else. The run's first message, not the system prompt, says "In
  this chat you are called @Fduv", so the system blocks stay cacheable. The
  word stays in the text: stripping it would change what the person wrote,
  and what the session shows. A bot's own handle on Slack or Telegram is not
  told yet; the run does not hold it.
- **An MCP secret is written whole, and never read back.** `PUT
  /teams/{id}/mcp-secrets/{name}` takes every key of the secret and writes
  them with one `PutAll`: an OpenBao write replaces the keys a path held, so
  keys written one at a time would leave only the last. The values reach the
  secret store and nothing else; no route returns or reports them, so the
  dashboard can say a token is set only because a server names one.
- **An apply discovers what it wrote, after it commits.** Each created or
  changed server is asked for its tools through the MCP servers' own
  `Refresher`, four at a time, on a context the caller cannot cancel. A
  failure is recorded on the server and reported in `discovered`; it never
  undoes the apply, which is already the team's. `propose`
  plans without permissions and records the blueprint with that plan; reading
  an open proposal plans it again as the reader, and applying it is the
  blueprint apply as the caller, with the proposal marked applied in the same
  transaction so it is applied once. A newer proposal supersedes the session's
  open one in the same transaction (a partial unique index keeps one open);
  one statement cannot do both, since its insert is checked against the row
  before the update. Proposals follow their session's visibility.
- **A run opens with a line before its work.** #335 asked for an opening line
  only in reply's tool description, and on staging 3 of 148 multi-step runs
  in a week called reply at all: a person heard nothing until the answer or
  the 3-minute nudge. Two pieces now. The system prompt of a root that holds
  reply asks for it as the first call (`openingLine`), a static block that
  is no cache breakpoint of its own, as instructions, skills, discovery and
  memory take all four. And the quiet nudge's machinery notes a root as its
  first step starts (`openingNote`). The step event reaches the recorder
  as the step's request is being built, so the note rides that request or,
  when it has left, the one after its first tool calls: the earliest the
  brain can speak to the model either way. It is worded "if this takes
  more than one step and you have not yet", as the brain cannot know
  whether step 1 already replied or was the whole task; waiting for step 2
  to know would land it after a step that may be a long one. The executor
  adds both, from the one decision of whether a root's tree listens, so a
  run told to open is the run reminded to. A resumed root keeps the line,
  so its system prompt and cached prefix match the run it resumes; its
  transcript already holds its opening, and it is not reminded. Only a run a message started opens,
  not one resumed (its person heard the question or approval), and the
  opening starts the quiet stretch, so the 3-minute nudge counts from it.
  Same scope as the nudge: the dashboard too, not a channel in events mode.
  Sending the model's own text written beside its first tool call was turned
  down: models often write none, and when they do it is as often a note to
  themselves. The step-1 note (`openingNote`) was later removed: see the
  entry below.
- **The brain sends the opening line itself.**
  - *Why.* The step-1 note above reached a staging run on 11 Dec after its
    first tool calls; the model called `remember` and `run_code`, delegated,
    and never said a line. A prompt line and a note can only ask.
  - *What.* A root a person's message started makes one request of its own
    beside its loop once the loop has started (`aside.open`, `opening.go`):
    no tools, the agent's `max_tokens` (a model that reasons spends some
    before it writes, and the run's budget must have room for them), 15 s, from the task and the conversation's last six
    messages, asking for one line worded as a plan ("I'll start by…"), as
    the loop may change it. The line is clipped to one line of 300 bytes,
    said and posted as reply says it under the call `opening`, and is the
    tree's first reply, so the quiet stretch starts from it; side answers'
    count (`CountRunAsides`) leaves it out. The loop is noted the line as
    sent, and reply answers the model's first reply from the step the line
    was posted in with "not sent" (`openNotSent`), uncounted, as that step
    runs beside the opening and the system prompt still asks it to open.
    One with `hand_to` is always sent: the opening asked nobody anything.
    One that only writes "@Raj" is not told apart from an opening that greets
    whoever asked, so it is answered as one, and the note says to send again
    what asks someone something.
    Both checks run under the tree's saying lock, with the count and the
    said event's write (`recordIf`), not across the post, so a slow post
    still holds up no other reply: the opening goes only to a tree that has
    said nothing, and the model's reply is bounced from the opening's said
    event on, so the two are never both said. The step-1 note is
    gone; the system line stays, for when the request fails.
  - *When none.* A tree that has said anything, in the store (read before
    the request and again under the saying lock) or in this execution (the
    quiet book's `heard`); a run wrapping up or short of budget; a failed,
    cut or empty answer; a run that ends first, whose request is cancelled.
    Scope is the nudge's, plus side answers on, which `cmd/brain` always
    wires (`WithAsides`); a client factory that fails turns both off.
  - *Cost.* One short request for every run a message starts, "hi" too: the
    brain cannot know a task's length before it starts, and a one-step
    answer reaches its person a few seconds after the line.
  - *Left open.* A run cancelled between the opening's said event and its
    post keeps the event, counted, with nothing posted; and a model reply
    bounced while the opening's post was under way stays bounced if that
    post then fails, as any failed post leaves its reply unsent. Forcing the first
    call to be reply was turned down: the API's tool choice is refused while
    a model thinks.

- **A run waiting for a slot says so, and teams take turns.**
  - *Why.* On staging, 12 Dec at 11:33 IST, a person's message waited about
    5 minutes in the run queue behind four long runs of another team, and
    nothing said so: the opening line goes out only once a run starts. A
    worker runs 4 root runs (`runsPerWorker`), and the queue was first come,
    first served.
  - *Order.* A new root run is enqueued at priority 1 plus its team's other
    root runs queued or running (`QueuePlace`; one waiting on a person holds
    no slot), so a team with nothing going is taken before another team's
    fifth. The load counts at most 8 (`maxTeamLoad`): priority never ages,
    so past the cap a busy team's runs tie and go oldest first rather than
    sinking for good. The cap bounds the rank, not the wait: a steady stream
    from lighter teams still goes first, and aging would need a job that
    re-ranks the queue. A resume (attempt > 0) has 0: it holds work already
    started, and goes first. A run the sweep enqueues again at attempt 0
    keeps the priority of its first enqueue if DBOS has it, as DBOS's enqueue
    is `ON CONFLICT` and never changes a priority. DBOS v1.2.0 takes a queue
    `ORDER BY priority, created_at` whether or not priority is enabled, and
    0 is what every run had before; the queue is registered
    `WithPriorityEnabled()` all the same, which DBOS stores and does not read.
    A test pins the order on DBOS itself. A place that cannot be read puts
    the run at 1, with a warning: fairness is not a reason to refuse it.
  - *The line.* Enqueuing the first attempt of a run a person's message
    started on a channel also queues its check (`openarity.runtime.queued`,
    a queue of its own) with a 5 s delay, which waits in the database and
    holds no slot; a durable sleep in a workflow would hold one of its
    queue's slots for the 5 s. Other runs (schedules, the dashboard, the API)
    queue none. If the run is still in the run queue then, its check counts
    the runs DBOS takes before it (lower priority, or equal and older; the
    backlog, read once per check) and writes a reply of kind `queued`:
    "You're in line behind N runs. I'll start as soon as a slot frees.", or
    "You're next in line…". Only while the run is still queued, once
    (`replies_one_queued_per_run`), in reply to its message, and kicked
    under its own workflow (`reply:<run>:queued`): under the run's, the
    answer's kick after it would be a repeat and wait for the sweep. The
    line that fails to send is given up, never resent: a resend would hold
    the conversation's later replies for its wait, so a failed line holds
    them only while it is being sent. Like any reply, one its sender never
    finished with (a crash, a failed mark, a send past the lease) is taken
    again when its lease runs out.
    The check that writes it is retried up to 3 times, a second apart and
    doubling; a check not queued at all loses its line, never the run.
    The line is not a `said` event, so it is not one of the tree's replies
    and the opening line still follows. The count, never a guess at the
    wait. The retention job prunes the checks with the rest of its batches.
  - *Which runs.* Only a run that a person's message started, on a channel
    that can be posted to, whatever its `reply_mode`: a line about a wait is
    as welcome to a channel that sees only the answer. A follow-up run (one
    started for messages the run before it never read) has no message of its
    own to answer, so it says nothing of a queue.
  - *Turned down.* A DBOS queue partition per team: each team gets its own 4,
    so five teams could run 20 at once on a box already short of disk. More
    slots alone: capacity, not fairness, though worth adding when the box
    allows. The line from the minute sweep: too slow. A line always, at once:
    noise for a run that starts a second later. A notice in the `notices`
    outbox: that is a stranger's, addressed by sender; this is the run's.

- **An answer at someone's computer waits for no clock.** On the team's app a
  person hears an answer as it is written, and later works by it, so each of
  the brain's own waits is one of theirs: the run queue read once a second,
  text gathered for 250 ms, the stream read every 500 ms, a stop found by the
  next heartbeat, up to 15 s later.
  - *The queue.* `LiveQueue` is read ten times a second and has 16 slots a
    worker that nothing else holds. In the run queue such a run would wait
    behind schedules and long jobs, and this channel posts nothing, so no line
    could say so. 16 and not 4: a slot mostly waits for a model, or for its
    person. The rooms a box holds are sandboxd's to limit, by its own budget.
    A run's place in it is counted as in the run queue, and every attempt goes
    there. DBOS keeps its queues in the database and a worker reads all of
    them, so an older build takes from this one too once a worker of this one
    has registered it: a deploy or a rollback leaves nothing behind in it.
  - *The text.* Its first word is written as it comes, and then each line or
    sentence as it ends. Thoughts and half sentences are gathered as before.
    That is a row for each piece that ends a line or a sentence, the full stops
    of an address as well. A hundred such answers at once, tried with an earlier
    build, cost the database less than one core.
  - *The stream.* It is read every 50 ms while an answer is written. Whether
    the device is still linked, and the answer still being written, is asked
    every 500 ms as before, and once more when a run ends.
  - *A stop.* Every run of such a tree looks for one every second between two
    heartbeats, and for the end of the run it works for: a delegate in the
    background ends with its root.
  - *Which runs.* Those of a chat on a `device` channel, by `live` in
    `QueuePlace` and `ClaimRun`, but for what a schedule or a watcher began
    (`run_fired`): nobody waits for that.
  - *Turned down.* `LISTEN`/`NOTIFY` for the stream: a connection held for each
    open answer, and a tenth of a second at most to gain. All of it for every
    channel: what is posted when it is finished gains nothing by it.

- **An agent works a person's computer by lines of its answer, and looks with a
  tool.** On the team's app a run may work the app in front of its person, where
  they let agents do that (`runs.device_id`, `runtime/computer.go`).
  - *Steps are lines.* A tool call is known once the whole answer is written, a
    line as it ends, so the first step is done while the rest is still to come.
    It is an event of its own (`device`), in order with the words, and never in
    the words that are read out.
  - *A step starts with a mark,* made from the chat's id: `k3x9>`. A mail or a
    page an agent reads out may say "press Delete", and nobody who wrote it knew
    the mark. Letters and digits in turn, as `div>` stands in every page. One for
    a chat and not for a computer: a person's computers share a chat, and an
    agent would write the other's from its own transcript.
  - *Each event names its computer,* as all of them follow the same chat. Only
    that one can answer the run's look (`AnswerLook`). A look has a name of its
    own, as some providers give every call the same id.
  - *The brain checks no step.* It cannot see what a button does. What waits for a
    yes is the app's to know (`apps/device/internal/act/rules.go`), and the API
    says what it has to ask about.
  - *The leave is for the run its words begin.* The app gives it with each thing
    said, and holds to it, as it does the steps. A run at work that is told
    something with no leave, or from another computer, is told that too.
  - *The look waits inside the run,* and reads its answer every 50 ms. To park
    the run, as `ask` does, takes a turn in the queue and a resume for each
    look, about a second.
  - *A stream begins where its app is* (`after`), also when it is for new words.
    An app hears one chat on several streams, and one may have lost its
    connection with nobody told, while the next brings what came after: a step
    would be done before the one it counts on. Begun after the last event heard
    on any of them, what has a higher number than all before is new, with nothing
    before it still to come.
  - *Words that answer a question say so* (`answers`). For any others the app does
    nothing more until the run has read them, as they may be a "no, wait".
  - *What the app tells an agent by itself is a `notice`.* An agent may end with
    no look, and promise what was not done. The app tells it so in the chat, where
    its person reads it too, and it stands there as their message. As their words
    it could be the answer to a question, or give up a request that waits for them.
  - *Whose question it was goes with their words* (`with`). Two agents may be at
    work at one computer, and "make it Saturday" calls neither.
  - *What a window says is in one place,* `looks`, and a trigger on `runs`
    deletes it as the run ends, whoever ends it, but for the last three windows:
    what a person says next is often about one of them ("now draw it there"). A
    job deletes those once the run is over for ten minutes, and signing the
    computer out at once. A window goes by the line with its app and its title
    (`window_of`), as the app may write a note before that. A transcript and an event hold
    a reference (`screen:`). The newest is filled in for each request, between
    two lines with a name that nobody who wrote on it knows, and an older one
    reads "an earlier look": an agent would press by its numbers. A compaction's
    summary is kept, so its request has none (`agent.IsSummaryCall`).
  - *A picture of it is a second reference* (`picture:`) to the same row, where an
    app tells no names or the agent asks for one (`look` with `picture`). It goes
    the same way: the newest, and the last of each of two windows before it, as
    a later look without one says nothing of how it looked. It is bytes in the
    row and no object: it is deleted with the row, and an object's delete may
    come late. A model's provider may not take pictures. Then the request goes without
    (`resolving`), and the agent is told to say so and to guess nothing.
  - *Pictures of before are asked for by their time* (`look` with `at`, or `from`
    and `to`). A device that watches its own screen tells times at which something
    came or went (22:08:21.4), and has the pictures. The brain hands a time back as
    it was told and reads nothing into it, so it needs to know neither the
    device's system nor its time zone. No video goes anywhere: these are single
    JPEGs, six at most, in the look's row and with a reference each (`moment:`).
    They are in a request until the next look, and deleted as the run ends. To
    look back is no step: after a second time in a row the agent is told to act.
  - *A schedule on a device is begun by that device* (`triggers/device.go`). Only it
    knows whether it is asleep, or its person is in the middle of something, so it
    keeps the time and says that it came. What the times are is worked out here:
    it is told the next one, and needs no calendar, whatever system it has. A time
    begins one run, however often it is said, and the minute tick leaves such a
    schedule alone until its time is a day old. Then it is missed. Turned down:
    the brain begins it and the device waits for it, as one that slept would find
    a run that gave up long ago.
  - *A worker that stops* leaves steps its transcript does not have, in the
    answer it was writing. The run taken up again is told of them, and to look:
    written once more they would be done twice.
  - *The plain loop,* whatever the agent's pattern is. Reflection writes its
    answer again, and ReWOO plans before it has seen what a step brought.
  - *Not tried again by the improver,* as what the windows said is gone.
  - *Turned down.* A tool for each step: slower by the length of the answer. The
    window in the transcript: it would be kept with the chat for good. Leave for
    each agent on the dashboard: the person gives it, on their computer, and an
    admin's switch can come when one asks for it.

- **A message goes to the run doing the work.** On staging on 11 Dec a
  person's messages waited behind a delegate for up to 14 minutes: a steer
  went to the root's transcript, and the root makes no request while it is
  inside a delegate call. The `SteerTree` query now leaves it for the run
  found going down from the root while a run has exactly one running child:
  the deepest delegate at work, or the parent of delegates running side by
  side, which reads it once they have all reported (the newest of them got it
  until delegates ran together, which made that one a random pick); the root
  when none runs. One statement, so the channel inbox and the API take the
  same choice. Delegates holding reply are told in their system prompt how
  such a message reaches them and that one meant for their parent goes in
  their report. By default a delegate does not continue for a steer that
  arrives after its last request (`SteerContinuations` is 0 unless the agent
  sets it, and is raised only for a channel-answering root), so a steer it
  never read is handed up (`HandSteersUp`) however it ends: its finish, or its
  cancel, hands its own and its subtree's to its parent; a root's finish takes
  its delegates' before its leftovers are carried on; and a reap hands the
  reaped runs' (only theirs: a waiting child left keeps its own) to the
  parent, or past it once it has ended.

  A cancelled root drops its tree's steers sent up to
  `cancel_requested_at`, its own too, and ends the messages behind them as
  read by it, before its finished event: it answers nothing, and the next
  run on its transcript, which shares its key, must not read
  or be credited with them. What arrives after the cancel was asked for,
  while the worker is still stopping the run, still goes to the tree (one
  writer per transcript, so no second run starts beside it) and is carried
  on to a follow-up run once the cancelled one has ended: "cancel, then do
  this instead" is answered. Rejected: skipping a cancel-requested run in
  `ActiveSessionRun`, which would start a second run writing the session's
  transcript while the first still saves its last turn. A run asked to
  cancel takes no more steers (`TakeSteersUnlessCancelled`, which the
  runtime's store wrapper calls in place of the SDK store's `TakeSteers`),
  so its loop, still running until a heartbeat sees the cancel, cannot
  read and so swallow a message sent after it. The take reads the whole
  chain of runs above it, since a delegate can be cancelled by itself
  while its own delegates work. Side answers stop too (`UnreadSteers` and
  `AnnotateSteers` refuse a flagged root), so the run after the cancel is
  the one that answers. A flagged run that ends as succeeded or failed
  before a heartbeat sees the flag is not settled as cancelled: its
  leftovers, from before the flag as well, are carried on as any finished
  run's are. A root cancelled at once by `RequestRunCancel` (queued or
  waiting) has no worker to carry anything on, so it drops all of its
  tree's, whatever an earlier flag said. The follow-up runs as the
  cancelled run's user, as `answerChannel`'s always has, not the sender of
  the later message. The cutoff compares transaction start times: a
  message whose transaction began before the cancel but committed after it
  counts as before; `session_seq` would be exact, later.

  A run's finish and a cancel each run under the session's lock, which the
  inbox takes too, so a steer cannot land on a run that ends unseen.

  Side answers read the whole tree's unread steers (`UnreadSteers` by
  root), so a message that waits on a delegate in a long call is still
  answered beside it, and its mark moves with it when it is handed up.
  Rejected: the root wording the delegate's answer, as the root is blocked
  in the call and would need a second model's request; and a copy of the
  steer for the root, as `ConsumeSteer` takes the oldest pending message
  per steer read, and a second read would take the next one. That also
  means the run credited with reading a message is the one that read the
  oldest waiting, not necessarily its own. The reply limit counts only
  what was said unasked (`CountSaidInTree` less the messages the tree read
  beyond the one that started it, never below zero): on 11 Dec a
  delegate's progress lines spent four of the ten and a later question was
  never answered. A message with no row, as through the API, makes no
  room.

  Whether to answer a message beside is the call of the run that reads it: the
  run it was left for or handed up to (`UnreadSteers` returns it as `owner`).
  A side answer waits until that run has been in one call for ten seconds,
  read from its open calls in memory, since a tree runs on one worker. Before,
  the root's delegate call decided, so a delegate between quick steps was
  answered beside although it would read the message within seconds. Rejected:
  the deepest running run (`SteerTree`'s pick then, before delegates ran
  together), as a message left for the root before it delegated waits for the
  root, however quick its delegate's steps. Each message is judged by its own
  run, so one whose run reads soon holds up none behind it. The dashboard
  names the run a waiting message is left for by `SteerTree`'s own walk
  (`readerOf`), as a stored steer has no link to its message.

  A run waiting on its model counts as busy too, once it has waited 30 s
  (`asideModelWaitAfter`). It waits from its step's start, and again from
  its last call's result, until its response's calls are held; each usage
  starts the wait again, as another request may follow in the same step (a
  cut-off answer carried on, or the step's own request after a
  compaction's summary), so each request is measured on its own
  (`busyCalls.waitingOnModel`). Before, only calls counted, as a long request is
  often the run's last, writing the answer; but on 14 Dec a delegate spent
  one request of 6 minutes writing a 50,000-token tool call, and a message
  for it waited 3 minutes unanswered. A message during a long last request
  now gets a side answer and then the answer, the lesser cost. 30 s, not a
  call's 10, as most requests take 5 to 20 s with thinking; a root in a
  shorter one reads nothing beside it.

  Side answers start before a resume's catch-up, which counts as one of the
  root's calls, so a message while a restart finishes a delegate is answered
  too. The recorder starts before the catch-up as well, and the catch-up
  writes the root's events through it: an event's seq is the run's last plus
  one, so a side answer writing beside a second writer could collide with it.

- **A side answer may be as long as its agent's answers.**
  - *Why.* A side answer was capped at 300 tokens. A model that reasons
    first spent them before it wrote, the answer finished at its length,
    and a cut answer is dropped: on staging (21 Dec 2026) a person writing
    during a long call got no answer at all.
  - *What.* The request asks for its agent's `max_tokens`. The budget gate
    counts what it reads (`asideRead`) plus that `max_tokens`. It checks
    them against what the run has left after the reserve for its own answer
    (up to another `max_tokens`), so a run needs its `max_tokens` and that
    reserve to spare before it asks; a tight run answers in its loop
    instead. At most `asidesPerRun` (5) are asked, so 5 × `max_tokens` is
    the most side answers add.
  - *Time.* The 30 s timeout is the only bound on time. A request that
    outlasts it is given up, as a cut one is, and the loop answers its
    message. Nothing is counted, because its usage never came back, and it
    is logged as a warning, so how often it happens shows. The opening
    keeps its own 300 tokens and 15 s.
  - *Rejected.* A timeout scaled with `max_tokens`: a side answer is worth
    having only while the run is still busy, and a longer wait mostly
    answers what the loop is about to answer anyway.

- **A resumed run's steps go on from its last.** The SDK numbers each
  execution's steps from 1 and counts `MaxSteps` per execution, so a
  resumed run showed step 1 again and got its agent's whole limit again.
  On every resume (a restart, an approval, an answer, a wait for room or
  for a delegate) the brain reads the last recorded step (`LastStep`),
  adds it to every step and skipped event the recorder writes
  (`softLines.numbered`), and gives the SDK what is left
  (`remainingSteps`). The limit so counts across all of a run's
  executions: a run resumed at 18 of 20 has two.

  What is left is never less than the run's pattern starts with
  (`leastSteps`): one for ReAct and ReWOO, two for Plan, three for
  `Reflection(1)`, which refuse fewer. That floor is a small grace: a
  step can read "21 of 20", and each resume past the limit grants that
  many more. The wrap-up is asked when the overall step reaches the limit
  less `stepsLeft`, so a run resumed at 18 of 20 is first asked at 19,
  one step later than a run never stopped. Rejected: more grace than the
  floor; a person raises the agent's limit.

  The cost falls on small limits: every wait spends steps, and a limit of
  3 or less is never asked to wrap up (`stepped` skips it), so it may end
  at `ErrMaxSteps`. ReWOO refuses a plan longer than what is left as
  `ErrMaxSteps`, which it answers as no plan: a skipped event, then an
  answer with no evidence.

  Left as they were: runs recorded before this keep their per-execution
  numbering, so `LastStep` undercounts them; and within one execution, a
  turn a message continues (`SteerContinuations`) runs the pattern again,
  numbered from 1 and with its whole `MaxSteps` again.

- **Delegates a turn asks for at once run together.** On staging, in the 14
  days to 13 Dec 2026, 300 of the 512 turns that delegated (59%) asked for two
  to four delegates at once, and they ran one by one: the 275 parent runs
  spent 67% of their time waiting on delegates (counted from `run_events` tool
  calls and results, by run and turn). The `delegate` tool is marked
  `Concurrent` (`sdk/agent` v0.10.3), so such calls run at the same time, four
  at most, their results in call order. The model decides what depends on
  what: the tool tells it to ask for a delegate that needs another's result in
  a later turn, and never to give two the same files or branch, as they share
  the session's workspace. Five things changed to allow it. The tree's 50 runs
  are counted where a child is started, under the session's lock
  (`Store.StartChild`): a count taken before starting let siblings pass the
  limit together. A person's message goes to the parent of siblings at work
  (`SteerTree`), which reads it once the slowest has reported, so it may wait
  a whole delegate's run, as it waited behind one delegate before; leaving it
  with each running sibling is a possible follow-up. A resumed run takes its
  waiting children back together, as it already carried on orphans, four at a
  time; one that cannot be handed back starts no more. The approval gate looks
  for a pending request and makes one as one step, so identical calls at once
  ask once, though `delegate` itself is never gated. The improver's trace
  names the agent each delegate result came from. Rejected: running delegates
  in the background, the parent working on, which is a feature of its own; and
  async calls in code mode, as scripts calling delegates are rare and a script
  stops at five minutes.

## Skills, full descriptions

- **`add-env-var`** — adding any new environment variable. Covers the struct
  field, the enum type if the value is a fixed set, validation, redaction in
  `String()`, and the three test files. Use it every time; a field wired into
  four of the five places is the normal failure.
- **`add-middleware`** — anything that wraps an `http.Handler`: auth, request
  IDs, panic recovery, rate limits, body size limits. Covers the signature,
  wrapping the response writer, chain order, and wiring into `server.New`. Use
  it every time; a middleware that is built and never applied passes every
  linter and every test except the wiring one.
- **`authorise-a-route`** — anything about who may call what: adding a
  permission, choosing a route's scope, adding a role, or working out why a
  request came back 403 or 404. Covers the five scopes, `rbac.json`, what is
  live versus what needs a restart, and the checks that fail the boot. Read it
  before adding a route, and before touching `internal/authz`.
- **`add-a-backend`** — a new implementation behind one of the storage ports,
  a secret store or an object store. Covers the port, the adapter package, the
  enum value that names it, per-backend validation, the wiring in `cmd/brain`,
  and the tests that catch a switch case falling through. Use it whenever a new
  provider must be selectable by name.
- **`update-api-spec`** — `api/openapi.yaml` whenever an endpoint is added,
  changed or removed. Covers what belongs in the spec, its conventions, the
  keywords that wreck the generated client, how to validate it, the test that
  fails when it drifts from the routes, and when a change is breaking. Use it
  alongside `add-route` for every endpoint.
- **`add-route`** — every API endpoint, and every new domain package under
  `internal/api`. Covers where the route lives, the `Router` and its prefix,
  per-package dependencies, the response contract, which status each failure
  gets, and the five tests a route owes. Use it
  every time; a route registered on the wrong mux passes every test written
  about its body.
- **`add-a-background-job`** — anything that runs on a schedule or off a queue
  rather than on a request. Covers where a `Job` lives, the two phases the
  durable runtime forces on it, names that are stored state, the six-field
  cron, and the tests that catch a job which registers cleanly and never fires.
  Read it before adding work to `brain worker`.
- **`write-migration`** — every schema change. Covers the goose file format,
  `lock_timeout`, expand-contract for column changes, batched backfills, and
  when an index needs `CONCURRENTLY`. Use it every time: the migration that
  freezes a table in production is indistinguishable from a safe one when the
  table is empty.
- **`write-query`** — every query that reads or writes Postgres. Covers the
  sqlc annotations, regenerating and committing the output, type overrides,
  when a write needs `InTx`, and the batch and copy modes. Use it every time;
  never hand-write the Go that runs SQL.
- **`write-tests`** — every test, any package. Covers naming, when
  `t.Parallel()` is allowed, contexts and ports and timing, what a fake owes
  you, and step 7: break the thing and confirm the test fails. Read it before
  writing a concurrency test.
- **`fix-lint`** — any golangci-lint or gofumpt failure, and any change to
  `.golangci.yml`. Lists the linters that actually fire here and the correct
  fix for each. The fix is almost never a `nolint`.
- **`test-with-postgres`** — any test that needs a real database. Covers
  skipping when none is available, one schema per test, why these cannot be
  `t.Parallel()`, and how to check a test would actually fail. Read step 5
  before writing any concurrency test: we shipped one that passed with the
  guard removed.

## Conventions, with their reasons

- **Initialisms keep one case**: `URL`, `DSN`, `API`, `ID`, `DB`. Unexported
  names starting with one go all-lowercase: `redactURL`, but `urlParser`.
  `revive`'s `var-naming` enforces this.
- **File names match content**: singular for one type (`config.go`), plural for
  several related things (`enums.go`). Split by job, not by size — loading,
  validating and the enums are three files.
- **A type, its constants and its methods stay together** in one file.
- **Interfaces only where a second implementation exists.** Methods on structs
  are the right amount of OOP here; an interface with one implementation just
  costs a hop when reading. Accept interfaces, return structs.
- **Do not create a package until it has an occupant.** No `util` package —
  name packages after what they do (`redact`, not `util`). A little copying
  beats a little dependency.
- **Tests mirror source files**: `validate.go` has `validate_test.go`.
- **Tests inject configuration, never mutate process env.** `load(map[...])`
  keeps tests isolated and `t.Parallel()`-safe; `t.Setenv` does not.
- **`os.Exit` appears only in `main`, and `main` holds no defers.** `os.Exit`
  skips deferred functions entirely, so a `defer` beside it is dead code. That
  is the entire reason `run(ctx, out)` exists — everything that needs cleanup
  lives there and returns an error instead. `gocritic`'s `exitAfterDefer`
  catches regressions.
- **Take the context and the writer as parameters.** Anything that builds its
  own context cannot be cancelled by a test, and anything that writes to
  `os.Stdout` directly cannot be observed by one. Both turn a fast test into a
  ten-minute timeout.
- **Tests reserve a real ephemeral port; they never hardcode one and never use
  port 0.** Bind `127.0.0.1:0`, read `l.Addr()`, close it, use the address.
  A hardcoded port collides with a running brain, and `checkHostPort` rejects
  port 0 outright.
- **`noctx` bans the context-free constructors.** Use
  `httptest.NewRequestWithContext`, `(*net.ListenConfig).Listen` and
  `exec.CommandContext` — never `httptest.NewRequest`, `net.Listen`,
  `http.Get` or `exec.Command`. In tests the context is `t.Context()`.
- **Lifecycle tests poll, they do not sleep.** Wait until `/healthz` answers
  200 before asserting anything, with a deadline that fails the test. A
  `time.Sleep` long enough to be reliable is long enough to be slow, and short
  enough to be fast is flaky in CI.
- **Use the stdlib type when it already encodes the constraint.** `LogLevel` was
  a hand-written enum until `slog.Level` turned out to be a `TextUnmarshaler`
  that parses case-insensitively and rejects unknown names with a better
  message. Write your own type when the constraint is yours — `Environment` has
  no stdlib equivalent and stays. Probe the stdlib before writing the enum.
- **The logger is a parameter, never a global.** `slog.Default()` is a hidden
  dependency and cannot be swapped safely under `t.Parallel()`. It reaches
  `internal/server` through `New`, and a nil one is left to panic rather than
  defaulted — see the trust rule below.
- **Log fields, not sentences.** `logger.Info("request", "status", 202)`, never
  `logger.Info(fmt.Sprintf("request returned %d", 202))`. The point is querying
  by field. Never log a whole struct: `"config", cfg` with `%+v` bypasses the
  `String()` that was redacting the password.
- **Log `r.URL.Path`, never `r.URL.String()`.** Credentials travel in query
  strings, and the log shipper takes them off the box.
- **Middleware returns a `Middleware`, it does not take `next` directly.**
  `func LogRequests(logger) Middleware` — dependencies in the outer call, the
  handler in the inner one. The two-argument form nests inside-out and becomes
  unreadable at three middlewares.
- **An exported identifier that nothing calls is invisible.** `unused` assumes
  an exported function has a caller in another package, so a middleware that is
  built and never applied passes every linter. Only a test that drives the wired
  object catches it.
- **Validate what comes from outside; trust what comes from the composition
  root.** `config.Load` validates because the environment is outside the
  program. `server.New` does not check its logger for nil because `run` is
  inside it — a nil there is a programming error, and a panic with a stack
  trace beats a silent fallback.
- **Cheapest failure first.** `run` parses arguments before loading config, and
  loads config before dialling Postgres. A typo in a Kubernetes Job spec should
  fail instantly with `unknown command "migrat"`, not after a connect timeout
  with an error blaming the database.
- **Parsing is separate from execution.** `parse` turns `[]string` into a
  `command` and is pure — no config, no database, no environment. `execute`
  validates nothing because `parse` already did. That is what lets the argument
  tests run with nothing set up.
- **A fixed set of strings is a defined type, not a `string`.** `commandName`
  and `direction` exist so `exhaustive` fails the build when a new role is
  added and a switch forgets it. That guarantee depends on
  `default-signifies-exhaustive: false` — it was `true` here for three steps,
  and adding a `commandName` reported 0 issues. Keep the `default:` arm anyway:
  it is unreachable, it returns a clear error rather than silence, and it is
  tested.
- **Never put a DSN in an error message.** pgx already redacts the password in
  its own errors — `postgres://user:xxxxx@…` — and wrapping with the raw string
  undoes that. Errors reach stderr and the log shipper.
- **Never delete error handling to raise a coverage number.** When a branch is
  untestable, say so in a comment and pin the assumption with a test that fails
  if it stops holding — see `TestTheSessionLockerWeBuildCannotFail`.
