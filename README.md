<img src="assets/logo.svg" alt="" width="72">

# Openarity

[![ci](https://github.com/LaplacianAI/openarity/actions/workflows/ci.yml/badge.svg)](https://github.com/LaplacianAI/openarity/actions/workflows/ci.yml)
[![license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![go](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.work)

**An open-source home for your team's AI agents.** They share tools, skills and memory, answer where
you already chat, and get better from their own work, once you say yes.

[Website](https://laplacianai.github.io/openarity) ·
[Docs](https://laplacianai.github.io/openarity/docs/) ·
[Contributing](CONTRIBUTING.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/mark/intro-dark.gif">
  <img src="assets/mark/intro-light.gif" alt="A swarm of agents joined by edges converges into the openarity mark, a rounded-square O; it splits on the diagonal into two halves, a visor opens, a signal runs down the cut from one node to the other, and the name openarity arrives beside it" width="720">
</picture>

## Try it

You only need Docker:

```sh
git clone https://github.com/LaplacianAI/openarity
cd openarity/deployment
make start-docker
```

It sets everything up, then prints the address of your dashboard and how to sign in. You bring the
model: any address that speaks the OpenAI API, and its key.

## What you get

- **A hub for each team.** Ask it anything. It finds the right agent and hands over the work.
- **Agents in your chats.** Slack, Telegram, WhatsApp, or your own webhook. Nobody new gets an answer
  until you let them in.
- **Tools and skills.** Connect any MCP server and add skills. Credentials stay in a secret store.
- **A safe place to work.** Agents run commands and keep files in a sandbox.
- **Schedules and memory.** Agents work at set times, or when a web page changes, and remember what
  matters.
- **Agents that improve.** They suggest changes to themselves from how their runs went. You approve
  each one, and can undo it.
- **A dashboard and a CLI.** Use whichever you like.

Not there yet: Discord, and the [app for your own computer](apps/device), which is on its way.

## Why a graph?

Most frameworks give an agent one long list of tools. The longer it gets, the more often the agent
picks the wrong one: in [one study](https://arxiv.org/abs/2505.03275) it was right only 14% of the time.

In Openarity, agents, tools and skills are connected, like a map. An agent finds a tool by following the
connections, and only sees what it is allowed to use.
[Read more](https://laplacianai.github.io/openarity/docs/concepts/why-a-graph/).

## From the terminal

```sh
cd apps/cli && make install

oa login
oa teams create platform
oa build platform "an agent that answers support questions"
oa runs start platform "Why is the build red?" --follow
```

[Every command](https://laplacianai.github.io/openarity/docs/reference/cli/)

## Only need the agent loop?

It is a Go library of its own, with no server and no database:

```sh
go get github.com/LaplacianAI/openarity/sdk/agent
```

[Get started with the SDK](https://laplacianai.github.io/openarity/docs/agent-sdk/)

## What is where

| Folder | What it is |
| --- | --- |
| [`apps/brain`](apps/brain) | the server that runs the agents |
| [`apps/dashboard`](apps/dashboard) | the web dashboard |
| [`apps/cli`](apps/cli) | `oa`, the command line |
| [`apps/device`](apps/device) | the app for your own computer |
| [`sdk/agent`](sdk/agent) | the agent loop, as a library |
| [`sdk/stream`](sdk/stream) | live conversations as events, as a library |
| [`deployment`](deployment) | how to run it all |

## Help out

Pull requests are welcome. For anything bigger than a bug fix, please open an issue first.

- [How to contribute](CONTRIBUTING.md)
- [Run the server from source](https://laplacianai.github.io/openarity/docs/platform/quick-start/)
- [All settings](https://laplacianai.github.io/openarity/docs/platform/configuration/)
- [Report a security problem](SECURITY.md), never as a public issue
- [Code of conduct](CODE_OF_CONDUCT.md)

[MIT](LICENSE) licensed.
