---
title: Schedules and watchers
---

A **schedule** runs an agent with an objective at a time, every so often, or
on a cron rule. A **watcher** runs one when a web page or a feed changes, or
when a service such as GitHub calls its address. Both run as the person who
made them, with what that person may use, and both answer where they were
told to.

Make them on the dashboard, under **Work › Schedules**, with
[`oa schedules` and `oa watchers`](../reference/cli.md), or let an
[agent with the grant](agents.md) propose one in a chat for you to confirm.

## A schedule

A schedule has a name, an objective, and a time:

- **Once**, at a day and a time;
- **every** so often, in whole minutes: every 30 minutes, every hour, every
  week, up to every 31 days;
- or on a **cron rule** of five fields, such as `0 9 * * 1-5` for weekdays at
  09:00, or `@daily`.

A once and a cron rule are read in the schedule's time zone, which is the
team's unless it names its own. A once in an hour the clocks skip is refused;
on the dashboard, a once in an hour the clocks pass twice is the first time it
comes round. The dashboard shows the next three times as a
rule is typed, in your own zone and in the schedule's.

It names the agent that runs it, and so does a watcher: each needs one. A new
form has none chosen, unless the team has only one agent. The agent runs as
itself, with its own tools, and hands work on only if its own settings let it.
An agent proposing one in a chat runs it itself unless it names another; the
team's built-in [orchestrator](hub.md) is no agent, so it must name one. Each
run is given the objective, whole, as its instruction.

### What a fire does

Each time is fired once. A fire can be:

| Shown as | What happened |
| --- | --- |
| Answered | It ran and said something |
| Ran, with nothing to say | It ran; nobody is told |
| Started late | The brain was down or busy at its time, and it ran soon after: within its grace, which is half its period but at least 2 minutes and at most 2 hours, and a day for a once |
| Caught up | Several of its times came and went while the brain was down; one run stands for them all |
| Missed | One of those times: the catch-up ran for it |
| Skipped | Its agent was still at work in the chat it answers in until its grace had gone, or its last run was still working in its own conversation; or the team's runs an hour were used, its maker may not run it now, or it had no agent to run it |
| Failed | The run failed |

Five failed runs in a row pause it. So does its maker leaving the team or
losing the right to run its agent, and its agent being deleted. A paused
schedule says why on its page; Resume starts it again. One with no agent is
started again by choosing one: **Choose an agent** on its page, or
`oa schedules update … --agent NAME` and then `oa schedules resume`. One
already paused for something else stays paused with its new agent, until you
resume it. One from before each named its agent was given its team's hub
agent, which had run it until then; in a team that had chosen none, one that
was running paused the same way.

Only its maker may run it now, change what it does, or confirm what an agent
asked; anyone else who may see it can pause, resume or delete it. An admin with
`schedule:manage` can **take over** a paused one whose maker left, or may no
longer start runs or post where it answers, whatever paused it: it becomes
theirs and stays paused until they resume it. It runs as them from then, so
they need `run:write` too, and `channel:write` where a group reads it. One that
answers in its maker's direct messages or their own thread is not handed on.

## Where it answers

By default a schedule or watcher answers in a conversation of its own on the
dashboard, where each run can be read. It can answer instead:

- **in a chat you talked in**, on Slack, Telegram or WhatsApp, in the last 90
  days;
- **at a channel's top level**, such as a Slack channel or a Telegram or
  WhatsApp group the bot is in. This takes `channel:write`, and the app must
  be in the channel;
- **in your direct messages** with the bot. Slack opens them; on Telegram and
  WhatsApp, a chat you already have with the bot.

It answers as its agent's own bot, so the agent must have a bot on that
channel, and the bot must be in the chat. So the agent is chosen first, and the
picker then lists every place you may choose for it, and shows one you cannot, with why. Outside
Slack's list of channels, a bot is known to be in a chat once a message there
has reached it: invite it, and mention it there once.

Changing the agent later keeps the place, so the new agent is held to the same,
and cannot take over direct messages, which are with one bot. One made before
this was checked, whose agent's bot is not known to be there, answers as the
channel's first bot; so does one whose bot was since removed.

Where it answers is fixed once it is made: to move it, delete it and make
another. Deleting keeps its conversation and its runs.

In a chat or your direct messages, its runs are part of that chat's
conversation, so when you reply to what it posted, the agent answering you has
read it. If its agent is still at work in the chat when it is due, it waits:
it starts late, once the agent is done, within its grace, and is skipped after
that; a catch-up already past its grace is skipped at once. A watcher keeps
the change until the agent is done. Another agent at work in the chat does not
hold it up. In the API, a run a schedule or watcher started says which one, by
name, to anyone who can read the run; a run it handed work to does not. A
Slack channel's top level has no conversation of its own (each post starts a
thread), so a schedule posting there keeps its own.

Runs from before a schedule answered in its chat's conversation were moved
into the chat, after its newest messages, each keeping its time. Some could
not move then and stay in the schedule's own conversation, which its page and
`oa schedules get` point to as earlier runs: a run was still at work, a
message was waiting for an agent, the chat was closed, changed or busy, or
moving them would have left something behind. While the chat is closed and no
new one is open there, the schedule points to its own conversation, and to no
earlier runs.

## A watcher

A watcher looks at one of these.

- **A page.** Its text is compared from one look to the next: the whole page,
  or only what a CSS selector such as `#prices` matches.
- **A feed.** New entries in an RSS or Atom feed are changes.
- **A webhook.** It runs when its own address is called with a signed request.
- **A window or a folder** on your own computer, where the Openarity app looks.
  Ask your agent there: "tell me when the export is done".

A page or feed watcher looks as often as it is told, no more often than the
team's shortest interval. Its first look is kept to compare against. After
that, a change starts a run, which is given the objective and what changed.
A change within the **cooldown** of the last run (an hour unless set, 0 for
none, up to 7 days) is held until the cooldown ends.

A page or feed that fails to load, or loads but cannot be read, for a day
pauses the watcher. So do five failed runs in a row.

### A window or a folder

The app looks as often as you say, every minute unless told and every 10 seconds
at most, and touches nothing. It compares, and a small model on that computer
decides whether it is what you wait for. Only then does a run start, on that
computer. What the app does not take for it stays there.

"Tell me when" ends once it found that, and looks on by itself where it was a
false alarm. "Each time" goes on, and rests an hour between two runs unless you
set another cooldown. You can pause either one here as well.

### A webhook watcher

A webhook watcher shows its address and a secret **once**, when it is made or
when **Generate secret** makes a new one. The old secret stops working at
once. Copy both straight away: the secret cannot be shown again.

**From GitHub:** in the repository, *Settings › Webhooks › Add webhook*. Paste
the address as the payload URL, choose `application/json`, and paste the
secret. GitHub signs each delivery with it.

**From anything else:** sign each request as a [custom channel's
webhook](channels.md) is signed, with a timestamp and an HMAC of the body,
keyed by the secret.

An unsigned request is refused. A delivery sent twice starts one run.

## When an agent proposes one

An agent with the **schedule** grant can propose a schedule or a watcher in a
chat, and ask to change, delete, resume or run one that runs. Nothing happens
until you confirm:

- **in the chat**, by replying `yes` and the four-digit code the agent gave you,
  such as `yes 4821`. It is taken as it comes, also while an agent is at work
  there, which is not disturbed, and the chat is told what came of it:
  "“daily summary” is on. Next: Mon 4 Jan 09:00 (UTC)." The code says which yes it
  is, as more than one thing may wait. Said aloud in English, digit by digit, it counts as well.
  Where it cannot be done yet, the chat is told why, and the same yes works later
  within its hour. In a group that needs no mention, where the
  bot is given messages without one: on Slack reply in its thread, and on Telegram
  reply to its message if it reads only what is for it. One that names somebody
  else there is not taken.
  Send it on its own: a yes that comes with a file is for the agent to read.
  The same holds on the dashboard and in the app;
- **on the dashboard**, with **Confirm** on its page;
- or with `oa schedules confirm` or `oa watchers confirm`.

An ask left unanswered for an hour lapses. The team can turn proposals off
for every agent in its settings.

## What needs you

**Needs you › Scheduled** counts what your schedules and watchers did that you
have not seen: a fire that failed, was skipped or was missed; a page that
could not be read; and an answer kept in a schedule's own conversation.
Opening one marks it seen, and so does opening the schedule's or watcher's page
once each of them is listed there, unless an answer you have not read is
waiting in its own conversation or you have more news than the dashboard reads
at once. With
notifications on, the dashboard tells you of each as it happens, naming the
schedule and never what it said.

## The team's limits

**Team settings › Schedules** holds, for `team:settings`:

| Setting | Range |
| --- | --- |
| Whether agents may propose schedules and watchers | on or off |
| The team's time zone | any IANA zone |
| The shortest repeat, and the most often a watcher looks | 5 minutes to 7 days |
| Schedules and watchers per person | 1 to 100, and 20 to begin with |
| Schedules and watchers per team | 1 to 1,000, no fewer than per person, and 20 to begin with |
| Runs they may start in an hour, across the team | 1 to 1,000 |

To begin with, one person can have all that the team may have. Where several of
you make them, raise the number per team.

A schedule already made keeps its rule; the limits hold from its next fire or
change.

## Permissions

| Permission | What it allows |
| --- | --- |
| `schedule:read` | Seeing your own schedules and watchers, and what they did |
| `schedule:write` | Making, changing, pausing, running and deleting your own |
| `schedule:manage` | Seeing everyone's, and taking over one whose maker is gone |
| `team:settings` | The team's limits |
