# device

Openarity on a person's own computer: they say what they want, the team's
agents answer, and the app presses and types for them where they ask it to.

**Not released yet.** The part every system shares comes first, in
`internal/`. The Mac follows, in a folder of its own, then other systems in
theirs. On a phone it will be a chat only.

```sh
make tools   # once, and after a Go upgrade
make check   # everything CI runs; needs nothing running
```

It shares no code with the brain, only the calls in
[`openapi.yaml`](../brain/api/openapi.yaml). How a computer is linked to a team,
and what it may do there, is in
[Channels](https://github.com/LaplacianAI/openarity/blob/main/site/content/docs/platform/channels.md).
