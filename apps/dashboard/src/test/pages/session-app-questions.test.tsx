/**
 * What a tool's own screen (an MCP App) asks the person: a first call, words
 * to send as theirs, a link; one at a time, in sight, read before answered.
 */
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";

import {
  LONGEST_WAIT_S,
  MOST_ASKED,
  OPEN_WITHIN_MS,
  PACED_TRIES,
  READ_FIRST_MS,
  SHOWN_CHARS,
  SHOWN_NAME,
} from "@/lib/app-limits";
import {
  answerTo,
  CALLS,
  CONSENT,
  call,
  called,
  callsMade,
  consentRegion,
  frame,
  loadSessionPage,
  ME,
  page,
  press,
  REF,
  RESERVED,
  RUN,
  resetApps,
  SID,
  sf,
  started,
} from "@/test/app-page";

beforeAll(loadSessionPage);
afterEach(resetApps);

describe("what an app asks the person", () => {
  it("asks once a call: a yes the brain still wants again is an error, not a loop", async () => {
    const { seen } = page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(20));
    await press(await consentRegion(), "Allow");
    await waitFor(() => expect(answerTo(posted, 20)).toBeDefined());
    expect(answerTo(posted, 20)?.result).toEqual({
      content: [{ type: "text", text: "The call still needs your yes." }],
      isError: true,
    });
    expect(callsMade(seen)).toEqual([
      { name: "reserve_desks", arguments: {} },
      { name: "reserve_desks", arguments: {}, consent: "once" },
    ]);
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
  });

  it("asks about two calls one at a time, and answers each", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: (x) => (JSON.parse(String(x.body)).consent ? RESERVED : CONSENT) },
    });
    const { posted, send } = await started();
    send(call(21, "reserve_desks"));
    send(call(22, "release_desk"));
    const first = await consentRegion();
    expect(first).toHaveTextContent("reserve_desks");
    expect(screen.getAllByRole("region", { name: "plan_desks wants to call a tool" })).toHaveLength(
      1,
    );
    await userEvent.click(
      within(first).getByRole("checkbox", { name: /for the rest of this conversation/ }),
    );
    await press(first, "Allow");
    const second = await waitFor(() => {
      const r = screen.getByRole("region", { name: "plan_desks wants to call a tool" });
      expect(r).toHaveTextContent("release_desk");
      return r;
    });
    // A new question starts unticked, whatever the last one was.
    expect(
      within(second).getByRole("checkbox", { name: /for the rest of this conversation/ }),
    ).not.toBeChecked();
    await press(second, "Allow");
    await waitFor(() => expect(answerTo(posted, 22)).toBeDefined());
    expect(answerTo(posted, 21)?.result).toEqual(RESERVED.body);
    expect(answerTo(posted, 22)?.result).toEqual(RESERVED.body);
    expect(callsMade(seen)).toHaveLength(4);
  });

  it("does not ask again about a tool the person said no to, in that frame", async () => {
    const { seen } = page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(23));
    await press(await consentRegion(), "Don't allow");
    await waitFor(() => expect(answerTo(posted, 23)).toBeDefined());
    send(call(24));
    await waitFor(() => expect(answerTo(posted, 24)).toBeDefined());
    expect(answerTo(posted, 24)?.result).toMatchObject({
      content: [{ type: "text", text: "You did not allow this call." }],
    });
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
    expect(callsMade(seen).every((c) => c.consent === undefined)).toBe(true);
  });

  it("keeps no more than three questions waiting", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    for (const [id, tool] of [
      [25, "a"],
      [26, "b"],
      [27, "c"],
      [28, "d"],
    ] as const) {
      send(call(id, tool));
    }
    await waitFor(() => expect(answerTo(posted, 28)).toBeDefined());
    expect(answerTo(posted, 28)?.result).toEqual({
      content: [{ type: "text", text: "Too many questions are waiting. Try again." }],
      isError: true,
    });
    expect(answerTo(posted, 25)).toBeUndefined();
  });

  it("shows every argument whole, with what would hide marked", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    const args = Object.fromEntries(
      Array.from({ length: 8 }, (_, i) => [`k${i}`, `v${i}`.padEnd(200, "x")]),
    );
    send(call(29, "reserve_desks", { ...args, file: "invoice\u202Etxt.exe" }));
    const ask = await consentRegion();
    const box = within(ask).getByLabelText("The call");
    expect(box).toHaveTextContent(`k7${"v7".padEnd(200, "x")}`);
    expect(box).toHaveTextContent("invoice\uFFFDtxt.exe");
  });

  it("gives up on a call the brain keeps pacing, after as many tries as it takes", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "0" } } },
    });
    const { posted, send } = await started();
    send(call(30));
    await waitFor(() => expect(answerTo(posted, 30)).toBeDefined());
    expect(answerTo(posted, 30)?.result).toEqual({
      content: [{ type: "text", text: "slow down" }],
      isError: true,
    });
    expect(callsMade(seen)).toHaveLength(PACED_TRIES + 1);
  });

  it("stops waiting on the brain when the app goes, and calls nothing more", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "1" } } },
    });
    const { send } = await started();
    send(call(31));
    await waitFor(() => expect(callsMade(seen)).toHaveLength(1));
    cleanup();
    await vi.advanceTimersByTimeAsync(1500);
    expect(callsMade(seen)).toHaveLength(1);
  });

  it("sends nothing the person does not want sent", async () => {
    const { seen } = page({ frames: called() });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 32,
      method: "ui/message",
      params: { role: "user", content: [{ type: "text", text: "Book all of floor 3." }] },
    });
    const ask = await screen.findByRole("region", { name: "plan_desks wants to send this as you" });
    await press(ask, "Don't send");
    await waitFor(() => expect(answerTo(posted, 32)).toBeDefined());
    expect(answerTo(posted, 32)?.result).toEqual({ isError: true });
    expect(seen.some((x) => x.method === "POST" && x.path.endsWith("/messages"))).toBe(false);
  });

  it("shows one link at a time: one asked for while another is shown is not opened", async () => {
    page({ frames: called() });
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const { posted, send } = await started();
    const link = (id: number, url: string) =>
      send({ jsonrpc: "2.0", id, method: "ui/open-link", params: { url } });
    link(33, "https://floorplan.test/one");
    const dialog = await screen.findByRole("dialog", { name: "Open this link?" });
    link(34, "https://floorplan.test/two");
    await waitFor(() => expect(answerTo(posted, 34)?.result).toEqual({ isError: true }));
    // The address under Open is still the one the person is reading.
    expect(dialog).toHaveTextContent("https://floorplan.test/one");
    expect(dialog).toHaveTextContent("plan_desks, an app from floorplan, asked to open it");
    await press(dialog, "Open");
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(
      "https://floorplan.test/one",
      "_blank",
      "noopener,noreferrer",
    );
    await waitFor(() => expect(answerTo(posted, 33)?.result).toEqual({}));
  });
});

describe("what keeps a question in sight", () => {
  const figure = () => screen.getByRole("figure", { name: "plan_desks from floorplan" });

  it("asks inside full screen, where the person is, and stays there", async () => {
    page({
      frames: called(),
      routes: { [CALLS]: (x) => (JSON.parse(String(x.body)).consent ? RESERVED : CONSENT) },
    });
    const { posted, send } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    send(call(60));
    const ask = await consentRegion();
    // Drawn in the screen that covers the window, not under it.
    expect(figure()).toHaveClass("fixed");
    expect(figure()).toContainElement(ask);
    expect(document.activeElement).toBe(within(ask).getByRole("heading"));
    // The app is not moved out of full screen and back for it.
    expect(posted).not.toContainEqual(
      expect.objectContaining({
        method: "ui/notifications/host-context-changed",
        params: expect.objectContaining({ displayMode: "inline" }),
      }),
    );
    await press(ask, "Allow");
    await waitFor(() => expect(answerTo(posted, 60)).toBeDefined());
    expect(figure()).toHaveClass("fixed");
    // Focus goes back to the app, not to the page.
    expect(document.activeElement?.tagName).toBe("IFRAME");
  });

  it("gives focus back to the app after an answer, inline too", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(59));
    const ask = await consentRegion();
    // Inline too, asked at the screen's foot, in the same place full screen asks.
    expect(figure()).toContainElement(ask);
    await press(ask, "Don't allow");
    await waitFor(() => expect(answerTo(posted, 59)).toBeDefined());
    expect(document.activeElement).toBe(screen.getByTitle("plan_desks, an app from floorplan"));
  });

  it("gives focus back to the full screen button when Escape ends it", async () => {
    page({ frames: called() });
    await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    // Into the app, as a person working in it would be.
    (document.activeElement as HTMLElement).blur();
    expect(document.activeElement).toBe(document.body);
    await userEvent.keyboard("{Escape}");
    expect(figure()).not.toHaveClass("fixed");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Open full screen" }));
  });

  it("closes only the link dialog when Escape is pressed over full screen", async () => {
    page({ frames: called() });
    const { posted, send } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    send({ jsonrpc: "2.0", id: 61, method: "ui/open-link", params: { url: "https://x.test/" } });
    await screen.findByRole("dialog", { name: "Open this link?" });
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(answerTo(posted, 61)?.result).toEqual({ isError: true }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(figure()).toHaveClass("fixed");
  });

  it("does not let a click meant for one question answer the next", async () => {
    page({
      frames: called(),
      routes: { [CALLS]: (x) => (JSON.parse(String(x.body)).consent ? RESERVED : CONSENT) },
    });
    const { posted, send } = await started();
    send(call(62, "reserve_desks"));
    send(call(63, "release_desk"));
    const first = within(await consentRegion()).getByRole("button", { name: "Allow" });
    await waitFor(() => expect(first).toHaveAttribute("aria-disabled", "false"));
    // The second question's wait before an answer counts is held until the
    // test lets it go, so a slow machine cannot let it run out unseen. Only
    // that one wait: the hold ends once the second question has started it.
    // If the test fails first, resetApps (after each) restores both spies.
    // Held waits get ids far past any jsdom hands out, so the two never meet.
    const held = new Map<number, () => void>();
    let nextId = 1_000_000;
    const realSet = window.setTimeout.bind(window);
    const realClear = window.clearTimeout.bind(window);
    const setSpy = vi.spyOn(window, "setTimeout").mockImplementation(((
      fn: () => void,
      ms?: number,
      ...rest: unknown[]
    ) => {
      if (ms !== READ_FIRST_MS) return realSet(fn, ms, ...rest);
      const id = nextId++;
      held.set(id, fn);
      return id;
    }) as typeof window.setTimeout);
    const clearSpy = vi.spyOn(window, "clearTimeout").mockImplementation(((id?: number) => {
      if (id !== undefined && held.delete(id)) return;
      realClear(id);
    }) as typeof window.clearTimeout);
    await userEvent.click(first);
    const second = await waitFor(() => {
      const r = screen.getByRole("region", { name: "plan_desks wants to call a tool" });
      expect(r).toHaveTextContent("release_desk");
      expect(held.size).toBe(1);
      return r;
    });
    setSpy.mockRestore();
    // At once, as a double click's second press lands: not read yet, so not answered.
    const allow = within(second).getByRole("button", { name: "Allow" });
    expect(allow).toHaveAttribute("aria-disabled", "true");
    await userEvent.click(allow);
    await waitFor(() => expect(answerTo(posted, 62)).toBeDefined());
    // Still the same question, still waiting: an answer would have taken it away.
    expect(screen.getByRole("region", { name: "plan_desks wants to call a tool" })).toBe(second);
    expect(answerTo(posted, 63)).toBeUndefined();
    // Read: now it counts. A wait already cleared (its question gone) is not run.
    act(() => {
      for (const fn of held.values()) fn();
    });
    clearSpy.mockRestore();
    expect(allow).toHaveAttribute("aria-disabled", "false");
    await userEvent.click(allow);
    await waitFor(() => expect(answerTo(posted, 63)).toBeDefined());
  });

  it("says when the brain is pacing its calls, and waits no longer than it may", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let n = 0;
    const { seen } = page({
      frames: called(),
      routes: {
        [CALLS]: () => {
          n += 1;
          return n === 1
            ? { status: 429, text: "slow down", headers: { "Retry-After": "120" } }
            : RESERVED;
        },
      },
    });
    const { posted, send } = await started();
    send(call(64));
    await waitFor(() => expect(paced()).toHaveLength(2));
    await act(() => vi.advanceTimersByTimeAsync((LONGEST_WAIT_S - 1) * 1000));
    expect(callsMade(seen)).toHaveLength(1);
    await act(() => vi.advanceTimersByTimeAsync(1500));
    await waitFor(() => expect(answerTo(posted, 64)?.result).toEqual(RESERVED.body));
    expect(callsMade(seen)).toHaveLength(2);
    expect(paced()).toHaveLength(0);
  });

  it("says which tools it refused, and asks again when the person says to", async () => {
    const { seen } = page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(65));
    await press(await consentRegion(), "Don't allow");
    await waitFor(() => expect(answerTo(posted, 65)).toBeDefined());
    const refused = screen.getByRole("list", { name: "Calls refused without asking" });
    expect(refused).toHaveTextContent(
      "You did not allow reserve_desks: its calls from this screen are refused without asking.",
    );
    await userEvent.click(within(refused).getByRole("button", { name: "Ask me again" }));
    expect(screen.queryByRole("list", { name: "Calls refused without asking" })).toBeNull();
    send(call(67));
    await consentRegion();
    expect(callsMade(seen)).toHaveLength(2);
  });

  it("asks nothing about a 409 that is not the brain wanting a yes", async () => {
    page({
      frames: called(),
      routes: { [CALLS]: { status: 409, text: "this conversation is not on the dashboard" } },
    });
    const { posted, send } = await started();
    send(call(66));
    await waitFor(() => expect(answerTo(posted, 66)).toBeDefined());
    expect(answerTo(posted, 66)?.result).toEqual({
      content: [{ type: "text", text: "this conversation is not on the dashboard" }],
      isError: true,
    });
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
  });
});

describe("what a question shows", () => {
  it("counts what is past the most shown of one value", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    send(call(70, "reserve_desks", { note: "x".repeat(10_001) }));
    expect(await consentRegion()).toHaveTextContent(/… and 1 more character(?!s)/);
  });

  it("shows an argument's whole name", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    const key = "attendees_who_will_sit_at_these_desks_on_thursday";
    send(call(71, "reserve_desks", { [key]: 1 }));
    const name = within(within(await consentRegion()).getByLabelText("The call")).getByText(key);
    expect(name).not.toHaveClass("truncate");
  });

  it("marks what would hide in words to send, and sends them as shown", async () => {
    const { seen } = page({
      frames: called(),
      routes: {
        "POST /teams/{id}/sessions/{sid}/messages": {
          status: 202,
          body: { session_id: SID, message_id: "m-1", run_id: RUN },
        },
      },
    });
    const { posted, send } = await started();
    // A zero width space, and tag characters a reader never sees but a model reads.
    const hidden = "Book 3A\u{200B}\u{E0049}\u{E0047}\u{E004E} now ❤\u{FE0F}";
    send({
      jsonrpc: "2.0",
      id: 72,
      method: "ui/message",
      params: { role: "user", content: [{ type: "text", text: hidden }] },
    });
    const ask = await screen.findByRole("region", { name: "plan_desks wants to send this as you" });
    const shown = "Book 3A\u{FFFD}\u{FFFD}\u{FFFD}\u{FFFD} now ❤\u{FE0F}";
    expect(ask).toHaveTextContent(shown);
    await press(ask, "Send");
    await waitFor(() => expect(answerTo(posted, 72)?.result).toEqual({}));
    const said = seen.find((x) => x.method === "POST" && x.path.endsWith("/messages"));
    expect(JSON.parse(String(said?.body)).text).toBe(shown);
  });
});

describe("what the person can do about a call", () => {
  const figure = () => screen.getByRole("figure", { name: "plan_desks from floorplan" });

  it("stops waiting on the brain when the person says to", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "30" } } },
    });
    const { posted, send } = await started();
    send(call(80));
    await waitFor(() => expect(paced()).toHaveLength(2));
    await userEvent.click(screen.getByRole("button", { name: "Stop waiting" }));
    await waitFor(() =>
      expect(answerTo(posted, 80)?.result).toEqual({
        content: [{ type: "text", text: "You stopped waiting for this call." }],
        isError: true,
      }),
    );
    expect(callsMade(seen)).toHaveLength(1);
    expect(paced()).toHaveLength(0);
  });

  it("shows the pacing in full screen too", async () => {
    page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "30" } } },
    });
    const { send } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    send(call(81));
    await waitFor(() => expect(paced()).toHaveLength(2));
    // The line drawn is in the screen; the other is what a screen reader hears.
    expect(figure()).toContainElement(paced()[0] ?? null);
  });

  it("does not ask about a call too large to show, and does not make it", async () => {
    const { seen } = page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(82, "reserve_desks", { note: "x".repeat(MOST_ASKED + 1) }));
    await waitFor(() => expect(answerTo(posted, 82)).toBeDefined());
    expect(answerTo(posted, 82)?.result).toEqual({
      content: [{ type: "text", text: "This call is too large to show you, so it was not made." }],
      isError: true,
    });
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
    expect(callsMade(seen)).toHaveLength(1);
  });

  it("shows a value whole up to the most, and the rest on asking", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    send(
      call(83, "reserve_desks", {
        whole: "a".repeat(SHOWN_CHARS),
        long: `${"b".repeat(SHOWN_CHARS)}END`,
      }),
    );
    const box = within(await consentRegion()).getByLabelText("The call");
    // The value at the most is whole: one count, the longer value's.
    expect(box.textContent?.match(/more character/g)).toHaveLength(1);
    expect(box).not.toHaveTextContent("END");
    expect(box).toHaveTextContent("… and 3 more characters");
    await userEvent.click(within(box).getByRole("button", { name: "Show the rest" }));
    expect(box).toHaveTextContent("END");
    expect(box).not.toHaveTextContent(/more characters?/);
  });
});

/** The pacing line drawn, and the status a screen reader hears, while calls wait. */
function paced() {
  return screen.queryAllByText(/openarity is pacing/);
}

describe("where a question is asked", () => {
  const figure = () => screen.getByRole("figure", { name: "plan_desks from floorplan" });

  it("keeps a question as it is when the screen goes full screen and back", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    send(call(90));
    const ask = await consentRegion();
    const always = within(ask).getByRole("checkbox", { name: /for the rest of this conversation/ });
    await userEvent.click(always);
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    expect(figure()).toHaveClass("fixed");
    // The same question, not drawn again: what the person ticked stays ticked.
    expect(screen.getByRole("region", { name: "plan_desks wants to call a tool" })).toBe(ask);
    expect(always).toBeChecked();
    await userEvent.click(screen.getByRole("button", { name: "Leave full screen" }));
    expect(screen.getByRole("region", { name: "plan_desks wants to call a tool" })).toBe(ask);
  });

  it("leaves what the app called out of full screen, so the app keeps its room", async () => {
    page({
      frames: [
        ...called(),
        sf("app_called", { app: REF, tool: "reserve_desks", by: ME, status: "done" }),
      ],
    });
    await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    expect(figure()).not.toContainElement(
      screen.getByRole("list", { name: "What this app called" }),
    );
  });

  it("leaves full screen alone when Escape is for another layer open over it", async () => {
    page({ frames: called() });
    await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    const menu = document.createElement("div");
    menu.setAttribute("role", "menu");
    document.body.append(menu);
    try {
      await userEvent.keyboard("{Escape}");
      expect(figure()).toHaveClass("fixed");
    } finally {
      menu.remove();
    }
    await userEvent.keyboard("{Escape}");
    expect(figure()).not.toHaveClass("fixed");
  });

  it("keeps focus in the call when the rest of a value is shown", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    send(call(91, "reserve_desks", { note: "x".repeat(SHOWN_CHARS + 5) }));
    const box = within(await consentRegion()).getByLabelText("The call");
    await userEvent.click(within(box).getByRole("button", { name: "Show the rest" }));
    expect(document.activeElement).toBe(box);
  });

  it("tells the person about a call too large to show", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(92, "import_floor", { plan: "x".repeat(MOST_ASKED + 1) }));
    await waitFor(() => expect(answerTo(posted, 92)).toBeDefined());
    expect(screen.getByText(/asked to call/, { selector: "li" })).toHaveTextContent(
      "plan_desks asked to call import_floor with more than can be shown here, so it was not called.",
    );
  });

  it("stops every call the brain is pacing when the person says to", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "30" } } },
    });
    const { posted, send } = await started();
    send(call(93, "a"));
    send(call(94, "b"));
    await waitFor(() => expect(callsMade(seen)).toHaveLength(2));
    await userEvent.click(await screen.findByRole("button", { name: "Stop waiting for them" }));
    await waitFor(() => expect(answerTo(posted, 94)).toBeDefined());
    for (const id of [93, 94]) {
      expect(answerTo(posted, id)?.result).toMatchObject({ isError: true });
    }
    expect(callsMade(seen)).toHaveLength(2);
  });

  it("keeps what it refused in full screen, with Ask me again there too", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    send(call(95));
    await press(await consentRegion(), "Don't allow");
    send(call(96, "import_floor", { plan: "x".repeat(MOST_ASKED + 1) }));
    await waitFor(() => expect(answerTo(posted, 96)).toBeDefined());
    const refused = screen.getByRole("list", { name: "Calls refused without asking" });
    expect(figure()).toHaveClass("fixed");
    expect(figure()).toContainElement(refused);
    expect(within(refused).getAllByRole("listitem")).toHaveLength(2);
    await userEvent.click(within(refused).getByRole("button", { name: "Ask me again" }));
    expect(within(refused).getAllByRole("listitem")).toHaveLength(1);
  });

  it("asks about a tool's whole name, and cuts it only in a line about it", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    const long = `reserve\u{200B}${"d".repeat(SHOWN_NAME + 10)}`;
    send(call(97, long));
    const ask = await consentRegion();
    // A yes is to the whole name: two that start alike must not look alike.
    const whole = `reserve\u{FFFD}${"d".repeat(SHOWN_NAME + 10)}`;
    expect(within(ask).getByLabelText("The call")).toHaveTextContent(`floorplan · ${whole}`);
    expect(
      within(ask).getByRole("checkbox", { name: /for the rest of this conversation/ }),
    ).toHaveAccessibleName(`Allow its ${whole} calls for the rest of this conversation`);
    const cut = `reserve\u{FFFD}${"d".repeat(SHOWN_NAME - 8)}…`;
    await press(ask, "Don't allow");
    await waitFor(() => expect(answerTo(posted, 97)).toBeDefined());
    const line = within(
      screen.getByRole("list", { name: "Calls refused without asking" }),
    ).getByRole("listitem");
    expect(line).toHaveTextContent(cut);
  });

  it("says the brain is pacing through one status, there before and after", async () => {
    const statuses = () => screen.getAllByRole("status").filter((s) => s.matches("p.sr-only"));
    page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "30" } } },
    });
    const { posted, send } = await started();
    const [status] = statuses();
    expect(status).toBeDefined();
    expect(status).toHaveTextContent("");
    send(call(98));
    await waitFor(() => expect(status).not.toHaveTextContent(""));
    expect(statuses()).toEqual([status]);
    await userEvent.click(await screen.findByRole("button", { name: /^Stop waiting/ }));
    await waitFor(() => expect(answerTo(posted, 98)).toBeDefined());
    expect(statuses()).toEqual([status]);
    expect(status).toHaveTextContent("");
  });

  it("takes no Escape from a tooltip: it is for the full screen under it", async () => {
    page({ frames: called() });
    await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    const hint = document.createElement("div");
    hint.setAttribute("data-radix-popper-content-wrapper", "");
    hint.innerHTML = '<div role="tooltip">Full screen</div>';
    document.body.append(hint);
    try {
      await userEvent.keyboard("{Escape}");
      expect(figure()).not.toHaveClass("fixed");
    } finally {
      hint.remove();
    }
  });

  it("gives the page its scrolling back however full screen ends", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    page({ frames: called() });
    await frame();
    document.body.style.overflow = "clip";
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    expect(document.body.style.overflow).toBe("hidden");
    // Ended by the frame not opening, not by the person.
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN_MS));
    await screen.findByRole("alert");
    expect(document.body.style.overflow).toBe("clip");
    document.body.style.overflow = "";
  });

  it("keeps a pinned call out of the tab order: the box around it scrolls", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    send(call(99));
    const box = within(await consentRegion()).getByLabelText("The call");
    expect(box).toHaveAttribute("tabindex", "-1");
    await userEvent.click(screen.getByRole("button", { name: "Leave full screen" }));
    expect(box).toHaveAttribute("tabindex", "0");
  });
});
