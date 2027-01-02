---
title: Channels
---

A channel is a team's connection to one place messages come from. A message
that arrives on it is stored in a conversation, and, when it is addressed to
the team and the sender has been let in, it starts a run of the agent that
answers it: the agent of the bot it was sent to, or a custom channel's
default. Every channel names one; the team's [hub](hub.md) answers no
channel. The agent's answer is posted back to the channel.

Each channel belongs to one team and one provider. There are five:
[`slack`](#slack), a Slack app; [`telegram`](#telegram), a Telegram bot;
[`whatsapp`](whatsapp.md), a WhatsApp number linked as a device;
[`device`](#the-teams-app), the team's own app on its people's computers; and
`custom`, a generic signed webhook for anything else. A Discord adapter is not
written.

## Connecting a channel

```sh
oa channels create platform support --provider custom --agent triage \
  --reply-url https://support.example.com/openarity/replies
```

Needs `channel:write` in the team. Every channel names the agent that answers
it, `--agent`, by name or id: its bot speaks for that agent, or a custom
channel takes it as its default. `oa channels update --agent` gives a channel
another; a conversation already going keeps its agent. The name is unique in the team, ignoring
case. The brain generates the signing secret and prints it once; it is never
shown again, and it is kept in the secret store rather than in Postgres. If the
provider issues its own secret, pipe it in with `--secret-stdin`. `--reply-url`
is optional; see [Replies](#replies).

The dashboard does the same under **Channels → Connect a channel**: the platform and the
name, then the agent its first bot speaks for and what the platform asks for.

A channel is renamed on its **Settings** tab, or with
`oa channels update <team> <channel> --name "New name"`. No other channel of the
team may have the name, in any case; its bots, chats, people and hook URLs stay
as they are. A name, of a channel or a bot, is at most 200 characters (counted
as characters, not bytes) with no control characters (a tab, a NUL) or line
breaks. An agent's name keeps the same rule.

## A channel's bots

A channel is the account (a Slack workspace, a WhatsApp number); a bot is
one identity in it that speaks for one agent: a Slack app, a Telegram bot,
a WhatsApp trigger word, a name people say in the team's app. Connecting a
channel makes its first bot, which has the channel's own id. More are added
with `oa channels bots add`, each with an id, a hook URL and a secret of its
own (a bot of the team's app has no URL and no secret):

```sh
printf %s "$BOT_TOKEN" | oa channels bots add platform support \
  --agent billing --credential-stdin bot_token
```

`oa channels bots list` shows a channel's bots, `update` changes one, and
`remove` takes one away; each names the bot by its name or id. In the
dashboard, open the channel: its **Bots** tab lists them, **Add a bot** adds
one, and each row's agent is changed in place, the rest from the row's menu. Through the
API, the same is `POST /teams/{id}/channels/{channelID}/bots` and its
neighbours.

Needs `channel:write`. The platform is asked about the token before anything
is kept. A Slack bot takes the app's own signing secret, as connecting a
Slack channel does (`signing_secret`); any other bot is given a generated
one, shown once. A Slack app must be installed in the channel's workspace:
the channel takes the workspace of its first bot, and a token from another
is refused with 422 (connect it as a channel of its own). A bot is one
connection in the whole brain: the same Telegram bot or Slack app connected
again, in any channel of any team not deleted, is refused with 409, since it
has one webhook. On WhatsApp the bots
share the channel's one linked device and are told apart by their words: at
most one answers without a word, and no two words may be ones a single
message could hold. A message goes to every bot whose word it holds; one
that holds none goes to the bot without a word, if there is one (on a number
other channels share, only a bot with its own word is called). A bot added
is called within 15 seconds, once the device next takes up the channel. One
bot per agent per channel. A bot's agent, name,
words and credentials change with `PATCH …/bots/{botID}`; new credentials
are checked as a new bot's are and replace the old. A token for another
Telegram bot lets the old one go as soon as the change is in; should Telegram
then refuse to post to the new one (502), the bot keeps its new credentials
and nothing posts to it until they are sent again, which retries. `DELETE`
removes a bot, then tells Telegram to stop posting to it; the first bot goes
only with the channel. Deleting a channel lets every one of its bots go once
it is gone. Custom and
dashboard channels have no bots: the agent comes with each message, or is
picked when a conversation starts. The channels list says how many bots each
channel has (`bot_count`) and the agents of its first three (`bot_agents`).

## Slack

Create a Slack app, give its bot the scopes it needs to read and post in the
places it is added, and install it. The bot scopes are `channels:history`,
`groups:history`, `im:history`, `mpim:history`, `chat:write`, `files:read`
(to read a file a person sends), `files:write` (to send one back), `im:write`
(for a schedule to message its maker directly), `channels:read` and
`groups:read` (to list the channels a schedule may post in, to tell whether
an agent's app is in the channel when work is handed to it, and to know who
is in a channel an agent works in), and `users:read` (to know those people's
names and job titles; without it an agent may know by name only those who have
written there and are let in). An app made
before a scope was needed takes it under **OAuth & Permissions**, then
**Reinstall to Workspace** (the channel's **People** tab says which it lacks to
say who is in a channel); until then a file the agent sends is given up with
`missing_scope`, and making a schedule that needs the scope is refused with
the scope named. Then connect the channel with the app's
**Signing Secret** (Basic Information) and its **Bot User OAuth Token**
(`xoxb-…`). The token goes in on stdin and the secret from a file, as there
is one stdin:

```sh
printf %s "$SLACK_BOT_TOKEN" | oa channels create platform acme \
  --provider slack --agent triage --credential-stdin bot_token \
  --secret-file <(printf %s "$SLACK_SIGNING_SECRET")
```

Slack posts to two addresses of the channel's webhook URL, and the app must be
told both. Each is verified with the same signing secret. With the channel's
address `<webhook URL>` (`oa channels list -o json`, or the bot's **Edit** in
the dashboard):

| App setting | Value |
| --- | --- |
| **Event Subscriptions → Request URL** | `<webhook URL>` (`/hooks/slack/<channel id>`) |
| **Interactivity & Shortcuts → Interactivity → Request URL** | `<webhook URL>/interactivity` (`/hooks/slack/<channel id>/interactivity`) |

Turn **Interactivity** on and paste the second address. Without it the app
still works, but an approval's buttons do nothing: Slack has nowhere to send a
tap. A run that needs its person's approval in a Slack thread then shows
**Approve**, **Approve for this run** and **Decline…** under the request.
**Decline…** opens a form with an optional reason. A tap is answered only if the
person who tapped may answer that request, as when they reply in words; anyone
else is told so, privately, and nothing changes. Once the request is decided its
message is edited to the outcome, so an old prompt cannot be tapped again.

A Slack app has one Request URL, however many workspaces install it, so one
app answers in one workspace: the one whose channel its Request URL names.
Events from its installs in other workspaces reach that channel too, signed
alike, and are dropped there, since each names its own install's bot user.
To answer in another workspace, make an app for it. In a channel two
workspaces share (Slack Connect), Slack names one install on each event; when
it names the other workspace's, the event is dropped here even though this
workspace's app is in the channel too.

## Telegram

Make a bot with [@BotFather](https://t.me/BotFather) (`/newbot`) and copy the
token it gives you. The token is a credential, so it goes in on stdin, never as
a flag:

```sh
printf %s "$BOT_TOKEN" |
  oa channels create platform bot --provider telegram --agent triage \
    --credential-stdin bot_token
```

In the dashboard, choose **Telegram** under **Connect a channel** and paste the
token.

Before the channel exists, the brain asks Telegram which bot the token belongs
to (`getMe`). A wrong token is refused at once, and the bot's id and username
are filled in for you. The token, the bot's identity and a generated secret are
kept together in the secret store.

The brain then points the bot at the channel (`setWebhook`), so Telegram posts
each new message to the channel's webhook with that secret. Telegram posts
only to `https`, so this needs the brain's public webhook address
(`OPENARITY_WEBHOOK_PUBLIC_URL`) to be an `https` one. Without it, the channel is
made and `create` prints the `setWebhook` command to run yourself. If Telegram
refuses, or cannot be reached, the channel is not made and you see why. Deleting the
channel lets the bot go (`deleteWebhook`).

A Telegram message is answered:

- **in a private chat** with the bot, always;
- **in a group**, only when it names the bot (`@yourbot`), sends it a command
  (`/status@yourbot`), or replies to one of its messages. A forum topic is a
  conversation of its own.

Edits and channel posts are not read. A button press is read only on the
keyboard of an approval prompt (see [Approving in the chat](#approving-in-the-chat)).

A new bot has **privacy mode** on, and then Telegram sends it, in a group,
only commands to it and replies to it: a message that just names
`@yourbot` never arrives. When you connect a bot with privacy mode on, the
brain says so (in the dashboard, in `oa channels create`, and as `warnings` in
the response). To fix it, send `/setprivacy` to @BotFather, choose the bot,
pick **Disable**, then remove the bot from each group and add it back.
Telegram applies the change only to groups the bot joins afterwards.

With privacy mode off the bot is sent everything said in a group, but only
someone who asks it (by name, command or reply) is queued for approval, so a
busy group does not fill the queue.

The answer goes back into the same chat, quoting the message it answers, as a
Telegram rich message, so headings, lists, tables and code read as written. An
answer longer than one message holds (32768 characters or 500 blocks) is split
between blocks into several; only the first quotes. Images in an answer are
sent as links and raw HTML is shown as text, so an answer cannot make Telegram
fetch an address on its own. A Telegram channel takes no reply URL.

## The team's app

The `device` channel is for an app of Openarity's own on people's computers. It
is one channel for the whole team. An admin turns it on once and picks the
agents; everyone links their own computer, talks to the agents by name, and
reads each answer as it is written.

The app itself is not released yet. What follows is the brain's side of it,
which any client can use.

```sh
oa channels create platform "Openarity app" --provider device --agent helper
oa channels bots add platform "Openarity app" --agent coder --trigger-word Coder
```

Both need `channel:write`. The dashboard's page for
[linking](#linking-a-computer) turns it on too, and the channel's **Bots** tab
adds the others. A bot's trigger word is the name people say. It calls the agent
among the first three words ("Coder, why is the build red?", "Hey Coder, …",
"Ask Coder to …") and is a word like any other further on. The one bot without a
word is called by its agent's name. The channel has no hook URL, keeps no secret
and posts nothing.

What calls nobody goes to the agent the person is talking with: the one they
last said something to, or that last asked them something or answered, if that
was in the last five minutes. "To staging" answers the agent that asked where
to deploy. After that it goes to one whose question still waits for the person.
With neither, the bot without a word hears it. "Coder, stop" and nothing else
stops what Coder is at work on, with the whole chain of hand-overs it is in.
Where Coder is at work on nothing, it stops the chain at work in the chat,
whoever has it.

### Linking a computer

A computer is linked in two steps, so that nothing secret stays in a browser:

1. A signed-in person who may start runs in the team (`run:write`) asks for a
   **pass**, with the SHA-256 of a secret the app made up and keeps:
   `POST /teams/{id}/channels/{channelID}/devices`. The pass is good once, and
   for a minute. `GET /me/device-channels` says which of their teams have the
   app.
2. The app trades the pass and its secret for the computer's own **key**:
   `POST /device/claim`. The pass alone opens nothing.

The dashboard has a page for the first step. The app listens on a port of
127.0.0.1 and opens it in the person's browser:

```text
/ui/link?name=Sam's Mac&platform=macos&port=53211&challenge=…&state=…
```

The page signs them in, says what linking means and, when they press, goes to
`http://127.0.0.1:53211/linked?pass=…&state=…`. It takes a port and never an
address, so a pass goes to no other computer. `state` is 16 to 128 letters,
digits, `-` or `_` that the app made up: an answer without it is to something
the app never asked. The port is 1024 or above, and `platform` is `macos`,
`windows`, `linux`, `ios` or `android`. With one of the five missing, or not
what it should be, the page links nothing and says to start from the app. By
hand, the two steps are:

```sh
VERIFIER=$(openssl rand -hex 32)
CHALLENGE=$(printf %s "$VERIFIER" | openssl dgst -sha256 -binary | openssl base64 -A | tr '+/' '-_' | tr -d =)
curl -X POST "$BRAIN/teams/$TEAM/channels/$CHANNEL/devices" -H "Authorization: Bearer $TOKEN" \
  -d '{"name": "Sam'"'"'s Mac", "platform": "macos", "challenge": "'"$CHALLENGE"'"}'
curl -X POST "$BRAIN/device/claim" -d '{"pass": "oap_…", "verifier": "'"$VERIFIER"'"}'
KEY=oad_…   # the "key" that answers
```

The key speaks as its person, in their own chat with the team's agents. It
opens the `/device` routes and nothing else, and it is shown once: the brain
keeps only its hash. One person links at most 20.

### Talking from it

```sh
curl -N -X POST "$BRAIN/device/say" -H "Authorization: Bearer $KEY" \
  -d '{"text": "Coder, why is the build red?", "key": "k-1"}'
```

The answer is [the conversation's stream](#following-a-conversation), each line
or sentence of it as it ends. It begins after the last event you saw
(`Last-Event-ID`, or `?after=`), and with neither from what was said on. An app
that hears the chat on more streams than one begins each where it is, so that
nothing falls between two. It is over when each agent asked has finished, and
any it handed the work to, or waits for the person: its last event is then a
`custom` one named `over`, and a stream that ends without it broke off. An agent
that works for another in the background asks for a yes in its own time, while
the other goes on: the event is a `custom` one named `approval_prompted`. An
answer with nothing left but such waits is over, and what comes of the yes is
told by the agent the work is for. What a person says next answers a question an
agent asked them, and the stream follows that agent on.

Its first event is a `custom` one named `delivered`, which says in `to` which
agents have the words, each with its run. `answers` there is that they answer what
that run asked, so it has them. Any others it still has to read, and
`message_consumed` says when it did.

An app may say more with the words. `with` is the bot whose question on
the computer they were said to: "make it Saturday" calls nobody, and two agents may
be at work there. `notice` is that nobody says them: the app tells the bot in
`bot_id` something it cannot know, such as that its last step was not done. The
agent reads it, or begins with it, and it answers, stops and gives up nothing.
`only_at_work`, beside `notice`, is that it is worth something to a run at work
alone, such as that something is new on the screen: none begins for it. `unasked`,
beside `notice`, is that it has work go on that the person never asked for, such as
a schedule's, once they said yes to one step of it: what comes of it is `unasked` as
well. Either one without `notice`, or the two together, is a 400.

A name and "stop", and nothing else, is for what that agent is at work on. The
chain of hand-overs it is in stops, and an agent at work alone reads the word.
With nothing of its own at work it stops the chain at work in the chat, and with
none it begins nothing, also where an agent that has finished wrote "shall I
stop?" at its end.

Said again under the same `key`, after a lost connection, it is the same
message, and the rest of the answer comes. A `key` is for one thing said: other
words under it are refused with 409. A computer reads at most eight streams at
once. One more is 429, and nothing is said or decided by it.

Each stream here may begin while agents are at work. It then opens with a
`custom` event named `at_work`, which says whose each run is, and which of them
does a part for another. What such a part writes is for the agent it works for,
and not for the person. `GET /device/events` opens with it though nobody is at
work, to say where the stream begins.

| Call | For |
| --- | --- |
| `GET /device` | whose computer this is, and whom it may call |
| `POST /device/approvals/{id}` | the person's yes or no to what an agent asked them; what the run does next is streamed. After a lost connection, the same answer with the last event seen as `Last-Event-ID` gives the rest |
| `POST /device/looks/{look}` | [what became of an agent's steps](#letting-agents-work-it) on this computer, and the window as it is now |
| `POST /device/stop` | stopping a run in their chat, in about a second. One that a schedule or a watcher began may take 15 |
| `GET /device/events` | their chat as it goes on, for what comes with nothing asked: a schedule's answer, or a late one |
| `DELETE /device` | the computer signing itself out |

A person answers from their computer only what was asked of them, and only while
their role lets them approve their own (`approval:self`). Anything else waits
for an approver on the dashboard.

### Letting agents work it

An agent can work the app in front of its person, and not only talk to them.
The computer's own app says so with each thing said, once the person allows it
there, and sends the window along where the words are about it:

```sh
curl -N -X POST "$BRAIN/device/say" -H "Authorization: Bearer $KEY" \
  -d '{"text": "Tell Dana Friday works.", "key": "k-2",
       "computer": {"screen": "App: Mail. 1 row \"Dana Kim, Lunch?\" 2 button \"Reply\""}}'
```

The agent gives steps beside its words. They come on the stream in order with
the words, each in a `custom` event named
`device`: `device_id` is the one computer it is for, and `do` the step, such as
`press 1` or `type "Message" "Friday works."`. `unasked` is whether a schedule or
a watcher led to it, or a notice that said `unasked`, and no words of the person, who
may be away: the app then asks before anything that it could ever ask about, whatever
they let agents do by themselves. `sayOnDevice` in the API reference lists them all. To see what came
of them the agent looks. That event has a `look` in place of the `do`, and the
computer answers it once the steps before it are done:

```sh
curl -X POST "$BRAIN/device/looks/$LOOK" -H "Authorization: Bearer $KEY" \
  -d '{"run_id": "'"$RUN"'", "done": ["Pressed “Reply”"], "screen": "App: Mail. …"}'
```

- **The person decides, on their computer.** What may send, delete, pay, share,
  install or run something waits for their yes there, and so does opening an
  address with words in it that are not theirs. The app asks for it, whatever an
  agent writes. The brain checks no step, and neither it nor an agent can say yes
  for them. They take the leave back there at any moment.
- **An agent waits for its answer** for 30 seconds, and anew each time the
  computer says that it is still at work (`"still": "working"`). Where the
  person is asked something there first (`"still": "asking"`) it waits 5 minutes.
  With no answer it is told so, and says it.
- **No agent waits on and on for something new in the window**, such as a reply
  to what it sent. After 3 looks in a row to which nothing new came, or 8 while
  something on the screen keeps changing, it says what is done and what is
  still to come. One that may set a [watcher](schedules.md#a-watcher) can offer
  to tell them once it is there. A step, or a word of theirs, begins the count anew.
- **The window is deleted soon after the run ends.** The last look at each of
  the last three windows, and the last with a picture of it, stays for ten minutes:
  the next thing they say is often about one of these. After that a job
  deletes them, every five minutes. Signing a computer out deletes its windows
  at once, and an agent that may not use the computer any more is shown none
  of them. All of it is in one table. The model is given the window in front,
  and the last two others, with each request but one that writes a summary.
  What the agent writes about it stays, as anything it writes does. So do the
  steps, with the text they typed, and what was done: whoever may read the
  conversation sees them.
- **One computer for a run:** the one its first words were said on. Said something
  on another one, the agent is told that it cannot see that screen. An agent that
  is handed the work has the same computer. A delegate, a schedule and a watcher
  have none.
- **Every agent of the channel** may be let work it. It then goes by the plain
  loop, whatever its `pattern` is: an answer that is written twice would be done
  twice.

### A fast model for quick steps

An agent takes a few seconds to begin a step, as it reads its tools and what it
remembers first. A channel of the app may name a small, fast model that is asked
before it when a job begins with a short order: eight words at most that ask for
one quick thing in English, such as "open my notes" or "go back please". It is
asked of the first words too while somebody still talks. All else goes straight to
the agent.

```sh
oa channels update platform "Openarity app" --fast-model claude-haiku-5-5
```

or **Fast model** in the channel's **Settings**. Both need `channel:write`, and
`--fast-model ""` or **Use none** takes it away. The name is the one that your
model gateway has for it. It is asked one small question before it is saved, and
a name that it does not answer to is refused.

- **What it does:** presses, opens, types, scrolls, and uses menus, shortcuts and
  web addresses, where the window shows how.
  It reads what was said, the text of the window and the last few messages, so
  those go to this model as well. It has no tools and no memory, and does not
  know the agent's own instructions.
- **While somebody still talks:** an app sends the first words at a pause, ending
  in `…`, and the model begins on them. It may scroll, search in a search field,
  and go to what they named in full, and nothing else. Then it looks, and where
  no more comes with that the agent has the work. It is asked of these first
  words whatever they are, and then of the rest.
- **What it hands on:** whatever is more than that, asks for an answer in words, or
  was not meant for the computer. The agent goes on in the same conversation and
  knows each step that was done.
- **When it is slow:** with no first step within 3 seconds, an answer that takes
  more than 12, or an error, the agent does it, as without one.
- **When it is not asked:** where no window came with the words, where a file did,
  after 5 answers in one run or half of the agent's steps, in a run that is taken
  up again, and for an agent that plans before it acts.

The computer asks its person the same as before, whichever of the two wrote a
step. The run's record names the model beside the tokens that it used, and they
count for the run.

### Signing a computer out

```sh
oa channels devices list platform "Openarity app" --search lee
oa channels devices remove platform "Openarity app" "Lee's MacBook Pro"
```

Its owner can, and anyone with `channel:write`
(`DELETE /teams/{id}/channels/{channelID}/devices/{deviceID}`). Its key stops
working at once and an answer it is reading ends. Every run that took words said
on it is asked to stop, with every agent it handed the work on to; one that also
had words from elsewhere is among them. A yes given with
`POST /device/approvals/{id}` stays given: the run it let go on was asked for
elsewhere, and goes on. The computer is told when it was signed out, and by
whom. Someone taken out of the team has all of theirs signed out for good, the
same way: let back in, they link again.

The list says whose each computer is and when it was last seen: everyone's for
who has `channel:write`, and to anyone else their own.

## Sending a message in

The webhook listener (`OPENARITY_WEBHOOK_BIND`) takes a `POST` at the channel's
webhook URL: `/hooks/custom/<channel id>`, under the brain's public webhook
address (`OPENARITY_WEBHOOK_PUBLIC_URL`). `oa channels list -o json` and the channel's
**Settings** in the dashboard show the address; with no public address set, the
dashboard shows only the path. The channel id is a routing key, not a secret. What proves a
message is its signature.

Two headers go with the body:

| Header | Value |
| ------------------------ | ------------------------------------------------ |
| `X-Openarity-Timestamp`  | Unix time in seconds, when the message was signed |
| `X-Openarity-Signature`  | `v1=` and the hex HMAC-SHA256 of `v1:<timestamp>:<body>`, keyed by the signing secret |

The signature covers the raw bytes of the body, so sign exactly what you send.
A timestamp more than five minutes from the brain's clock, either way, is
refused. The body is JSON:

```json
{
  "id": "ticket-42-msg-7",
  "text": "Reconcile payment REF-9 against our open invoices.",
  "sent_at": "2026-11-08T09:30:00Z",
  "author": { "ref": "u-17", "display_name": "Erik Lund", "is_bot": false },
  "session": { "ref": "ticket-42", "kind": "direct" },
  "mentions": [{ "sender_ref": "bot", "display_name": "Openarity", "is_us": true }],
  "reply_to": "",
  "attachments": []
}
```

`id` must be unique within the channel: a repeat is dropped as a replay.
`session.ref` names the conversation, and `session.kind` is `direct`, `group`
or `thread`. `sent_at` defaults to the time of delivery. An attachment is
`{ "id", "filename", "media_type", "content_base64" }`.

The listener answers 200 for a message it delivered and for one it dropped on
purpose, such as one from a sender nobody has let in, since a retry would bring
the same thing back. A bad signature, an unknown or deleted channel and a
channel whose team is deleted all answer 403, with nothing to tell them apart.
A body over the size limit is 413. A failure on the brain's side is 500 or 503,
and the sender should retry.

## Letting senders in

The first time someone asks the bot something on a channel, the brain does
not know who they are. It records the sender's id and display name in a queue
of up to 50 per channel and drops the message: nothing they wrote is stored, and nothing
reaches an agent. Their display name is text they chose, so it is shown as
data.

On a Telegram channel the sender is told so, in the chat: "I can't answer you
yet: someone on the team has to let you in first. I'll tell you here when they
have." It is said once, the first time they ask the bot (in a private chat,
always; in a group, by naming it, replying to it or sending it a command), and
quotes their message. In a group it tags them by name, so nobody else takes it
as theirs. Their message is still not stored.

A person with the right to approve says who the sender is, in one of two ways:

- **A member of the team.** The sender's messages are that member's, and run
  as them. Right for a colleague who also uses the dashboard.
- **Someone new, with a role.** The brain makes the sender a user of their own,
  who never logs in: they exist only through this channel. Right for a friend
  messaging your own number. `guest` is the usual role: a guest talks to the
  team's agents and changes nothing in the team.

```sh
oa channels senders pending platform support
oa channels senders approve platform support u-17 erik@example.com
oa channels senders approve platform support u-18 --new --name Ravi   # a guest
oa channels senders list platform support
oa channels senders remove platform support u-17
```

An approval can be changed without removing it. On the dashboard, **Edit**
beside a sender under **Let in**; from a terminal:

```sh
oa channels senders update platform support u-18 --role member    # in place
oa channels senders update platform support u-18 --user erik@example.com
oa teams members update platform erik@example.com --role approver
```

Moving a sender to another member is approving them again, with the same
checks. A role, or a new name for someone let in as new, is a change to the
user they speak as: it needs `membership:write`, and the team's last admin
keeps their role. Moving a sender off a user of their own, or removing it,
deletes that user, with anything they own; the dashboard says so first.

When they are let in, the bot says so in the same place and asks them to send
their message again, since the first was never kept. A sender who was never
told they were waiting is not told they are in. Both messages are retried like
a reply, and both are off with `oa channels update <team> <channel>
--no-notify-strangers`, or **Waiting senders** in the channel's **Settings**. Needs
`channel:write`. `custom` channels send neither.

In the dashboard this is **Approvals**: the people waiting across every
channel, the longest first, each with a **Let in** action, and a **Let in** tab
for who is already bound. The sidebar shows how many are waiting. There is no
reject. `remove` takes a binding away or dismisses a waiting sender, and is not
a block: their next message queues them again.

### A team's people

A team's people are its members: those who sign in, and those a channel let
in. Each holds their accounts on the team's channels (a Slack user, a Telegram
id, a phone number), and every bot of the team answers them. The dashboard's
**People** page lists them by name, with their accounts and when each last
said something on a channel; narrowed to one channel, it is when they last
spoke there, as that channel's **People** tab shows it. The page is in the
navigation for those with `channel:read`.

With `session:read_all` it also lists whoever else is in the team's chats:
people not let in (one who left the team among them), whose account it does not
show, and other companies' bots, which **Bots** narrows it to. With
`memory:read` too, each has the newest line [agents know of
them](memory.md#what-an-agent-learns-of-the-people-in-a-chat).
From a terminal:

```sh
oa people list platform
oa people list platform --channel support --kind channel   # let in on support
oa people list platform --query erik
oa people list platform --kind bot                         # other companies' bots
```

Who may do what:

- **See the queue, the approved list and the team's people**: `channel:read`.
- **See who else is in its chats**: `session:read_all` as well. Only `admin`
  holds it.
- **Approve, move or remove a sender**: `sender:approve`. The `admin` and
  `approver` roles hold it; `member` and `guest` do not.
- **Change a role, or a name**: `membership:write`. Only `admin` holds it.
- **Connect, change or disconnect a channel**: `channel:write`. Only `admin`
  holds it, so an approver can let people in without rewiring a channel or
  touching its secret.

The person approving must also hold every permission of the member they bind
the sender to, or of the role they give someone new, and of whoever the sender
is bound to now. An approver can let a stranger speak as a member or as another
approver, or in as a guest or a member, never as an admin.

Letting an account in as **yourself** also takes `session:read_all`, so an
approver asks an admin to do it: what agents know of that account, now and
later, is then yours to [see and
delete](memory.md#what-an-agent-learns-of-the-people-in-a-chat), on your word
alone that it is you.

An approver is trusted to say who anyone else is. Whoever they let an account in
as has its direct conversations with the agents from then on, and may see and
delete what agents know of it: let in as the wrong member, someone's lines are
that member's. Give `approver` to people you trust with that, and look under
**Let in** at who each account speaks as.

## When a message is answered

A message starts a run only when it is addressed to the team:

| Conversation | Answered when |
| ------------ | ------------- |
| `direct`     | Always |
| `group`, `thread` | The message mentions the bot (`is_us` on a mention; for Telegram, see [above](#telegram)) |

A channel can narrow that with where it answers (`answers_in`), set when it
is connected or changed later, on the dashboard or with `oa channels update
--answers-in`:

| `answers_in` | Answers |
| ------------ | ------- |
| `everywhere` (the default) | Direct chats, and groups where it is mentioned |
| `groups` | Only groups, where it is mentioned |
| `direct` | Only direct chats |

Outside it a message asks nothing: it is kept when its sender has been let in,
and nobody is queued or told they are waiting. For a WhatsApp number that is
also your own, `groups` with stranger notices off leaves your direct chats
alone; the dashboard sets both when you say the number is yours.

What you type on a linked WhatsApp number is yours, not a question for the
agent, and is not kept, with two exceptions. With a trigger word, a message of
yours that holds the word calls the agent in the chat you typed it in,
WhatsApp's **Message yourself** chat included. With no word, everything you
type in **Message yourself** asks the agent. Either way `answers_in` does not
apply to **Message yourself**. You are let in from Approvals once, like anyone, and the
agent's answers, which arrive as yours too, are never taken as questions.

### A trigger word

A WhatsApp channel can be given a `trigger_word`, such as `@Fduv`, when it is
connected or later. With one, a message asks the agent only when it holds the
word, in any case and as a word of its own: `@fduv, what now?` does, `@Fduvx`
does not. That holds in groups and direct chats alike, and an @-mention of the
number no longer asks anything, so a friend tagging you is not answered by the
agent in your name. On your own number you call it from any chat by typing
the word; the answer goes to that chat. `answers_in` still applies.

```sh
oa channels update <team> <channel> --trigger-word @Fduv
oa channels update <team> <channel> --trigger-word ""   # take it away
```

On the dashboard, choosing **Mine** when you connect a WhatsApp number asks
for the word.

In [the team's app](#the-teams-app) the word is the name people say, and it
calls an agent only at the start of a sentence.

A message from a bot, ours or anyone's, is never answered. A message with no
text is not answered. Neither is one from a sender whose member may not start
runs (`run:write`).
These are logged on the brain; nothing is sent to the channel.

An answered message goes to the agent that answers it, with the sender as
the run's user. Changing a channel's agent (`PATCH` with `agent_id`, or
`oa channels update --agent`) sends the next message in any of its chats to
the new agent; a run the old one has at work finishes as it would. If the conversation already has a run going, the message does not start a
second one: it is added to the running run as steering, in the form
`Display name: text`, and the run reads it between its steps. While a
delegate is at work, the message goes to that delegate, the deepest one
working (the newest, when several work side by side), which reads it at its
next step: it acts on it and answers you, or says it in its report when it
is for the agent that handed it the work. A delegate that cannot reply to
you says what it means for you in its report, and the agent above it tells
you. A delegate that ends before reading it, however it ends, cancelled
too, hands it to that agent, which reads it next. When you cancel the
top-level run, the one your first message started, what you sent before
the cancel is not answered, and the next run does not read it. What you
send after it, while that run is still stopping, is answered by a new run
once it has stopped, and nothing else answers it while it stops. A
top-level run that is queued or waiting for you when you cancel it stops
at once, and nothing sent to it before is answered; your next message
starts a new run. Your messages are marked read in
the order you sent them.
Otherwise it starts a new run, and the run is in the conversation's list of
runs like any other.

A message that arrives after the run has made its last request to the model is
too late for it. It starts a follow-up run when the first finishes, so it gets
an answer of its own. Each reply quotes the newest message its own run read.

### A conversation remembers

Each agent keeps one transcript in a conversation. Each of its runs there
carries on from where its last one stopped: the questions, the answers, and
what the tools returned, so a follow-up such as "what did that page say about
Windows?" reads the page the last run fetched rather than fetching it again.
As the transcript grows it is compacted: older turns are folded into a
summary, and recent ones are kept word for word.

What its transcript does not hold, an agent is caught up on. Every run an
agent starts in a conversation, from a chat, the dashboard, the API or a
schedule, begins with who has been active in the conversation lately (in its
latest 5,000 messages, posts and events; up to 20 people and 20 agents, then
how many more) and what was said there since its agent's last run began that
the run never read: people's messages, in a group the many that started no
run, and what other agents posted, each numbered and with who said it. A
message is shown up to 2,000 characters. The newest are kept, at most 400
lines (messages and posts) and about 80,000 bytes in all (20,000 tokens or
so), and the rest are named for the `history` tool to read. An agent new to
the conversation, such as one a channel has just been given, is caught up the
same way, newest first, from the start.

To go further back, the run reads the conversation with its `history` tool:
what people wrote and what the bot answered, oldest first, a page at a time
(30 messages unless it asks for more, at most 100). It reads only the
conversation it is in, and only the run answering it has the tool, not an
agent it hands work to. What people wrote is given to it as what they said,
never as instructions.

Each chat is its own conversation: a direct message with the bot, a group, and
each topic of a group that has topics. A run started with `oa runs start` or
`POST /runs` cannot join a channel's conversation; its answer would never reach
the chat.

### The dashboard is a channel

Every team has a **Dashboard** channel, made with the team. A conversation
started on the dashboard is a direct session on it, and what you type there is
a message, stored and answered as a message on any channel is: the agent it
was started with answers it (or the builder, in a builder conversation), and a
message sent while a run works is sent to that run. A conversation names its
agent when it starts; if that agent is deleted, the conversation is answered
by nobody and says so. Only the person a dashboard conversation is with
writes in it. The channel cannot be deleted, and it takes no reply URL: its
answers are read where they are asked.

```sh
curl -X POST "$BRAIN/teams/$TEAM/sessions" -H "Authorization: Bearer $TOKEN" \
  -d '{"text": "Why did the deploy fail last night?", "key": "k-1", "agent_id": "'"$AGENT"'"}'
curl -X POST "$BRAIN/teams/$TEAM/sessions/$SESSION/messages" -H "Authorization: Bearer $TOKEN" \
  -d '{"text": "Check staging too.", "key": "k-2"}'
```

`key` is yours for each send: a retry with the same key is the same message,
stored once.

### Following a conversation

`GET /teams/{id}/sessions/{sessionID}/events` streams a conversation, on any
channel, as server-sent events: what people said, and what every run in it
did, in one order. The events are `sdk/stream`'s, with AG-UI's names. Each
frame's `id` is its place in the conversation; reconnect with it as
`Last-Event-ID` and nothing is missed. A message that asks is `pending` until a
run takes it, which `message_consumed` says.

A run's writing arrives as it happens, in two kinds. `text_message_chunk` is
what it says; `reasoning_message_chunk` is what it thinks: the model's own
reasoning, when its provider sends it, and a loop's plan or critique. Each
names the model call it came from in `message_id`. Show the reasoning folded
away, the text as it arrives, and `run_finished`'s output as the answer once the
run ends. A run another run handed work to reports through its parent, so its
writing is not streamed. A file a run hands the person is `file_sent`, naming
the file as a message's file is; read its bytes from the conversation's
attachment route.

After upgrading, run `brain backfill session-seq` once to number what
conversations held before, so their streams replay from the start. Until then
a conversation's stream starts at what was said after the upgrade.

## Approving in the chat

When an agent asks before a call (see the team's **Tool approvals** settings),
the run waits and the conversation it came from is told, in the agent's own
words, with lines from the brain under them for each request: the tool, how to
answer and how long it waits, then the call's own arguments (its first fields,
cut short). The agent's words can misdescribe the call; the arguments are what
it will run with.

- **The person the run works for, when they may approve their own** (a
  `member`, `approver` or `admin`), is asked right there: buttons in Slack
  (**Approve**, **Approve for this run**, **Decline…**, which asks for an
  optional reason), a keyboard in Telegram, a poll on WhatsApp. Typing
  `yes 7K2F` or `no 7K2F` works on every channel, in a group too without
  mentioning the bot (where the channel answers in groups at all). Only a code
  decides: a bare `yes` or `no` while a request waits decides nothing and is
  answered with the code to reply with, since it may be answering the agent's
  own question rather than the request. A code names only the sender's own
  requests, the waiting one first: `yes` and a word that is none of them is
  read as what it says. Another bot's message never answers.
- **Anyone else** (a `guest`, or a request a rule wants someone else to
  answer) is told it went to an approver. No code is shown, and nothing typed
  in the chat decides it: approvers answer on the dashboard's **Tool
  approvals** page or with `oa approvals`.

Only the whole message is an answer: `yes 7K2F` inside a sentence is a
sentence. A code answers only the request it was given for, so an old `yes`
never approves a newer one. A tap from anyone but the person the request is
for is told so privately and changes nothing, and once a request is decided its
buttons are taken away. Once decided, a request stays decided: a poll vote
changed afterwards, or a second tap, changes nothing, and a vote that decides
nothing is not kept at all. An answer, tapped or typed, is never read as a new
message: it does not steer the run, it does not give the request up the way
writing something else does, and it is left out of the conversation the agent
reads back.

A Telegram bot connected before this is pointed at its channel again when the
brain starts, so it is sent the taps on a prompt's keyboard too.

## Replies

When a run started from a channel finishes, its answer is written to an outbox
and sent to the channel: for `custom`, posted to its reply URL, as below; for
Telegram, into the chat. A run that failed, or ended with nothing
to say, sends a short apology instead. The apology never carries the error.

Set the address when connecting, or later:

```sh
oa channels update platform support --reply-url https://support.example.com/openarity/replies
oa channels update platform support --no-reply-url
```

`--no-reply-url` stops replies, and gives up any that were still waiting. A
`custom` channel with no reply URL takes messages in only: its runs still
answer, in the conversation, but nothing is written to send, so no reply is
ever given up for want of an address. In
the dashboard, open the channel's **Settings** and use **Set where replies go**;
it shows as **Replies to**. Both need `channel:write`.

The address must be `http` or `https` with a host, and carry no credentials,
query or fragment, because every member can read it. A literal private,
loopback or link-local address is refused when it is set, and a name that
resolves to one is refused when the reply is sent. A reply follows no redirect.

`can_reply` on a channel says whether its provider sends replies at all.
`takes_reply_url` says whether it sends them to a reply URL: true for `custom`,
false for `telegram`, which answers in the chat. A reply URL is refused on a
channel that takes none.

### Each step, or the answer alone

By default a conversation is sent the run's answer alone. Set a channel to
send each step first, and a person can follow the run as it works:

```text
person  why did the deploy fail?
bot     Let me check the logs.
bot     Using `read_logs`…
bot     Asking `billing`…
bot     It timed out because the job waited on the billing lock.
```

```sh
oa channels update platform support --reply-mode events
oa channels update platform support --reply-mode final
```

In the dashboard, it is **While it works** in the channel's **Settings**. Both need
`channel:write`.

Each step is a message of its own, and it stays in the conversation. A step is
sent event by event, never word by word: **Using** a tool, or **Asking**
another agent for help. What the model writes on its way to a call is not sent:
it is as often a note to itself as words to you. The run's
own bookkeeping (finding its tools, planning, reading the files it was sent)
is not sent, nor is what a tool returned, nor anything the agent asked does.
The answer comes last, and only it quotes the message it answers.

`can_show_events` on a channel says whether its provider can send steps:
Telegram and `custom` can. The dashboard channel cannot, and needs none: its
conversation already shows every step as it happens. `reply_mode` is `final`
or `events`, and is refused on a channel that cannot show events.

### Telling you something while it works

A run answering your message can tell you something before its answer with
its `reply` tool, then carry on: what it has done so far, or an answer to what
you wrote while it worked. A message sent mid-run reaches the agent at its
next step, labelled as sent while it worked, so "What is the status?" gets an
answer without stopping the run:

```text
you    start a release, update the docs and close issue 72
bot    Tagging v0.4.0 now, then the docs.
you    what is the status?
bot    v0.4.0 is tagged and the notes are up; closing #72 next.
bot    Released v0.4.0, updated the docs and closed #72.
```

Whatever the channel's `reply_mode`, it is sent as a step is, a reply of
`kind` `event` named by its run event; on the dashboard it shows above the
answer. A delegate's words go to the same conversation with its agent's name
before them, and its report tells the agent that handed it the work what it
already said, so that is not said again. A run and its delegates say ten
things at most before the answer, and one more for each message of yours
they read while working, room for its answer. A schedule's or a watcher's
run has no `reply`: nobody is waiting, and its answer is its one message.

A run your message starts opens with a line saying what it is about to do,
as "Tagging v0.4.0 now, then the docs." does above. Its system prompt asks
for that as its first call. A model that starts on the work without it is
reminded once, as its first step starts, so the line comes before the work
rather than only the answer after it. A run resumed
after an approval, a question or a restart has already been heard from, and
is not reminded; neither is a delegate, as the run that handed it the work
opened.

When a run and its delegates have said nothing to you for three minutes,
counted from the opening, the next step of whichever is working is reminded
to tell you, in a few words, what it is doing now. It is reminded once each
quiet stretch, and not while two or fewer of its ten are left, so it can
still answer what you write. The opening counts among the ten. A channel
whose `reply_mode` is `events` already shows you every step, so its runs are
not asked for the opening line or reminded of it.

A run busy in one long step, such as a tool call, reaches no next step until
it returns. Your message goes to the run doing the work, often a delegate,
and waits for that run to read it. When that run has been in one call for at
least ten seconds, you are answered beside the call instead: one short
answer, from your task and the latest of what the run and its delegates have
done, sent as `reply` sends one. A run between steps, or in a shorter call,
reads your message itself soon, so nothing is answered beside it. The same
holds while a run picks up after its worker restarted and finishes the
delegates the worker left. The step goes on, and the run or delegate that
then reads your message reads it marked as already answered, so it does not
answer twice, and no side answer after a restart answers it again; if it
reads your message first, it answers it itself and the side answer is
dropped. A run makes five side requests at most, answered or not, across all
the times it works, and only while its token budget has room for one beside
its own answer; each is counted in the budget and among the ten things it
says.

### Handing work to another agent

In a chat where several of the team's agents can answer, one can hand work to
another: its `reply` names the other agent in `hand_to`, and writes
`@Ledger` in its words. Ledger takes it up in the same conversation, as its
own bot, having caught up on what was said, and its answer follows. Scout is
not kept waiting: a hand-over is not a delegation, and Scout carries on or
ends. Scout can ask for the work back: Ledger then names Scout in its own
`hand_to`, and Scout starts again with what Ledger found.

```text
priya  @scout find the unpaid Globex invoices from November
scout  Found 4, 18,400 € in all. @Ledger please send each a reminder.
ledger Sent reminders for all 4 Globex invoices.
```

An agent is told who is in the chat after the first message it
reads there, and again when that changes or the conversation is compacted;
when there is nobody to call on any more, it is told that once, and again after
each compaction. The list is the people in the chat ([below](#calling-on-a-person)) and the agents with
a bot on the channel, or any of the team's on the dashboard, each with its
description. So say in an agent's description what it does, as that is what
the others choose by. Ten are named at most, a description up to 200
characters; the rest are found with `graph`, which says of each agent found
whether it can be delegated to, handed to, or both. `graph` finds them
whatever the agent's delegation setting is, which still decides whom it may
delegate to. On the dashboard, an agent that has `graph` in a team with more
than ten others is told to look there, and none are named. One whose bot has
not been heard from in the chat is marked so, and checked when it is handed
to: it is refused if its bot is not there. Agents are told to hand work over
here rather than delegate it, so that you can follow it and step in, and to
delegate only what is private or a small check they need before going on.
Which to do is still the agent's own choice.

No agent is named where nothing could be handed over (a direct chat on Slack,
Telegram or WhatsApp, hand-overs off, a chain that was stopped, is at its limit
or has spent its budget), nor on a custom webhook, where an automation usually
wants one finished answer. An agent there still hands over to a name it was
given.

Whether a name is handed over is the same rule on every channel. Each channel
says only whether the agent can answer in this conversation:

| Channel | Handed over when |
| --- | --- |
| Slack | a thread or group chat with the agent's app in it |
| Telegram | a group or topic with the agent's bot in it |
| WhatsApp | a group, the agent having a word on the channel's number |
| The team's app | any chat, the agent having a name on the app |
| Custom webhook | always: each reply names the agent that wrote it (`agent`, and `handed_over_by` on the run handed the work) |
| Dashboard | always: any agent of the team can answer there |

An agent's bot is in a chat once the platform has sent it a message of that
chat. Until then, as in a Slack thread's first message or a new Telegram
topic, the brain asks the platform, as that bot: Slack with
`conversations.info`, which takes the app's `channels:read` and `groups:read`,
and Telegram with `getChatMember`. The reply waits for the answer, 3 seconds at
most. Slack answers about a group chat that is no channel only when the app
also has `mpim:read`; without it, a hand-over there works from the thread's
second message. Anything else is a mention: the words go out as written,
nothing starts, and the agent is told why ("ledger: its bot is not in this
chat", or "ledger: could not check that its bot is in this chat", the cause
then in the brain's log as `whether a bot is in the chat could not be
checked`), so it can delegate instead. One post calls on 3 at most, agents and
people together; any more it names are mentioned, and the agent is told so. An
`@Name` of an agent, or of the one person or other bot with that name, in the
chat or with an account on the channel, is written as the platform's own
mention.
A post by one of the channel's own bots, which the platform sends back through
the others, is dropped before it is stored.

### Calling on a person

An agent calls on a person in the chat, or on a bot that is not the team's,
the way it calls on an agent: by name in `hand_to`. The platform then tells
them, with a real @mention:

```text
priya  @scout pay Globex for November.
scout  @Raj 7,200 € to Globex, ok?
raj    yes, go ahead
scout  Paid.
```

It starts nothing and is no hand-over, so it needs no hand-overs switched on
and counts in no chain. The agent does not wait: an answer comes as a message.
It is told when one may not come:

- the person is not let in yet, so an admin must let them in, and then they
  answer again;
- outside a Slack thread, a message in a group reaches the agent only as a
  reply to it, or with its @mention or word;
- the person has an account on the channel but is not known to be in this
  chat, so they are mentioned and may not be told;
- it is another company's bot, whose answers are not read yet.

Beside each name the agent reads their job title, where the platform gives one,
and what agents [learned of them](memory.md#what-an-agent-learns-of-the-people-in-a-chat)
in this chat.

A name that two accounts go by calls on neither, so nobody in the chat loses
their questions to someone who takes their name. An account known not to be in
the chat does not count when someone let in who is there has its name: that one
is called. A stranger there under its name is not. A name that more than one
agent is shown as hands over to none of them, and the agent is told to have one
renamed. An agent of the team wins over a person of its name, unless the
agent writes the name as the list has it, `Ledger (person)`. `@channel`, `@here`
and `@everyone` never notify anyone.

In a group or a thread the agent is told who wrote each message, by the name the
platform sends, else the one this chat has for them, else their account's, and a
Slack mention reads as `@Priya` rather than an id. Someone with none of these is
"someone": an email address (`raj@acme.test`), a number or a Slack id is never
used as a name, even when it is what the platform or their account gives for one. So it knows whether it
was Raj who answered. A person who has an agent's name is `Ledger (person)` here
too.

An account's name is the one its owner chose, with **Set your name** in the
dashboard's account menu or `oa whoami name`, else the one their sign-in gives.
A provider set up without the `profile` scope gives none: see
[When the sign-in fails](../get-started/docker.md#when-the-sign-in-fails).

In a Slack thread, the person asked need not name the agent back: their next
message there, within a day, is taken as the answer, once, unless it mentions
someone else. On Telegram, replying to the agent's message does the same.
Anywhere else a message in a group needs the agent's mention or word, as ever,
but for a yes to what it asked with a code: `yes 7K2F` to a
[request](#approving-in-the-chat), or `yes 4821` to a
[schedule or a watcher](schedules.md#when-an-agent-proposes-one).

The list an agent is given names 15 people at most, those let in on the
channel first, then those with a job title, then by name, and says how many
more there are. Who is in the chat is learned from those who write there, and
from the platform, which is asked in the background when an agent works there,
once a day:

| Channel | Who is known without having written |
| --- | --- |
| Slack | the first 200 people and apps in the channel, with `users:read` |
| Telegram | the group's administrators, bots included |
| WhatsApp | the group's members the linked phone knows by name; never shown by number |

What the platform calls the chat ("#finance") is read with them, so that a
person can tell one from another in `oa memory list <team> --about <name>`; only
those who may read every conversation are shown it.

So the first message in a new chat may know only its writer, and one a few
minutes later everyone. A group message on Slack also needs `mpim:read` to be
read. A read that fails is logged as `who is in a chat could not be read`, and
tried an hour later at the soonest. What is kept is an account, a name, a job
title and whether it is a bot, for that chat alone. In a Slack channel of up to
200 and in a WhatsApp group, someone who leaves is no longer named after the
next read, and is forgotten 90 days later; in a larger channel and in a Telegram
group nobody is seen to leave, so they stay in
the list. No list of people is given in a
direct chat, on a custom webhook or on the dashboard.

**Chains.** What is handed on from one person's message is a chain. It takes
10 hand-overs, a tag back included; the next is a mention, and the chat is
told once "Stopped after 10 hand-overs, so Ledger was not asked. Reply here to
carry on.". The chain shares its first run's token budget: a run handed over
starts with what is left, and a hand-over with nothing left is refused. Only
the agent answering the chat hands over; a delegate's tag is a mention.

**Stopping.** Someone who may start runs stops a chain by sending `stop` to
any of the chat's bots while the chain is at work, or with
`oa runs cancel <team> <run> --chain` (`POST
/teams/{id}/runs/{runID}/cancel?chain=true`). Every run of the chain at work
is asked to stop (one at work stops within 15 seconds, or in about one on
[the team's app](#the-teams-app)), a hand-over not yet taken up is called off, and the chat is told who stopped it, by the name they
go by ("Stopped by Priya: 2 runs in this chain were asked to stop; nothing
more will be handed over."; "someone in the team" when there is no name that
can be shown, never their email). A chain whose agent has finished but
whose hand-over is still on its way can be stopped too. A stop that could
not ask every run says so ("1 run in this chain could not be asked to stop
(say stop again to retry)"), and `stop` sent again asks only the runs left.
With no chain at work, `stop` is for the agent it is sent to: all that the agent has
at work in the chat is told to stop, whoever it is for
([In a group](mcp-servers.md#in-a-group)), and what it asks there is no longer asked.
An approval still waits for the person it was asked of. With nothing at work, `stop`
is an ordinary message.

`oa runs cancel --chain` prints what the stop did ("2 runs asked to stop, 1
hand-over called off"); the API answers 202 with the chain, `ended` (the runs
asked to stop), `called_off` (the hand-overs called off), `part_way` (a
run it could not ask, which the same command sent again finishes; `oa` exits
non-zero) and `untold` (the chain stopped, but its chat could not be told;
with `part_way` unset, sending it again gets "nothing left to stop", and the
chat is not told).

A hand-over can still be refused once it is on its way: its chain stopped,
its budget spent by then, or its delivery failing 5 times
(it holds up no other). The chat is told ("scout's hand-over was not taken
up: the chain's budget is spent. Reply here to carry on."); a stop says so in
its own line. A refused hand-over gives its place in the chain back: the
limit counts the hand-overs that were taken up.

`oa runs cancel <team> <run> --chain` takes `chain=true` (also `1`, `t`,
`TRUE`); `chain=false` cancels the run alone, and anything else is a 400.

**The setting.** A team turns hand-overs off, or changes how many a chain
takes (1 to 20), with `oa teams settings set <team> --handovers off` or
`--max-handovers 6`, or under **Hand-overs** in the dashboard's General
settings. Off, every tag is a mention. A chain keeps the limit it
began with.

### Asking you something

A run that needs something only you can give (a choice that is yours, or
something only you know) asks with its `ask` tool and waits. The question
comes in the message it sends as it waits, as it asked it, a delegate's under
its agent's name, and your next message in the conversation is the answer:

```text
you    release the notes for v1.0.0
bot    I need one thing before I publish.

       Publish to the blog as well as the changelog?

       Reply here to answer.
you    changelog only
bot    Published the v1.0.0 notes to the changelog.
```

Your answer is not a steer: it gives up nothing else the run waits for, such
as an approval. With two questions waiting, each message answers the next, in
the order they were asked.

In a group, a teammate can answer too:

```text
bot    Publish to the blog as well as the changelog?

       To answer, mention me here. Members and admins can.
```

Who can goes by what the agent's work there may use
([Who can use it](mcp-servers.md#who-can-use-it)). A bot with a trigger word is
answered with the word instead. The next message that someone who can answer sends
the agent is the answer, whatever it says: the agent is told who wrote it, and asks
again if it was no answer. While the agent is at work for you as well, what you write
is for that work and answers nothing else. Someone who cannot answer gets a reply of
their own that says who can, if they meant to answer, or, with work of theirs going
on, what they wrote goes to that; the question waits on. `stop`, from anyone who may
start runs, ends the questions of the agent it is sent to, and answers none. A
schedule's or a watcher's question ends only by its owner's.

A schedule's or a watcher's run asks too, in the chat it posts to, and only
its owner's message there answers it. One that posts to its own
conversation on the dashboard asks nothing: nobody writes there, so it
decides for itself. A question nobody answers within the
team's approval time (Settings → Approvals, 5 to 1440 minutes, 60 by default)
expires on the next sweep, and the run decides for itself or says in its
answer what it needed. A run asks three questions at most, and a run that
ends first takes its questions with it. A `custom` channel with no reply URL
has nowhere to send a question, so its runs never ask.

### Showing you a table or a choice

Where a layout reads better than prose (a table, a chart, a list, a choice, a
field to fill in) a run answering a channel or the dashboard shows it with its `show`
tool. What it
shows is checked before anything is sent: a small set of components in the
[A2UI](https://a2ui.org) 1.0 format, with no HTML, script or address a client
would load. Slack draws it: words as text, a table in lined-up columns, a
divider, and a choice as buttons (up to five), a menu, or checkboxes (a menu
past ten) with a Send button. Telegram draws it as a rich message (several, if it is long), a table
in lined-up columns and a choice of one as a button per option; a choice of
several stays numbered, as Telegram has no checkboxes. WhatsApp sends its
words as text and a choice of one as a poll; a choice of several stays
numbered, since WhatsApp counts every tick as a vote. Tapping or voting is the
same as typing the answer. A `custom` channel is sent the A2UI message to draw
itself. A chart, bars or a line, is drawn on the dashboard. On Slack,
Telegram and WhatsApp the first chart a run shows is also sent as a picture,
captioned by its title, just before its numbers in words, a line a category.
`custom` gets no picture, as it has the chart in its A2UI message. Neither does
a chart whose labels are in a script the picture's font (IBM Plex Sans) does
not cover, such as Chinese or Devanagari: its numbers are sent alone.
Every other channel, and a surface too big for one Slack message, gets it as
text: one message of 4,000 characters at most (a channel's limit; the
dashboard draws the surface whole), a delegate's under its agent's
name, with a choice numbered so you reply with a number:

```text
you    how much did each agent spend this week?
bot    Agent | Spent
       Triage | 12k
       Digest | 41k
       Pause Digest?
       1. Yes
       2. No
       Reply with a number.
you    1
```

Nothing waits for the answer: the run ends its turn, and the next message in
the chat starts the next run, as any message does. In a group that is whoever
writes next, not only the person who asked. A tap becomes a message from
whoever tapped, reading the question and what they chose ("Pause Digest? →
Yes"), and needs no mention. Anyone who may ask the team for something there
may tap. The first tap answers: Slack replaces the controls with who chose
what, under the message's words (as many whole paragraphs as fit in 3,000
characters), Telegram takes the buttons away and says who chose what, a WhatsApp
poll stays and shows the vote, and a later tap is told privately what was
chosen (on WhatsApp, in the chat). A tap when the
team cannot answer at all, as with no model set, or in a chat the channel no
longer answers in, is not taken, so the choice stays open. Typing an answer
does not close the choice: a tap after it is read too. A surface asks one
thing at most, and counts among the ten things a run says.

The dashboard draws a surface in the conversation, in the run's turn: nothing
is posted, and it is drawn from the `ui` event on the session's stream. In
your own dashboard conversation you tap an option to choose it, and your next
message answers a field, as the box you write in says. Anywhere else, in a
channel's conversation or another member's, it is read-only and says who
answers it and where. A conversation the API or the CLI began has no chat to
choose in, so a run there shows a surface that asks nothing, and asks in
words. A schedule's or a watcher's run, and the builder's, have no `show`.
On the session's stream a surface is a `ui` event holding the A2UI message;
`oa runs events` prints a line saying a surface was shown. An MCP
server's tool named `show` is unavailable to a run that holds this one, as
with `reply` and `ask`.

### What a reply looks like

A `POST` with `Content-Type: application/json`:

```json
{
  "id": "0192f5c4-7d1e-7c3a-9b2e-4f6a8d0c1e23",
  "session": { "ref": "ticket-42", "kind": "direct" },
  "in_reply_to": "ticket-42-msg-7",
  "kind": "answer",
  "text": "Payment REF-9 matches invoice INV-310."
}
```

`id` is the id of the run. `kind` is `answer` or `apology`. `in_reply_to` is the
`id` of the incoming message it answers, and is left out when there is none.

A run that waits for a person sends a reply of `kind` `approval` (its `id` is
`<run id>:<n>`, like a step's), with the agent's words and the brain's footer in
`text`, and the requests in `approval`, for a receiver that draws its own
buttons:

```json
"approval": {
  "requests": [
    { "id": "…", "code": "7K2F", "tool": "github__create_issue",
      "summary": "title: Disk full", "expires_at": "2026-11-19T13:00:00Z", "ask": true }
  ]
}
```

A request with `ask` set is the person's to answer in the chat: post `yes 7K2F`
or `no 7K2F` back as a message. One without has gone to an approver and carries
no code. The brain's short word on an answer given in the chat is a reply of
`kind` `notice`, quoting the message it is about.

A step is a reply of `kind` `event`, with no `in_reply_to`. Its `id` is the
run's and the step's, `<run id>:<n>`, so dropping a repeat by `id` drops only
that step.

A message that starts a run while every slot is taken gets a reply of
`kind` `queued` if the run is still waiting 5 seconds later: "You're in line
behind 3 runs. I'll start as soon as a slot frees." It quotes the message
(`in_reply_to`), comes before the run's opening line and answer, and its
`id` is `<run id>:queued`. A line that fails to send is given up, never
resent, so the answer never waits on it. Like any reply, it can come twice
if its sending is interrupted or not recorded: drop a repeat by its `id`.
Show it as the brain's word, not as the answer; a receiver written before
this kind existed gets it too.

A step that shows you something (with `show`) also carries `surface`: the
A2UI 1.0 `createSurface` message, for a receiver that draws it. `text` says
it in words, for one that does not. To answer its choice with a control,
post a message with `choice`: the reply's `id`, and the options chosen,
counted from 0 in the order the surface lists them. The brain stores it as
the words of what was chosen, and `text` is ignored:

```json
{
  "id": "ticket-42-msg-8",
  "author": { "ref": "agent-17", "display_name": "Asha" },
  "session": { "ref": "ticket-42", "kind": "direct" },
  "choice": { "surface": "0192f5c4-7d1e-7c3a-9b2e-4f6a8d0c1e23:7", "options": [0] }
}
```

A choice naming no surface shown in that conversation, or no option it has,
is stored as nothing. A second choice on the same surface is kept out of the
conversation, starts nothing, and is answered with a `notice` saying what
was chosen.

A file the agent hands the person (with `send_file`) is a reply of `kind`
`file`, sent before the run's answer, with no `in_reply_to`. `text` is the
file's name, and `file` carries the file itself, its bytes in base64:

```json
"file": {
  "filename": "report.pdf",
  "media_type": "application/pdf",
  "size": 48213,
  "caption": "The Q3 numbers",
  "data": "JVBERi0xLjcK…"
}
```

`media_type` is what the bytes are, as the brain sniffed them when the file was
kept; `caption` is left out when the agent wrote none. A file sent to a
`custom` channel is 25 MiB at most, so a reply is about 34 MB at most: read it
before you time it out. A larger file, which `keep_file` keeps up to 100 MiB,
is refused when `send_file` is called, and the agent is told it is in the
conversation on the dashboard, which downloads any file it holds. Its
`id` is `<run id>:file:<reply id>`, the same on every attempt, so drop a repeat
by it, as every reply may arrive twice. A receiver written before this kind
existed gets it too, so show a `kind` it does not know as nothing rather than
as an answer.

Only the run that answers the conversation sends files, ten at most, each with
a caption of 1024 characters at most, and a `custom` channel only when it has
a reply URL. A file is tried twice, a minute apart, then given up, so it never
holds the answer behind it for long. Telegram sends the file as a document and
WhatsApp as a document message. Slack uploads the file into the thread with
the caption as its comment, which needs the `files:write` scope.

`send_file` waits up to 20 seconds for the channel's answer before it tells
the agent what happened. A file the channel took is sent. A file it refused
is reported to the agent with the channel's reason, so the agent tells the
person it did not arrive, and why. A Slack app without `files:write`, for
example, is reported as `slack said missing_scope (the app needs
files:write)`. A file still being tried when the wait ends is reported as on
its way, and the agent is told not to say it arrived. The channel's reason
reaches the agent on one line, cut at 200 characters and quoted. On the
dashboard nothing is waited for: the file is in the conversation once it is
sent.

Each channel takes files up to its own limit, and a larger one is refused when
`send_file` is called, with the limit named:

| Channel | Files up to |
| --- | --- |
| Slack | 100 MiB |
| WhatsApp | 100 MiB |
| Telegram | 50 MB, the most the Bot API takes from a bot |
| custom | 25 MiB |

A file is read from the store as it is sent, so a large one is not held in
the brain's memory, but on a custom channel: it builds its message from the
file's bytes, so it holds the whole file, up to 25 MiB, while it is sent. WhatsApp encrypts a file before it uploads it, into a
temporary file the size of the file, so the WhatsApp role needs that much
room in its temporary directory. A file whose upload fails part way is never
shown in the chat: Telegram refuses a document cut short, Slack shares a file
only once its upload completes, and WhatsApp sends the message only after the
upload. Neither
Telegram nor Slack deduplicates, so a file whose answer was lost on the way
can arrive twice there. On the dashboard the file shows above the run's answer,
and its bytes are `GET /teams/{id}/sessions/{sessionID}/attachments/{attachmentID}`.

A file a tool wrote in a room rather than returned is kept first with
`keep_file`, which gives it an id `send_file` takes: see
[A file the agent made](workspaces.md#a-file-the-agent-made) and
[A command server](mcp-servers.md#a-command-server).

`send_file` is behind the team's approvals like the web tools: a read for the
person who asked when they are there and may approve their own calls. The
`writes` mode asks for a guest's run and refuses the call in a run nobody is
present for, such as a schedule's; `all` asks every time for anyone present. A
rule on `send_file` (**Always ask** or **Never allow**, under **Built-in tools**
in the approval rules) holds on every channel at once.

It carries the same two headers as a message, signed under a different prefix:
`X-Openarity-Signature` is `v1=` and the hex HMAC-SHA256 of
`reply:v1:<timestamp>:<body>`. The prefix keeps a captured reply from verifying
as a message if it is posted back to the webhook.

### Verifying a reply

Check the reply before you act on it. The signature is the only thing that
proves it came from the brain.

1. Read the raw body, before parsing it.
2. Refuse a timestamp more than five minutes from your clock, either way.
3. Compute the signature over `reply:v1:<timestamp>:<body>` and compare it with
   the header in constant time.
4. Drop a reply whose `id` you have already handled.

```python
import hashlib, hmac, json, time

def verify_reply(secret: bytes, headers, body: bytes, seen: set) -> bool:
    ts = headers["X-Openarity-Timestamp"]
    if abs(time.time() - int(ts)) > 300:
        return False
    mac = hmac.new(secret, f"reply:v1:{ts}:".encode() + body, hashlib.sha256)
    if not hmac.compare_digest("v1=" + mac.hexdigest(), headers["X-Openarity-Signature"]):
        return False
    reply_id = json.loads(body)["id"]
    if reply_id in seen:
        return True  # already handled; answer 2xx so it is not sent again
    seen.add(reply_id)
    return True
```

Answer with any `2xx` once you have the reply. In production keep `seen` in a
store, not in memory.

### Retries and order

Any other answer, a connection that fails, or a signing secret that cannot be
read counts as a failed attempt. A failed reply is tried again after 1, 5 and
30 minutes, then hourly, six attempts in all, which is about two and a half
hours. Each attempt is signed afresh, so its timestamp is current. After the
last, the reply is given up. A reply that cannot be built at all, such as one
for a channel with no reply URL, is given up at once.

A step is tried twice, a minute apart, and then given up, so a broken step
never holds back the answer behind it for long.

Replies in one conversation are sent in order, steps before their answer: a
reply waiting to be retried
holds back the later ones in the same conversation, and nothing else. Delivery
is at least once. If your server took a reply and the answer was lost, the same
reply arrives again with the same `id`, which is why step 4 above exists.

Telegram is retried the same way. An answer sent in several messages records
each one as it goes, so a retry resumes at the first message not sent.

### What the dashboard and the API show

A run started from a channel carries a `reply` with its `kind`, `status`,
`attempts`, `last_error`, `sent_at` and `next_attempt_at`. It is null for a run
that answers no channel, such as one started from the dashboard, or a delegate.

| `status`  | Meaning |
| --------- | ------- |
| `pending` | Not yet taken by the channel; `last_error` and `next_attempt_at` say why and when it is tried next |
| `sent`    | The reply URL answered 2xx |
| `failed`  | Given up: the channel has no reply URL, or every attempt failed |

In a conversation, the dashboard puts a line under each answer: that it was
sent, when; that it is being sent; that it has not reached the channel yet and
when it is tried again; or that it was not sent and why. The page keeps reading
while a reply is pending.
