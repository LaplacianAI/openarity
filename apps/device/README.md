# device

Openarity on a person's own computer: they say what they want, the team's
agents answer, and the app presses and types for them where they ask it to.

**Not released yet.** The part every system shares is in `internal/`. The Mac is
the first with a folder of its own, `mac/`; other systems follow in theirs. On a
phone it will be a chat only.

On a Mac with an Apple chip, macOS 14 or later, the Command Line Tools and cmake
(`brew install cmake`):

```sh
make app && open mac/build/Openarity.app
```

It lives in a bubble on top of your apps and in the menu bar. The first time it
asks for three things: your team's address, that macOS lets it use other apps
(Accessibility), and that it may hear you. Then you talk to it as in a call: a tap on
the right ⌥ key mutes it, and has it hear you again. ⌥ space opens a line to type in
instead, from any app. Esc twice stops everything while an agent works. macOS asks for
its leave again after each build, as nobody has signed it yet. What went wrong is
written to `~/Library/Logs/Openarity/openarity.log`.

In a drawing, a map or a game nothing has a name that a system could tell. There agents work by a
picture of that one window and with your mouse, once you allowed it for the app: it goes to your
team's model, and is deleted when the job ends. Before each click the app looks whether the place is
still as it was, and asks you where it may send, delete or pay. Touch the mouse and it is yours: they
go on once you have left it alone for two seconds.

What you say becomes words on your Mac, while you still say it.
At a short pause an agent begins on what it has, where that names what to open or whom to
answer, and gets the rest once you are done. Nothing is asked, sent or deleted while you
talk. To a question you say yes, no, or what to change. “Go ahead”, “do it” and what the
button says are a yes too. “Okay” and “yeah” count only with one of these beside them, as
you may be saying them to somebody else.

What an agent answers to something you said aloud is read out to you while it writes it: the
first three sentences, and the rest is on the screen. It is silent as soon as you talk. Where
that was only a door, it goes on where it was. “Stop” ends it, and what agents do on your Mac as
well. It does not hear itself: macOS takes its voice out of what the microphone hears. With
several loudspeakers at once macOS cannot, so there it hears only what ends it while it reads,
such as “stop” or “mute”. What you type is answered on the screen alone, and nothing is read out
any more once you lock your screen or let your Mac sleep. In Settings, under Models, you switch
it off, or choose another voice.

How much it asks you is yours to choose, in the settings or in the menu bar:

- **Ask first:** once for each app, and each time before something is sent, deleted or paid. It
  begins so.
- **Auto:** no question for an app, or to see one. What you told it to do is done, sending too. It asks
  where you did not say so yourself: you name who gets it in full, and what you said is good for one
  message to them. It asks too where it sees that something pays or deletes for good, which it knows
  by the words on the button and in the window, and before a web address that you did not name.
- **Full access:** it never asks, for an hour or until you end it. The edge of the bubble is red all that
  time. A page or a mail can trick an agent, and nothing stops that then.

Password managers, Keychain, System Settings, private windows and Openarity itself stay out of all
three, and so does an app that you said no to. Another team's agents begin with Ask first. With Auto
and Full access what was on your screen is kept of every other app too.

What is in the window in front of you goes to your team’s agent with every request you speak, for
apps that agents may use only: it is read on your Mac as you begin to talk, so that your agent does
not have to ask for it. With what you type it goes where that is about it. How
long each part of an answer takes is in `~/Library/Logs/Openarity/openarity.log`, in milliseconds,
and nothing of what you said or saw.

While it is not muted it remembers what was on your screen, for ten minutes, or for an hour if you
choose that. So you can ask “what was that error a minute ago?”, and your agent gets the picture of
that moment. It is of the window in front alone, of apps that you let agents see now, and never of
one whose title says that it is private. Password fields are painted over. It stays on your Mac:
locked, and gone once Openarity ends, or this Mac is linked to nobody any more. Which moment you mean
is told by the small model on your Mac alone, whoever else you chose: where that is not there it finds
none. You are told once that this is on. “Forget it now” is in the settings and in the menu bar.

While an agent works your Mac looks out for it: when an error comes up, a question, or what it waits
for is there, it tells the agent by itself to look again. That is so while it is not muted, while it
remembers what was on your screen, and in apps that you let agents see. What is new is weighed by the
small model on your Mac alone, so without that no agent is told.

Say where you want to be, in your own words, and an agent opens it. The next time you say the like it
opens by itself, before your agent does its first step, in any app and on any site. "No, in the
browser" changes that. The settings show each place with what you said last for it, to be changed or
forgotten, and another team's agents have none of them. Of an address the site is kept, and what comes
after it only where that is your own words. Which place you mean is told by whoever decides small things:
with a model that is not on your Mac, what you said for a few of these places goes there as well.
"Open" and the name of an app opens that with no agent at all, also an app that agents may not use.

When a tool of an agent takes long, such as a search of your mail, it goes on by itself and you
can talk of something else. It stands under the answer with its time. The cross beside it ends that
alone, and “Stop” ends everything.

Muted means that the microphone is off. It is so each time the app starts, and from when you
lock your screen, your Mac goes to sleep, or somebody else uses it, until you unmute it. No
sound is kept, and none leaves your Mac unless you choose somebody else to hear you. Whoever hears
you is told the names in the window in front of you, of apps that agents may use, so that it spells
them right. Numbers of four digits and more are left out of that.

What it heard stays on show while that is worked at. If it is wrong, press “Not right?” and write what
you said: your agent is told that it was heard wrong, and nothing is sent or deleted for the wrong
one unasked. A name that is new in it is remembered, unless you switch that off there. All of these
names are at Models, Hearing, “Names it should know”, where you add others and take them away. They
stay on your Mac, whichever team it is linked to. Whoever hears you is told up to 50 names: your own,
your agents', then those of the list that came up last, 40 at most, and then those in the window,
for which 20 of the 50 are held.
Somebody who is not on your Mac is told them only where you let names go.

A small model in the app tells a voice from a fan, a key or a door, so those start nothing.
What it hears and does not take for a request, such as a greeting or your talk with somebody else,
goes to no agent. It stands there as “Not sent”, with a button to send it. While the small
model is missing, or takes too long, all you say goes out.
Somebody else in the room, or a television, is a voice to it as well.

Once it is linked, three small models come in the background, once, from Hugging Face into
`~/Library/Application Support/Openarity/models`, and run on your Mac:

- **Two that hear you:** Whisper small, 264 MB, is here soon and hears you until Qwen3-ASR 0.6B is,
  1 GB. On a Mac with less than 12 GB of memory it is Whisper small alone. Without one you type.
- **One that decides small things,** 812 MB: whether what you say is for your agents, whether your
  window goes along with what you type, and whether a button nobody knows does harm.
  Without it you are asked a little more often.

Together they take about 2.5 GB of memory, or 1.5 GB with Whisper small, and none comes where less than 2 GB of the
disk would stay free. To be rid of them, quit Openarity and remove that folder; they come
again with the next start.

Who does these two jobs, and who reads out, is yours to choose, in Settings under Models:

| | Hearing | Voice | Small decisions |
| --- | --- | --- | --- |
| On your Mac | Qwen3-ASR 0.6B, Whisper small, or another from Hugging Face | those of macOS, or Pocket TTS with an Indian voice | qev 0.8B, Kev 4B, another from Hugging Face, or rules alone |
| Elsewhere | Sarvam AI, Deepgram, ElevenLabs, OpenAI, Groq, Together | Sarvam AI, Deepgram, ElevenLabs, Groq, Together | TypeSafe, Ollama, Cloudflare |
| Where you say | your gateway, such as LiteLLM or OmniRoute | your gateway | your gateway |
| What it gets to know | the sound while you talk, and if you allow that names from your window, your own as your Mac has it, and those of your agents | the sentences that are read out | what you said, the app, its window's title and eight names in it, or a button's name |

You give a key, which goes into your Keychain and into no file, and try it with your own
voice before you use it. Which models there are the app asks whoever you gave a key to, so a
new one is there to choose the day it comes out. Some do not tell: any model, and any
voice, can be chosen by its name, too. Where one does not hear you within 2 seconds, or decides too late, your Mac
does it, and the bubble says so once. English and Hindi suit
Qwen3-ASR well. For Tamil, also mixed with English, say in Settings what you speak, and try one
that is made for that: of those that run on a Mac none we tried got it right.

**From Hugging Face** you write a name, an address or a few words, such as “whisper tamil”.
Before anything comes you are told whether it runs on your Mac, what it takes, and its licence.
Hearing runs GGUF files of speech models that come with their part for sound, `mmproj-….gguf`, and
Whisper files made for whisper.cpp, `ggml-….bin`. Small decisions run GGUF files of models that give
chances. PyTorch files do not run in the app: run such a model on a server, and choose your gateway. What wants you to agree to its terms there
first cannot be had. One comes once, goes on where it stopped, and has to match the fingerprint
that Hugging Face gives. An engine of its own opens it, and never the app itself. You try it
before you use it, as a bigger one takes longer: on an M1 Qwen3-ASR 1.7B took three times as
long as the one of 0.6B, and heard no more.

**The Indian voice** is Pocket TTS, 129 MB, under Models, Voice. It speaks English with the voice of
speaker p248 of the [VCTK corpus](https://doi.org/10.7488/ds/2645), recorded for this at the University
of Edinburgh by Yamagishi, Veaux and MacDonald. The model is by
[Kyutai](https://huggingface.co/kyutai/pocket-tts). Both are under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), and both were changed: Kyutai cleaned the
recording (“enhanced”), and the model was converted to GGUF, with its numbers rounded to 8 bits, by
[audio.cpp](https://huggingface.co/audio-cpp/audio.cpp-gguf). On an M1 it begins after less than 0.1 s.
Each time the app starts it takes a while to be there. Until then, for any other language, and where
it does not begin within 2 seconds, a voice of macOS says it. No voice is made of anybody's recording
here but this one.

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
