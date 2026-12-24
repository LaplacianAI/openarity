# internal/gateway — decisions worth not relitigating

Read on demand from [AGENTS.md](AGENTS.md): before changing the gateway's design, a boundary, or a rule there.

## Result{} is "nothing to do"

Most of what a busy webhook receives is not a message — a reaction, an edit,
someone joining a room. The zero `Result` is the correct answer, not an error.

`Result.Ack` exists for one reason: Slack refuses to save a webhook URL until
the endpoint echoes its `url_verification` challenge back in the response. The
adapter *returns* the bytes and the handler writes them, so the adapter still
cannot set a status, stream, or hijack the connection. When one provider needs
an escape hatch, widen the return value, not the capability.

It is `Ack` and not `Reply` because `Reply` is the name the outbound seam will
want. The agent's answer is a long-running job — a workflow that finishes
minutes later and posts through the provider's API on a new connection. It
cannot ride this response, which is closed within seconds. Two directions, and
they are not symmetric: inbound is synchronous and mandatory, outbound is
asynchronous and optional.

## Validate belongs to Inbound

`Inbound.Validate()` holds the rules the handler depends on: an `ExternalID`,
an `Author.Ref`, a `Session.Ref`, a known `Kind`, and a `SenderRef` on
every mention. Written once, because they are the same rules whoever produced
the message.

It is **not** a `Provider` method. Every implementation would be identical,
which makes it a shared function wearing an interface — and an adapter could
stub it to `return nil`, which is the same bug in a new place. A method on
`Inbound` cannot be overridden by an adapter.

The dividing line: **rules about the type live on the type; rules about the
format live in the adapter.** `ExternalID` must be non-empty whoever produced
the message. `sent_at` must be RFC 3339 because *our JSON* says so, and Slack
sends a float string — so that rule stays in `custom`.

The handler calls `Validate` on everything `Parse` returns, in `resolve`, and
that is the only production call site. Adapters do not call it themselves: a
rule each implementer must remember to apply is documentation, not enforcement.
`providertest` checks it too, but the suite is opt-in and so cannot be the
guarantee — the handler is on the path every message takes.

A message that fails is dropped and logged; the rest of the batch survives, and
its sender is *not* queued for approval. An adapter bug must not be able to
fill a channel's pending list.

## A channel has sessions; a session has messages

`Session.Ref` answers "which conversation is this", and the adapter is the only
thing that can answer it. Same ref, same conversation. New ref, new one.

| platform | situation | ref | kind |
| --- | --- | --- | --- |
| Slack | DM with the bot | `D01ABC` | `direct` |
| | a channel | `C01ABC` | `group` |
| | a thread in it | `C01ABC:1699999999.0001` | `thread` |
| | group DM (`mpim`) | `G01ABC` | `group` |
| Telegram | private chat | `4471122` | `direct` |
| | a forum topic | `-1001234567:42` | `thread` |
| WhatsApp | anyone | the phone number | `direct` |
| custom | whatever downstream sends | `ticket-4821` | its choice |

`EnsureSession` is find-or-create and "somebody spoke" in one statement, so a
message never arrives at a session that does not exist and the session's place
in the list is always the last time it was used.

**A provider gives you identity, never episode.** It tells you which room and
which person; it does not tell you where one conversation stopped and the next
began. Only a clock can, and only for the adapters that need it:

- A **Slack thread** ends on its own — the ref stops being used.
- A **Slack DM, a Telegram chat, an untreaded channel, any WhatsApp
  conversation** never end. One ref, forever, which is a relationship rather
  than a conversation.

Three of Slack's four conversation types are in the second group. Threads are
the exception that makes "one session per ref" look sufficient, and they are
what you will test with.

So `sessions` carries `status` and `last_message_at`. A person's message on a
channel, the dashboard's included, bumps `last_message_at`; an agent's post does
not. The lists order by it. `status` is still only `open`, though the lists
already filter on it. The unique index is partial — `WHERE status = 'open'` —
which today means exactly one session per conversation and find-or-create is
unambiguous. When an idle sweep lands, the same index lets the next message open
a second row for the same ref, and `EnsureSession` does not change. That is the
whole reason the columns are there before anything uses them.

**A session belongs to a team, not to a channel.** A channel is one way a
session starts; the dashboard and the API are others, and neither has a webhook
behind it. It is also what a workspace or a sandbox will hang off, which is why
it is a row with an id rather than a grouping derived from messages.

`sessions.team_id` duplicates what `channels.team_id` already says whenever
there is a channel. The database keeps them equal rather than trusting every
writer: `channels` has a `UNIQUE (id, team_id)` for a composite foreign key to
reference, so a session naming a team its channel is not in cannot be written.

**`messages` still carries `channel_id`.** Not for convenience — the unique
index that makes retries free is `(channel_id, external_id)`, because a
provider's message id is unique within its channel and not within a session. A
redelivery arriving after a session closed would otherwise be stored twice.
Denormalise when a constraint needs the column, not when a query would find it
handy.

## Attachments are named here and fetched later

`Parse` cannot download, so an attachment it produces is a `Ref` plus what the
provider claimed about the file:

```go
type Attachment struct {
	Ref              string
	ClaimedFilename  string
	ClaimedMediaType string
	ClaimedSize      int64
}
```

Three of those four fields are chosen by whoever sent the message, and the
names say so. The ingest path re-derives the type from the bytes it actually
received and enforces `objects.MaxAttachment` against the bytes it actually
counted — `ClaimedMediaType` and `ClaimedSize` are a hint for logging and an
early cheap refusal, never the value that gets stored.

`Ref` is the exception: it is the only field the handler trusts, because it is
the only one it cannot work without.

**Fetching is a separate, optional interface.**

```go
type Fetcher interface {
	FetchAttachment(
		ctx context.Context, req WebhookRequest, ref string, creds Credentials,
	) ([]byte, error)
}
```

Optional rather than a `Provider` method, for the reason under "Not here" in
[AGENTS.md](AGENTS.md): a provider with no concept of an attachment has nothing to implement, and
a stub returning `nil, nil` is a missing feature that reads as an empty file.
`providertest` checks both directions — refs with no `Fetcher`, and a `Fetcher`
nothing will ever call.

**It takes the request, not only the ref.** A ref alone is enough for Slack,
whose refs are file ids you hand back to its API with a token. It is not enough
for a provider whose bytes arrive inside the delivery, where the ref means
nothing without the body it came in. That is what `custom` exposed and three
downloading adapters would have agreed to get wrong together.

**Fetching happens inline, between resolve and the write.**

```text
Parse -> resolve (drops strangers) -> fetch (network) -> Deliver (write)
```

Both boundaries are load-bearing. *After* resolve, because resolve is what
drops an unapproved sender and a message that failed `Validate` — fetching
before it lets a stranger who was never approved for the channel make us
download and store bytes under a team's key, objects no row will ever name.
*Before* the write, because a download must not hold a row lock open.

**A file the provider holds is downloaded, and the adapter still holds no
client.** `Downloader` builds each request (the first from the ref, each next
from the answer before) and the ingest sends them with the reply client:
public addresses and the operator's `MCP_PRIVATE_NETWORKS`, no redirect,
exactly what a reply may reach. Telegram
is two requests: `getFile` for a path, then the path under the bot's token.
No error quotes a request's URL, since a provider's carries its token.
Considered: `Fetcher` doing the network itself, which hands every adapter a
client; and one request per file, which Telegram's API does not allow.

It is bounded by `fetchBudget`, two seconds for the whole delivery and one for
a single file. Those numbers come from the ack window rather than from what a
download needs: Slack allows three seconds. Sized this way, inline fetching
cannot blow an ack — and a file that does not fit is dropped with a log line,
which is the signal that the provider needs a queue rather than a bigger
constant. Raising them past the ack window trades a lost file for a lost
message and an endpoint the provider eventually disables.

A provider whose webhook waits for its answer may say so (`Budgeted`):
Telegram gives its files six seconds each and eight in all, since a slow
answer only holds back the bot's next update. Considered: a queue that
fetches after the message is stored, which needs the run to wait for it;
"attachment budget exhausted" in the logs is when that becomes worth it.

**A file not kept is said to the run.** Each is a sentence in
`Delivery.Missed` ("film.mov is video/quicktime, which is not accepted",
"report.pdf could not be fetched"), and the run's input ends with them, so the
agent tells the person rather than answer as if it had seen the file. A
message whose every file was missed is still answered for that reason.

**A failed fetch is a log line; a failed row is an error.** They look
symmetrical and are not. A file that 404s would 404 on every retry, so the
message is stored without it and the answer is 200. By the time a row is being
written the bytes are already in the bucket, so a failure there has to be a 500
— answering 200 leaves an object nothing names and a message nobody has. The
replay skip is what makes that retry safe.

**A replay writes nothing, and that is not only about the message.** The fetch
step has no memory: a redelivery downloads the same file again and stores it
under a fresh object key. Without the skip, that second key gets a row and the
first object is orphaned — and deleting the message later cascades the row away
and leaves the bytes forever.

**A ref is unique within one delivery.** `FetchAttachment` gets a ref and
nothing else, so two attachments sharing one means the second resolves to the
first one's bytes and is stored under the second one's filename — an ingest
that succeeds and is wrong. The suite asserts uniqueness; adapters that build a
ref with a fallback have to check the *computed* ref, because an id can collide
with another attachment's fallback form.

## A reply is built by the adapter and sent by the gateway

Considered: `Reply(ctx, ch, out, creds) error`, the adapter posting with an
HTTP client it was given. Refused because it hands every adapter — code
written against someone else's documentation, often by whoever wanted that
platform — a client that can reach the network, which is the capability this
package exists to withhold. The pure form keeps the address check, the
no-redirect rule and the error text that reaches `last_error` in one place,
and makes `Reply` testable the way `Parse` is.

What it costs: a provider that answers 200 with an error in the body (Slack's
`"ok": false`) needs to read the response. It is a field rather than a
method: `OutboundRequest.Accepted`, set by the pure `Reply` and called by the
poster with the answer, so the adapter still never holds a client.

Ordering is a claim condition rather than a worker per conversation. The
tombstone sweep's rule — no ordering, because deletes commute — does not hold
for replies, and a `NOT EXISTS` over the session's older pending replies gives
the order without a partition scheme to run.

## A run's steps are replies, sent through the outbox

A channel's `reply_mode` is `final` (the answer alone) or `events`: each
step a person would follow is a message of its own, then the answer. The
choice is the channel's, on every provider; a provider renders a step through
its own `Reply`, as kind `event`, and marks itself an `EventReplier`.

Considered first: token-by-token drafts (Telegram's `sendMessageDraft`, a
typing indicator in a group), sent best effort from the worker. Refused: a
draft is a 30-second preview Telegram removes when the answer arrives, exists
only in private chats, and has no equivalent on most platforms. Event by
event fits every chat, and a step that stays is the history of how the answer
was reached.

A step that stays must survive a restart and a 429, and never arrive after
the answer, which is what the outbox already does: oldest first within a
conversation, under a lease, at least once. So a step is a `replies` row
(`event_seq`, the run event it came from; one answer per run, any number of
events), written after its run event so a channel never shows what the
stream does not. A step is tried twice, not six times: a broken one must not
hold its answer back for hours. Each is kicked under its own workflow id,
since a second kick under the run's would be the first one again.

Which steps are sent, and their words ("Using `<tool>`…", "Asking
`<agent>`…"), are the runtime's: every platform says the same. Bookkeeping
tools and every tool's result are never sent; a delegated run never replies
to a channel (`runs_reply_from_a_root`), so its parent's "Asking" is all of it.

## Telegram: a shared secret, rich messages, and getMe

Telegram proves a delivery with the `secret_token` given to `setWebhook`,
echoed in `X-Telegram-Bot-Api-Secret-Token`. It signs neither the body nor a
timestamp, so `providertest` is told so (`SignsNoBody`, and no
`EnforcesFreshness`) rather than weakened for everyone; a repeated update is
dropped by its `ExternalID`, `chat:message_id`, since a message id is unique
only inside its chat. The generated signing secret is the `secret_token`: its
`oawh_` + base64url form is within Telegram's `A-Z a-z 0-9 _ -`.

Replies go out with `sendRichMessage` and `rich_message.markdown`, Bot API
10.1, so an agent's Markdown (headings, lists, tables, code) is sent as
written, up to 32768 characters and 500 blocks a message. Considered:
`sendMessage` with MarkdownV2 or HTML, which needs a converter and fails the
whole message on one unescaped character. Two rewrites run first, outside
code only: an image becomes a link, because Telegram fetches an image's URL to
show it and an injected `![](https://x/?data)` would leak without a click; and
raw HTML is escaped, because an unknown tag refuses the message and no retry
fixes it.

A long answer is split between blocks, never inside a code block unless one
block is itself too big, and then the fence is closed and reopened around each
cut. Considered: one request a reply, cut at the limit. Refused because the
user wants the whole answer; the cost is `parts_sent` and resuming.

A photo is kept at its largest size a bot may download (20 MB, the Bot API's
limit), named `photo-<message_id>.jpg`; a document and audio keep their names;
a caption is the text. A voice note, a video or a sticker names no file. An
album arrives as one update per photo, so the first starts a run and the rest
steer it; merging them would mean holding a message back to wait for the next.

`Parse` receives the credentials, because "addressed to us" in a group needs
the bot's id and username. Considered: answering only private chats. Refused
because groups are where a team's bot is most used. The username comes from
`getMe` when the channel is connected (`Setup`), not from a person, so a typo
cannot silently mute the bot in every group.

The brain calls `setWebhook` itself (`Connector`), with the hook URL, the
secret and `allowed_updates=["message"]`, as Hermes and OpenClaw do at
startup. Considered: printing the command for the person to run, which is
what happens when the brain has no public https address, since Telegram posts
only to https. A refusal or Telegram out of reach removes the channel and its
secret and answers 502 with Telegram's reason: a channel nothing posts to
looks connected and is not. Deleting a channel calls `deleteWebhook` first,
best effort, so a person's delete is never held up by Telegram.

## Slack: the Events API, threads, and a URL the person pastes

Slack posts each event to the hook (the Events API), as Telegram does, and
signs it: `v0=` and an HMAC-SHA256 of `v0:<timestamp>:<raw body>` under the
app's Signing Secret, with the timestamp refused more than five minutes from
arrival either way. The secret is Slack's, so the channel takes it
(`SecretIssuer`) rather than the brain making one. Considered: Socket Mode,
which needs no public address. Refused for now because it is a held
connection, the WhatsApp role's shape, and every brain that runs Telegram
already has the public https address the Events API needs.

The URL check Slack sends when a Request URL is saved goes back through
`Result.Ack`. Slack has no API to set the Request URL (only the manifest API,
with a configuration token a person would have to make), so there is no
`Connector`: the dashboard opens Slack's create-from-manifest page filled in,
and the person pastes the hook URL into Event Subscriptions last. `auth.test`
at setup checks the token and gives the bot's user id, which is how a mention
(`<@U…>` in the text) is told to be ours and our own messages dropped: Slack
sends a bot what it posts.

A direct message is one conversation, answered in place. In a channel, a
mention at the top starts a thread (`C…:<ts>`) and the answer goes in it; a
reply in a thread is that thread's. A message at the top that names no bot is
dropped in `Parse`, not stored: Slack sends a bot everything said in a channel
it is in, and no run would ever read the channel-wide session it would land
in. A reply in the thread from someone let in is kept for `history`, and asks
again only with a mention, as a Telegram group does. Considered: answering a
thread the bot has answered in without a mention. Refused for now, to keep one
rule across providers.

Replies are `chat.postMessage` with `markdown_text`, standard Markdown up to
12,000 characters, split by the shared `markdown` package, with unfurling off
so Slack never fetches a link in an answer. Broadcasts are broken outside
code (`<!here>`, `<!channel>`, `<!everyone>`, `<!subteam^…>`, and the bare
`@here` words) with an invisible word joiner, so an injected answer cannot
notify a workspace. Slack says no with a 200, so `Accepted` reads `ok`, and
gives up at once on a refusal no retry fixes (`not_in_channel`,
`channel_not_found`, `invalid_auth`, …). A file is one GET of its
`url_private_download`, only on `files.slack.com`, under the token; the
sign-in page Slack serves a token without `files:read` is refused as not the
file. The sender's name is the `user_profile` Slack sends beside a message,
which is not in its reference, so a message without one is a sender with no
name.

A file the agent sends is Slack's external upload, three calls a step at a
time (`FileUploader`), because the second and third are built from the first's
answer and `Reply` builds every request up front: `files.getUploadURLExternal`
for an address and a file id, the raw bytes to that address, which must be
`https` on `files.slack.com` and is sent no token, then
`files.completeUploadExternal` into the thread with the caption, through
`Sanitize`, as its comment. Slack shares a file only when its upload completes,
so a retry starts again from the first step and an upload abandoned part way is
never seen; one whose last answer was lost is shared twice, as Slack does not
deduplicate. The upload's three posts share one deadline inside the reply's
lease, so no second sender claims it midway. An app without `files:write` answers `missing_scope`, which gives the
file up: `send_file` is offered on every Slack channel rather than only where
the token has the scope, since telling them apart means reading `auth.test`'s
`x-oauth-scopes` header at setup and reconnecting every existing channel.

## An answer in the chat decides only its person's request

A run that waits for a person sends its conversation a reply of kind
`approval`: what the agent said, then the brain's footer, which the model never
writes, so it cannot be talked into a different code. Its `detail` carries the
requests for a platform's controls (Slack's buttons, Telegram's keyboard,
WhatsApp's poll); typing `yes <code>` works everywhere.

**Who answers here.** Only the person the request was made for, and only when
they may approve their own (`approval.AsksInChat`). A guest, or a request a
rule wants someone else to answer, is only said to have gone to an approver,
with no code: a code shown to someone who may not use it invites a reply that
is always refused, and a request wanting a second person deserves the
arguments read on the dashboard, not a "yes" in passing in a group. An
approver in a group cannot decide someone else's from the chat; that can be
added later if it is asked for.

**A tap is an input, never a capability.** `Inbound.Answer` names a request by
id, code or a poll option's hash. The adapter never authorises; `approve.go`
does, against the requests waiting in that conversation.

**Decided in the message's own transaction.** `EnsureSession`'s upsert locks
the conversation's session, which every writer of a request takes first (a
person deciding elsewhere, the sweep, a tree ending), so the request read as
pending is still pending, nothing more is locked, and a crash cannot lose a
yes the message was stored with. Deciding after the commit, through the
runtime's `Decide`, would have taken the session again in a second
transaction and could lose the answer between the two.

**Never a steer.** A message that answered is not marked as asking, so no run
takes it, and it gives nothing up: writing anything else to a waiting run
gives up its writer's requests, and a yes must not give up the very request it
answers. Only the whole message is an answer, so `yes 7K2F` inside a sentence
is what it says.

**A code is one of the sender's own, or it is not a code.** The word after
yes or no names a request only if it is the code of one the sender was asked
in this conversation: a waiting one is decided, an answered one is said to be
over. Any other word ("yes sure") is what they wrote. A lookup over everyone's
requests would tell a group which codes are live, and a "no such code" reply
would swallow an ordinary message. A typed code answers in a group without a
mention, as the footer asks for it. **Only a code decides.** A bare yes or
no, while the sender has a request waiting and the message asks the bot, is
told the code and decides nothing, with one request waiting as with several:
"yes" may answer the agent's own question, and read as an ordinary message it
would give up the very request it meant to approve. A bare yes in a group
that does not ask the bot is not an answer at all, since "yes" to a colleague
is not one. Either is read only where the
channel answers at all (`answersHere`, the part of `addressed` that is not
about being asked), and never from a bot. A code can come round again across
a conversation's runs: the waiting request is the one it names, else the
newest answered.

**The footer shows the call, not the agent's account of it.** Under each
request go the stored call's own arguments (`approval.Summary`: the first
fields, cleaned of control and format characters, cut short), indented so no
argument reads as the brain's line. Someone approving with a word or a vote
sees what will run, not only what the agent said it would do.

**Short replies are notices.** Approved, which code, only Sam can answer: a
reply of kind `notice`, one at most for each message it answers, carrying the
tap's handle so a platform can answer where it was tapped and take the
controls away.

## A stranger is told, from an outbox of its own

A sender nobody has let in used to hear nothing, and from their side the bot
was broken. Now the first time they ask the bot in a wait, it says they are
waiting, and when they are let in, it says so and asks them to send their
message again (it was never stored). Telegram and Slack only: `Notifier` is optional
beside `Replier`, and `custom` is left alone because its receivers already
parse a reply's shape.

A notice is not a reply. A reply hangs off a run, a session and a stored
message, and a stranger has none of the three, so `notices` is its own table,
addressed by the provider's ids (conversation, message) kept on the pending
row. Never what they wrote. One sender drains both tables with one attempt
path, so lease, retry and give-up exist once.

Once per wait is `pending_senders.notified_at`, set by the statement that
writes the notice, not `seen_count = 1`: in a group the first message may not
name the bot, and the one that does would never be told. Two messages at once
make one notice. "You're in" is written by the approving statement and only
when "waiting" went, so nobody is welcomed who was never told to wait.

The brain owns the words and the adapter names the sender: in a group by a
link to their account, so nobody else takes it as theirs; the name is the
sender's own text, so it is escaped. A notice that cannot be written is
logged and the stranger stays queued: the queue is what they came for.

## Only a stranger who asked is queued; privacy mode is said at connect

`ResolveSender` queues an unknown sender only when the message is addressed
to the bot, by the same rule that decides whether a message is answered. A
Telegram bot with privacy mode off is sent everything said in a group, and
queueing everyone who spoke would fill the 50-place queue with people who
never asked for anything.

A new Telegram bot has privacy mode on, and is then sent in a group only
commands and replies to it, so a plain mention never arrives; this was found
on staging, not in Telegram's reference, which does not list mentions either
way. `getMe` reports `can_read_all_group_messages`, so `Setup.Complete`
returns warnings beside the credentials and the create response carries them.
They are said once, at connect, and not stored: the setting can change in
BotFather at any time, and a stored one would keep warning after it was
fixed. Considered: refusing such a bot. Refused because private chats,
commands and replies work, and some teams want exactly that.

## WhatsApp: a linked device, held in the brain

WhatsApp is a number linked as a device, as WhatsApp Web is, through
whatsmeow, rather than Meta's Cloud API: the API charges for service
messages past 1,000 a month per number since 2026-10-01 and needs a verified
business. A linked device costs nothing and is unofficial, so it can be
banned; the connection paces itself as a person would (typing first, gaps,
caps a minute and a day), and the docs say to give it a number of its own.

It is held in the brain, not in a bridge beside it. A Node bridge on Baileys
was the first design; whatsmeow is Go, so the bridge's HTTP contract, its
token and signing, an exception in the reply client for its address and a
second language and image all went away. What that costs is that a
connection has one owner, where a webhook lands on any replica: the
`brain whatsapp` role leases each channel and holds its connection.

So the provider is a `Socket`, and the outbox is kept rather than bypassed.
`Reply` stays pure and returns parts, so splitting, `parts_sent`, retries and
ordering are what every provider has; only the `Poster` differs, and the
claims are split so the worker never takes a reply it cannot send. Messages
in go through `Inbox.DeliverOne`, as the dashboard's do: there is no webhook
to verify.

A message the owner types on the phone is dropped for now: storing it needs
an approved sender, and a dedicated number makes it rare. History WhatsApp
sends on linking is stored as `Historical` and never answered.

## A model is shown who a message mentions, never a phone number

WhatsApp writes a mention into the text as `@` and the person's address: a
LID (`@55293492875486`), its privacy id, or, in some chats, their phone
number. Read raw, the model learns nobody's name, and the people in a group
would have their numbers put in front of it.

So a `Mention` carries the `Token` the text names it by and the `Handle` a
model may be shown for them. The WhatsApp holder fills both from the linked
device, after the pure `Map`: the name its owner saved, else the name the
person set, and, for a number, the LID it maps to. The account itself is
"you", so a model knows it was addressed. The gateway keeps them beside the
text as `messages.mentions` under `mention.Kept`'s rules: a token that stands
whole in the text, once each, at most 32, a name with no brackets or `@` and
none that is mostly a number, a handle only if it is `@` and letters or
digits. A mention that breaks them is dropped, never the message. The text
stays exactly as sent.

Every place a model reads a message shows it through `mention.Show` or
`Render`: a run's input, a steer, an answer to its question, what was said
since its last answer, `history()`, and the conversation around a run that
the improver's judge and digest read. A kept mention is `Dharshini
(@55293492875486)`, by name alone with no handle, and as someone with
neither. Slack's mention is `<@U…>`, an account and no name, so it is kept as
a token too, named as below and shown with an @ (`At`); one of the channel's
own bots is shown by its agent's name rather than "you", as every agent in the
thread reads the one stored message. Any other `@` and seven or more digits is
shown as someone: a mention past the cap, a message kept before mentions were (rows from before
the column hold `[]`, and are not backfilled), or mentions kept in a form
that does not read. A Slack mention that was not kept is someone too. A steer
from a sender nobody knows the name of says "Someone in the chat", never their ref, on every provider: a ref is an address, and on
WhatsApp it is a phone number.

What people read is left as it was sent: the dashboard's conversation, its
stream and its list of sessions, and the places a schedule may post to. The
`custom` provider sets no `Token`; its messages are shown with only the
numbers hidden.

Slack's events carry no name for anyone (182 of 189 messages on staging had
none, 2026-12-24), so an agent that asked someone could not tell who answered.
A message whose writer or mentions have no name gets them as it is taken in
(`Receiver.named`, one read, best effort): the name the chat has for the
account, else the account's own, the same order the list of who is here uses
(`real_name` in SQL), so an agent can call on whoever spoke by the name it was
told. A number the platform gives for a name is none, and is looked up the same
way: what a name is is one rule, `real_name` in SQL and `names.IsName` in Go, held
to the same names by one test. A guest let in with no name has their address
for one in `users`, which is no name either (`name_of`), unless it reads as
one, as a custom channel's may. Nor is anything with an email address in it,
given by a platform, a sign-in provider or whoever let them in: it is how to
reach someone, in a chat others and other companies' bots may read. The
dashboard's messages are sent with their account's name, and older ones, sent
with its email or sign-in id, are named by the account (`speaker_name`, which
every read of who wrote a message uses).
A person mentioned who has an agent's name is marked `(person)`, whoever named
them, by the comparison `hand_to` makes (`names.ReadName`), of the name as it is
shown (`mention.Plain`). The name is kept with the message; what the chat was
seen to have is not changed by it. An older message with no name is its
account's in the `conversation` view, never their email. That view asks
`real_name` of every message of a chat, so it is one expression Postgres folds
into the read, with no pattern for a name of ASCII alone: as a call, `history`
on 100,000 messages took 0.57 s against 0.20 s.

Rewriting the text as it arrives was smaller and was refused: the stored
message would no longer say what was sent. Filling `Enrichment.Replace`
would have put how a name is shown inside WhatsApp's code.

## A handle a reply writes back tags a group's member

A model writes back the handle it was shown, `@55293492875486`, and WhatsApp
tags someone only when the message names them in its mentions as well. So
the WhatsApp holder's poster, which holds the connection, reads the handles
in a group part's text (`gateway/whatsapp.Handles`: a number
`mention.NumberAt` finds, the scanner `mention.Show` hides numbers by, of 7
to 20 digits, that no letter, digit or `_` touches, with no `/` or `` ` ``
right before it, so a link's path, and a code span that starts with the
handle, tag nobody; one further inside a code span still does, as code
spans are not parsed), and tags each one that
is a member of the group, by the address the group sends them at. A group
that addresses its members by phone number is sent the number in place of
the LID the model wrote (`gateway/whatsapp.Retag`), as WhatsApp shows a tag
only where the text names the address it carries; the model never sees it.
`Reply` stays pure.

Members are keyed by their LID and by the address the group sends them at,
never by a phone number the group does not send at: in a group by LID, a
handle of a number the model was never shown finds nobody, so a reply cannot
learn whose number is in the group. The account itself is no member to tag,
known by its number or its LID, so before its LID is known too. Keys are
bare users, as a handle is; a LID and a phone number of the same digits
would collide, and do not occur.
A part's own mentions, the "you wait" notice's, are mapped to the same
addresses, so one person is mentioned once; a part mentions at most 32 in
all, its own first, as a message keeps at most 32. A member past that stays
as the model wrote them.

A group's members are read with `GetGroupInfo`, about once in ten minutes a
group, and kept on the connection under a lock of their own. A read has 10
seconds, taken before the send's own deadline starts, so one that hangs
fails without spending the send's time. A read that fails is not tried
again for 30 seconds. Each read, and each failure, is timed from when the
call returns, so a slow read does not use up its own wait.

Meanwhile the members read last still tag, for up to an hour past their ten
minutes: a member removed in that hour may still be tagged, which is better
than no tag for an hour of WhatsApp trouble. A failure is marked on what is
kept when it is learnt, so members another part read meanwhile stay. A
failed read is logged once, saying whether the handles went untagged, or
were tagged by the members read last, or by members another part just
read; parts that ask at the same moment may each log theirs. A read the
caller gave up on, cancelled or out of its own time, is neither kept as a
failure nor logged; one that ran out of its own 10 seconds is a failure,
and so is an answer with no group. A part's pace, typing, read and longest
post fit inside the reply's lease (`TestAPartFitsItsLease`).

Digits no member has stay plain text, as nobody is tagged by a guessed
address. Members that cannot be read tag nobody new, and the part still
goes: a tag is a nicety, a lost answer is not. A direct chat is never asked
about, as a tag in it does nothing.

Matching names, `@Dharshini`, was refused: names repeat, and anyone may
type one. So was setting `Part.Mentions` from the people a conversation
mentioned before: it would miss anyone in the group who had not been.

## Settled: who may read a direct session

**Its participant, plus anyone holding `session:read_all` in the team.** A
`group` or `thread` session stays readable by the whole team — a shared room is
shared — and a `direct` one does not, because on every platform that is a
private message: the person sent it to the agent, not to the room.

The gateway is where the participant is recorded. `Deliver` sets
`sessions.user_id` to the approved sender for a direct session and to nothing
for any other kind. Only one other path writes that column:
`CreateDirectSession`, which `POST /teams/{id}/runs` uses when it is given no
session, and which owns the new direct session by the caller. `EnsureSession` leaves it alone on conflict, so a second approved
sender reaching the same conversation cannot take over somebody else's thread.

Two things that look like details and are the whole rule:

- **A group session naming a participant is refused by the database**, not just
  avoided here. It would read as "this belongs to one person" while several
  people speak in it.
- **Null means nobody, never everybody.** `user_id` is `ON DELETE SET NULL`, so
  deleting a person leaves their direct sessions with no participant. In SQL
  `user_id = $viewer` is null there, and null is not true, so those rows fall
  out of every non-moderator's list. Read the other way — "unset, so
  unrestricted" — it would publish exactly the conversations that were private.

A permission rather than a role, because which role holds it is data in
`rbac.json`. A super admin passes it the way they pass every permission.

**A tap is an action, not something said.** An answer given with a control (a
WhatsApp poll vote, a Telegram keyboard tap, a Slack button) is matched to its
request before its message is stored. One that names nothing it may act on is
refused there and never stored: a poll vote changed after it decided its
request, since WhatsApp cannot take a poll back, or a tap on someone else's
request that is already over. One that acts is stored with `messages.answer`
set, as is a typed message read as an answer (decided, told it is over, or
told the code), and every read of the conversation leaves those rows out: the
`history` tool, the next run's "said since", the session's stream and lists,
and the message a reply quotes. They are kept rather than dropped because a
notice is a reply to a message (`replies.in_reply_to`), and the notice is what
takes a Slack or Telegram prompt's buttons away. The decision itself is on the
approval and its events. Found on staging, 2026-11-20: two requests, each
voted on and then changed, left four "Voted in the poll" messages the model
read as things the person had said.

"Answer" here is the column's meaning: a message that acted on a request. It
is not `Delivery.Answer`, the control an adapter parsed, nor `unanswered`, a
message no run took. Rows from before the column are left as they were, since
telling an old vote from something said would be a guess by its text. A bare
yes or no told the code is an answer too, and so hidden: while a request waits
its run is parked on that request, so the yes is about it, and the model
reading it would take it for an approval nothing made.

## The team's app: read live, called by name, linked by a key of its own

The `device` channel is for an app of ours on people's computers (design
approved 2026-12-24). What is said on one reaches the inbox from the API, as
the dashboard's does, so runs, steers, approvals and the stream are the ones
every channel has.

- **One channel a team** (`channels_team_device_key`). A team turns the app on
  once and chooses its agents once; a computer is one person's way in. A
  channel for each computer would have put a row, a first bot and a set of
  names on every laptop, and split a person's chat by machine.
- **A key of its own, not the person's sign-in.** A sign-in opens all its
  person may do, and signing one computer out would mean signing the person
  out. A device's key opens `/device` and nothing else, and ending one leaves
  the rest as they were. It is looked up on every call and at every read of an
  open stream, so signing out takes hold at once.
- **A lost computer's orders do not go on, however far they got.** What stops
  is each run at work in its person's chat that carries on work of one that
  took words said on it (`StopSignedOutDevice`). A run is found by what it read
  (`message_asks.consumed_by`) and not by the message that began it: a
  follow-up has none, and one begun at a desk may have been given orders from
  the lost computer since. Which runs carry on whose work is one rule, `came_of`
  in SQL, which the end of an answer and a late hand-over ask too: a run's
  chain, and each chain that handed it work while it was at work already. Such
  a run is stopped, whatever else it was for: the chat is one person's own, and
  what it has read cannot be taken back out of it. It is looked for until
  nothing new turns up, as a run that ends may start another, and again once
  words are stored, as a sign-out just before could not see them. A hand-over
  written too late for all that is refused at its delivery
  (`FromSignedOutDevice`). A column on `runs` was the other way: each query
  that starts a run would have had to carry it on.
- **A yes pressed on a lost computer stays given.** The run it let go on was
  asked for elsewhere, and by the time the computer is missed the call it
  allowed has been made. A typed "yes 7K2F" is words, and does stop its run.
- **A hand-over names the run that reads it** (`PassHandoversOn`). One steered
  into a run that ended first is the next run's, which begins with it. The
  steer is written in the transaction that settles the hand-over, so the two
  bear one time, and a text both hold in full need not be compared.
- **A pass goes through the browser, the key never does.** The address a
  browser hands the app stays in its history, and another program may have
  claimed it. So what goes that way is a pass: good once, for a minute, and
  only beside the secret behind the challenge, which never left the app (the
  idea of RFC 7636). Only hashes are stored, and a plain SHA-256 is enough:
  each secret is 32 random bytes, so there is nothing to guess.
- **Its routes stand beside the guard, not behind it.** The guard answers what
  a signed-in person may do in a team, and a device is not one: a sixth scope
  would have made every other route say whether it takes one. Each route reads
  the key first (`linked`), and the person, team and channel come from the
  key's row, never from the request.
- **Waiting, linked or signed out, and the table holds it to one**
  (`devices_one_state`). A signed-out row keeps the hash in a column that opens
  nothing. That is how an app is told it was signed out, when and by whom,
  and does not mistake it for a broken install.
- **Leaving the team signs a person's computers out for good,** in the
  removal's own transaction. The key's lookup asks for the membership too, so
  one would have stopped anyway, but only until they were let back in. A claim
  holds the membership while it links, so a removal at that moment finds the
  device, or leaves nothing to claim it with.
- **`say` answers with the stream itself,** not an id to follow, so the first
  words come with no second request, and a lost connection is the same request
  again under its key. It ends when no agent asked is still at work, and the
  store is asked that before the events are read (`StillAnswering`): a run's
  last event is written with its end, so all of it is in what is read next.
  Judging by the events alone was tried, and ended a stream right after an
  approval, before the run had gone on. The runs of a chain count as one
  answer. One whose agent waits for those it set to work in the background is
  over once only the person can move them, which is judged run by run: a request
  that stood for its whole tree ended an answer while a second agent worked
  beside it. It counts once its prompt is written. An answer that ended before
  that would leave them with nothing to say yes to.
- **A device's streams say who was at work when they began** (`at_work`). A
  run's first event says whose it is and whether it does a part for another,
  and a stream that begins in the middle of the run has not got it: an app
  would write words with no name, or read an agent's report to another out to
  the person. Saying it on every event was the other way, and the stream's
  package keeps those names for the events themselves.
- **An answer's stream says that it is over** (`over`), in an event of its own.
  One that breaks off, as when a server is replaced, ends no differently, and an
  app cannot tell from the events: with two agents asked, one has finished and
  the other has not. An app that sees no `over` asks again and goes on from the
  last event it saw. With nothing asked the stream opens by saying where it
  begins, for the same reason.
- **The same answer to a request again is the one that was given,** as the same
  words under their key are. An app whose connection goes right after a yes
  cannot know whether it was heard, and a 409 would leave it without the rest.
- **A message that answers, or stops, is noted as taken** (`RecordTaken`), by
  the run it went to, as a message that asks is once it is read. It is on
  every channel: an answer to a question left no trace of who had it, so a
  platform's retry of it steered the run again or, once that was over, began
  another, and a stream had nothing to follow.
- **A name calls that begins among the first three words** (`calledIn`), or
  that stands in one list with such a name: "Coder, …", "Ask Coder to …", "Hey
  Coder, Helper and Nila, …". Anywhere in the sentence, as on WhatsApp, would
  call the coder for "send this to the coder": a voice has no `@` to set a name
  apart with. Trigger words cannot hold one another, but an agent's name may
  hold another's word, so the longest that fits is the one that was said: "Code
  Review, …" does not call Review.
- **What calls nobody goes on with whom they are talking** (`DeviceTalksWith`).
  Found by talking to it: Coder asked "To staging or to production?", and "to
  staging" went to the agent that hears whatever calls nobody. A person answers
  whoever spoke last, and says a name to turn to someone else, so the one bot
  with no word is called by its agent's name. It is whoever they last said
  something to, read by it or not, or who last asked or answered, for five
  minutes, a guess until people use it. After that it is one whose question
  waits for them, which one of half an hour ago still does: "to staging" with
  no name is an answer, and an agent that gets other words instead can say so.
  Before that it is not, as "and tomorrow?" is for the agent that just told them
  of today. A request for their yes does not count after those minutes. It has a
  yes and a no of its own (`/device/approvals`), words given to it would cancel
  it (`Supersede`), and the person may not even be the one who can answer it.
  The same words sent again go to whoever had them (`DeviceMessageAsked`).
- **"Hey Coder, stop" is a stop.** On other channels a name in a message has a
  mark on it, and the rule for "stop" and nothing else passes over it. Said
  aloud it has none, so a device's words come with the names of all they call
  (`Delivery.Called`), and beside a name may stand what people say with one. It
  is for what the one it names is at work on (`toStop`): their chain stops, and
  a run of their own reads the word. The chat's newest chain, which a typed one
  stops, may be another agent's: a person has one chat with them all, and
  "Research, stop" stopped what Coder had handed on. It is stopped where the one
  named has nothing at work, as "stop" with no name is said by someone who sees
  it going on. With nothing at work it begins nothing: "Coder and Helper, stop"
  may find all of it stopped by the time Helper is told. Which chain it is for is
  decided once: sent again, as after a brain that ended part-way, it is the one
  it was taken for. Looked for anew it was the chat's newest, which Coder may
  have begun since, and Research went on.
- **The same answer again is theirs wherever they gave it first.** A yes on the
  dashboard and then one on the computer is one yes, and the computer gets what
  follows. Another answer, or someone else's, is still refused with 409.
- **An answer is read every half second, a quiet chat every five.** Every
  linked computer keeps a quiet stream open for what comes unasked, a
  schedule's answer or a late one, which is in no hurry.

## A schedule's place is looked up on its platform once, when it is made

A schedule may answer in a channel's top level or in its maker's direct
messages. Both are asked of the platform when the schedule is made, through
three optional capabilities like `Notifier`: `DirectOpener` (Slack's
`conversations.open`), `ChannelFinder` (`conversations.info`) and
`ChannelLister` (`conversations.list`). Each is pure, building the request and
reading the answer; `Chats` sends them with the channel's own credentials
through the replies' poster, so they reach only what replies may.

- **A refusal is said for a person, naming the fix.** `missing_scope` on
  `conversations.open` is "the Slack app needs the im:write scope …, then
  Reinstall to Workspace", unlike a reply's raw `missing_scope`: here a
  person is waiting for the answer, and nothing retries.
- **Slack's channel list is kept about five minutes per workspace,** and a
  refusal about thirty seconds. Slack has no search by name and lets the list
  be asked for only so often, so a person typing a search reads the kept list;
  a refusal is kept briefly so a scope just added, or a rate limit, clears
  soon. Callers asking at once share one listing. A list is read to fifteen
  pages (3,000 channels); one longer is kept as read and said incomplete.
  Failing to ask is not kept, and is a problem beside the other places.
- **Telegram and WhatsApp have none of the three.** A bot may not start a chat
  with someone who never wrote to it, and neither lists its groups, so their
  places are the conversations the brain has already seen.
- **Where a post landed is read from the same answer** (`OutboundRequest.Posted`)
  and kept on the reply as `posted_ref`, for the first part only, so `history`
  can show the post a thread replies to. A reply in that thread still needs a
  mention, as in every thread (*user*, 2026-11-26). A file sent as its own
  reply records none: it is not a post a thread grows from.
