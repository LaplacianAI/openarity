---
title: oa, the CLI
---

`oa` talks to a brain over its HTTP API and holds no state of its own beyond a
config file. Against a development brain it needs no setup — run `oa whoami` and
it finds the shared token already in your shell. Anywhere else, `oa login`.

## Commands

| Command | What it does |
| ------------------------------ | ------------------------------------------------------- |
| `oa login`                     | Log in to the current context's brain                    |
| `oa logout`                    | Discard the current context's credential                 |
| `oa whoami`                    | Show who the current credential authenticates as         |
| `oa whoami name <your name>`   | Set the name agents and your teams call you by; `--clear` goes back to your sign-in's |
| `oa context list`              | List the saved contexts                                  |
| `oa context create <name>`     | Add a context and switch to it                           |
| `oa context use <name>`        | Make a context the one every command talks to            |
| `oa context rename <old> <new>`| Rename a context, keeping its address and credential     |
| `oa context delete <name>`     | Forget a context and its credential                      |
| `oa config show`               | Show the effective settings and where each came from     |
| `oa config set <key> <value>`  | Write a setting to the config file                       |
| `oa config unset <key>`        | Remove a setting from the config file                    |
| `oa config path`               | Print the config file location                           |
| `oa teams list`                | List the teams you can see                               |
| `oa teams create <name>`       | Create a team                                            |
| `oa teams delete <team>`       | Delete a team; it can be restored until it is erased     |
| `oa teams restore <team>`      | Bring back a deleted team                                |
| `oa teams list --deleted`      | List deleted teams, and when each is erased              |
| `oa teams members list <team>` | List a team's members                                    |
| `oa teams members add <team> <user>` | Add someone to a team, with `--role` (`member`, `approver` or `admin`) |
| `oa teams members remove <team> <user>` | Take someone out of a team                      |
| `oa teams settings show <team>` | Show a team's model, web search, self-improvement (with trying changes on past runs), compaction and hub |
| `oa teams settings set <team>` | Change only the settings named by flags, such as `--compaction-messages`, `--compaction-tokens-min` and `--compaction-tokens-max` (30,000 to 1,000,000, the least never above the most), `--judge-model` (with `--judge-max-tokens`, `--judge-temperature`) or `--no-judge-model`, `--sample-share` (0 to 100) `--daily-passes` (1 to 200, the most improver passes a day; 20 until set), `--pass-tokens` (100,000 to 2,000,000, the tokens a pass may spend across its tries) and `--pass-minutes` (1 to 25, the minutes for each try); 400,000 and 20 until set |
| `oa teams settings set <team> --daily-runs <n>` | The judged runs an agent needs since its last pass before the daily improver pass looks at it, 1 to 100; 5 until set |
| `oa teams settings set <team> --efficiency on\|off` | The weekly efficiency pass, which proposes making an agent's good runs cheaper and faster; off until set, and it runs only while improvement is on. Its numbers: `--efficiency-runs` (10 to 500 good runs needed; 20), `--efficiency-days` (7 to 60; 14), `--efficiency-spread` (125 to 1000, in percent of the usual run, 200 being twice; 200), `--efficiency-mark-runs` (2 to 50 runs a sign of waste must show in, at most `--efficiency-runs`; 3) and `--efficiency-margin` (0 to 3 bad runs sooner an applied efficiency change is flagged; 1) |
| `oa teams settings set <team> --memory on\|off` | Whether the team's agents remember; off keeps every memory but puts none in a prompt and refuses changes. `--memory-user on\|off` does the same for people's own memory alone. `--memory-learn on\|off` (off) reads each conversation once it goes quiet, private chats too, for [what agents should remember](../platform/memory.md#learning-from-finished-conversations). Its numbers: `--memory-max-chars` (100 to 2000; 500), `--memory-always-bytes` (512 to 8192, one owner's always memories; 2048) and `--memory-max-per-owner` (10 to 1000; 200) |
| `oa teams settings set <team> --handovers on\|off` | Whether the team's agents hand work to each other in a conversation; off, a tag is a mention. `--max-handovers` (1 to 20; 10) is how many one chain takes |
| `oa teams settings set <team> --replay on\|off` | Try each proposed change on a few of its agent's past runs before it is decided, sending and changing nothing; off until set, and it runs only while improvement is on. Its numbers: `--replay-runs` (1 to 10 past runs a change; 4), `--replay-tokens` (20000 to 1000000 a try; 200000), `--replay-minutes` (1 to 30 a try; 10) and `--replay-daily` (1 to 500 tries the team runs a day; 40) |
| `oa improvements list <team>` | List the changes agents propose to themselves: waiting for an approver, applied for everyone else; `--status`, `--agent` and `--query` narrow it, and `--status flagged` lists the applied changes whose watch flagged them |
| `oa improvements show <team> <proposal>` | Show one proposal: why, what it expects, what it reaches, the improver pass that wrote it and the change, and for an applied one how it went: its runs after against the ones before, the agent's usual rate and the bar it sets, cost, and the pattern it targeted; and, once tried on past runs, how each went before and after |
| `oa improvements replay <team> <proposal> <run>` | One try of a proposal on a past run: each call with how it was served (recorded, live, or not made) and the answer it came to; only for someone who may read the run's conversation |
| `oa improvements passes <team>` | List the improver's passes, newest first: the agent, why it ran (a pattern, the daily pass, or the weekly efficiency pass with the good runs it drew from), status, proposals made and screened out (or why it failed), tokens and start; `--agent` narrows it, `-o json` carries each pass's report, withheld (`report_withheld`) when it draws on a conversation you cannot read (needs `improvement:approve`) |
| `oa improvements approve <team> <proposal>` | Apply a waiting change (needs `improvement:approve` and the write it makes) |
| `oa improvements reject <team> <proposal>` | Refuse a waiting change |
| `oa improvements revert <team> <proposal>` | Put back what an applied change replaced, if nothing has changed since |
| `oa improvements clear <team> <proposal>` | Keep a change its watch flagged: a person looked (needs `improvement:approve` only) |
| `oa channels list <team>`      | List a team's channels                                   |
| `oa channels create <team> <name>` | Connect a channel: `--provider` and `--agent`, the agent that answers it, and optionally `--reply-url`, `--secret-stdin`, or `--credential-stdin NAME` for a provider's credential such as Telegram's `bot_token` |
| `oa channels update <team> <channel>` | Rename a channel (`--name`), set where its replies go (`--reply-url`), stop them (`--no-reply-url`), switch the notices to waiting senders (`--notify-strangers`, `--no-notify-strangers`), send each step of a run before its answer (`--reply-mode events`, `--reply-mode final`), give it another agent to answer it (`--agent`), or name the [fast model](../platform/channels.md#a-fast-model-for-quick-steps) of the team's app (`--fast-model`) |
| `oa channels delete <team> <channel>` | Disconnect a channel                              |
| `oa channels bots list <team> <channel>` (alias `ls`) | List a channel's bots: each one's agent, where it answers, its word, and which is the first |
| `oa channels bots add <team> <channel>` | Add a bot: `--agent`, and optionally `--name`, `--answers-in`, `--trigger-word` (WhatsApp, and the name people call it by in the team's app), `--credential-stdin NAME`, and with it `--secret-file PATH` for a Slack app's signing secret |
| `oa channels bots update <team> <channel> <bot>` | Change a bot's `--agent`, `--name`, `--answers-in`, `--trigger-word`, or its token (`--credential-stdin NAME`, and with it `--secret-file PATH` for a new signing secret) |
| `oa channels bots remove <team> <channel> <bot>` (alias `rm`) | Remove a bot; the channel's first goes only with the channel |
| `oa channels devices list <team> <channel>` (alias `ls`) | List the computers linked to the team's app: whose each is, and when it was last seen; `--search TEXT`, `--status linked` or `signed-out` |
| `oa channels devices remove <team> <channel> <computer>` (alias `rm`) | Sign a computer out, by its name or id: its key opens nothing, and what was asked for on it is told to stop |
| `oa channels senders pending <team> <channel>` | List senders waiting to be approved      |
| `oa channels senders list <team> <channel>` | List approved senders                       |
| `oa channels senders approve <team> <channel> <sender-ref> <user>` | Let a sender speak as a user |
| `oa channels senders remove <team> <channel> <sender-ref>` | Take a sender's access away, or dismiss a pending one |
| `oa sessions list <team>`      | List a team's conversations, or one channel's with `--channel` |
| `oa sessions get <team> <session>` | Show a conversation: its kind, where it came from and when |
| `oa sessions read <team> <session>` | Read a conversation                                 |
| `oa sessions feedback <team> <run> up\|down [--note TEXT]` | Give or change your 👍/👎 on a run's answer, which outranks the judge's verdict; `--clear` removes it |
| `oa runs start <team> [agent] <input>` | Ask the team's hub, or start an agent on a task; `--session` continues a conversation (a run already working there takes the input as a message, and the row says `steered`), `--follow` prints its events |
| `oa runs events <team> <run>`  | Follow what a run does, as it does it: each call and result, `↧ compacted` when it set part of its context aside (`--verbose` adds the summary), `⚠ wrapping up` when it was asked to finish before a limit, and a code-mode script's calls indented under it, then how it ended (`--verbose` adds the script); a call made after a person approved it prints under `in script <id>:`. A run that waits says for what (`⏸ waiting for its delegates in the background`); a delegate's report it read prints as `↩ read <agent>'s report`, and a request one of its delegates in the background put to the person as `? <agent>, in the background, needs approval`, with the code and the command that answer it. A stream that ends with the run still waiting exits non-zero, naming the command that shows what it waits for: `oa runs get` for a question, room in the sandbox or its delegates, and `oa approvals list` for a person's approval or a reason this `oa` does not know |
| `oa runs get <team> <run>`     | Show a run: its status (and, while it waits, what for), input, answer, and what it spent of its token budget; one a schedule or watcher started names it; a delegate says whose it is, and whether it was started in the background |
| `oa runs list <team> <session>`| List the runs started in a conversation; one a schedule or watcher started shows its name in place of its instructions |
| `oa runs cancel <team> <run>`  | Stop a run; `--chain` stops the whole chain of hand-overs the run is in: every run of it at work is asked to stop, and every hand-over still on its way is called off, and the row says how many of each. A stop left part-way prints what it did and exits non-zero; sending it again finishes it. One whose chat could not be told says so; part-way too, sending it again tells the chat as it finishes. A chain with nothing left to stop is refused, "nothing left to stop: every run of the chain ended or was already asked to stop, and nothing is left to hand over" |
| `oa schedules list <team>`     | List your schedules, or everyone's with `--all`; `--status` for some; a row says what an agent asked of it, waiting for your yes |
| `oa schedules get <team> <schedule>` | Show a schedule: its objective, when it runs and the next three times, its agent by name, or how to give it one, where it answers with that conversation's session, and the session some of its earlier runs are still in, if any |
| `oa schedules create <team>`   | Make a schedule: `--name`, `--objective` or `--objective-file` (`-` for stdin, 4,000 characters at most), one of `--at` (RFC 3339, or `YYYY-MM-DD HH:MM` in `--tz`), `--every` (whole minutes: `30m`, `1h`, `1d`, `1w`) or `--cron`, `--agent`, the agent that runs it, then `--tz` (the team's zone unless given) and `--target`: `own` (the default), `chat:<session>`, `channel:<channel>:<ref>` or `direct:<channel>`, as `places` lists them |
| `oa schedules update <team> <schedule>` | Change its name, objective, time, zone or agent; what is not given stays. A `YYYY-MM-DD HH:MM` `--at` is read in `--tz`, or the schedule's own zone |
| `oa schedules pause\|resume <team> <schedule>` | Stop it firing, or start it again |
| `oa schedules run <team> <schedule>` | Run it now, once, without moving its next time |
| `oa schedules fires <team> <schedule>` | What each time it fired did, how late its run started when that was 2 minutes or more, and whether the chat it answers in stayed busy |
| `oa schedules confirm <team> <schedule>` | Confirm what an agent proposed or asked of it; in a chat you reply `yes` and its code instead |
| `oa schedules take-over <team> <schedule>` | Take a paused one whose maker left, or may no longer run it or post where it answers (`schedule:manage`) |
| `oa schedules delete <team> <schedule>` | Delete it; its conversation and runs are kept |
| `oa schedules places <team>`   | Where a schedule or watcher of yours run by `--agent` may answer, each with the `--target` to pass, or why it cannot be chosen; `--search`, `--kind` |
| `oa schedules settings show\|set <team>` | The team's limits and whether agents may propose schedules: `--agents-may-schedule`, `--no-agents-may-schedule`, `--tz`, `--min-interval` (5m to 7d), `--per-member` (1 to 100), `--per-team` (1 to 1000, no fewer than per member), `--fires-per-hour` (1 to 1000) (`team:settings`) |
| `oa memory list <team>`        | The team's memories; `--agent`, `--conversation`, `--about` (someone in the team's chats, by name or id: each line with the chat it is used in and whose word it is) or `--mine` for another owner's, `--about-me` for what agents know of you in the team's chats, which takes no permission, `--dropped` for the dropped and replaced ones too (not with `--mine`: yours are deleted, never kept), `--query` to search, `--limit` and `--cursor` to page. Each is cut to a line; `-o json` shows it whole |
| `oa memory add <team> <text>`  | Keep a memory: the team's, or with `--agent`, `--conversation`, `--about` or `--mine`; `--chat` says which chat a line about someone in several is used in; `--always`, not with `--about`, puts it in every prompt it reaches (`--always=false` with `=`: a true or false word of its own beside it is refused, so quote a text that holds one), `--until YYYY-MM-DD` ends it |
| `oa memory get\|history <team> <memory>` | Show one memory, or every version of it, newest first |
| `oa memory edit <team> <memory> [text]` | Change its text, `--always=true\|false` (with `=`: `--always false` is refused, since `false` would become the text), `--until` or `--no-until`; the old one is kept as replaced. `--mine` for your own, whose old text is deleted |
| `oa memory rm <team> <memory>` | Drop it (alias `drop`), kept so `restore` can bring it back; with `--mine`, delete your own, or a line known of you (`--about-me` lists them) |
| `oa memory restore <team> <memory>` | Make a dropped or replaced memory active again |
| `oa memory waiting <team> [suggestion]` | What agents found in your private chats, which no agent uses until you say yes: whose memory it would be, how often it came up, and whether it would replace one. Name one to read it whole, by its id or the first 4 or more characters of it |
| `oa memory keep\|decline <team> <suggestion>` | Say yes or no to one. `keep` takes your own words after it; one for the team or an agent goes to Improvements, unless you may approve it. One you decline is not suggested again |
| `oa memory learning <team> [on\|off]` | Whether your private chats are read for this, and your own switch for it, which takes no permission |
| `oa memory forget <team> --mine` | Delete every memory of yours in the team, and what was found in your private chats and not shared, after you type its name; `--yes` skips asking, and is required with `--non-interactive` |
| `oa watchers list\|get\|update\|pause\|resume\|delete\|confirm\|take-over <team> …` | As for schedules |
| `oa watchers create <team>`    | Make a watcher: `--source web_page` (`--url`, `--selector`), `feed` (`--url`) or `webhook`; `--every`, `--cooldown` (up to 7d, `0` for none, an hour unless given), and `--agent` and `--target` as for schedules. A webhook one prints its URL and secret, once |
| `oa watchers run <team> <watcher>` | Have a page or feed watcher look now |
| `oa watchers checks <team> <watcher>` | What each look or delivery found |
| `oa watchers secret <team> <watcher>` | Make a webhook watcher a new secret; only its URL and the secret reach stdout, and the old one stops working |
| `oa agents list <team>`        | List a team's agents                                     |
| `oa agents get <team> <agent>` | Show an agent, with its instructions and its grants      |
| `oa agents create <team> -f <file>` | Define an agent                                     |
| `oa agents replace <team> <agent> -f <file>` | Replace an agent's definition and grants   |
| `oa agents delete <team> <agent>` | Delete an agent                                       |
| `oa skills list <team>`        | List a team's skills                                     |
| `oa skills get <team> <skill>` | Show a skill: its frontmatter, where it came from, and its files |
| `oa skills cat <team> <skill> <path>` | Print one of a skill's files                      |
| `oa skills upload <team> <dir\|zip>` | Upload a skill from a directory or a zip          |
| `oa skills import <team> <source>` | Import a skill from a GitHub folder, a zip at an allowed address, or the brain's built-in skills |
| `oa skills builtin <team>`     | List the skills the brain ships, to add with `oa skills import <team> builtin:<name>` |
| `oa skills sync <team> <skill>` | Fetch an imported skill again from where it came from   |
| `oa skills replace <team> <skill> <dir\|zip>` | Replace a skill's files with a new directory or zip |
| `oa skills delete <team> <skill>` | Delete a skill                                        |
| `oa mcp-servers list <team>`   | List a team's MCP servers                                |
| `oa mcp-servers get <team> <server>` | Show an MCP server                                 |
| `oa mcp-servers create <team> <name>` | Register an MCP server, by `--url` or a command after `--` |
| `oa mcp-servers discover <team> <server>` | Ask an MCP server for its tools now, and record them |
| `oa mcp-servers tools <team> <server>` | List the tools it offered when it was last discovered |
| `oa mcp-servers replace <team> <server> <name>` | Replace an MCP server's definition       |
| `oa mcp-servers delete <team> <server>` | Delete an MCP server and its tools              |
| `oa access <team> [--person P]` | Who can have agents use the team's MCP servers and sandbox, or what agents may use for one person |
| `oa access set <team> <server\|sandbox> --to LEVEL [--tool T]` | Set it to `everyone`, `members` or `admins`; with `--tool`, one tool apart from its server, and `--to server` puts it back (needs `team:settings`). Opening something to `everyone` asks first; `--yes` skips that, and `--non-interactive` needs it |
| `oa export <team>`            | Print a team as a blueprint: grants by name, ready to edit and plan; `--agent`, `--mcp-server` for only some |
| `oa plan <team> -f <file>`    | Show what applying a [blueprint](../platform/blueprints.md) would change |
| `oa apply <team> -f <file>`   | Make a team what a blueprint says, after showing the plan and asking; `--yes` for a script |
| `oa build <team> <ask>`       | Ask the team's [builder](../platform/blueprints.md#the-builder) for agents, servers or skills; it proposes and writes nothing. `--session` answers it |
| `oa proposals list\|get\|apply <team>` | The builder's proposals; `apply` plans one again as you, shows it and asks |
| `oa setup skills`             | Install oa's [agent skills](../platform/blueprints.md#building-with-a-coding-agent) for Claude Code, Codex, Cursor, Copilot, Gemini CLI and others; `--project`, `--dir` |
| `oa people list <team>` (alias `ls`) | List a team's people by name: each one's role, how they came in, their accounts on its channels and when they last spoke. With `session:read_all`, also bots and people in its chats who are not let in, and with `memory:read` the newest line agents know of each; `--channel`, `--kind signin\|channel\|bot`, `--query` |
| `oa users list [subject]`      | List users, or find one by subject                       |

`list` accepts `ls`, `delete` and `remove` accept `rm`, and `mcp-servers` accepts `mcp`. `oa memory rm` is a verb of its own, which drops, with `drop` as its alias.

Anywhere a command takes `<team>`, `<channel>`, `<user>`, `<agent>`, `<skill>`,
`<server>`, `<schedule>` or `<watcher>`, a name works as well as an id. A uuid is used as given and never
looked up, so a script that passes ids pays nothing for the convenience.
A `<schedule>` or `<watcher>` name is looked for among your own, or everyone's
for `take-over` and with `--all`, which takes `schedule:manage`; two of a name
among everyone's ask for the id.

## Flags on every command

| Flag | What it does |
| ------------------- | ------------------------------------------------------------------ |
| `-o, --output`      | `table`, `json` or `yaml`. Default: `$OPENARITY_OUTPUT`, then the saved config, then `table` |
| `--server`          | The brain's API address. Default: `$OPENARITY_SERVER`, then the saved config, then `http://127.0.0.1:21120` |
| `--token`           | The credential to send, instead of the saved one                    |
| `--non-interactive` | Never prompt; fail instead of asking                                |

Lists page. A paged command prints `{items, next_cursor}` under `-o json` and
tells you the command to run for the next page under `-o table`; `--limit` and
`--cursor` control it.

!!! info

    This table is the command tree as `oa --help` prints it. For the flags and the
    prose belonging to one command, ask it: `oa channels senders approve --help`.

## Signing in, and more than one brain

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


## Settings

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

`oa` reads these variables too. Each one overrides the file for one shell:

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
