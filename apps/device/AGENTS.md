# device

The team's app on a person's own computer. They talk, the team's agents do the
thinking, and the app reads the screen and presses, types and asks for them.
One Go module, and a Swift package for the Mac's window. Nothing is released yet.

The design is in the openarity-ideation repo:
`Specs/2026-12-23-openarity-for-mac-design.md` ("the real app"),
`Specs/2026-12-24-openarity-for-mac-part-1-lld.md` (talking to the brain) and
`Specs/2026-12-24-openarity-for-mac-a1-lld.md` (the part that thinks).

## Working agreement

The agent writes it, and the user approves the design before code: a
high-level one with the person's path through it, then a low-level one. What a
person sees or hears is part of the design, with mock screens.

## Layout

```text
apps/device/
  internal/      what every system shares, in Go. It knows none of them
    agents/      the team's agents, over the brain's /device calls
      agents.go    the calls that answer at once, and what a refusal means
      chat.go      what is said and heard until it is over: streams, joined where they were cut, each event with whose it is and how late
      looks.go     what an agent asks of a computer, the answer to its look, and stopping a run
    link/        linking this computer: the browser is opened on the team's page, and brings a pass back to 127.0.0.1
    keys/        this computer's key, and those of the providers that people chose (secret.go), in the system's own safe place (the Keychain on a Mac)
    words/       what was said against what is on the screen: folded, by stems, by letters apart, in any script; which app is meant by what someone calls it (called.go), which names sound alike (sound.go)
    screen/      a window as items of the same kinds on every system
      view.go      Item, View: what can be used, and what a row is called
      identity.go  what an item is known by, so that it is found again after it moved: its row, or the names of its entry
      name.go      Fit, how surely something goes by a name: it is the name, starts with it, or has it in it
      list.go      a view written for an agent, with a number for each item it can use; told, the only way what is on the screen is written
      menus.go     an app's menus, told, and a command found by its path
      passages.go  the parts of a long page that fit a request
    steps/       what an agent writes: a step a line (step.go), and keys (keys.go)
    act/         an agent's steps done on a computer, with a yes first where the rules say so
      computer.go  Computer, the port each system's hands implement; App, Page
      person.go    Person, the port to who the work is for: may it use an app, a question, what was done; Judge, for a button no rule knows
      rules.go     what may be done without a question, all of it, and how it is read from a name: of buttons, keys, files, fields and addresses; what counts as a yes, what is never touched
      worker.go    Worker: goes through the lines, finds an item as it is now, waits for what a step brought, follows a file into its app; Look, what an agent is shown
      press.go     deed, one thing done to an app; press, open, menu, keys, scroll
      painted.go   what a step erased, filled or drew over, which is known without a new look
      sight.go     what has no name, by a picture: Picture, Mouse, and the five checks before a click
      going.go     going, all that goes along with a deed: words, who gets them, files, how it is set
      ask.go       the question written from that; agree, the one way something is done after a yes
      write.go     type, add, Return; what of a text is the person's own
      places.go    another app, a web address
      themselves.go what they have done to the app in front by a word of their own: scroll, back
      pretend/     a computer that is not there, with a mail app: what thinks is tried on it whole. Only tests import it
      handstest/   what the hands of every system have to do, and the pretend computer with them. A system has hands once they pass it
    reel/        the last while of the screen, on this computer alone: locked, and the oldest goes as a new one comes
      reel.go      what is kept, how it is locked, and how one is found by what somebody says
      watch.go     adds the window in front, where something changed in it, and looks more often where that is wanted
      moments.go   what came and went between two of them, for an agent
      then.go      how a window looked at a time that an agent was told, or for a while
    watch/       what begins on this computer without a word: at a time, or as something is there that they wait for
      times.go     the server tells the next times, so there is no calendar here; each is said once
      looks.go     what they wait for in a window or a folder: looked at as often as it says, compared line by line, and a model asked only of what changed
      folder.go    a folder by names, sizes and times. Nothing in it is opened, and a hidden one is not looked at
    understand/  what the app makes by itself of something said, while they still talk
      place.go     at which of the places they were at something begins that they ask for, or at none. It knows no app by name
      told.go      whether they said themselves that something is to be sent or done
      rules.go     what is quick, and done with no agent: stop, mute, scroll, back; what they say to a question
      names.go     the names in what they meant that were heard otherwise
      spelled.go   names written as they write them, and what was heard of such a line, which is what they gave leave for
      begins.go    whether an agent may begin on the first words of what they still say, and what comes after them
      window.go    does the window go along? Rules, then the small model. testdata has the sentences it is measured on
      meant.go     Meant: is what was heard for an agent at all? Rules, then the small model
      wanted.go    Wanted: is what changed what they wait for? It says no only where it is sure. testdata/wanted.jsonl has the changes it is measured on
      judge.go     Judge: a button no rule knows, as the small model sees it
    speech/      how they are heard, and read to. port.go has Microphone and Ear, and speak.go Voice and Speaker, which each system and each provider implement
      room.go      whether somebody talks, beside whatever noise there is
      voice.go     whether that is a voice, by the small model in silero/
      hear.go      Hearing: words while they still talk, at a pause, and once they are done; a second look with care where the ear is not sure. An ear that is somewhere else (Far) is asked at pauses alone
      languages.go what people speak, as they know it and as an ear is told
      phantom.go   what ears hear in a noise that nobody says: "thank you for watching"
      lately.go    how they pause, and how long the ear takes, as it was of late
      speak.go     Speaking: what agents write is said sentence by sentence, while they write it. Nobody else plays anything
      aloud.go     what of a text can be said, where a sentence ends, and which language it is written in
      echo.go      what they said of what was heard, without what this computer said itself
      wav.go       sound in and out of a file
      pretend/     a voice whose words are hums, and an ear that knows them. Only tests import it
    providers/   who hears them, who makes the small decisions and who reads answers out, as they chose
      providers.go Set: who does each job now; the list of all of them; one alone, for a try
      hears.go     its ear. Where the one they chose does not answer, the one on this computer does
      decides.go   its model, so too; and that the one here rests while the rules decide alone
      says.go      its voice, so too: also where the one they chose has none for a language
      has.go       which models and voices one has at the moment, and which of them are shown first
      here.go      which model of this computer does a job, of the one that comes with the app and those that people got; one runs at a time
      offer/       what one offers (Provider), how it is asked, and the six things that can go wrong. Whatever they share is here
      openai/ …    a folder for each. Another one is a folder and a line in All
      check/       what each of them has to do, whatever its request looks like. Only tests import it
    local/       models on this computer: each is got once and run by an engine of its own (kept.go, engine.go). Some decide (model.go, small.go), some hear (whisper.go, ear.go), and one reads out (mouth.go)
      runs.go      whether a model from Hugging Face runs here, by the names of its files and how one begins
      shelf.go     Shelf: looking for one, getting it, taking it away, and running it beside the one that does the job, for a try
    hub/         Hugging Face: what there is under a name, before anything of it comes (look.go), and a file, got once: it goes on where it stopped, and has its name only once its sum was right (fetch.go)
    session/     a person at their computer with their agents
      session.go   Session: what they say goes out with the window, in the order they said it, the first words before the rest (Talk); one chat out of all its streams, whom words reach, whose turn it is
      first.go     what they ask for opens before any agent does a step, and their agent is told
      ready.go     the window in front, read as they begin to talk, so that it goes along with their words
      stirs.go     an agent at work is told of something new on the screen, if that matters for it
      job.go       job, what one run does here: its steps in order, why they stopped, the answer to its look, the time a question has
      kept.go      Kept, a question that nobody answered: its agent ends, and is told to go on once they said yes, for that alone. What is kept is here and nowhere else
      order.go     order, what came after what: who goes by something new after a stop, and who has yet to hear of words that got lost
    shell/       the app as its person meets it. What draws it is told what is on show, and tells what they do
      shell.go     Shell: linked or not, the session, what they switch on and off; Options, with System, the port that each system implements
      wire.go      Shows, all that is on show, and Does, what they did, as a window gets and sends them
      person.go    the session's Person: a question each time it changed, what agents say and do, which app they may use
      voice.go     what they say aloud: muted or not, first words, answers, and nothing asked while they talk
      aloud.go     what is read out to them, and that this computer does not take itself for them
      eyes.go      what they are asked and shown where agents work by a picture and with their mouse
      models.go    the small models on their way to this computer, told of as one
      pick.go      who does the smaller jobs: what is shown of them, and what people choose
      try.go       one of them tried, with their own voice, before they choose it
      mine.go      models that they got from Hugging Face, or could
      leave.go     what an agent may do in the team only with their leave, asked here as on the dashboard
      behind.go    what an agent's tools do behind it while it hears them: on show until that is over, and ended alone
      link.go      linking this computer to a team
      pipe.go      Serve, for a window that is another program
      homes.go     the places they were at, in any app: kept with what they said as an agent opened them, and opened by itself from then on
      known.go     the names they want written right, what whoever listens is told, and a line that was heard wrong
      times.go     what begins at a time: at once where nobody is at the computer, and else they are asked
      looks.go     the eyes of what they wait for: only where agents may look, and why one cannot look is told once
      alone.go     the list of both, as the settings show it, and its switches
      later.go     what nobody answered, asked again once they are back. It gives way to any other question
      left.go      they quit, and that alone goes on: nothing heard, seen or kept, no agent at work. What is to be seen has the app back
      hour.go      how much of the screen is kept, and which of it they speak of
      ways.go      how much they are asked: first, only where they did not say so themselves, or not at all
      choices.go   what they chose, in a file of this app's folder
      besides.go   what they are at is the app they came from, and never this one
      words.go     what others wrote, tamed; who answers them
  mac/           what only a Mac has
    cmd/openarity/  the program beneath the app's window (run.go), and what it does in a terminal: link, say, listen, work (work.go) and unlink
    hands/          its hands: other apps are read and worked by Accessibility
      hands.go        Hands, Main, the first thread where all of it is done; a reading, and what it holds of an app
      read.go         a window and the menus, in the shared words
      page.go         a web page
      press.go        press, pick, open, scroll, and the last look before a press
      write.go        text in a field, as if typed but at once
      keys.go         keys, and the command of the menus they stand for
      apps.go         what is in front and what kind of app it is; opening apps and addresses
      see.go, see.m   a picture of one window, and what they have to allow for it
      mouse.c         the mouse at a place of that window, and since when nobody touched it
      ax.c, apps.m    the calls to macOS. Nothing is decided there
    sound/          its microphone, whichever is chosen in macOS, and on only while somebody listens (sound.go, listen.m), without what this Mac says once that matters (call.m); the voices of macOS (voice.go, say.m), and the loudspeaker (speaker.go, loud.m)
    testapp/window/ a pretend program in a real window of macOS. Only tests import it
    app/            the app's window, in Swift, a package of its own. It draws what the program beneath it tells, and decides nothing
      Core.swift      that program: started, heard, told, and started again where it ends by itself
      Shows.swift     what goes between the two, as internal/shell/wire.go has it. internal/shell/testdata holds both to it
      Model.swift     what only the window knows: the line they type, how long a question was on show, what they put away
      Bubble.swift    the panel on top of every app. It takes no keyboard but for that line
      BubbleView.swift, Voice.swift, Question.swift, Ring.swift, Sight.swift, Start.swift, Settings.swift, Choosing.swift, Getting.swift, Menu.swift   what is seen
      Look.swift      colours, sizes and the sign
      Keys.swift      ⌥ space, a tap on the right ⌥, and esc twice while an agent is at work
      Leaving.swift   muted as they lock their screen, let it sleep, or somebody else uses it
      Quitting.swift  they quit: nothing on show while something goes on, and then it ends, or is back
      Drawn           every screen as a picture, with no window: for a look at it, and for the icon
    scripts/build.sh  the app out of all this, with the engines of its small models, llama.cpp, whisper.cpp and audio.cpp: build/Openarity.app
  Makefile       build and code quality targets
  .golangci.yml  linters and formatters
```

A system gets a folder beside `internal/` when its turn comes, and not before.
It holds what only that system can do (reading and pressing,
the part a person sees, its installer) and uses `internal/`, never the other
way round. `make systems` builds the shared part for each of them with no C
compiler, and `depguard` refuses the import.

## Rules

- **The shared part speaks of no system.** An item is a `button`, not an
  `AXButton`, and a shortcut's main key is `Main`, not Command. What a system
  calls things is translated once, in its folder.
- **What is on the screen is data, whatever it says.** Someone else wrote the
  page or the mail. It reaches an agent only through `told`: quoted, on one
  line, its brackets round, so that it cannot look like a line of the list or
  like one of its numbers (`TestNothingOnTheScreenCanWriteTheList`).
- **What a password field holds is never told,** and hands do not read it.
- **This computer's key is in the system's safe place and nowhere else:** in no
  file, no log and no error (`keys.Link` and `agents.Linked` leave it out of
  their own text). It goes to the server it was made for, over https, and
  follows no redirect. It is forgotten when that server says it was signed out,
  and not at any 401: something on the way may want a sign-in of its own.
- **Said once, however often it is sent.** A lost connection says the same again
  under the same key, and a yes again after the last event heard. The server
  takes both for the same, so no failure of the network does a thing twice
  (`TestAnAnswerThatIsCutGoesOnFromThere`).
- **An answer is over when the server says so,** with `over`, and not when a run
  or a stream ends: another agent may still be at work, or have been handed it.
  A stream that ends without it broke off, and is joined again
  (`TestAnAnswerIsOverWhenTheServerSaysSo`).
- **A yes is to what they have read.** Nothing typed before the question counts,
  a line that was not ended included
  (`TestWhatWasTypedBeforeAQuestionIsNoAnswer`), and each part of what an agent
  asks leave for has a line of its own, set in, since a value may look like
  another part or like the question.
- **They are asked while an agent stands still for it,** and not when all else is
  done: it says so with `run_waiting`, or, from the background, with
  `approval_prompted` (`TestAnAgentInTheBackgroundAsksThemAtOnce`). A request
  goes with its run.
- **What one agent writes for another is not for the person** (`Event.Whole`).
  The one that asked says what comes of it.
- **A pretend server in a test has one chat, as the real one does.** Every
  stream gives all of it from where it was heard, begins with `at_work`, and
  ends with `over` or never: a server that gave each call a script of its own
  hid an app that listened for ever, and one that asked too late.
- **Every number an agent is given has its line,** no two lines say the same,
  and a number goes through `List.Pick`, with the name the agent takes it for.
  What does not fit on a list is left out whole and said to be there.
- **When in doubt, nothing.** An item is found again only while its row says
  the same, or the names of its entry where there are no rows: another entry's
  Delete cannot be undone, and to look again costs a moment
  (`TestTheDeleteOfAnotherEntryIsNeverTaken`). A name that fits several items
  gives all of them, and how surely, for whoever asks to tell apart; what is
  greyed out is not given up for something that fits less. A line with
  anything left over, before it or after, is no step (`ErrUnclear`), and stops
  the job, since the steps after it may count on it: "press 3 - do not" is not
  a press of 3.
- **What the person said goes ahead; what only the screen or an agent came up
  with waits for their yes,** as does all that sends, deletes or pays, whoever
  thought of it. An app they did not name comes up once they let agents use it.
  Every rule about it is in `act/rules.go` and nowhere else. Of a button that no
  rule knows a judge (the small model) says whether to ask. With none, or one that
  cannot tell, they are asked.
- **A button whose name says nothing is asked about** ("OK", "Continue", "Yes"),
  with what stands around it, and no judge is: it may be a payment.
- **A yes is looked for last.** The name of a button is a yes to it, but not where it
  says something else already: "forget it" at “Forget This Network” is a no
  (`TestTheNameOfAButtonIsNotAlwaysAYes`). After "leave it" or "forget this" only a
  word of the button's own name makes it a yes, whatever else follows.
- **A name is matched whole where a match lets something through, and loosely
  where it only asks more.** "Message #search" is a box to write in, "Sure,
  delete it" deletes, and "github.zip" is not what someone means by GitHub
  (`looksUp` beside `mayLookUp`, `pressing`, `namedSite`).
- **A question shows all that goes along and who gets it,** as the window has
  them, and not as they were typed or opened: a letter from Dana can be
  forwarded to anyone, and a form holds more than the agent typed. Of a Delete
  it says what stands around it. What the screen says stands in quotes, but for
  plain names.
- **A yes is compared with all that goes along (`going`), as the window has it,**
  and not with the sentence alone, which has room for a part of it only: the
  words, who gets them, the files, and how it is set, which is what is ticked or
  chosen, whom it is from and when it goes. When any of it changed since, it is
  asked about anew, and "make it Saturday" is no yes
  (`TestAYesCountsForAllThatGoesAlong`, `TestAYesCountsForHowItIsSet`,
  `TestNothingGoesOutThatWasNotOnShow`). What a window says besides is not in it:
  in a chat someone is always typing, and people would be asked twice.
- **What was done is noted, whatever comes after it,** and what was agreed to
  is done once. When nothing shows that it worked, or the hands failed on the
  way, it is said so (`Unknown`), and never tried again: a mail may have gone.
  Of all errors only `ErrChanged` and `Held` say that nothing was done.
- **What is quick is done at once and by rules alone,** and only where nothing more
  was said with it: "stop the recording" is for an agent. At a question (`To`) it is
  no answer: "stop" ends all of it, "scroll down" scrolls and the question stands,
  "hold on" leaves them time, and "cancel" is a no.
- **Half a sentence does nothing they would miss.** While they talk an agent begins only
  on words that name what to open or whom to answer (`understand.Begins`), and they are
  asked nothing, so nothing is sent or deleted (`TestNobodyIsAskedWhileTheyTalk`). The rest
  neither overtakes the first words nor goes out without them
  (`TestTheRestDoesNotOvertakeTheFirstWords`, `TestFirstWordsAndTheRest`).
- **A yes that is said counts only where the ear is sure of it,** and nothing an ear is told
  beforehand may be one: some say what they were told where there was only a noise
  (`TestAYesThatItMayHaveMisheard`, `TestNoHintIsAYes`, `TestWhatAnEarIsTold`). Nor does one
  that people say all day to somebody else count: "okay", "yeah", and "press it" where
  keys are to be pressed (`act.Meant`, `TestAYesToSomebodyElse`).
- **Muted is off.** The microphone is opened as they unmute it, and closed as they mute it,
  sign out, quit, lock their screen, let their Mac sleep or hand it to another user. No sound
  is kept or written down, and no word of it is in the log.
- **Nobody is held up by a noise or by an ear that is stuck,** as they are asked nothing while
  somebody seems to talk. What hardly changes, or an ear hears no word in, is the room before long,
  and ten seconds after their last word they are told what was not heard
  (`TestANoiseThatGoesOnIsTheRoom`, `TestAnEarThatIsStuck`).
- **It never talks over them, and never answers itself.** While they may be talking it is
  silent. Where that was a door it goes on where it was (`TestItGoesOnWhereNobodyTalked`), and
  at a word of theirs it is over (`TestItIsSilentOnceTheyTalk`). Its own voice is taken out of
  what the microphone hears from the first time they said something: not before, as macOS hears
  nothing for half a second when that begins. Where a microphone cannot, nobody can tell the
  two voices apart: only "stop" and "mute" count while it reads, and then what comes after its
  own words (`speech.Theirs`, `TestItDoesNotAnswerItself`). They may answer a question by its own
  words where one can (`TestAnAnswerByItsOwnWords`).
- **On a Mac there is one call** (`mac/sound/call.m`), and it is kept: making one and
  letting it go leaves every microphone deaf. As long as there is one macOS turns down everybody
  else, also what they hear of a device, so whatever measures that has to be in this program.
  `AudioDeviceDuck` undoes it for the others. Apple does not document that function, and Chrome
  calls it too: it is linked weakly, and without it they are a little less loud.
- **Only what they asked aloud is answered aloud,** and for five minutes. The session says which
  runs have something they said, and whether they typed it (`session.Person.Reaches`). A run that
  begins while one of these goes on is taken for a part of it, as agents hand work on. That holds
  for one of a schedule too, as the chat does not say what began a run. At any other time that
  stays on the screen, and so do steps, questions and what this app says itself
  (`TestOnlyAnAnswerIsReadOut`). Whoever types, had enough or leaves their computer hears nothing
  more of any run (`Shell.quiet`).
- **The small model helps, and no rule gives way to it.** It never picks who answers.
  When it is wrong a window goes along for nothing, or an agent looks a second later,
  and work that goes on stays where it is: that follows only where they surely point
  at it themselves ("reply to this", "put it here"; `understand.Here`), and "make it
  this Friday" does not. When it is away the rules do. Of a
  button that no rule knows it halves the needless questions. One in a script it was
  not tried in is always asked about, and one it says nothing of.
- **What has no name is worked by a picture of its window,** and nothing else is
  (`act/sight.go`). Five checks come before each click there, on every system: the app may be used
  and seen, and its window is the one in the picture; the step is harmless by the agent's words, by
  what the system knows to be there, and by the small model that sees the place and hears none of the
  words; the place looks as it did, but for what its own step erased, filled or drew over with one
  colour (`painted`); the person has left mouse and keys alone; and then it is done. A
  system adds a picture of one window, the mouse, and since when nobody touched it.
- **A model that takes no pictures says that all of them are harmless.** So `Judge.RiskyAt` tries
  each with two whose answers are known, and an error means that the person is asked.
- **What it is told keeps its order** (`understand.Facts`): the same words in
  another order made 48 right of 55. Before another model, or another way to ask
  one, measure it: `TestTheModelItself` runs the real one.
- **A model that a stranger made is a file, and never opened here.** What it is its repository and
  the first bytes of its file tell (`local.Runs`, `local.Whispers`, `local.Sounds`), it stays at the version that was
  looked at, and has to have the sum that Hugging Face gave (`hub.Get`). An engine of its own
  opens it. It does its job only once it was tried, and all of it is there (`Shell.here`).
- **Loudness only wakes it; that it is a voice Silero's small model says** (`speech.Voices`,
  `internal/speech/silero`, worked out in Go). No ear is given a noise. A television is a voice to it.
- **A speech model is told no language at first** (`local.Listener`). Told one it makes words of any
  noise. It is told one only where it found another than they speak, or doubted a word.
- **An engine ends with the app, however that ends.** It is started with this
  program as its guard (`local.Guard`), which sees the app go. So whatever starts
  an engine has a command for that.
- **An engine listens on a socket that only this person may open,** and on no port.
  Another program could take that first, and say of every button that it is harmless.
  Its folder is the app's for as long as it runs, so its path is never anyone else's.
- **What is sent to a provider goes over https,** and follows no redirect. Its key is in one
  header of its requests, and nowhere else: `keys.Secret` prints as "a key", no error holds
  what a provider wrote, and the window is told the last four letters. A new one is held to
  that by `check.Ear`, `check.Model` or `check.Voice`, and `check.Plain` and `check.Has`,
  with a pretend server in its place.
- **No model has to be known here.** Which ones a provider has it is asked itself
  (`Provider.Has`), and people may name any other. The names in `Models` say no more than
  which one is taken where they choose none, and `hints` only which come first. What a
  model needs is in no list either: one that refuses what helps others, as names to listen
  for, is asked once more for the least (`offer.Plain`), and a try shows whether it does
  the job at all.
- **Whoever they chose may fail, and nothing waits for that twice.** The first time the one
  here steps in after 2 s, or a third of the time a decision has. From then on it hears them
  at once, and one question at a time beside it finds out whether the other works again
  (`TestNobodyWaitsForOneThatFailed`).
- **Nothing leaves this computer that they did not choose to send.** Names, their own, their
  agents' and those from their window, go along only where they let them (`Chosen.Nameless`), a try sends none, and one that decides
  is tried with a window that is made up (`understand.Try`).
- **One chat, however many streams.** Each begins after what was heard so far on
  any of them, and what has a higher number than all before is new. So a step is
  done once and in order, whatever the network does (`TestTwoStreamsAreOneChat`).
- **What an agent writes counts on what it wrote before.** Where a step was not
  done, whatever the reason, none after it is, until the agent was told: by its
  look or, if it ends with none, by a line of this computer's in the chat. One
  step at a time is done, in the order of the chat, whichever agent wrote it, and
  a number is of the window that one was shown.
- **What they say may be a "no, wait".** Nothing is done while it is on its way,
  a question it reaches the agent of is taken back, and what that agent wrote
  before it read it is not done. Words that got lost count as that too: for whoever is
  at work here, and for whoever comes later and goes by something from before that was
  known, as one that is handed the work (`TestLostWordsCountForWhoComesLater`).
- **Every press of a random day is checked** (`TestARandomDay`): agents at work at once,
  who hand on their work, words that are slow, lost, or for another, stops that the
  brain hears or not, decisions, leave taken back. None may be made with no leave, twice,
  out of its order, while they speak, by what they stopped, or by an agent that has yet to
  hear what was not done or got lost; and what is not done is told to somebody. Reviews and
  small tests missed five faults that it found. Whoever changes who comes before whom
  in here runs some thousand days first: set `days` higher.
- **The last look is right before each press and each key** (`Person.Still`), and
  after every yes. A step may wait seconds for its button, and a yes for its
  answer: they may have spoken since, stopped it, or taken their leave back
  (`TestAYesWaitsForWhatTheySaidSince`, `TestAStepThatWaitsIsNotDoneAfterAll`).
- **A stop is for all of it:** also for words on their way, for what this computer
  says itself, and for whoever is handed the work after it
  (`TestNothingGoesOnAfterAStop`). A run from before it does nothing here until something
  new is with it: words, or their answer, given here, to what it or a helper of it asked.
  One that begins once something new is with someone may go by that (`order`). What gets
  lost changes nothing, nor does what is for another (`TestWhatTheyStoppedStaysStopped`).
  Only where nobody can tell whose it is may any. The brain may not hear of a stop: then
  an agent is told as it looks, and goes on from there only with something new
  (`TestARunThatGoesOnAfterAStop`). A helper is given no computer by the brain.
- **An agent hears that something is new, and not what** (`Stirs`): what is on the screen may
  speak to it, and a look has all the rules (`TestAnAgentIsToldWhatIsNew`). It goes to a run at
  work alone (`only_at_work`), so nothing on a screen begins one. The model that weighs it runs
  here (`Set.Here`), as for what was on the screen before.
- **What this computer writes in the chat stands there as said by the person,**
  so nothing that a window says is in it (`noYes`, `notDone`): a page could speak
  for them. An agent hears that in the answer to its look. It goes as a notice, to
  the agent whose steps they were, and answers and stops nothing.
- **What was not done is told, always,** as an agent may have promised it: to the
  agent by its look, or by one notice once its run is over. Where that cannot be,
  or the work would go on out of nowhere by it, as after a night's sleep, the
  person is told (`Person.NotDone`).
- **Nothing is done for an agent that has given up:** it waits 30 seconds for a
  sign of life, and 5 minutes for the person. What is heard later, or was slept
  through, is not done, and a question is taken back in time. That goes by the
  clock on the wall: Go's own stands still while a Mac or a Linux computer
  sleeps, and on Windows it does not, which is to be seen to there.
- **Any installed app opens, by whatever they call it** (`words.Meant`): "photoshop" is
  Adobe Photoshop 2026, and "vs code" Visual Studio Code. What fits several is not
  guessed, nor is what only says a kind ("editor"): the agent is given the names of
  the apps there are, and says which. What is off limits is not even opened.
- **A window is read through `read` alone,** and a private one is given to
  nobody, also when it became one a moment ago.
- **The person's own words are never written over,** in a document or a note.
- **Hands decide nothing and ask nobody.** They read a window or do one thing
  to it. What may be done, and whether it worked, is decided in `act`.
- **Hands go by what the window shows, not by what an app answers.** On a Mac an
  app may say that a press failed which it did. A second way is tried only for
  what does not offer the first, or where the field still holds what it did: else
  a mail goes out twice.
- **What is pressed is the thing that was judged.** Right before it hands look once
  more: it goes by the same name, but for a time that counts down (`act.SameThing`),
  its row says the same, and its window is open. A list uses its rows again for
  others, and many an app keeps a window that was closed, with buttons that answer
  as before. "Pay 500" is not "Pay 10".
- **A text is never given anew where something would be lost that it does not tell
  of,** as the links, pictures and the quoted mail in a box of a web page.
- **A reading that is cut short is none.** Nobody knows what is missing from it:
  a second Delete, or a box in front.
- **All that hands do on a Mac is done on its first thread,** in order, while
  `hands.Main` runs macOS's loop there. A look can be left as someone says stop;
  a press that has begun is seen through.
- **What draws the app decides nothing.** It is told all that is on show, each time
  whole (`shell.Shows`), and tells what they did (`shell.Does`). So the window of a
  system is small, one that begins later has missed nothing, and no rule is written
  twice. A terminal is such a face too (`openarity work`).
- **A press counts for what was on show for a while.** Someone who presses a button in
  the moment it comes up, or changes, aimed at what was there before
  (`TestAPressIsForWhatTheySaw`). A line they type is for the question they had read
  as they began it.
- **An app is asked for once,** and that is kept. A file that cannot be read any more
  may have held a no, so agents use nothing until they switch that on again.
- **What was said was heard by a machine.** Compare it by stems and letters
  apart (`words`), never as strings.
- **The lines come from a model and the items from other programs.** Either may
  be nonsense, so neither may make this fail: no panic, no endless loop.

## Releasing

An annotated tag `app/vX.Y.Z-beta.N` on a commit of main whose CI passed, with the notes below its first
line and an empty one (`git tag -a --cleanup=whitespace`, or a heading in them is taken for a comment), has `release-app.yml` build the Mac's disk image and put it in a draft of a release. Look at the
draft, install what is in it, and publish it by hand: nobody else sees it before that. What is published is
never changed. Tag another version.

- Nobody has signed the app, so macOS holds it back until its person allows it (`mac/scripts/open.txt`), and
  each version is a beta. With a Developer ID it would be signed and notarized between `make app` and the image.
- `mac/licences/engines.txt` has what is built into the engines beside their own sources. `build.sh` goes no
  further once their version is another: look through that one's vendor folder first, and through the files
  under `ggml/` (`grep -rhi copyright ggml/src ggml/include`), as some have a copyright of their own.
- llama.cpp is built with no web page. Its own build has one, with parts and logos that the app would have to
  have a licence for, and that nobody sees.

## Known limits

- **An entry at an end of its list, or the only one,** is known by its eight
  nearest texts, or by as many as the longest entry has. One that differs from
  another only farther from its button than that is taken for it.
- **What counts down is known by its words, in English,** and what denies in
  the languages `name.go` lists. A countdown in another language only loses
  what stands beside it.
- **The words that send, delete or pay are known in English alone.** In another
  language a button goes to the judge or the person, but a link does not.
- **What is typed in a web page is there for the page to read** before anything
  is sent, and typing is not asked about, but in a search.
- **Someone who gets a mail and stands beside its To as a name alone** is not
  seen. Addresses are. Hands that know their programs give both as what the
  field holds.
- **What comes new in the moment of the press goes along unasked:** someone more
  who gets it, a file, or a time to send it at. The last look is at what was
  there: the words, who gets them and how it is set.
- **A file in a row above the fields of its page is not shown.** There stand the
  page's lists, and a chat is full of files that go nowhere.
- **Whom something is from and when it goes are known by words in English,** by
  an address, or by a date alone on a button. A text that says so counts only
  under the fields of its part, or beside a name for it, as "Send at". A price
  that changes in the moment of the yes is seen only beside the button.
- **A button that is dated and speaks of doing something is asked about,** also
  where it is a chat that only opens: "Kim, pay now, today". A row is not.
- **When the person goes to another app in the moment a press is waited for,**
  the work goes there with them.
- **What an agent from before a stop hands to another goes on here** once they said
  something new to anyone: the brain does not say whose work a hand-over is.
- **An agent may go on here long after they spoke,** as when a yes it waited for
  comes from the dashboard an hour later. Whatever sends, deletes or pays is asked
  about as ever, but its window comes up.
- **What opens in a window of its own is in no picture of the one before,** as a menu or a palette,
  and gets no click by sight. A private window that lies exactly on another one of its app is
  not told apart from that: macOS has no open way to ask which one was read.
- **What goes in a formatted text on a page in Chrome is typed,** also in an app that is made
  with it. What is put there in any other way the page is not told of: it has its own text
  back a moment later, or sends nothing. So line breaks become spaces, and Chrome has to
  be in front: behind another app it makes no text of keys. The agent is told to open it first.
- **A hint that a page draws in such a box is read as its text** until something is to be typed
  there (`Computer.Blank`), as only what can be marked there tells them apart.
- **No window speaks for the person.** In Auto something goes ahead without a question only if they said
  so themselves. Rules come first, and no model turns them round: whoever gets it was named by them
  in full, and so was each file. What they said is good for one deed like it, in whichever run, and for
  none after a no (act.Said). What is seen to pay or to delete for good is asked about, and so is what is
  known by its picture alone. Where nobody can tell, they are asked. What is off limits is so in full
  access too.
- **What was on the screen is the person's.** It is kept while they are not muted, of apps that agents
  may see, never of a private window, and with passwords painted over. The key is in memory alone. What
  leaves the computer is the one picture they speak of, and with Recent moments on the words that came and
  went in the windows of the app that their agent works in, and the pictures of then that it asks for.
- **It knows no app and no site by name.** It does what a person can do, in every app, also in one
  that nobody here has seen. So there is no list of apps or services, no rule and no question for one
  of them: what there is comes from the computer at that moment, and from what the person did and
  said. Only what is off limits is named, and some sites where people search
  (`internal/act/rules.go`). `TestItKnowsNoAppByName` holds it.
- **Which app they let agents use is known by its name,** as they see it. Another app
  of the same name counts as that one.
- **Which menus are the person's own is known by their English names:** History,
  Bookmarks, Open Recent. In another language an agent is told what is in them.

The conventions of the other Go apps hold here too: `apps/brain/AGENTS.md`,
"Conventions".

## Commands

```sh
make          # list targets
make check    # everything CI runs that needs no Mac; needs nothing running
make systems  # build the shared part for every system
make window   # on a Mac: test the window
make app      # on a Mac: put the app together, in mac/build
make dmg VERSION=1.2.3-beta.4   # and on a disk image, as people get it
swift run --package-path mac/app Drawn pictures   # every screen as a picture, in mac/app
DEVICE_TEST_ENGINE=…/llama-server DEVICE_TEST_MODEL=…/qev-0.8b-Q8_0.gguf go test ./internal/local -run TestTheModelItself -v   # the real small model, on a Mac that does nothing else
make mac      # test the Mac's part on a Mac; no window is seen
make mac-screen   # and its hands on another program's window. CI does: it shows windows and clicks
go test ./internal/act/ -run TestAWholeJob -v   # a mail answered on the pretend computer
make fmt      # apply gofumpt and fix import order
```
