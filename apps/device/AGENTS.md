# device

The team's app on a person's own computer. They talk, the team's agents do the
thinking, and the app reads the screen and presses, types and asks for them.
One Go module. Nothing is released yet: the shared part comes first, and the
Mac has a command to try it with.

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
      chat.go      what is said and heard until it is over: streams, joined where they were cut, each event with whose it is
    link/        linking this computer: the browser is opened on the team's page, and brings a pass back to 127.0.0.1
    keys/        this computer's key, in the system's own safe place (the Keychain on a Mac)
    words/       what was said against what is on the screen: folded, by stems, by letters apart, in any script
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
      going.go     going, all that goes along with a deed: words, who gets them, files, how it is set
      ask.go       the question written from that; agree, the one way something is done after a yes
      write.go     type, add, Return; what of a text is the person's own
      places.go    another app, a web address
      pretend/     a computer that is not there, with a mail app: what thinks is tried on it whole. Only tests import it
      handstest/   what the hands of every system have to do, and the pretend computer with them. A system has hands once they pass it
  mac/           what only a Mac has
    cmd/openarity/  the app without its window: link, say, listen and unlink, in a terminal
    hands/          its hands: other apps are read and worked by Accessibility
      hands.go        Hands, Main, the first thread where all of it is done; a reading, and what it holds of an app
      read.go         a window and the menus, in the shared words
      page.go         a web page
      press.go        press, pick, open, scroll, and the last look before a press
      write.go        text in a field, as if typed but at once
      keys.go         keys, and the command of the menus they stand for
      apps.go         what is in front and what kind of app it is; opening apps and addresses
      ax.c, apps.m    the calls to macOS. Nothing is decided there
    testapp/window/ a pretend program in a real window of macOS. Only tests import it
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
- **What one agent writes for another is not for the person** (`Event.Part`).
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
  Every rule about it is in `act/rules.go` and nowhere else. A judge (the small
  model) may add a question, never take one away.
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
  Of all errors only `ErrChanged` says that nothing was done.
- **A window is read through `read` alone,** and a private one is given to
  nobody, also when it became one a moment ago.
- **The person's own words are never written over,** in a document or a note.
- **Hands decide nothing and ask nobody.** They read a window or do one thing
  to it. What may be done, and whether it worked, is decided in `act`.
- **Hands go by what the window shows, not by what an app answers.** On a Mac an
  app may say that a press failed which it did. A second way is tried only for
  what does not offer the first, or where the field still holds what it did: else
  a mail goes out twice.
- **A reading that is cut short is none.** Nobody knows what is missing from it:
  a second Delete, or a box in front.
- **All that hands do on a Mac is done on its first thread,** in order, while
  `hands.Main` runs macOS's loop there. A look can be left as someone says stop;
  a press that has begun is seen through.
- **What was said was heard by a machine.** Compare it by stems and letters
  apart (`words`), never as strings.
- **The lines come from a model and the items from other programs.** Either may
  be nonsense, so neither may make this fail: no panic, no endless loop.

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
- **What comes new in the moment of the press goes along unasked:** a file, or a
  time to send it at. The last look is at what was there: the words, who gets
  them and how it is set.
- **A file in a row above the fields of its page is not shown.** There stand the
  page's lists, and a chat is full of files that go nowhere.
- **Whom something is from and when it goes are known by words in English,** or
  by an address, or a date that stands alone. A price that changes in the moment
  of the yes is seen only beside the button.
- **A button that is dated and speaks of doing something is asked about,** also
  where it is a chat that only opens: "Kim, pay now, today". A row is not.
- **When the person goes to another app in the moment a press is waited for,**
  the work goes there with them.
- **The mouse and pictures cannot be used yet.** On a Mac what offers nothing by
  its name is clicked, but only where its app is on top.
- **Which menus are the person's own is known by their English names:** History,
  Bookmarks, Open Recent. In another language an agent is told what is in them.

The conventions of the other Go apps hold here too: `apps/brain/AGENTS.md`,
"Conventions".

## Commands

```sh
make          # list targets
make check    # everything CI runs; needs nothing running
make systems  # build the shared part for every system
make mac      # test the Mac's part on a Mac; no window is seen
go test ./internal/act/ -run TestAWholeJob -v   # a mail answered on the pretend computer
make fmt      # apply gofumpt and fix import order
```
