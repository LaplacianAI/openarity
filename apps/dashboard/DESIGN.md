---
name: openarity dashboard
description: Where a team of agents is run, read as a framed sheet of paper in BRAND's Spectral palette.
colors:
  background: "#FBF7EF"
  surface: "#F2ECE0"
  foreground: "#2E3A3D"
  muted-foreground: "#5F6763"
  primary: "#0B6A5C"
  success: "#41692A"
  warning: "#85540F"
  destructive: "#A83229"
  background-dark: "#1A2023"
  surface-dark: "#232B2F"
  foreground-dark: "#D9D3C7"
  muted-foreground-dark: "#8A9391"
  primary-dark: "#5FD3BC"
  success-dark: "#93C97E"
  warning-dark: "#E3B778"
  destructive-dark: "#E88A82"
  frame: "#F2ECE0"
  sheet: "#FBF7EF"
  sheet-edge: "color-mix(in oklch, #2E3A3D 11%, #FBF7EF)"
  rule: "color-mix(in oklch, #2E3A3D 8%, #FBF7EF)"
  border: "color-mix(in oklch, #2E3A3D 13%, #FBF7EF)"
  border-strong: "color-mix(in oklch, #2E3A3D 22%, #FBF7EF)"
  input: "color-mix(in oklch, #2E3A3D 16%, #FBF7EF)"
  secondary: "color-mix(in oklch, #2E3A3D 7%, #F2ECE0)"
  muted: "color-mix(in oklch, #2E3A3D 5%, #F2ECE0)"
  accent-wash: "color-mix(in oklch, #0B6A5C 10%, #FBF7EF)"
typography:
  headline:
    fontFamily: "IBM Plex Sans, Plex Sans Fallback, ui-sans-serif, system-ui, sans-serif"
    fontSize: "1.25rem"
    fontWeight: 600
    lineHeight: "1.75rem"
    letterSpacing: "-0.025em"
  title:
    fontFamily: "IBM Plex Sans, Plex Sans Fallback, ui-sans-serif, system-ui, sans-serif"
    fontSize: "1.125rem"
    fontWeight: 600
    lineHeight: "1.625rem"
    letterSpacing: "-0.025em"
  section:
    fontFamily: "IBM Plex Sans, Plex Sans Fallback, ui-sans-serif, system-ui, sans-serif"
    fontSize: "1rem"
    fontWeight: 500
    lineHeight: "1.5rem"
  body:
    fontFamily: "IBM Plex Sans, Plex Sans Fallback, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: "1.25rem"
    fontFeature: "tnum"
  label:
    fontFamily: "IBM Plex Sans, Plex Sans Fallback, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: "1rem"
    fontFeature: "tnum"
  code:
    fontFamily: "IBM Plex Mono, Plex Mono Fallback, ui-monospace, SFMono-Regular, monospace"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: "1rem"
rounded:
  control: "8px"
  sheet: "16px"
  full: "9999px"
spacing:
  hairline: "1px"
  inset: "8px"
  tight: "12px"
  gutter: "16px"
  step: "20px"
  section: "24px"
  columns: "32px"
components:
  sheet:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.foreground}"
    rounded: "{rounded.sheet}"
    padding: "24px"
  card:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.foreground}"
    rounded: "{rounded.control}"
    padding: "12px 16px"
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.background}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "8px 16px"
    height: "36px"
  button-outline:
    backgroundColor: "{colors.background}"
    textColor: "{colors.foreground}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0 12px"
    height: "32px"
  button-ghost:
    textColor: "{colors.foreground}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0 12px"
    height: "32px"
  input:
    textColor: "{colors.foreground}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "4px 12px"
    height: "36px"
  nav-item:
    textColor: "{colors.muted-foreground}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0 10px"
    height: "36px"
  nav-item-current:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.foreground}"
  status-pill:
    textColor: "{colors.foreground}"
    typography: "{typography.label}"
    rounded: "{rounded.full}"
    padding: "2px 8px"
  chip:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.foreground}"
    typography: "{typography.code}"
    rounded: "{rounded.control}"
    padding: "2px 6px"
  run-row:
    textColor: "{colors.foreground}"
    typography: "{typography.body}"
    padding: "10px 12px"
  run-row-current:
    backgroundColor: "{colors.sheet}"
  step-number:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.foreground}"
    typography: "{typography.label}"
    rounded: "{rounded.full}"
    size: "24px"
  token-bar:
    backgroundColor: "{colors.rule}"
    rounded: "{rounded.full}"
    height: "6px"
    width: "192px"
---

# Design System: openarity dashboard

## Overview

**Creative North Star: "The Framed Sheet"**

The dashboard is a sheet of paper laid in a frame. The frame, in BRAND's stone surface, holds the sidebar and a 48px top bar on one ground with no rule between them; the work sits on a lighter sheet of BRAND's bg, inset 8px from the window's right and bottom, edged by one 1px line, with 16px corners and no shadow. Everything a reader came for is on the sheet; everything that moves them between sheets is on the frame. Below 768px the frame drops away and the sheet is the screen, with navigation in a bar at the bottom.

The voice is plain and exact, set in IBM Plex Sans at five sizes. Plex Mono appears only where a reader might copy or compare exact characters: ids, tool names, arguments and output. Colour is BRAND's Spectral palette and nothing else: warm graphite neutrals and one cool teal, with BRAND's ok, warn and error carrying status, always beside an icon and a word. Depth is tone, not shadow: the frame is one step darker than the sheet, a card one step darker than the sheet again.

The reference screen, the session and its run trace, carries the system's signature: a run read as a timeline of numbered steps on a rail, each step's tokens drawn as a bar against the run's largest step, tool calls folded to one line each, and a delegation nested under the call that made it. The system as recorded here is what that screen, the shell and the states gallery ship. Home, Runs, Sessions list, Approvals, Agents, MCP servers, Skills, Channels, Graph, Team settings, Teams, Deleted teams and Sign in sit inside the new shell but still carry their pre-redesign internals; they are not evidence for this system and should be brought into it, not copied from.

**Key Characteristics:**
- A frame and a sheet, told apart by tone and a 1px edge, never by shadow.
- Eight colour roles copied from BRAND.md; every other colour is a role or an oklch mix of roles.
- One typeface family, five sizes (12, 14, 16, 18, 20), tabular figures throughout.
- Teal is rare and means "act here", "you are here" or "this is running".
- Status is always icon plus word, never colour alone.
- Text from people, models and tools stays text: shown, never restyled into something else.

**Open, not decided.** The finish review shipped the reference screen with these left open; they are not rules to copy:
- The token bar can read as a progress bar.
- Section heads are body size (16px, and 14px inside a run), so the hierarchy leans on weight alone.

## Motion

Motion answers what the reader did, and nothing performs an entrance: no page-load stagger, no count-ups, no route transitions.

- **Durations** (`styles.css`, `:root`): a press 160 ms (`--dur-press`), a popover 180 ms (`--dur-pop`), a dialog 200 ms (`--dur-dialog`), a sheet 280 ms in and 200 ms out (`--dur-sheet`, `--dur-sheet-out`). Tooltips are quicker, at 125 ms.
- **Curves:** `--ease-out` for anything entering or answering a press, `--ease-drawer` for sheets.
- **A press** scales a button to 0.97. **A popover or menu** grows from its trigger at 96%. **A dialog** grows from 97% and stays centred, and slides up from the bottom on a phone. **A sheet** slides in from the right on a desktop, and from the bottom on a phone.
- **A live run** has a static Live badge whose dot breathes over 2 s. Nothing else on a screen loops except a spinner.
- **⌘K, table keys and adjacent tooltips** do not animate.
- **Reduced motion:** nothing travels, scales or spins; fades and colour changes stay.

## Colors

Warm graphite paper with a single cool teal: BRAND's Spectral palette, copied into `src/styles.css` as `--spectral-*` and pinned by `src/test/palette.test.ts`.

### Primary
- **Spectral Teal** (light #0B6A5C, dark #5FD3BC): the primary action (a filled button), the selection (the current nav item's icon, the chosen run's 1px edge, selected text at 22%), the running state (its spinner, its Live badge, the growing step's bar), the keyboard focus ring and caret, and links inside running text.

### Status
- **Moss** (light #41692A, dark #93C97E): succeeded, healthy, open.
- **Ochre** (light #85540F, dark #E3B778): queued and waiting, idle, degraded.
- **Brick** (light #A83229, dark #E88A82): failed, refused, a destructive action. A failed run's error sits on an 8% wash of it.
- **Muted Slate** (light #5F6763, dark #8A9391): cancelled, closed, absent.

### Neutral
- **Paper** (background / sheet; light #FBF7EF, dark #1A2023): the sheet the work sits on.
- **Stone** (surface / frame; light #F2ECE0, dark #232B2F): the frame around the sheet, and the fill of cards, chips, messages and step numbers on the sheet.
- **Graphite** (foreground; light #2E3A3D, dark #D9D3C7): body text and headings. Headings are not teal in this dashboard.
- **Muted Slate** (muted-foreground): labels, metadata, secondary detail.
- **Hairlines**, all Graphite mixed into Paper in oklch: the rule (8% light, 10% dark) between rows and down the trace's rail; the sheet edge (11% light, 14% dark) around the sheet and the current nav item; the border (13%) and the strong border (22%) for form controls and dashed empty states; the input stroke (16%).
- **Washes**: secondary (Graphite 7% into Stone) and muted (5%) fills; the accent wash (Teal 10% light, 14% dark, into Paper) behind a row focused from the keyboard.

### Named Rules
**The Eight Roles Rule.** A colour enters the dashboard only as one of BRAND's eight roles or an oklch mix of them. A token pointing at a colour of its own is a bug, and the palette test is the gate. A change starts in BRAND.md.

**The Rare Teal Rule.** Teal is for what you act on, where you are, and what is running: the primary action, the selection, the running state, plus the focus ring and in-text links. A bar, a badge, an avatar or a heading in teal says "act here" where nothing is to be done.

**The Icon And Word Rule.** Every status is an icon and its word in the status colour. Colour is never the only signal.

## Typography

**Body Font:** IBM Plex Sans 400, 400 italic, 500, 600 (with "Plex Sans Fallback", local Arial metric-matched to Plex, then system sans)
**Label/Mono Font:** IBM Plex Mono 400, 500 (with "Plex Mono Fallback", local Courier New metric-matched)

**Character:** One engineered sans for everything a person reads, and its mono sibling only for exact characters, so the shift into mono itself says "this is an id, an argument, output". Both are served from the app as Latin-1 woff2 with `font-display: swap`, and the fallbacks are sized to Plex's metrics so nothing reflows when Plex arrives.

### Hierarchy
- **Headline** (600, 20px, 28px line, -0.025em): the page title, such as a session's name.
- **Title** (600, 18px, 26px line, -0.025em): the subject of a pane, such as the run's agent.
- **Section** (500, 16px, 24px line): the heads of the two halves of a page ("Conversation", "Runs"). Inside a run, section heads (Input, Answer, Trace) are 500 at 14px.
- **Body** (400, 14px, 20px line, tabular figures): messages, the run's input and answer, step and call names. Text from people and models is held to 75ch.
- **Label** (400, 12px, 16px line, tabular figures): breadcrumbs, metadata, timestamps, token counts, durations, status words. Sentence case, no tracking.
- **Code** (Plex Mono 400 or 500, 12px, 16px line; 1.625 line in output blocks): ids, tool names, argument chips, raw output. Names, emails, counts and paths are text, not mono.

### Named Rules
**The Five Sizes Rule.** 12, 14, 16, 18 and 20px, a 1.125 step, and no others. A size between them is drift, not nuance.

**The Mono Means Exact Rule.** Plex Mono marks characters a reader may copy or compare: ids, tool names, arguments, output. Anything a person would read aloud stays in Plex Sans.

**The Sentence Case Rule.** Every head and label is sentence case at its role's size. Uppercase tracked labels are refused.

## Layout

**The frame.** The shell has three layouts, chosen by width. From 1280px it is a two-column, two-row grid: a 228px sidebar spanning both rows, grouped by job (Home alone, then Needs you, Work, Build, Team), a 48px top bar, and the sheet in the remaining cell, inset 8px from the window's right and bottom edges. From 768px to 1279px the sidebar folds to a 56px rail of icons, each named in a tooltip, with a dot on each queue while something waits. The sidebar or rail and the top bar share the frame's ground with no line between them. From 768px the sheet scrolls, never the window, so the sidebar and top bar stay where they are. Inside the sheet, content is padded 24px; below 768px the sheet is the whole screen, padded 16px across and 20px down, the top bar becomes a sticky 48px strip with the mark, the team picker and search, and a bar is fixed to the bottom.

**The reference screen.** A title row (breadcrumb, headline, a status line of state, kind and times joined by middle dots), then two halves. At 1280px and wider they sit side by side, conversation on the left (two fifths) and the run on the right (three fifths), 32px apart, and fill the sheet: each half scrolls on its own, the conversation with its composer under it and the run with its switcher over it, so what arrives in one never moves the other. Narrower, they stack behind a line of tabs (Conversation, Runs) that the URL remembers.

**The finding.** A finished run's title is followed by one line in full ink at 14px that answers the screen's question before the trace does: "Failed at step 2, in lookup.", "Failed before its first step." or "Step 2 spent 62% of the tokens." A running run, and a run of one step that succeeded, have no finding: the status and the trace already say it.

**Rhythm.** 24px between major blocks of a page or a run (header, answer, trace); 12px between a section head and its content and between related lines; 20px between steps on the trace; 8px between messages. Rows pad 10-12px vertically and 12px across. Lists divide with a rule, not with gaps between cards.

**The timeline.** Each step is a 24px numbered circle on a 1px rule that runs down to the next, with the step's name, its token bar (112px track at 390, 192px from 640) and its count on one line. Tool calls under a step sit in one card, one line each, divided by rules; a delegation's child run nests under its call.

### Named Rules
**The Two Panes Rule.** At 1280px and wider the session page is two panes, each its own scroll; the composer and the run switcher sit outside them, so neither scrolls away. Narrower, a trace is read in the sheet's (or, on a phone, the page's) own scroll. Nothing else on a page scrolls in a box, except raw output (320-384px) and a menu's list.

**The Positioned Scroller Rule.** Every box that scrolls, the sheet and the panes included, is also positioned (`relative`, written first in its class list and never behind a breakpoint). An absolutely placed child, such as a screen-reader label, then stays inside it rather than stretching the window past the frame. `src/test/scrollers.test.ts` fails on any that is not.

## Elevation & Depth

Flat. Depth is tonal: the frame (Stone) sits behind the sheet (Paper), and on the sheet a card (Stone again) is one step back from the sheet. Edges are 1px hairlines in oklch mixes of Graphite into Paper. Where a hairline must not take layout space (the current nav item, the chosen run, step numbers, argument chips, output blocks), it is drawn as an inset 1px ring rather than a border.

### Shadow Vocabulary
- **Inset hairline** (`box-shadow: inset 0 0 0 1px var(--sheet-edge)`, or `var(--rule)` on quieter parts, `var(--primary)` on the chosen run): an edge that costs no space.
- **Keyboard row focus** (`box-shadow: inset 3px 0 0 0 var(--primary)` on the accent wash): a list row focused from the keyboard.
- **Floating layers** (dialogs, menus, select popovers, the phone menu sheet over a 40% black scrim): the only things that cast a shadow, because they float above the sheet.

### Named Rules
**The No Shadow Sheet Rule.** The sheet, cards, rows and controls at rest cast no shadow. Only a layer that floats over the sheet may.

## Shapes

Two working radii: 8px on controls, cards, messages, chips and list containers; 16px on the sheet alone. Things that are points or tracks are fully round: status dots, the trace's step numbers, status and hub pills, the Live badge, and token bars. Borders are 1px hairlines; a dashed strong border marks an empty state. A folded long answer fades out over its last 30% rather than ending on a hard line.

## Components

### Buttons
Quiet, compact, one filled button at most per view.
- **Shape:** gently rounded (8px).
- **Primary:** Teal fill, Paper text, 14px 500, 36px high (32px small).
- **Outline:** Paper fill with the border hairline; the everyday secondary action (Cancel a running run, Load more).
- **Ghost:** no fill; hover lays a 6% Graphite wash (a neutral one: teal stays on the action, the selection and the run). Used in the frame (Sign out, theme toggle, menu) and for in-flow toggles ("Show the whole answer").
- **Focus:** the teal ring at 50%, 3px.
- **Destructive:** Brick fill for a destructive confirmation.

### Status
- **Inline:** a 14px icon in the status colour and the word in 12px (running spins; succeeded a checked circle; failed a crossed circle; cancelled a ban sign; queued a clock).
- **Pill:** the same inside a fully round 1px sheet-edge outline, beside a run's title.
- **Live:** a fully round teal badge, teal dot and the word "Live" on a 10% teal wash, while a run streams.

### Chips
- **Style:** Plex Mono 12px, 8px radius, 2px by 6px. A filled chip (Stone) names a capability the run used; a quiet chip (no fill, inset rule) names one it had but did not use, and carries an argument's key and value on a tool call.

### Cards / Containers
- **Corner Style:** 8px.
- **Background:** Stone on the Paper sheet.
- **Shadow Strategy:** none (see Elevation).
- **Border:** none; rows inside divide with the rule.
- **Internal Padding:** 12px by 16px for a message or the answer; 10px by 12px for a row.

### Inputs / Fields
- **Style:** transparent fill, the input hairline, 8px radius, 36px high, 16px text on a phone and 14px from 768px.
- **Focus:** the border turns teal and a 3px teal ring at 50% appears.
- **Error / Disabled:** invalid turns the border Brick with a 20% Brick ring; disabled drops to 50% opacity.

### Navigation
- **Sidebar:** 36px rows, 14px Muted Slate text and a 16px icon, 8px radius. Hover lays the sheet at 60%. The current item becomes a small piece of sheet (Paper fill, inset sheet-edge ring, 500 Graphite text) with its icon in teal.
- **Phone:** a bar fixed to the bottom holds Home, Runs, Approvals and More; More opens the rest of the list in a sheet that rises from the bottom, up to 85% of the screen's height.
- **Groups:** Home stands alone with no label. Needs you holds the four queues that wait for a person (Sender approvals, Tool approvals, Improvements, Scheduled), each with its count. Then Work (Runs, Sessions, Schedules), Build (Agents, Skills, MCP servers, Channels, Builder, Blueprint, Graph) and Team (Team settings, Teams, Deleted teams). Within a group, the screen used most comes first.
- **A page's own pages** (Team settings): from 1024px a 160px list beside the page, held as it scrolls; its current item is a Stone fill and 500 Graphite text. From 768px the same links are a line of tabs. On a phone the list is a page of its own, each entry with what it decides, and each page has a breadcrumb back to it.
- **Tabs (narrow screens):** a line of tabs over a rule; the current tab is Graphite with a 2px Graphite underline, the rest Muted Slate. A count sits in a small Stone pill.

### Conversation
Read off the session's stream, in the brain's order.
- **A person's message:** a Stone card, its sender (or "You") and time, the text held to 75ch. Under it, while no run has taken it, an Ochre clock and "Waiting"; once one has, a muted check and "Read by <agent>".
- **What started a run nobody asked for:** a 12px muted line over its turn, "Started by <name>", the name at 500 in Graphite and linked to the schedule's or watcher's page for a reader who may open it (its maker, or one who may manage it), with a calendar-and-clock icon for a schedule and an eye for a watcher. The same line, at 14px, is on the run's page. In the switcher and the runs table, whose rows are links already, it is the icon and the name under the agent's, unlinked, on one line. A run a person or an agent started has no such line.
- **A run:** its agent at 14/500, the hub tag, the Live badge while it works or its status and duration once it has ended, then three parts: the working, the answer, and "Open its trace".
- **The working** folds to one line ("Working · step 2 · 1 tool" while running; "2 steps · 1 tool · handed to billing" after). Open, it hangs off a 1px rule like the trace's rail: the model's reasoning in muted body text, each tool call on one line as in the trace, a message the run read while working, and each run it handed work to with its status and a link. It is open while the run works and folds when it ends, unless the reader opened it; the fold is the height through `grid-template-rows`, 200 ms on `--ease-out`, and changes without travel under reduced motion.
- **The answer** is the text being written while the run works, ending in a static 2px teal caret (teal is what is running; it does not blink, as nothing loops but the Live dot), then the run's output as Markdown, cut and faded past 1200 characters. A failure is said in the dashboard's words on the 8% Brick wash.
- **A surface** is what a run showed beyond words (`show`): drawn in the run's turn, in time order with what it said, a delegate's under its name. It is the model's content in the dashboard's own parts, no new colour, size or radius: Text as typed (a caption at 12px muted), stacks 8px apart and rows 12px apart that wrap, a Card in Stone, a bulleted List, one rule for a Divider, and a Table with 12px muted heads, rows divided by rules and numbers flush right, folded after 10 rows to "Show all N rows", scrolling in its own box when wider than the pane, and each row a card of label and value below 640px. A Chart is bars across, a row a category with each value beside its bar in 12px tabular figures, or a line drawn at the pane's own width with 11px muted ticks, round steps from zero and markers while the points are 16 or fewer; it takes the four series colours (`--series-1..4`, BRAND.md's chart series, never a status colour) in order, gives each line its own dash as well as its colour (solid, then 6 3, 1.5 3, 8 3 1.5 3), names two series or more in a legend drawn as the marks are, folds after 10 bars as a Table does, says its unit as a caption, shows every value at a hovered point in a dark tip beside a dashed guide, is a slider to assistive technology (role description "chart"), whose arrow keys, Home and End move along the points and whose value is the point's words, and puts its tip away with Escape, clips an axis label past 11 characters with the whole in its title, and switches to its numbers as a Table whose first column is Category. A part this dashboard does not know is its words in a dashed box, with "Reload to update". The table's box is a stop for the keyboard only when it scrolls, and the table is named by a caption, once.
- **A choice** wears the waiting edge a question does. In your own dashboard conversation each option is a 40px outline button (44px and 16px text on a phone) that presses to 0.97; a choice of several is a checkbox row an option and an outline "Send 2 choices", so the composer's Send stays the view's one filled button. A tap shows the option busy and "Sending" with the others held, and settles only when its message streams back: a check on the chosen, the rest muted, and "You chose Fabrikam · 10:04" (or who chose it, and where). A refusal or a failed send is a Brick line saying why, and the options again; nothing retries by itself. A choice stored that has not streamed back in 20 seconds stops saying "Sending" and says to reload. Focus follows the tap to the settled line, unless the reader has gone elsewhere. A choice stays tappable after someone writes, as on a channel: a tap after a typed answer is read too. Anywhere else the options are words, and a line says who answers and where, or that it was not answered once the run has ended. Until the page knows whose conversation it is and what the reader may do, it offers nothing and says nothing about answering.
- **An app** is a tool's own screen (an MCP App), drawn in its run's turn in time order with what it said and showed: a figure with an 8px radius and the sheet-edge ring, its head a Stone strip with the tool's name at 14/500, "from <server>", an "i" that lists what the screen asked to reach, and Full screen. The screen itself is the app's own look, in a frame on a host of its own, full width and as tall as it asks up to 720px, then it scrolls inside; full screen covers the window, inside its safe area, with the page under it held still, until Escape or the button, and only the person's button opens it: an app asking for it stays inline. What the app asks the person, and the lines about what it was refused and what is paced, are drawn at the screen's foot inside its figure, in the same place inline and in full screen, so a question is never drawn again when the screen changes size; in full screen that foot scrolls past half the height (38% on a window under 480px tall, a phone on its side), with a question's answers pinned at its bottom, and the app is told the height it is left. What it called stays under the figure, out of full screen. A failure to open ends full screen. Leaving by Escape or the button puts focus back on the button; Escape while another layer is open over it (the link dialog, the palette, a menu) is that layer's. Every scroller behind it holds still. While it opens, its space is held at its last height (180px the first time) with muted bars and "Opening <tool>…". A screen that cannot be shown is the tool's words, with why in 12px muted text (and, for someone who may, a link to turn apps on); one that did not open is the same on the 8% Brick wash, with Try again. Anyone who cannot use it reads a 12px line under it saying why (someone else's conversation, one held in another chat, one whose chat cannot be found, or a permission it takes): they can look, and what it asks to do is refused. Where the apps address is still loading it holds its place; where it is the dashboard's own origin, the tool's words stand in. What it calls first is asked in the dashboard's own words, a Stone card at the screen's foot with an Ochre shield, the tool and every argument with its whole name, each value whole up to 10,000 characters and the rest counted with Show the rest, in a mono box that scrolls past 240px (characters that control, turn or hide text shown as a mark, an emoji's own joiners kept; a browser without Unicode's emoji list marks a joined emoji's joiners too), outline Allow and Don't allow, 40px and 44px on a phone (the composer's Send stays the one filled button), and "for the rest of this conversation"; focus moves to its heading. Words it wants sent as the person's are the same card with a speech mark, the words whole, and Send and Don't send; what is sent is what was shown, marks included. An answer counts only once a question has been shown 300ms, its buttons at half strength until then, so a double click never answers the next one; answered, focus goes back to the app. A call too large to read in a question (over 100,000 characters) is not asked about or made, and a 12px line says so. One question at a time, three at most waiting; a tool the person said no to is not asked about again in that frame, and a 12px line under it says so, with Ask me again. While the brain paces its calls, a 12px line says it is waiting and tries again by itself, with Stop waiting (for them, when several wait); a screen reader hears it from a status there before anything waits. A tool's name in a line is cut past 128 characters, with an ellipsis, and wraps anywhere; the question about its call shows it whole, as a yes is to the whole name. Each call it made is a quiet 12px line under it, a check or a Brick cross, "Called <tool> · done". A link it asks to open is shown whole in a dialog first, naming the app; another asked for while one is shown is not opened, so the address under Open never changes. Try again, and the dialog's buttons, are 44px on a phone; focus that was in a frame that did not open goes to Try again, without scrolling; a failure elsewhere takes no focus. A link from a chat to a screen names its team and the screen: the page opens that team, on the conversation, and jumps to the screen at once (its head, when it is taller than half the window), marked as a found call is, and focus goes to it unless the reader is already somewhere on the page; one naming a team the reader is not in says "Not in your teams", reads nothing, and offers Your sessions; while its team is read the page holds a placeholder, and if the teams cannot be read it says so with Try again. The screen is marked as where the link pointed for a screen reader too.
- **A field** is its question on the waiting edge and "Your next message answers this."; the composer then reads "Answer: <the question>" until someone writes, and takes focus once when a field opens while its run is at work, unless the reader is somewhere else on the page; a field already open when the page is opened was shown by a run that has ended its turn, and leaves focus alone, so a phone's keyboard does not rise over what is being read.
- **Streamed text does not animate**, piece by piece or as a block: it arrives many times a second.
- **The composer** sits at the foot of the view, above the phone's bar: a one-line field that grows with what is typed, up to 160px, and Send, the view's one filled button. Elsewhere it is a line saying where replies go and an outline "Start one on the dashboard". The page follows what arrives while the reader is at its end; scrolled up, they get an outline "New activity" button instead.

### Run switcher
One Stone line over the run that is shown: its agent, its status, when it started and "3 of 7", with newer and older buttons beside it. The line opens a menu of the session's runs, newest first (agent, status, tokens and time; the chosen one Paper with a 1px inset teal ring), with "Load older runs" at its foot. Choosing one changes the address, so a trace can be linked, and leaves the page's scroll alone.

### The Trace Timeline (signature)
Numbered steps on a rail. Each step's token bar is a 6px fully round track in the rule colour, filled in Graphite at 45% to its share of the run's largest step (at least 2%), or in teal while that step is the one running. Tool calls fold to one line each: a chevron, the tool name in mono, argument chips clipped to one line, and the duration at the right; a failed call opens itself on its error in Brick mono. A delegation shows the target agent, its objective in two lines, the child's status, its time, and a link to the child's run. Events that are not steps (a plan, a missing tool, the finish) sit on the rail as small muted lines with a dot or a warn icon.

## Do's and Don'ts

### Do:
- **Do** take every colour from the eight Spectral roles or an oklch mix of them, and change BRAND.md first.
- **Do** separate the frame from the sheet by tone and a 1px edge (sheet 16px corners, inset 8px).
- **Do** show every status as its icon and its word in the status colour.
- **Do** keep text to the five sizes (12, 14, 16, 18, 20) with tabular figures, and Plex Mono for ids, tool names, arguments and output only.
- **Do** draw quantities as length (tokens as bar length against the run's largest step) on a shared track so they compare.
- **Do** fold repeated detail to one line and open the failing item by itself.
- **Do** write user-facing text in plain words: no backend settings, environment variables or code identifiers.

### Don't:
- **Don't** put a shadow on the sheet, a card, a row or a control at rest.
- **Don't** use teal for decoration, headings, avatars, counts or bars that are not the running step.
- **Don't** set uppercase tracked labels or small kickers above headings.
- **Don't** render a card per event in a trace, or scroll a trace inside a box.
- **Don't** introduce a size between the five, a sixth radius, or a grey that is not a mix of the roles.
