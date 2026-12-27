# device

Openarity on a person's own computer: they say what they want, the team's
agents answer, and the app presses and types for them where they ask it to.

**Not released yet.** The part every system shares comes first, in
`internal/`. The Mac has a folder of its own, `mac/`, with a command to try the
app by, before it has a window. Other systems follow in theirs. On a phone it
will be a chat only.

```sh
go run ./mac/cmd/openarity link openarity.example.com   # in the browser: press Link
go run ./mac/cmd/openarity say "Coder, why is the build red?"
go run ./mac/cmd/openarity listen   # what comes with nothing asked, until ctrl+C
go run ./mac/cmd/openarity work     # they work in the app you came from, until ctrl+C
go run ./mac/cmd/openarity unlink
```

It needs a team whose admin turned the app on, and keeps this computer's key in
the Keychain. For `work` macOS has to let the terminal use other apps: System
Settings, Privacy & Security, Accessibility. You are asked as an agent first wants to
use an app, and each time before something is sent, deleted or paid for.

```sh
make tools   # once, and after a Go upgrade
make check   # everything CI runs that needs no Mac; needs nothing running
```

It shares no code with the brain, only the calls in
[`openapi.yaml`](../brain/api/openapi.yaml). How a computer is linked to a team,
and what it may do there, is in
[Channels](https://github.com/LaplacianAI/openarity/blob/main/site/content/docs/platform/channels.md).
