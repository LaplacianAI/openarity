# device

The team's app on a person's own computer. They talk, the team's agents do the
thinking, and the app reads the screen and presses, types and asks for them.
One Go module. Nothing is released yet: the shared part comes first, and the
Mac has a command to try it with.

The design is in the openarity-ideation repo:
`Specs/2026-12-23-openarity-for-mac-design.md` ("the real app") and
`Specs/2026-12-24-openarity-for-mac-part-1-lld.md`.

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
  mac/           what only a Mac has
    cmd/openarity/  the app without its window: link, say, listen and unlink, in a terminal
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

The conventions of the other Go apps hold here too: `apps/brain/AGENTS.md`,
"Conventions".

## Commands

```sh
make          # list targets
make check    # everything CI runs; needs nothing running
make systems  # build the shared part for every system
make fmt      # apply gofumpt and fix import order
```
