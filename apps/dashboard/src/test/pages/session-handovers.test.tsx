import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import type { Handover, SessionChain } from "@/api/types";
import { brain, feed, pageOf, type Seen, STAMP, showAt, team } from "@/test/brain";

const { Route } = await import("@/routes/ui.sessions.$sessionId");
await pageOf(Route);

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
  window.sessionStorage.clear();
  setToken(null);
});

const SID = "5e55a0b1-0000-4000-8000-0000000000c1";
const SCOUT = "scout-run";
const LEDGER = "ledger-run";
const CHAINS = "GET /teams/{id}/sessions/{sid}/chains";
const STOP = "POST /teams/{id}/runs/{rid}/cancel";

let seq = 0;
function sf(kind: string, data: Record<string, unknown>): string {
  seq += 1;
  return `id: ${seq}\nevent: ${kind}\ndata: ${JSON.stringify({ at: STAMP, ...data })}\n\n`;
}
const began = (id: string, agent: string) => sf("run_started", { run_id: id, agent });
const ended = (id: string, status = "succeeded") =>
  sf("run_finished", { run_id: id, status, output: "Done." });
const told = (id: string, call: string, text: string, agent = "Scout") =>
  sf("said", { run_id: id, tool_call_id: call, agent, text });
const handed = (id: string, call: string | undefined, ...names: Record<string, unknown>[]) =>
  sf("custom", {
    run_id: id,
    name: "handed",
    value: { said_seq: 3, tool_call_id: call, handed: names },
  });
const over = (to: string, id: string) => ({
  to,
  state: "pending",
  hop: 1,
  limit: 5,
  handover_id: id,
});

const handover = (id: string, extra: Partial<Handover> = {}): Handover => ({
  id,
  from_run_id: SCOUT,
  from_agent: "Scout",
  to_agent: "Ledger",
  hop: 1,
  state: "started",
  reason: null,
  run_id: LEDGER,
  run_status: "running",
  ...extra,
});
const chain = (extra: Partial<SessionChain> = {}): SessionChain => ({
  id: "c1",
  max_handovers: 5,
  path: ["Scout", "Ledger"],
  spent: 38_000,
  budget: 1_000_000,
  at_work: true,
  stoppable: true,
  run_id: LEDGER,
  stopped_at: null,
  stopped_by: null,
  called_off: 0,
  handovers: [handover("h1")],
  ...extra,
});

/** Scout's reply handing to Ledger, whose run is at work. */
const TALK = () => [
  began(SCOUT, "Scout"),
  told(SCOUT, "c1", "Found 4 unpaid invoices."),
  handed(SCOUT, "c1", over("Ledger", "h1")),
  ended(SCOUT),
  began(LEDGER, "Ledger"),
];

function open({
  frames = TALK(),
  chains = [chain()],
  perms = ["run:write"],
  more = {},
}: {
  frames?: string[];
  chains?: SessionChain[] | (() => SessionChain[]);
  perms?: string[];
  more?: Parameters<typeof brain>[0];
} = {}) {
  const f = feed();
  for (const x of frames) f.push(x);
  const seen = brain({
    ...team(perms),
    "GET /teams/{id}/channels": {
      body: { items: [{ id: "ch", name: "Acme", provider: "slack" }] },
    },
    "GET /teams/{id}/members": {
      body: { items: [{ user_id: "u-priya", email: "priya@team.test", subject: "p" }] },
    },
    "GET /teams/{id}/sessions/{sid}": {
      body: {
        id: SID,
        channel_id: "ch",
        provider_ref: "#finance",
        kind: "group",
        status: "active",
        started_at: STAMP,
        last_message_at: STAMP,
      },
    },
    "GET /teams/{id}/sessions/{sid}/events": () => ({ stream: f.stream }),
    "GET /teams/{id}/sessions/{sid}/attachments": { body: { items: [] } },
    "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [] } },
    [CHAINS]: () => ({ body: { items: typeof chains === "function" ? chains() : chains } }),
    ...more,
  });
  showAt(`/ui/sessions/${SID}?tab=messages`, [["/ui/sessions/$sessionId", Route]]);
  return { seen, push: f.push };
}

const turn = async (id: string) =>
  waitFor(() => {
    const el = document.querySelector<HTMLElement>(`[data-turn="${id}"]`);
    if (!el) throw new Error(`no turn ${id}`);
    return el;
  });
const reads = (seen: Seen[]) => seen.filter((s) => s.path.endsWith("/chains")).length;
const line = () => screen.findByRole("region", { name: "The chain at work" });

describe("a mark under a reply", () => {
  it("opens the run the hand-over started, with how it stands", async () => {
    open();
    const mark = await within(await turn(SCOUT)).findByRole("link", {
      name: "Handed to Ledger · running",
    });
    expect(mark.getAttribute("href")).toContain(LEDGER);
    // Under the words that handed it over.
    expect(mark.closest("[data-told]")).toHaveTextContent("Found 4 unpaid invoices.");
  });

  it("follows the run as the stream does, before the chains are read again", async () => {
    const { push } = open();
    const scout = within(await turn(SCOUT));
    await scout.findByText("running");
    push(ended(LEDGER, "failed"));
    expect(await scout.findByRole("link", { name: "Handed to Ledger · failed" })).toBeVisible();
  });

  it.each<[string, Partial<Handover>, string, boolean]>([
    [
      "on its way",
      { state: "pending", run_id: null, run_status: null },
      "Handed to Ledger · starting",
      false,
    ],
    [
      "given to a run at work",
      { state: "steered" },
      "Handed to Ledger · joined its run · running",
      true,
    ],
    [
      "given to a parked run",
      { state: "woken" },
      "Handed to Ledger · joined its run · running",
      true,
    ],
    [
      "refused after it was sent",
      { state: "refused", reason: "the chain's budget is spent", run_id: null, run_status: null },
      "Ledger did not take this up: the chain's budget is spent",
      false,
    ],
  ])("says what became of one %s", async (_, state, words, links) => {
    open({ chains: [chain({ handovers: [handover("h1", state)] })] });
    const scout = within(await turn(SCOUT));
    await waitFor(() =>
      expect(document.querySelector("[data-handed-mark]")?.textContent).toBe(words),
    );
    expect(scout.queryAllByRole("link", { name: words })).toHaveLength(links ? 1 : 0);
  });

  it("says why a name was only a mention, and reads no chains for it", async () => {
    const { seen } = open({
      frames: [
        began(SCOUT, "Scout"),
        told(SCOUT, "c1", "Over to @Ledger."),
        handed(SCOUT, "c1", { to: "Ledger", state: "mentioned", reason: "it has no bot here" }),
        ended(SCOUT),
      ],
    });
    expect(
      await screen.findByText("Mentioned Ledger, not handed over: it has no bot here"),
    ).toBeVisible();
    await new Promise((r) => setTimeout(r, 400));
    expect(reads(seen)).toBe(0);
  });

  it("says a person was told, and what may keep their answer from coming", async () => {
    open({
      frames: [
        began(SCOUT, "Scout"),
        told(SCOUT, "c1", "@Raj ok?"),
        handed(
          SCOUT,
          "c1",
          { to: "Raj", state: "notified", person: true },
          { to: "Tom", state: "notified", person: true, reason: "not let in here" },
          { to: "Sam", state: "mentioned", person: true, reason: "two people share it" },
        ),
        ended(SCOUT),
      ],
    });
    expect(await screen.findByText("Notified Raj")).toBeVisible();
    expect(screen.getByText("Notified Tom: not let in here")).toBeVisible();
    expect(screen.getByText("Mentioned Sam: two people share it")).toBeVisible();
    // Nothing was handed over, and the list does not say so.
    expect(screen.getByRole("list", { name: "Called on" })).toBeVisible();
    expect(screen.queryByRole("list", { name: "Handed over" })).toBeNull();
  });

  it("keeps each of two replies' marks under its own", async () => {
    open({
      frames: [
        began(SCOUT, "Scout"),
        told(SCOUT, "c1", "First, the invoices."),
        told(SCOUT, "c2", "Then, the parcels."),
        handed(SCOUT, "c2", over("Courier", "h2")),
        handed(SCOUT, "c1", over("Ledger", "h1")),
      ],
      chains: [
        chain({
          handovers: [handover("h1"), handover("h2", { to_agent: "Courier", run_id: "x" })],
        }),
      ],
    });
    const post = async (words: string) =>
      (await screen.findByText(words)).closest("[data-told]") as HTMLElement;
    expect(await within(await post("First, the invoices.")).findByText(/Ledger/)).toBeVisible();
    expect(within(await post("First, the invoices.")).queryByText(/Courier/)).toBeNull();
    expect(within(await post("Then, the parcels.")).getByText(/Courier/)).toBeVisible();
  });

  it("claims no state when the chains cannot be read, says so, and reads them again when asked", async () => {
    let away = true;
    open({
      more: {
        [CHAINS]: () =>
          away ? { status: 500, text: "the store is away" } : { body: { items: [chain()] } },
      },
    });
    expect(await within(await turn(SCOUT)).findByText("Handed to Ledger")).toBeVisible();
    expect(await screen.findByText(/could not be read: the store is away/)).toBeVisible();
    away = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await line();
    expect(screen.queryByText(/could not be read/)).toBeNull();
  });

  it("keeps saying so, its button under the finger, while it is read again", async () => {
    let reading = 0;
    let answer = () => {};
    open({
      more: {
        [CHAINS]: () => {
          reading += 1;
          return reading < 3
            ? { status: 500, text: "the store is away" }
            : new Promise((r) => {
                answer = () =>
                  r(
                    reading === 3
                      ? { status: 500, text: "the store is away" }
                      : { body: { items: [chain()] } },
                  );
              });
        },
      },
    });
    const again = await screen.findByRole("button", { name: "Try again" });
    await waitFor(() => expect(reading).toBe(2));
    await userEvent.click(again);
    await waitFor(() => expect(reading).toBe(3));
    expect(again).toHaveFocus();
    await waitFor(() => expect(again).toHaveTextContent("Trying again…"));
    // Failed again: it says so, and may be pressed again.
    answer();
    await waitFor(() => expect(again).toHaveTextContent("Try again"));
    expect(again).toHaveFocus();
    await userEvent.click(again);
    await waitFor(() => expect(reading).toBe(4));
    answer();
    await line();
    expect(screen.queryByText(/could not be read/)).toBeNull();
  });

  it("asks once however often it is pressed while it reads", async () => {
    let answers: "well" | "badly" | "never" = "well";
    const { seen, push } = open({
      more: {
        [CHAINS]: () =>
          answers === "well"
            ? { body: { items: [chain()] } }
            : answers === "badly"
              ? { status: 500, text: "the store is away" }
              : new Promise(() => {}),
      },
    });
    await line();
    await waitFor(() => expect(reads(seen)).toBe(2));
    answers = "badly";
    push(ended(LEDGER));
    const again = await screen.findByRole("button", { name: "Try again" });
    answers = "never";
    const before = reads(seen);
    await userEvent.click(again);
    await waitFor(() => expect(again).toHaveTextContent("Trying again…"));
    await userEvent.click(again);
    await new Promise((r) => setTimeout(r, 50));
    expect(reads(seen)).toBe(before + 1);
    // What happens meanwhile reads it anew: that read is still on its way.
    push(began("later", "Scout"));
    await waitFor(() => expect(reads(seen)).toBe(before + 2));
    await new Promise((r) => setTimeout(r, 50));
    expect(again).toHaveTextContent("Trying again…");
  });

  it.each([
    [403, 0],
    [500, 1],
  ])("reads again by itself after a %i: %i time in ten seconds", async (status, times) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { seen } = open({ more: { [CHAINS]: { status, text: "no" } } });
    await screen.findByText(/could not be read/);
    await vi.advanceTimersByTimeAsync(1000);
    const settled = reads(seen);
    await vi.advanceTimersByTimeAsync(10_500);
    expect(reads(seen)).toBe(settled + times);
  });
});

it("says on the receiving turn who handed it over, and goes to that turn", async () => {
  const went = vi.fn();
  Element.prototype.scrollIntoView = went;
  open();
  const ledger = within(await turn(LEDGER));
  const back = await ledger.findByRole("button", { name: "Scout" });
  expect(back.closest("[data-came-from]")).toHaveTextContent("Handed over by Scout · 1 of 5");
  await userEvent.click(back);
  expect(went.mock.contexts[0]).toBe(await turn(SCOUT));
  // The keyboard goes where the eye was taken.
  expect(await turn(SCOUT)).toHaveFocus();
  // Nothing stays over the turns here, so each keeps its own room under the header.
  expect((await turn(SCOUT)).style.scrollMarginTop).toBe("");
});

it("names who handed over without a way there when that turn is not in the conversation", async () => {
  open({
    frames: [...TALK()],
    chains: [chain({ handovers: [handover("h1", { from_run_id: "gone" })] })],
  });
  const ledger = await turn(LEDGER);
  await waitFor(() => expect(ledger).toHaveTextContent("Handed over by Scout · 1 of 5"));
  expect(within(ledger).queryByRole("button", { name: "Scout" })).toBeNull();
});

it("reads nothing more, and shows no line, where nothing was handed over", async () => {
  const { seen } = open({
    frames: [began(SCOUT, "Scout"), told(SCOUT, "c1", "On it."), ended(SCOUT)],
  });
  await screen.findByText("On it.");
  await new Promise((r) => setTimeout(r, 400));
  expect(reads(seen)).toBe(0);
  expect(document.querySelector("[data-chain], [data-handed-mark], [data-came-from]")).toBeNull();
});

describe("the chain's line", () => {
  it("says who it went through, how far it may go and what it spent", async () => {
    open();
    const l = await line();
    expect(l).toHaveTextContent("Scout");
    expect(l).toHaveTextContent("1 of 5 hand-overs");
    expect(l).toHaveTextContent("38k of 1M tokens");
  });

  it("goes once a read after a run's end finds the chain over", async () => {
    let over = false;
    const { push, seen } = open({ chains: () => [chain({ at_work: !over, stoppable: !over })] });
    await line();
    const before = reads(seen);
    over = true;
    push(ended(LEDGER));
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "The chain at work" })).toBeNull(),
    );
    expect(reads(seen)).toBeGreaterThan(before);
  });

  it("is read again every ten seconds while the chain is at work, and not after", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let over = false;
    const { seen } = open({ chains: () => [chain({ at_work: !over })] });
    await line();
    await vi.advanceTimersByTimeAsync(1000);
    const settled = reads(seen);
    await vi.advanceTimersByTimeAsync(10_500);
    expect(reads(seen)).toBe(settled + 1);
    over = true;
    await vi.advanceTimersByTimeAsync(10_500);
    const last = reads(seen);
    await vi.advanceTimersByTimeAsync(30_000);
    expect(reads(seen)).toBe(last);
  });

  it("offers no Stop to someone who may not run things", async () => {
    open({ perms: [] });
    expect(within(await line()).queryByRole("button")).toBeNull();
  });
});

describe("Stop chain", () => {
  const press = async () => {
    await userEvent.click(within(await line()).getByRole("button", { name: "Stop chain" }));
    return within(await screen.findByRole("dialog", { name: "Stop this chain?" }));
  };
  const stops = (seen: Seen[]) => seen.filter((s) => s.method === "POST");
  const stopped = { chain: "c1", ended: [LEDGER], called_off: 1, part_way: false, untold: false };

  it("asks once, stops the whole chain by its newest run, and says it is stopping", async () => {
    let asked = false;
    const { seen } = open({
      chains: () => [chain(asked ? { stopped_at: STAMP, stoppable: false } : {})],
      more: {
        [STOP]: () => {
          asked = true;
          return { status: 202, body: stopped };
        },
      },
    });
    const dialog = await press();
    expect(stops(seen)).toHaveLength(0);
    await userEvent.click(dialog.getByRole("button", { name: "Stop chain" }));
    const going = await within(await line()).findByRole("button", { name: "Stopping…" });
    expect(stops(seen).map((s) => s.path)).toEqual([
      expect.stringMatching(new RegExp(`/runs/${LEDGER}/cancel\\?chain=true$`)),
    ]);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // Read again at once, not at the next ten seconds, so Stop is not offered back meanwhile.
    expect((await line()).dataset.chain).toBe("stopping");
    await userEvent.click(going);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("does nothing when the reader keeps it going", async () => {
    const { seen } = open();
    await userEvent.click((await press()).getByRole("button", { name: "Keep going" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(stops(seen)).toHaveLength(0);
  });

  it("says a run could not be asked, and lets it be stopped again", async () => {
    open({ chains: [chain({ stopped_at: STAMP, stoppable: true })] });
    const l = within(await line());
    expect(l.getByRole("alert")).toHaveTextContent("Stop again to ask it.");
    expect(l.getByRole("button", { name: "Stop chain" })).toBeEnabled();
  });

  it("says nothing was left when the chain finished first", async () => {
    let over = false;
    open({
      chains: () => [chain({ at_work: !over, stoppable: !over })],
      more: {
        [STOP]: () => {
          over = true;
          return { status: 409, text: "nothing left to stop" };
        },
      },
    });
    await userEvent.click((await press()).getByRole("button", { name: "Stop chain" }));
    expect(await screen.findByText(/Nothing was left to stop/)).toBeVisible();
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "The chain at work" })).toBeNull(),
    );
  });

  it("keeps what an older chain's stop came to, until a newer chain begins", async () => {
    let begun = false;
    const older = chain({ id: "c0", run_id: "older" });
    const newer = chain({ id: "c1", at_work: false, stoppable: false });
    const { push } = open({
      chains: () => [...(begun ? [chain({ id: "c2", at_work: false })] : []), newer, older],
      more: { [STOP]: { status: 202, body: { ...stopped, untold: true } } },
    });
    await userEvent.click((await press()).getByRole("button", { name: "Stop chain" }));
    expect(await screen.findByText(/its chat could not be told/)).toBeVisible();
    begun = true;
    push(began("later", "Scout"));
    await waitFor(() => expect(screen.queryByText(/its chat could not be told/)).toBeNull());
  });

  it("says so when the chain ends under the question", async () => {
    let over = false;
    const { push, seen } = open({ chains: () => [chain({ at_work: !over, stoppable: !over })] });
    await press();
    over = true;
    push(ended(LEDGER));
    const now = within(await screen.findByRole("dialog", { name: "The chain has ended" }));
    expect(now.queryByRole("button", { name: "Stop chain" })).toBeNull();
    await userEvent.click(now.getAllByRole("button", { name: "Close" })[0] as HTMLElement);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(stops(seen)).toHaveLength(0);
  });

  it("keeps focus in the conversation when the line goes with its chain", async () => {
    let over = false;
    const { push } = open({ chains: () => [chain({ at_work: !over, stoppable: !over })] });
    await press();
    over = true;
    push(ended(LEDGER));
    const now = within(await screen.findByRole("dialog", { name: "The chain has ended" }));
    await userEvent.click(now.getAllByRole("button", { name: "Close" })[0] as HTMLElement);
    await waitFor(() => expect(screen.getByRole("region", { name: "Messages" })).toHaveFocus());
  });

  /** Wide enough that the conversation is beside the run, scrolling inside itself. */
  function beside() {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query.includes("min-width"),
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
  }
  const scroller = () =>
    screen.getByRole("region", { name: "Messages" }).querySelector("[data-scroller]");

  it("gives it to what scrolls when the conversation is beside the run", async () => {
    beside();
    let over = false;
    const { push } = open({ chains: () => [chain({ at_work: !over, stoppable: !over })] });
    await press();
    over = true;
    push(ended(LEDGER));
    const now = within(await screen.findByRole("dialog", { name: "The chain has ended" }));
    await userEvent.click(now.getAllByRole("button", { name: "Close" })[0] as HTMLElement);
    await waitFor(() => expect(scroller()).toHaveFocus());
    expect(scroller()).toHaveAccessibleName("Conversation");
  });

  it("leaves focus free when what is written is clicked", async () => {
    beside();
    open();
    await userEvent.click(within(await line()).getByText("Chain"));
    expect(document.body).toHaveFocus();
    await userEvent.click(within(await turn(SCOUT)).getByText(/Found 4 unpaid invoices/));
    expect(scroller()).not.toBeNull();
    expect(document.body).toHaveFocus();
  });

  it("gives focus back to the button it was asked from", async () => {
    open();
    await userEvent.click((await press()).getByRole("button", { name: "Keep going" }));
    const button = within(await line()).getByRole("button", { name: "Stop chain" });
    await waitFor(() => expect(button).toHaveFocus());
  });

  it("keeps the question open with the brain's words when it is refused", async () => {
    open({ more: { [STOP]: { status: 403, text: "this takes run:write" } } });
    const dialog = await press();
    await userEvent.click(dialog.getByRole("button", { name: "Stop chain" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent("this takes run:write");
  });

  it("says when the chat could not be told", async () => {
    open({ more: { [STOP]: { status: 202, body: { ...stopped, untold: true } } } });
    await userEvent.click((await press()).getByRole("button", { name: "Stop chain" }));
    expect(await screen.findByText(/its chat could not be told/)).toBeVisible();
  });
});

it("names the agents a long path leaves out", async () => {
  open({ chains: [chain({ path: ["a1", "b2", "c3", "d4", "e5", "f6"] })] });
  await userEvent.hover(within(await line()).getByRole("button", { name: "2 more" }));
  expect(await screen.findByRole("tooltip")).toHaveTextContent("b2, then c3");
});

it("says after the last turn who stopped the chain, and what was called off", async () => {
  open({
    frames: [...TALK(), ended(LEDGER, "cancelled")],
    chains: [
      chain({
        at_work: false,
        stoppable: false,
        stopped_at: STAMP,
        stopped_by: "u-priya",
        called_off: 1,
        handovers: [
          handover("h1", { run_status: "cancelled" }),
          handover("h2", { state: "refused", reason: "the chain was stopped", run_id: null }),
        ],
      }),
    ],
  });
  const said = await within(await turn(LEDGER)).findByText(/Chain stopped by priya@team.test at/);
  expect(said).toHaveTextContent("1 hand-over was called off.");
  expect(within(await turn(SCOUT)).queryByText(/Chain stopped/)).toBeNull();
});

// A name is anyone's to choose: enough for who wrote, not for who did something.
it("names who wrote by their name, and who stopped the chain by their account", async () => {
  open({
    frames: [
      sf("message", {
        id: "m1",
        user_id: "u-raj",
        parts: [{ type: "text", text: "chase the invoices" }],
      }),
      ...TALK(),
      ended(LEDGER, "cancelled"),
    ],
    chains: [chain({ at_work: false, stoppable: false, stopped_at: STAMP, stopped_by: "u-raj" })],
    more: {
      "GET /teams/{id}/members": {
        body: { items: [{ user_id: "u-raj", name: "Raj Kumar", subject: "7f3a" }] },
      },
    },
  });
  expect(
    await within(await turn(LEDGER)).findByText(/Chain stopped by Raj Kumar \(7f3a\) at/),
  ).toBeInTheDocument();
  expect(screen.getByText("Raj Kumar")).toBeInTheDocument();
});

describe("a run's page", () => {
  const row = {
    id: LEDGER,
    session_id: SID,
    agent: "Ledger",
    status: "succeeded",
    input: "send reminders",
    output: "Sent.",
    error: null,
    input_tokens: 1,
    output_tokens: 1,
    created_at: STAMP,
    started_at: STAMP,
    finished_at: STAMP,
    parent_run_id: null,
    depth: 0,
    hub: false,
  };
  const ev = (n: number, kind: string, data: Record<string, unknown>) =>
    `id: ${n}\nevent: ${kind}\ndata: ${JSON.stringify(data)}\n\n`;

  function openRun(
    extra: Record<string, unknown>,
    events: string[] = [],
    now: Partial<SessionChain> = { spent: 38_200 },
  ) {
    const e = feed();
    for (const x of [...events, ev(99, "end", { status: "succeeded" })]) e.push(x);
    const f = feed();
    brain({
      ...team([]),
      "GET /teams/{id}/sessions/{sid}": { status: 404 },
      "GET /teams/{id}/sessions/{sid}/events": () => ({ stream: f.stream }),
      "GET /teams/{id}/sessions/{sid}/attachments": { body: { items: [] } },
      "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [row] } },
      "GET /teams/{id}/runs/{rid}": { body: { ...row, ...extra } },
      "GET /teams/{id}/runs/{rid}/events": () => ({ stream: e.stream }),
      [CHAINS]: {
        body: {
          items: [
            chain({
              ...now,
              at_work: false,
              handovers: [handover("h2", { run_id: "back", run_status: "succeeded" })],
            }),
          ],
        },
      },
    });
    showAt(`/ui/sessions/${SID}?tab=runs`, [["/ui/sessions/$sessionId", Route]]);
  }

  it("says who handed it over, its place in the chain and the budget they share", async () => {
    openRun({
      chain: {
        id: "c1",
        hop: 1,
        max_handovers: 5,
        path: ["Scout", "Ledger", "Scout"],
        spent: 38_200,
        budget: 1_000_000,
      },
      handed_over_by: { run_id: SCOUT, agent: "Scout" },
    });
    const facts = await waitFor(() => {
      const el = document.querySelector<HTMLElement>("[data-chain-facts]");
      if (!el) throw new Error("no facts");
      return el;
    });
    expect(within(facts).getByRole("link", { name: "Scout" }).getAttribute("href")).toContain(
      SCOUT,
    );
    expect(facts).toHaveTextContent("hand-over 1 of 5");
    expect(facts).toHaveTextContent("38,200 of 1,000,000 tokens, shared by its runs");
  });

  it("follows its chain's spending and stop by other runs", async () => {
    openRun(
      {
        chain: { id: "c1", hop: 1, max_handovers: 5, path: ["Scout"], spent: 1, budget: 1_000_000 },
      },
      [],
      { spent: 52_000, stopped_at: STAMP },
    );
    await screen.findByText(/52,000 of 1,000,000 tokens/);
    expect(document.querySelector("[data-chain-facts]")).toHaveTextContent("stopped");
  });

  it("shows nothing of a chain for a run in none", async () => {
    openRun({});
    await screen.findByRole("article", { name: "Run of Ledger" });
    await waitFor(() => expect(document.querySelector("[data-chain-facts]")).toBeNull());
  });

  it("marks what its reply handed over beside the step that did", async () => {
    openRun({}, [
      ev(1, "step", { step: 1 }),
      ev(2, "tool_call", { id: "c1", name: "reply", arguments: '{"text":"over"}' }),
      ev(3, "said", { tool_call_id: "c1", text: "over" }),
      ev(4, "handed", { said_seq: 3, tool_call_id: "c1", handed: [over("Scout", "h2")] }),
      ev(5, "tool_result", { id: "c1", name: "reply", output: "Sent." }),
    ]);
    const mark = await screen.findByRole("link", { name: "Handed to Scout · succeeded" });
    expect(mark.closest("[data-step]")).toHaveAttribute("data-step", "1");
  });
});
