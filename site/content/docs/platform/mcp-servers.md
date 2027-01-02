---
title: MCP servers
---

An MCP server gives agents tools. The brain calls one at a URL, over
streamable HTTP; the team registers it once and grants it, whole or tool by
tool, to the agents that need it. A server that is a command, spoken to over
stdio, is put behind a bridge first: see [A command server](#a-command-server).

## Registering one

```sh
printf %s "$GITHUB_TOKEN" | oa mcp-servers secret platform github token
oa mcp-servers create platform github --url https://api.githubcopilot.com/mcp/ \
    --auth-secret-ref teams/<team_id>/mcp/github#token
oa mcp-servers discover platform github     # ask it for its tools now
oa mcp-servers tools platform github
```

**Credentials are references, never the secret.** `--auth-secret-ref` and
`--env NAME=…` name a path in the secret store,
`teams/<team_id>/mcp/<name>#<key>`. The brain reads it when it connects, so a
credential is never in a row or a log, and never comes back out of the API.

**Writing one.** In the dashboard, what is typed into a server's form is
written to the secret store, and the server names it:

- **Token.** A url server's token is written as `<name>#token`, and the
  server is asked for its tools at once.
- **Client secret.** A sign-in with a client you registered yourself writes
  its secret as `<name>-oauth#client_secret`.
- **Environment.** A command server has a row per variable. A value typed
  there is written as `<name>-env-<VARIABLE>#value`, a secret of its own, so
  changing one leaves the others; **Use a reference instead** names a secret
  already in the store. A value is never shown again: the row says it is
  stored, and a new one replaces it. A variable's name is letters, digits and
  `_`, not starting with a digit, and the secret's whole name is at most 128
  characters, so with a 64-character server name a variable has 59.
- **Names no other server's secret could have.** A server whose name holds
  `-env-`, or ends in `-env` or `-oauth`, names its secrets by reference only,
  since a secret written for it could be another server's (`x-env-Y` is
  server `x`'s variable `Y`). A stored value belongs to its team, its server
  and its variable: rename either, and the row shows the secret as a
  reference, until it is renamed back or a new value is typed. A reference
  into another team's secrets is always shown as a reference.
- **If a write fails.** The form saves the server first, so a server the
  brain refuses writes no secret. When the server saves and a secret does
  not, the form stays open, says which one, and **Save** writes it again;
  closed instead, the dashboard says what the server lacks: it names a
  secret that holds nothing, or still the old value, until it is typed again.

`oa mcp-servers secret <team> <name> <key>` writes one from stdin, and a
builder proposal's card offers **Set** for each secret it needs. All of these
use `PUT /teams/{id}/mcp-secrets/{name}`, which needs `tool:write` and writes
every key of that secret together, because a write replaces the keys it held.
A secret you keep in OpenBao yourself still works: name it in the reference.

**Discovery connects from the brain**, and only to a public address or a range
its operator allowed with `OPENARITY_MCP_PRIVATE_NETWORKS`. A command server is
never asked: see [A command server](#a-command-server).

**Tool names.** A server's tools reach the model as `<server>__<tool>`, unless
it is registered `--bare`. A bare tool named like one of the brain's own on
that run — `graph`, `delegate`, `plan`, `web_search`, `web_fetch`,
`send_file`, `keep_file` — is left out of the run with a `tool_unavailable` event rather
than shadowing the brain's.

## A command server

Many MCP servers are a command, such as `npx mcp-mail-server`, spoken to over
stdio. **The brain never runs one itself**: a command a team chose would run
beside the database's credentials and every other team's data. A team that has
chosen a sandbox in Settings (E2B, Daytona or sandboxd) has its command servers
run there instead: the brain makes a room on the first call to the server,
keeps it while it is used, and deletes it after `OPENARITY_SANDBOX_IDLE`
(thirty minutes by default) without a call. The first start can take minutes,
a first download of the room image above all; a discovery waits up to four
for it, and then says the room did not start in time. A proxy in front of the
brain has to wait as long: the example ingress-nginx Ingress raises its read
timeout to five minutes for this. A team with no sandbox
is told to choose one, and its command servers are not run.

Without a sandbox, run the command behind a stdio-to-HTTP bridge, where you
choose and control the machine, and register the bridge's URL.
[Supergateway](https://github.com/supercorp-ai/supergateway) is one:

```sh
docker run -d --name mail-mcp --restart unless-stopped \
  -e EMAIL_USER -e EMAIL_PASS \
  -e IMAP_HOST=imap.gmail.com -e IMAP_PORT=993 -e IMAP_SECURE=true \
  -e SMTP_HOST=smtp.gmail.com -e SMTP_PORT=465 -e SMTP_SECURE=true \
  node:22-alpine npx -y supergateway \
    --stdio "npx -y mcp-mail-server@2.1.3" \
    --outputTransport streamableHttp --port 8000

oa mcp-servers create platform mail --url http://mail-mcp:8000/mcp
oa mcp-servers discover platform mail
```

- **Its secrets are yours to keep.** The bridge's environment holds them, so
  keep it on a network only the brain reaches: never publish its port to the
  internet, since anyone who reaches it can use the mailbox.
- **A private address must be allowed.** A bridge beside the brain is at a
  private address, which the brain refuses unless
  `OPENARITY_MCP_PRIVATE_NETWORKS` names it. Name that one address as a `/32`,
  as `deployment/docker-compose.searxng.yml` does for SearXNG, rather than the
  whole network, which would open Postgres and OpenBao to any URL a team saves.
- **Pin the package.** `mcp-mail-server@2.1.3`, not `mcp-mail-server`, so an
  update cannot change what runs.

**A command that installs as it starts**, as `npx -y` and `uvx` do, downloads
its package again in every new room, since a room starts with an empty home. It
has two and a half minutes to start and finish the MCP `initialize` handshake;
one that takes longer is stopped, and discovery says the room did not start in
time.

**A command that exits as it starts**, such as a package name mistyped or a
variable it needs left unset, is said within seconds. Discovery
answers with its exit code and the last lines it printed (4 KiB at most), and
stores them as the server's last error, which the dashboard and
`oa mcp-servers get` show. **Every member of the team can read that error**,
not only those who may run a discovery. The secrets the server was given are
blanked out of it, as given and in their JSON-escaped, URL-escaped and base64
forms; anything else the command printed, its plain variables among it, is
shown as it was. A run that calls the server hears only that it exited, with
its code: a guest in the conversation may read a run's errors. E2B keeps a
command's exit code for only 30 seconds and nothing of its output, so there
the room's shim writes both to a file as it fails and the brain reads that; a
team's own E2B template built from an older room image has a shim that does
not, and its command's exit is said without them.

**A file a command server saves** stays in its room. Some servers write a file
to disk and answer with its path rather than its bytes, as `mcp-mail-server`'s
`save_attachment` does. The agent keeps one with
`keep_file(path, server: "<server's name>")`, a path from where the server runs
or absolute, then reads it with `read_attachment` or sends it with `send_file`.
The room is one per server, shared by the team's runs, and its files go when it
is replaced or deleted after `OPENARITY_SANDBOX_IDLE`. `keep_file` never starts
a room to look: a room that is stopped is told to the agent, which can call one
of the server's tools to start it again. A file is kept up to 100 MiB.

Because the room is shared, any file in it can be kept from any of the team's
conversations. So a run that holds a command server is judged on `keep_file`
as it is on `send_file`: a read for a member who is there, a write for a guest
or a run nobody is present for, which asks or is refused with the team's mode
at `writes`. A rule on `keep_file` decides for a member.

A command server can still be registered, with its command after `--` and its
environment as references, so a team can record what it uses:

```sh
oa mcp-servers create platform files -- npx -y @modelcontextprotocol/server-filesystem /data
```

It is never discovered and never reaches a run: the dashboard says so where
**Discover** would be, and a run of an agent granted it starts without it.

## Granting

```sh
oa agents replace platform triage -f triage.yaml --mcp-server github=search_code
```

Seeing a team's servers and their tools needs only to be in the team;
registering, replacing, discovering or deleting one needs `tool:write`. A
server an agent is granted is not deleted: revoke the grant first. The secrets
it referred to stay in the secret store; they are the team's to remove. So does
the secret of a variable removed from a server's environment.

## Who can use it

An agent is given only the tools that the person it works for may use. Each
server is for one of three levels, **members** unless an admin says otherwise:

| Level | Who |
| --- | --- |
| `everyone` | Guests too |
| `members` | Members, approvers and admins: whoever holds `tool:use` or `team:settings` |
| `admins` | Admins: whoever holds `team:settings` |

What someone may not use is never given to the agent, so there is nothing to
approve, and the agent tells them that their role cannot use it.
[Approvals](channels.md#approving-in-the-chat) then ask about the tools that are
left. It holds for a delegate and for work handed on, which is still that
person's, for the schedules they made, and for a button in a server's app. It is
asked again at each call, so a role or a level that changes holds from the next.

```sh
oa access platform                                   # who can use what
oa access platform --person tom                      # what agents may use for one person
oa access set platform mail --to admins
oa access set platform github --tool merge_pull_request --to admins
oa access set platform github --tool merge_pull_request --to server   # as its server again
```

A tool set apart from its server keeps its level by its name: one that the server
drops and brings back does not come back open, and one that the server renames is a
new tool, as open as its server. The files in a command server's room are only for
someone who may use the server and every tool of it. Setting a level takes
`team:settings`. A server for admins, or with a tool that is, is theirs to edit,
discover, sign in to and delete as well, with the secrets that reach it. When
another server holds the same secret and is for more people, `oa access` says so,
as agents reach the same account through it.

A [blueprint](blueprints.md) does not carry levels. A server that it creates is for
members, so run `oa access set` again after applying one to another team; a server
the team already has keeps its level. An MCP server named `sandbox` is set by its id.

When a brain from before levels is upgraded, every server and sandbox becomes its
team's members'. Guests lose them until an admin opens them. A role that you made
yourself keeps them if it holds `approval:self` or `team:settings`, and otherwise
needs `tool:use`.

### In a group

An agent keeps its work apart by access. What it looked up for an admin is not in
view when it answers a guest, and a guest's message never steers work that has an
admin's tools: each gets an answer of their own, at the same time if need be. People
with the same access share the agent's work, as do all where it holds nothing that
is limited. An agent that can give work to others counts what they hold as its own.

What is said in the chat is everyone's: an answer for an admin is posted where a
guest can read it, and an agent reads what anyone wrote there. The sandbox is one
workspace for the whole conversation: whoever may use it can read a file that an
agent wrote there with an admin's tools. Where that matters, set it to `admins` too.

Someone whose role changes while an agent works is answered by the role they have now,
also for what they wrote before it. What someone wrote who has left the team since is
not answered, and work that one agent handed to another for them goes on.

Work done with an admin's tools stays apart when the agent loses them, or when they
are opened to more people. After the upgrade that brought this, someone who may not
use all that an agent holds starts afresh with it in each conversation, and nothing
is deleted.

## Not built

- **A deleted team's MCP secrets are left in the secret store.**
