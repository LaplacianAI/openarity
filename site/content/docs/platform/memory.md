---
title: Memory
---

An agent forgets everything between conversations unless it is told. **Memory**
is what a team's agents are told every time: short facts about the team, about
one agent's work, about one group conversation, about someone in a group
chat, or about you, kept by
the brain and put into the prompts of the runs they belong to.

Memory holds **facts**. A procedure an agent should follow belongs in a
[skill](skills.md).

## The five kinds

| Memory | What it holds | Who it reaches |
| --- | --- | --- |
| **The team's** | Facts every agent should know: "prod runs on GCP", "the on-call rota is in #oncall" | every run of every agent in the team |
| **An agent's** | What one agent has learned doing its job: "the deploy repo is `infra-live`" | that agent's runs, and its runs as a delegate |
| **A conversation's** | What one group chat or thread settled: "this thread is about release 3.2" | runs answering in that group conversation |
| **About someone** | What a person, or another company's bot, does in one group chat: "approves payouts over 5,000 €" | the team's agents answering in that chat, and no other |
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

An owner keeps at most `memory_max_per_owner` active memories, 200 unless
changed. Lowering it, or `memory_always_bytes`, removes nothing: an owner
already over the new limit keeps what it has. Over the count, an add, edit or
restore is refused until enough memories are dropped or deleted. Over the bytes,
the same holds for a write of an always memory.

Always memories sit in the system prompt, after the agent's instructions: the
agent's and the team's first, then yours or the conversation's. The system
prompt is built afresh for every turn and never kept in the conversation, so
what changes in memory reaches the next turn. The instructions and the
agent's and team's memory are cached across every run of the agent; yours or
the conversation's ends that shared part, so what follows it is cached for
one conversation at a time. When yours and the
team's disagree, yours win; a conversation's win over the agent's and the
team's.

Memory not marked always is found when an agent searches for it, with `graph`
and kind `memories`.

**What is known of someone** in a chat is neither: it is beside their name in the
list of who is there that an agent is given ([calling on a
person](channels.md#calling-on-a-person)), as many whole facts as fit in 200
characters; how many are left is said, and `graph` finds them.

## A date it ends

A fact true only for a while carries **valid until**, the last day it holds:
"Priya is on leave until 20 December". After that day it is left out of every
prompt, and lists show it as ended.

## Writing memory

Memory is written by hand, with `oa memory`. With no owner flag a memory is
the team's; `--agent` makes it one agent's, `--conversation` a group
conversation's, `--about` what is known of someone in a chat, and `--mine`
yours.

```sh
oa memory add acme "Prod runs on GCP." --always
oa memory add acme --agent deployer "The deploy repo is infra-live."
oa memory add acme --about Raj --chat "#finance" "back from leave on 4 January" --until 2027-01-04
oa memory add acme --mine "I work in IST." --always --until 2026-12-31
oa memory list acme
oa memory edit acme <memory> "Prod runs on GKE."
oa memory rm acme <memory>          # dropped, so restore can bring it back
oa memory history acme <memory>
oa memory forget acme --mine        # every memory of yours, for good
```

The API is `/teams/{id}/memories` for the team's, an agent's, a
conversation's and what is known of people, and `/teams/{id}/me/memories` for
your own.

- **The team's** takes `memory:write`, which admins, approvers and members
  hold; guests do not.
- **An agent's** takes `agent:write`, as changing the agent does.
- **A conversation's** takes `memory:write` and `session:read_all`, which only
  admins hold, since it says what a group conversation settled; reading it
  takes `session:read_all` too.
- **About someone** takes `memory:write` and `session:read_all`, to read it
  `session:read_all`, as it says what was said in a chat. A line is used in one
  chat alone, so for someone in several `--chat` names which, by the name the
  platform gives it or an id; `oa` asks rather than picks. `--about` takes the
  whole of someone's name, or an id where two share one.
- **Yours** is yours alone. Writing and editing it takes `memory:write`, so a
  guest keeps none; any member may read and delete their own.
- **What is known of you** in the team's chats is yours to see and delete, with no
  permission at all: see [below](#what-an-agent-learns-of-the-people-in-a-chat).

A memory is refused, never quietly cleaned, when it holds a control character
or an invisible one (a zero-width space, a direction override), so what a
person reads is what the agent reads. A newline and a tab are kept, and a
Windows line ending is kept as a newline. Spaces and line breaks at the start or
end are trimmed, a lone carriage return among them; one inside the text is
refused.

An edit keeps the old memory as **replaced**; dropping one keeps it as
**dropped**. Either can be restored, and a memory's history lists every
version. Your own memory is different: an edit replaces it, and deleting one,
or forgetting everything, deletes it. Forgetting everything, or leaving a
team, also deletes every request an agent made to remember something for you
(below); deleting a single memory leaves the request that made it.

Since memory is never kept in the conversation, editing, dropping or deleting
a memory takes it out of the next turn, in that conversation as in any other.
One exception: when a long conversation is compacted, its summary is kept, and
it may restate what the agent knew at the time, a memory included.
What a person said in a conversation is another thing: it stays in that
conversation's history, as every message does.

## When an agent asks to remember

An agent can ask to remember something itself, with its `remember` tool: a
fact it heard, a decision, or a correction of something it was told. It says
whose memory it should be, and is told at once that the request was asked,
not that it was kept: the request is sorted in the background, usually
within a minute, and may still be refused.

- **Your own**, asked in your own chat with the agent, is kept for you
  without anyone approving it, as long as you may write your own by hand: a
  guest keeps none, and an agent asking for a guest is refused on the spot.
  Nowhere else can an agent ask for your memory: not in a group, not in
  someone else's chat, not in a schedule's.
- **The team's, an agent's or a group conversation's** waits under
  **Improvements** until someone approves it. Deciding it takes
  `improvement:approve` and what writing that memory by hand takes, above; a
  conversation's is shown only to who holds `session:read_all`. The card says
  who asked, where, and whether someone outside the team spoke there. Its
  reason is the sorting model's, written not to repeat the conversation, but
  a fact asked for in a private chat is still that chat's to some degree:
  the approver reads it.
- **What someone in a group chat does** is kept without anyone approving it, for
  that chat alone (below).

Each request is sorted in the background by one call to the team's judge
model, or its model if it has none:

- **Screened.** It is refused if it looks like a key, a token, a password or
  an address with a password in it, holds an invisible character, is not a
  lasting fact, or tells the model what to do rather than stating something.
  The agent is refused one that looks like a secret before it is stored.
- **Made clear on its own.** It is written as a sentence a later reader
  understands, with every date made absolute in the team's time zone:
  "tomorrow" becomes the date it means, and "until Friday" its last day.
- **Compared with what its owner already remembers,** and with what is
  already waiting for approval for it. A duplicate is not kept or proposed
  twice, even when several runs ask for the same fact at once, as long as
  the model words it the same way each time. A fact that replaces or
  corrects one edits that memory rather than adding another. Only a
  correction that gives nothing true to keep drops a memory; one that says
  what is true replaces it.

A run asks at most 10 times. An agent of a team with no model has no
`remember`, since nothing could sort what it asks. Nobody is told later when
a request was refused. A refused or duplicate request is deleted 30 days
after it was sorted. One that was kept or proposed is kept as the record of
who asked: a request for your own memory until you forget everything or leave
the team, and any other until its team is deleted or the person who asked is.

### Learning from finished conversations

People seldom ask to have something remembered. In a team that turns this on, each
conversation is read once nobody has written in it for three hours, and what is
worth remembering is put to a person. **Nothing found this way is used until
someone says yes.** It is off until an admin turns it on, as it reads private chats:

```sh
oa teams settings set acme --memory-learn on
```

- **From your private chat,** what is found waits for you, and nobody else can
  see it, not even an admin. One about you becomes your own memory. One for the
  team or an agent is shared only if you keep it, and then an approver decides.
- **From a group chat,** it waits under **Improvements** like any other. Everyone's
  words there are read, a guest's too, but nothing is suggested about one person.
- **A guess waits.** Asking once for a short version does not make it a rule: it is
  suggested only if it comes up again on another day, and forgotten after 60 days.
- **Never learned:** health, family, beliefs, pay, a home address, why someone is
  away, and anything that looks like a key or a password. That is the model's
  judgement but for the last, so read what you keep. You can still ask an agent to remember
  something private yourself.

Not read: chats with a schedule, a watcher or the builder, custom webhooks, private
chats of guests, what an app tells an agent by itself, what agents say of that
before a person says something in the same work, and whatever was said before this
was turned on. To keep your own private chats out of it, whatever the team does:

```sh
oa memory learning acme off         # on again, what you said meanwhile is never read
oa memory waiting acme              # what waits for you
oa memory waiting acme 3f9c21ab     # one of them, whole
oa memory keep acme 3f9c21ab        # or with your own words after it
oa memory decline acme 3f9c21ab     # not suggested again
```

For now this is in `oa` alone. Tell people before you turn it on for a team whose
members use only the dashboard.

Each stretch of a conversation is one call to the team's judge model, or its model
if it has none, and each fact found one more. Forgetting everything, or leaving the
team, deletes what waits for you, what was held back and what you turned down; so
does deleting the chat's channel, within the hour.

### What an agent learns of the people in a chat

```text
priya  @scout pay Globex. Raj approves anything over 5,000 €.
```

Scout may keep "approves payouts over 5,000 €" of Raj, with no form to fill and
nobody to approve it. From then on the team's agents see it beside Raj's name in
that Slack channel, Telegram group or WhatsApp group, threads included, and so
know whom to ask.

- **It stays where it was said.** It is used in no other chat, no direct message
  and by no other team. To know it elsewhere, an agent asks for its own or the
  team's memory, which a person approves.
- **It comes only from what someone says there**, never from a schedule's run, an
  agent's guess, or what one agent told another in a hand-over. A run another
  agent handed work to, or that follows up on messages sent while its agent was
  busy, keeps nothing: say it again and it is heard. Someone who holds
  `memory:write` may say what anyone does. A guest is heard of themselves alone,
  also when a member repeats what they said: the sorting model names who said it,
  and the brain checks what that person may say. A guest changes only what they
  said themselves.
- **Who said it is kept with it**, not who asked the agent. What someone said of
  themselves reads "(they say)" in the list, as nobody else stands by it.
- **It gives no rights.** "Raj approves payouts" lets Raj approve nothing.
- **What happened once, health, family, pay, opinions of someone and ways to reach
  them are refused.** An email address and a phone number the brain refuses itself.
  Ten digits or more with only signs and spaces between them, or eight after a plus,
  are taken for a phone number. A date with its year, a UTC offset, an id, a time
  written 9:15 (written 9.15, only a range of quarter hours, as 9.15-10.00), and an IP
  address that is a network, has a port or starts with 192.168 are not counted.
  What passes is a number in groups of three by commas, an amount in groups of three
  (or lakhs and crores) beside its currency, and a ticket's or an invoice's number in
  one unbroken run; after a plus, only the first two, in whole thousands. Write a list
  with commas: "2024, 2025, 2026" passes and "2024 2025 2026" does not. The rest is
  the sorting model's judgement, which can be wrong, so look at what is kept:
  `oa memory list <team> --about Raj` lists it with who said it and where, and
  `GET /teams/{id}/memories?scope=about` everyone's.
- **What a person wrote stays:** an agent never changes or drops it. An agent's own
  lines it may update, or drop when told they are wrong.
- At most 20 are kept of one person in one chat, of 200 characters each. When they
  leave, the chat's list no longer has them, nothing more is written of them, and 90
  days later what was known of them is deleted; coming back sooner
  brings it back.

On the dashboard, the People page has a line of it beside each person and bot,
which opens the rest: who said each line, in which chat, and a way to change it,
forget it or add one. It shows to who holds `session:read_all` and `memory:read`.

**Of yourself you may see and delete what is known, whatever your role:** with
"What agents know about you" in the dashboard's account menu, or with `oa`. Only your own lines
are shown, on every account you are let in as, and one you delete is gone for
good, with every other version of it. If an agent has just asked to keep the
same thing, that may still add it again: most often within a minute, and up to
a day later when the model is not answering. A line someone else dropped is no
longer used and is not shown to you; should an admin restore it, it is yours to
delete again.

```sh
oa memory list acme --about-me
oa memory rm acme <memory> --mine
```

`oa memory forget --mine` deletes your own memory, and leaves these lines.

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
