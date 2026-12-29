# device

Openarity on a person's own computer: they say what they want, the team's
agents answer, and the app presses and types for them where they ask it to.

**Not released yet.** The part every system shares is in `internal/`. The Mac is
the first with a folder of its own, `mac/`; other systems follow in theirs. On a
phone it will be a chat only.

On a Mac with an Apple chip, macOS 14 or later and the Command Line Tools:

```sh
make app && open mac/build/Openarity.app
```

It lives in a bubble on top of your apps and in the menu bar. The first time it
asks for three things: your team's address, that macOS lets it use other apps
(Accessibility), and what you want. ⌥ space opens a line to type that in, from any
app. Esc twice stops everything while an agent works. macOS asks for its leave again
after each build, as nobody has signed it yet. What went wrong is written to
`~/Library/Logs/Openarity/openarity.log`.

Once it is linked, a small model comes in the background: 812 MB from Hugging Face,
once, into `~/Library/Application Support/Openarity/models`. It runs on your Mac and
decides two small things, so that you are asked less: whether your window goes along
with what you say, and whether a button nobody knows does harm. It takes about 1 GB of
memory, and does not come where less than 2 GB of the disk would stay free. Everything
works without it. To be rid of it, quit Openarity and remove that folder; it comes
again with the next start.

The same without a window, in a terminal:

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
