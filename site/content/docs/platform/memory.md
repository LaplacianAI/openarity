---
title: Memory
---

An agent forgets everything between conversations unless it is told. **Memory**
is what a team's agents are told every time: short facts about the team, about
one agent's work, about one group conversation, or about one person, kept by
the brain and put into the prompts of the runs they belong to.

Memory holds **facts**. A procedure an agent should follow belongs in a
[skill](skills.md).

## The four kinds

| Memory | What it holds | Who it reaches |
| --- | --- | --- |
| **The team's** | Facts every agent should know: "prod runs on GCP", "the on-call rota is in #oncall" | every run of every agent in the team |
| **An agent's** | What one agent has learned doing its job: "the deploy repo is `infra-live`" | that agent's runs, and its runs as a delegate |
| **A conversation's** | What one group chat or thread settled: "this thread is about release 3.2" | runs answering in that group conversation |
| **Yours** | Facts and preferences about you: "prefers short answers", "works in IST" | only runs for you alone |

**Yours is read only in runs for you alone**: your chats on the dashboard,
your direct messages to the team on a channel, and your own schedules that
answer you there. It is never used in a group, where others read the replies,
never handed to an agent the team delegates to, and nobody else reads it: not
another member, and not an admin.

## Always, or found when needed

A memory marked **always** goes into every prompt of the runs it reaches. Keep
these few and short: each owner's always memories together are held to the
team's `memory_always_bytes`, 2 KiB unless changed, and one that would pass it
is refused until another is taken out. A memory is at most
`memory_max_chars` characters, 500 unless changed.

Always memories sit in the system prompt, after the agent's instructions: the
agent's and the team's first, then yours or the conversation's. The system
prompt is built afresh for every turn and never kept in the conversation, so
what changes in memory reaches the next turn. The instructions and the
agent's and team's memory are cached across every run of the agent; yours or
the conversation's ends that shared part, so what follows it is cached for
one conversation at a time. When yours and the
team's disagree, yours win; a conversation's win over the agent's and the
team's.

Memory not marked always is kept, but agents do not search it yet.

## A date it ends

A fact true only for a while carries **valid until**, the last day it holds:
"Priya is on leave until 20 December". After that day it is left out of every
prompt, and lists show it as ended.

## Writing memory

Memory is written by hand, with `oa memory`. With no owner flag a memory is
the team's; `--agent` makes it one agent's, `--conversation` a group
conversation's, and `--mine` yours.

```sh
oa memory add acme "Prod runs on GCP." --always
oa memory add acme --agent deployer "The deploy repo is infra-live."
oa memory add acme --mine "I work in IST." --always --until 2026-12-31
oa memory list acme
oa memory edit acme <memory> "Prod runs on GKE."
oa memory rm acme <memory>          # dropped, so restore can bring it back
oa memory history acme <memory>
oa memory forget acme --mine        # every memory of yours, for good
```

The API is `/teams/{id}/memories` for the team's, an agent's and a
conversation's, and `/teams/{id}/me/memories` for your own.

- **The team's** takes `memory:write`, which admins, approvers and members
  hold; guests do not.
- **An agent's** takes `agent:write`, as changing the agent does.
- **A conversation's** takes `memory:write` and `session:read_all`, which only
  admins hold, since it says what a group conversation settled; reading it
  takes `session:read_all` too.
- **Yours** is yours alone. Writing and editing it takes `memory:write`, so a
  guest keeps none; any member may read and delete their own.

Runs are soon to ask for memories themselves. Except a person's own, which
is kept when they ask, each will arrive as a proposal under **Improvements**:
a new memory, an edit or a drop for the team, an agent or a group
conversation, which waits until an approver approves it. Deciding one takes `improvement:approve` and
what writing that memory by hand takes, above; a conversation's proposals are
shown only to who holds `session:read_all`. An approved one is kept as any
other memory, held to the same rules, and reverting it drops what it made or
restores what it replaced. It is refused when the memory it edits or drops
has changed since.

A memory is refused, never quietly cleaned, when it holds a control character
or an invisible one (a zero-width space, a direction override), so what a
person reads is what the agent reads. A newline and a tab are kept, and a
Windows line ending is kept as a newline.

An edit keeps the old memory as **replaced**; dropping one keeps it as
**dropped**. Either can be restored, and a memory's history lists every
version. Your own memory is different: an edit replaces it, and deleting one,
or forgetting everything, deletes it. Leaving a team deletes what its agents
remember about you.

Since memory is never kept in the conversation, editing, dropping or deleting
a memory takes it out of the next turn, in that conversation as in any other.
One exception: when a long conversation is compacted, its summary is kept, and
it may restate what the agent knew at the time, a memory included.
What a person said in a conversation is another thing: it stays in that
conversation's history, as every message does.

## Settings

Under the team's settings, an admin can turn memory off (`--memory off`),
which keeps every memory but puts none in a prompt and refuses changes (you
may still delete your own), or turn off people's own memory alone
(`--memory-user off`). The three numbers are `--memory-max-chars`,
`--memory-always-bytes` and `--memory-max-per-owner`, the most memories one
owner keeps, 200 unless changed.

```sh
oa teams settings set acme --memory-always-bytes 4096
```
