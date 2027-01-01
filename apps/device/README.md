# Openarity for your computer

Talk to your computer, and your team's agents do the work on it: they open apps, click, type and
answer you out loud.

> **Not released yet.** It runs on Macs with an Apple chip and macOS 14 or later. Windows, Linux and
> Android come later.

## Try it

You need the Command Line Tools, cmake (`brew install cmake`), and a team whose admin switched the
app on.

```sh
make app && open mac/build/Openarity.app
```

The first time, it asks for your team's address, for leave to use other apps (Accessibility), and for
the microphone. Then just talk:

- “Open my calendar”
- “Reply to Priya that Friday works”
- “What was that error a minute ago?”

| Press | To |
| --- | --- |
| right ⌥ | mute and unmute |
| ⌥ space | type instead of talking |
| esc esc | stop everything |

## You stay in control

| Way | What it asks you |
| --- | --- |
| **Ask first** (default) | once for each app, and before anything is sent, deleted or paid |
| **Auto** | only when you didn't ask for it yourself, or when it pays or deletes for good |
| **Full access** | nothing, for an hour or until you end it. A web page or a mail can trick an agent, so take care |

Agents never touch password managers, Keychain, System Settings or private windows. Move the mouse and
it is yours again.

Agents can also do something at a time you set, such as a report each Friday at five. It starts when you
aren't using the Mac, and asks first when you are. Sending, deleting and paying always need your yes then. If
you're away, the question waits up to a day for you, and your agent goes on once you say yes. Stop, quitting the
app, or a newer question of that agent drops it.

They can wait for something too: “tell me when the export is done”, or “each time an invoice lands in Downloads”.
Your Mac looks at that window or folder (one in your home folder) every minute, also behind other windows, and
touches nothing. What comes while Openarity isn't running isn't noticed. A small
model on your Mac decides whether it's what you wait for, and only then does your agent start. While the Mac
is locked it can't see windows, so it looks again when you're back.

This goes on after you quit, until you restart your Mac: with no window and no microphone. Openarity opens again
when something happens, or when you open it. To end it too, choose “Quit and stop watching”.

## Your privacy

- Your voice becomes text on your Mac. No sound is kept, and none leaves unless you choose a cloud
  model.
- The text of the window in front goes to your team's agent, only for apps you allowed, or in Auto and Full
  access every app you haven't refused. A picture goes along where you let agents see the app, with password
  boxes painted over. Auto and Full access don't ask first.
- With **Recent moments** on (off at first), your agent also hears what came and went in the app it works in,
  such as an error that was there for two seconds, and can see pictures of that app from while it works for
  you. These words and pictures leave your Mac.
- To answer “what was that a minute ago?”, it remembers the last 10 minutes of your screen: kept on
  your Mac only, locked, and gone when you quit. You can make it an hour, or switch it off.

## Models

Three small models download by themselves (about 2 GB) and run on your Mac. You can swap any of them
under Settings, Models:

| | On your Mac | In the cloud, with your key |
| --- | --- | --- |
| **Hearing** | Qwen3-ASR, Whisper, or one from Hugging Face | Sarvam AI, Deepgram, ElevenLabs, OpenAI, Groq, Together |
| **Voice** | the voices of macOS, or an Indian English voice (129 MB) | Sarvam AI, Deepgram, ElevenLabs, Groq, Together |
| **Small decisions** | qev, Kev, or one from Hugging Face | TypeSafe, Ollama, Cloudflare |

Your own gateway, such as LiteLLM, works for all three. Your keys stay in the Keychain.

**The Indian voice** is speaker p248 of the [VCTK corpus](https://doi.org/10.7488/ds/2645) by Yamagishi,
Veaux and MacDonald (University of Edinburgh), spoken by [Pocket TTS](https://huggingface.co/kyutai/pocket-tts)
of Kyutai. Both are [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Kyutai cleaned the recording, and
[audio.cpp](https://huggingface.co/audio-cpp/audio.cpp-gguf) made the model smaller.

## If something goes wrong

- **It can't click or type.** macOS forgets its permission after each new build. Remove Openarity under
  System Settings, Privacy & Security, Accessibility, and add it again.
- **It heard you wrong.** Press “Not right?” and write what you said. A new name in it is remembered; you
  can also add names yourself under Settings, Models, Hearing. A name that only sounds like yours is written
  your way, with dots under it.
- **It hears you badly.** Try another model there.
- **Anything else.** Look in `~/Library/Logs/Openarity/openarity.log`. It holds nothing you said.

## Work on it

```sh
make tools   # once
make check   # what CI runs
```

There is a version without a window as well: `go run ./mac/cmd/openarity --help`.

How the code is laid out is in [AGENTS.md](AGENTS.md). How a computer is linked to a team is in
[Channels](https://github.com/LaplacianAI/openarity/blob/main/site/content/docs/platform/channels.md).
