---
title: The dashboard
---

The brain serves a web dashboard at `/ui` — on a local stack,
`http://127.0.0.1:21120/ui`. It signs in through the same identity provider as
`oa`, and everything in it is scoped to the team chosen at the top.

## Finding your way

The sidebar opens with **Home**, then groups the screens by the job they are
for, the one used most first in each:

| Group | Screens | What they are for |
| ----- | ------- | ----------------- |
| Needs you | Sender approvals, Tool approvals, Improvements, Scheduled | Who is waiting to be let in, the tool calls waiting for a person, the changes agents propose to themselves, and what your schedules did that you have not seen |
| Work | Runs, Sessions, Schedules | What the team did, its conversations, and what runs on a clock or on a change |
| Build | Agents, Skills, MCP servers, Channels, Builder, Blueprint, Graph | Defining what the team can do and where it hears from, and the graph that holds it |
| Team | People, Team settings, Teams, Deleted teams | Everyone in the team with their accounts on its channels; how the team's agents run; its members; and, for super admins only, deleted teams and restoring one |

The team in the top bar is the one everything is scoped to, shown with your
role in it; with more than one team it is a switcher. Each screen in Needs you
shows how many things wait there; Improvements shows it only to someone who
may approve a change. From a tablet up, the sidebar and the top bar stay where
they are while a page scrolls.

**⌘K** (Ctrl+K elsewhere) opens a search over every screen and, by name, the
team's agents, skills and sessions. If you may start runs, what you typed can
also be asked of the team from there.

On a narrow screen the sidebar becomes a bar at the bottom with Home, Runs and
Approvals, and a **More** menu for the rest; on a tablet it is a rail of icons.
The phone is for reading and for one-tap answers, not for defining an agent.

## The screens

**Home** says in one line what needs you: runs that failed in the last 24
hours, people waiting to be let in, servers whose last discovery failed, or
that nothing does. Under it are the last day's runs by status, each count a
link to those runs, the latest failures, the runs asked of the team, the senders
waiting and any failing servers. If you may start runs, the box at the top asks
the team a question: it goes to the agent you choose under **Answered by**
(the last one you chose in this team, else the team's [hub](hub.md) agent),
and you land on the conversation to watch it. Ctrl+Enter (⌘+Enter on a Mac) sends it.

**Runs** lists every top-level run, newest first, filtered by status, by whether
the hub or a named agent answered, and by time. The filters are in the address,
so a filtered view can be linked. A run handed to another agent is part of the
run that started it, and its trace shows who it was delegated to, and a
delegate's run says who delegated it.

**Sessions** lists the team's conversations, with the channel each came from,
who is in it, its last message and its latest run, and filters by channel and
by the status of a run. A session is named by the provider's reference when it
has one, then by what was first asked in it, then "Direct session". Opening one
shows the **Conversation** and its **Runs**, each with its trace: tool calls,
delegations and fetched pages. On a wide screen the two sit side by side and
each scrolls on its own, so a conversation that keeps going never pushes the
run out of view; a line over the run says which of the session's runs it is
and chooses another, with newer and older beside it. Under a channel's answer is a line saying
whether the reply was sent, when, or why not; see [Channels](channels.md).
A schedule's or a watcher's own conversation has a line over it naming it,
when it fires next, and Pause and Run now. Wherever it appears, each run one
started says "Started by" and its name, linked to its page if you may open it:
you hold `schedule:read`, and either made it or hold `schedule:manage`. The lists of runs show the name.

When an agent [hands work to another](channels.md#handing-work-to-another-agent),
a line under its message says what became of it: "Handed to ledger · running",
linked to that run and following it to its end; "joined its run" when Ledger
was already working there; or why it was not taken up, or was only a mention.
The turn it started says "Handed over by scout · 1 of 10". While a chain is at
work, a line over the conversation shows the agents it went through, its
hand-overs and its tokens, and **Stop chain**, if you may start runs: it asks
once, then every run in the chain ends within 15 seconds and nothing more is
handed over. Afterwards the conversation says who stopped it. A run's page
names who handed it over, its chain and the budget the chain shares.

**Schedules** lists your schedules and watchers, in words ("weekdays at
09:00", "the page example.com, every hour"), each with its next time in your
zone, where it answers, what it last did and its state; an admin sees
everyone's. A schedule's page opens on what is next, or on why it paused or
what waits for your yes, and lists every fire. Making one is a page of its
own, which shows the next three times as the rule is typed and lists where it
may answer. See [Schedules and watchers](schedules.md).

**Improvements** lists the changes the team's agents propose to their own
harness: instructions, description, skills and their files, servers and tools,
limits, delegation and loop. Each shows the agent, why it proposed the change,
what it expects to happen, the runs it came from (linked when you may read
them), and the change itself as a line diff, names added and removed, or a
value before and after; a skill's script is shown in full. Marks say when a
change widens what the agent can reach or raises its cost, and a skill edit
names every agent that holds the skill. An approver sees **Waiting**,
**Applied** and **Closed** (rejected, reverted and withdrawn) and decides with
**Approve**, **Reject** or **Revert**; reject and revert ask once more.
Everyone else sees what was applied. A change is refused if its agent or skill
has changed since it was proposed, and approving one withdraws the others
waiting on the same target.

The changes come from the **improver**. When one signature (the part of an
agent's setup involved and the cause) recurs in three of its runs, or once a
day for an agent with enough judged runs since its last pass (five until the
team changes it) and something new to read, a pass reads the agent's setup, the digests
behind the pattern, up to ten of its runs in full and its record of earlier
proposals, and proposes zero or more changes; proposing nothing is the usual
answer. A daily pass has no pattern of its own, so it may answer any failure it
was shown. It also offers to drop a skill the agent held in each of its last 50
runs and never opened, or a tool it never called; a candidate it looked at is
not offered again for 30 days, and the Passes tab marks each one kept or
proposed for removal. Each proposal is held to its
kind's rules and screened by the judge model for one conversation's details (a
name, an id, a quoted message) before it is stored. A newer pass's proposal replaces one an earlier pass left
waiting on the same pattern, with the same kind of change to the same target; a
person's own proposal, and one of another kind, wait on. Anything a pass read
that someone outside the team spoke in bars it from proposing a change that
widens the agent. An approver's **Passes** tab lists every pass: why it ran,
what came of it, its tokens, and its report, including why it left a pattern
alone; a report drawn on a conversation the approver cannot read is withheld.
A pass runs on the judge model, else the team's. Team settings cap what it
costs: the passes a day (20 until changed), the tokens a pass may spend across
its tries (400,000), the minutes for each try (20), and the judged runs an
agent needs since its last pass before the daily pass looks at it (5); past
the tokens or the minutes it stops
and reports what it found. A pass cut short this way (or by improvement being
turned off) with nothing proposed leaves its pattern open, offered again after
six hours, and the Passes tab says it was cut short.

Every applied change is watched. The agent's next ten judged runs are counted
against the ones just before the change, measured against how much its runs
usually vary: from up to 50 runs before it, the brain works out how many bad
runs out of ten chance alone would give less than one time in twenty, and a
change whose runs reach that is **flagged** as worse. A change whose runs cost
clearly more (their median tokens above the usual 90th percentile) without
failing less is flagged as costlier. With fewer than ten runs before it, a
change is watched but cannot be flagged. The card says how it went in words,
with the tokens and steps a run, whether the pattern it targeted became rarer,
👍 and 👎 before and after, and other changes applied to the same agents
meanwhile. Flagged changes collect on the **Flagged** tab, where someone who
may approve clears the flag (keeping the change) or reverts it; nothing is
reverted by itself. Runs only count while improvement is on, and a change that
gets too few runs in 30 days stops being watched.

A team may also turn on **Also make good runs cheaper and faster**, off until
set. Once a week, on Sunday at 04:00 UTC, an **efficiency pass** looks at each
agent with enough runs judged good in a window (20 in 14 days until changed),
whose costliest good runs cost at least a multiple of its usual one in tokens
or work time (2×), or whose runs show one sign of waste in enough of them (3):
the same call made twice, a failed call made again, 20 or more tools offered
and 2 or fewer used, a run using 80% of its steps, or a tool that took over 30
seconds. Work time leaves out time spent waiting for a person's approval. An
agent with a pattern still open, a change waiting, or a change still watched or
flagged is left alone. The pass reads the costliest good runs beside cheap ones
on requests like them, and may only propose what makes a run do less: an
instruction, a tool note, a narrower tool list, a dropped skill, a lower limit,
a narrower delegation, a move from the Plan or Reflection loop to the plain
ReAct loop, or a skill edit without a script. It never proposes a different
model. An efficiency pass counts against the team's passes a day; one past the
cap waits for the next week. Its proposals are marked **Saves cost** or **Saves
time**. Once applied, such a change is flagged as worse a number of bad runs
sooner than any other (one until changed), and flagged **no saving** when the
median tokens or work time of its good runs, whichever it aimed at, did not
fall, both of them for a change aimed at both; its card shows both. Each of
these numbers is a team setting, explained beside its field, and a change to the
margin applies to changes still being watched.

With **Try each change on past runs first** on (off until a team turns it on),
each proposal is tried on a few of its agent's past runs before anyone decides
on it: half the runs it was proposed from, half recent runs that went well, one
a conversation. A try acts on nothing. A call the past run made, with the same
arguments, gets the result it got then; a new call runs for real only when it
only reads (the graph, the conversation and its files as they were before the
run, a trusted server's read-only tool, and a web search or fetch when a member
was there for the run; for a guest's run, or one nobody was there for, the web
is skipped too); anything else is skipped, and the try says it went a different
way. The judge decides each try as it decided the run. The
card's **Tried on past runs** block shows each run before and after, with its
tokens, steps and time, and the steps of a try behind **See the steps**;
**Worse on past runs** marks a change under which a run that went well now goes
wrong. Nothing is withdrawn or blocked by it: the approver may decide at any
time. A run that cannot be rebuilt as it was (a call too long to have been kept
whole, or a conversation compacted since) is not tried, and says why. What a
try may spend (tokens and minutes) and how many tries the team runs a day are
team settings; past the daily count a change is shown untried. The tokens are
checked as each model reply comes back, so a try may spend one reply past them
(and make a read that reply asked for, never anything else), and judging it is
not counted. A team rule that denies or asks about a tool
keeps a replay from making that call too.

**Approvals** is the queue of people who wrote in on a channel and have not been
let in, the longest waiting first, with a **Let in** action that binds them to
a member (it suggests the member whose name fits, when exactly one does). A
second tab lists who is already let in. See [Channels](channels.md).

**Agents** is a table of the team's agents with their model, grants, whether
they may use the web, and whom they hand work to. **Define agent** and each
agent's own page are for creating and editing one: its instructions, pattern,
model, grants and delegation. Saving replaces the whole agent. The page also
deletes it.

**Skills** and **MCP servers** are tables too, and a row opens a sheet. A
skill's sheet shows its description, source and files, and which agents hold
it; adding one uploads a folder or zip, or imports from a repository. A
server's sheet shows its tools, when discovery was last tried and why it failed,
and has **Discover** to ask it again; its credentials are references into the
secret store, never the secret.

**Channels** lists each connected account with the agents its bots speak for
(the first three, then how many more), who waits to be let in, and when it last
carried a message. Once the team has channels on more than one platform, a chip
per platform filters the list, and the filter is in the address
(`/ui/channels?platform=slack`), so a filtered list can be linked; a link with a
filter shows the chips to clear it. A row opens the channel's own page. **Bots**
comes first: each bot, the agent it speaks for (changed in place), where it
answers and, on WhatsApp, its word; **Add a bot** adds one, and a row's menu
edits it, gives it a new token or removes it. **People** shows who waits on the
channel and who is let in, **Chats** the conversations on it that you may open,
and **Settings** its webhook address, **Replies to**, what strangers are told
and **Disconnect**. When a Slack app lacks a scope it needs to say who is in a
channel, **People** says which bot's and which scope, to those with
`channel:write`. The tab is in the address too (`?tab=people`). A custom
webhook has no bots, so its page opens on **Settings**, which holds the agent
that answers it, then **Chats** and **People**; the dashboard's own channel has
only **Settings** and **Chats**, as everyone who writes there signed in. A list
that can't be read says why in its place, with a way to try again; one that
can't be read again keeps what it shows and says so above it, empty or not, and
a **Load more** that fails says so below, where **Load more** tries that page
again. Each says why: what the brain said, or that it couldn't be reached.
These are said politely to a screen reader, not as alerts, and a retry that
works leaves focus on the list it read. While connecting a channel or
adding a bot, the sheet stays open until the brain answers, so a secret it
shows once is never lost. When the team's members can't be read, editing a
sender can't move them to someone else until they are; the edit says so, as it
does while they are still being read.

What the list and the page show depends on what you may do. Who waits, and
**People**, need `channel:read`; without it the count is a dash. On **People**,
**Let in** and editing or removing someone let in need `sender:approve`;
changing their role or a channel user's name is part of that edit, so it needs
`membership:write` as well. Whether
a channel is receiving or quiet, and **Never** or *no messages yet*, need
`session:read_all`, as the brain counts only the conversations you may open.
Adding, changing and removing bots, and every change under **Settings**, need
`channel:write`.

**Builder** is a conversation with the team's builder: say what agents, MCP
servers or skills you want, answer what it asks, and apply what it proposes.
Each proposal is a card with its plan as it would apply for you; a refusal,
including a permission you lack, is shown and Apply is not offered. Opened
with no conversation, it lists your **Recent conversations**, so one is found
again after you leave it, and a builder run's trace links back with
**Continue in Builder**. See [Blueprints](blueprints.md#the-builder).

**Blueprint** (once called Compose; old links still land there) lists what the
builder proposed that nobody has applied yet, each opening its conversation to
review and apply, then gathers new and changed MCP servers, skills and agents into one
draft, through the same forms the other screens use, and writes nothing until
**Apply**. An agent may be granted a server or skill the draft creates, and
**Change an existing one** opens one of the team's own agents or servers.
**Plan** shows what applying the draft would change, with every refusal; Apply
appears only for a plan with changes and no refusals, applies exactly that
plan, and any change to the draft takes the plan away. It is a
[blueprint](blueprints.md), applied in one transaction.

**Teams** lists the teams you can see and their members, with each member's
role: `member`, `approver` or `admin`. **Team settings** has five pages:
**General** (the model, the hub, hand-overs and compaction, and deleting the team for a
super admin), **Tools** (web search, the sandbox and the browser),
**Approvals** (which tool calls wait for a person, and the rules) and
**Improvement** (whether the team's agents improve themselves from their
runs) and **Schedules** (whether agents may propose schedules and watchers,
the team's zone, and how many and how often; see
[Schedules and watchers](schedules.md)). While improvement is on, every
finished run is judged in the background on whether the task was done, by the
team's model or a judge model chosen here, and a share of the good runs (10%
until changed) is studied beside every bad one, as is a run that ended well
after one of its tools failed twice or more on the way. Under each answer in a
conversation, a member who may run agents can press 👍 or 👎, with a line on
what was wrong; that outranks the judge for that run. A run's trace shows how
it was judged, and how many members gave 👍 and 👎, never who. Judging
sends the run's conversation, trace and tool results to the same model
endpoint the team's agents use, and what it says is stored with the run.
While that endpoint cannot be reached, a run is tried again every hour for
a day before it is marked as one the judge could not tell.
Only runs that finish while improvement is on are judged: turning it off
and on again starts from that moment.
To see it working without opening the dashboard, read the worker's log. Each
judged run logs `A run was judged` with its verdict, and each digested run
logs `A run was digested` (or `A run's digest was skipped` when the model
could not study it). Each pass logs `An improver pass began` and then
`An improver pass finished`, with how many changes it proposed and how many
the screen held back; a failed pass also logs a warning with its cause. These lines carry ids and counts, never what a run or a
report said.
Compaction says when a run folds its earlier turns into a summary: past a
number of messages, and when its next request would read a tenth of its
token budget, held between an at least and an at most the team chooses
(50,000 and 60,000 until it does, each from 30,000 to 1,000,000). The
section says in a sentence what the two lines do, refuses an at least above
the at most before saving, and offers the defaults back. A run's transcript shows each
compaction, with the summary that replaced the older turns, and a
**Wrapping up** line, with the reason, when it was asked to finish: near a limit, or as it got no
further at a computer or waited there for long. A run that
stopped at its budget shows what it had under **What it had when it stopped**.

**Graph** draws the hub, the agents and whom they hand work to, and the servers,
tools and skills they are granted; it can be shown as a list. A search box
finds a node by name. Changes show within about a minute.

Everything is in the permissions of the signed-in person. A write you may not
make is shown with the permission it needs, rather than hidden, and the brain
still checks every request.

Sign-in needs a secure context, so a dashboard reached at a LAN or tailnet
address must be served over HTTPS; on the machine itself, `127.0.0.1` works
over plain HTTP.

## Not built

- **Rejecting a sender.** Someone never let in never reaches an agent, but
  there is no button that refuses them.
