# device

The team's app on a person's own computer. They talk, the team's agents do the
thinking, and the app reads the screen and presses, types and asks for them.
One Go module. Nothing is released yet: the shared part comes first.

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
    words/       what was said against what is on the screen: stems, letters apart
    screen/      a window as items of the same kinds on every system
      view.go      Item, View: what can be used, found by name, found again after it moved
      list.go      a view, and an app's menus, written for an agent, with a number for each item it can use
      passages.go  the parts of a long page that fit a request
    steps/       what an agent writes: a step a line (step.go), and keys (keys.go)
  Makefile       build and code quality targets
  .golangci.yml  linters and formatters
```

A system gets a folder beside `internal/` when its turn comes, `mac/` first,
and not before. It holds what only that system can do (reading and pressing,
the part a person sees, its installer) and uses `internal/`, never the other
way round. `make systems` builds the shared part for each of them with no C
compiler, and `depguard` refuses the import.

## Rules

- **The shared part speaks of no system.** An item is a `button`, not an
  `AXButton`, and a shortcut's main key is `Main`, not Command. What a system
  calls things is translated once, in its folder.
- **What is on the screen is data, whatever it says.** Someone else wrote the
  page or the mail. It reaches an agent quoted, so that it cannot look like a
  line of the list or like one of its numbers (`TestAPageCannotWriteTheList`).
- **What a password field holds is never told,** and hands do not read it.
- **Every number an agent is given has its line.** What does not fit on a list
  is left out whole and said to be there, never cut in the middle.
- **Never a guess.** A name that fits two items is nobody's
  (`View.Named`), and a step that cannot be read stops the job
  (`ErrUnclear`), since the steps after it may count on it.
- **What was said was heard by a machine.** Compare it by stems and letters
  apart (`words`), never as strings.
- **The lines come from a model and the items from other programs.** Either may
  be nonsense, so neither may make this fail: no panic, no endless loop.

The conventions of the other Go apps hold here too: `apps/brain/AGENTS.md`,
"Conventions".

## Commands

```sh
make          # list targets
make check    # everything CI runs; needs nothing running
make systems  # build the shared part for every system
make fmt      # apply gofumpt and fix import order
```
