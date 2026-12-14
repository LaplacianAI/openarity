/**
 * What a run shows in a conversation, drawn on the session's page: a table
 * and a choice, tapped in your own dashboard conversation and settled when
 * the message streams back; read-only anywhere else.
 */
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { STALLED, STALLED_MS } from "@/components/choose";
import { brain, feed, pageOf, type Seen, STAMP, showAt, TEAM, team } from "@/test/brain";

const { Route } = await import("@/routes/ui.sessions.$sessionId");
await pageOf(Route);

const real = window.matchMedia;
/** A screen at least 640px wide, where a table is a table. */
function wide() {
  window.matchMedia = ((query: string) => ({
    matches: query.includes("40rem"),
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
}

/** A wide table's box is wider inside than out, as layout would make it; jsdom lays nothing out. */
function overflowing() {
  vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(900);
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(600);
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  window.matchMedia = real;
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const SID = "5e55a0b1-0000-4000-8000-000000000002";
const RUN = "a1b2c3d4-0000-4000-8000-000000000009";
const REF = `${RUN}:7`;
const ME = "user-me";
const NIL = "00000000-0000-0000-0000-000000000000";
const SEND = "POST /teams/{id}/sessions/{sid}/messages";

const mine = {
  id: SID,
  channel_id: "dash",
  provider_ref: `${ME}:first`,
  kind: "direct",
  status: "active",
  started_at: STAMP,
  last_message_at: STAMP,
  user_id: ME,
  first_asked: "Chairs for the new floor",
};

const QUOTES = {
  version: "1.0",
  createSurface: {
    surfaceId: "call-1",
    catalogId: "urn:openarity:a2ui:catalog:1",
    components: [
      { id: "root", component: "Column", children: ["t", "pick"] },
      {
        id: "t",
        component: "Table",
        columns: ["Supplier", "Total"],
        rows: [
          ["Northwind", "11960"],
          ["Fabrikam", "10400"],
        ],
      },
      {
        id: "pick",
        component: "ChoicePicker",
        label: { "@path": "/question" },
        variant: "mutuallyExclusive",
        options: [
          { label: "Northwind", value: "nw" },
          { label: "Fabrikam", value: "fb" },
        ],
      },
    ],
    dataModel: { question: "Which supplier?" },
  },
};

const FIELD = {
  version: "1.0",
  createSurface: {
    surfaceId: "call-2",
    catalogId: "urn:openarity:a2ui:catalog:1",
    components: [{ id: "root", component: "TextField", label: "Which date suits you?" }],
  },
};

let seqs = 0;
function sf(kind: string, data: Record<string, unknown>, at = STAMP): string {
  seqs += 1;
  return `id: ${seqs}\nevent: ${kind}\ndata: ${JSON.stringify({ at, ...data })}\n\n`;
}

/** A run that showed spec, still waiting on its person unless ended; long ago unless `at` says when. */
function shown(spec: unknown, ended = false, at = "2026-12-13T10:02:00Z"): string[] {
  return [
    sf("run_started", { run_id: RUN, agent: "researcher" }),
    sf("ui", { run_id: RUN, tool_call_id: "call-1", agent: "researcher", spec, surface: REF }, at),
    ...(ended ? [sf("run_finished", { run_id: RUN, status: "succeeded", output: "Shown." })] : []),
  ];
}

/** The tap's message as the stream brings it back. */
function tapped(by = ME, values = ["fb"]): string {
  return sf(
    "message",
    {
      id: "m-tap",
      user_id: by,
      parts: [{ type: "text", text: "Which supplier? → Fabrikam" }],
      choice: { surface: REF, values },
    },
    "2026-12-13T10:04:00Z",
  );
}

function page(opts: {
  session?: Record<string, unknown>;
  frames: string[];
  send?: Parameters<typeof brain>[0][string];
  can?: string[];
  /** Routes that answer otherwise than the page's usual brain. */
  routes?: Parameters<typeof brain>[0];
}) {
  const f = feed();
  for (const x of opts.frames) f.push(x);
  const seen = brain({
    ...team(opts.can ?? ["run:write"]),
    "GET /whoami": { body: { id: ME, subject: "me" } },
    "GET /teams/{id}/channels": {
      body: {
        items: [
          { id: "tg", name: "support", provider: "telegram" },
          { id: "dash", name: "Dashboard", provider: "dashboard" },
        ],
      },
    },
    "GET /teams/{id}/members": {
      body: {
        items: [
          { user_id: "user-meera", subject: "meera", email: "meera@team.test", role: "member" },
        ],
      },
    },
    "GET /teams/{id}/sessions/{sid}": { body: opts.session ?? mine },
    "GET /teams/{id}/sessions/{sid}/events": { stream: f.stream },
    "GET /teams/{id}/sessions/{sid}/attachments": { body: { items: [] } },
    "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [] } },
    ...(opts.send ? { [SEND]: opts.send } : {}),
    ...opts.routes,
  });
  showAt(`/ui/sessions/${SID}?tab=messages`, [["/ui/sessions/$sessionId", Route]]);
  return { seen, push: f.push };
}

const sends = (seen: Seen[]) =>
  seen
    .filter((x) => x.method === "POST" && x.path === `/teams/${TEAM}/sessions/${SID}/messages`)
    .map((x) => JSON.parse(String(x.body)) as Record<string, unknown>);

/** A wide table's box, which its caption names through the table. */
async function scrollBox(name: string) {
  const table = await screen.findByRole("table", { name });
  expect(table.parentElement).toHaveAttribute("role", "group");
  expect(table.parentElement).not.toHaveAttribute("aria-label");
  return table.parentElement as HTMLElement;
}

async function question() {
  return screen.findByRole("group", { name: "Which supplier?" });
}

/** An option of the open choice, once the page knows the reader may answer. */
async function option(name: string | RegExp) {
  // The choice is drawn again once the page knows who may answer, so it is found afresh.
  return waitFor(() =>
    within(screen.getByRole("group", { name: "Which supplier?" })).getByRole("button", { name }),
  );
}

describe("what a run shows", () => {
  it("draws its table and its choice, the choice's words read from the data model", async () => {
    wide();
    page({ frames: shown(QUOTES) });
    const figure = await screen.findByRole("figure", { name: "Shown by researcher" });
    const table = within(figure).getByRole("table");
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Supplier", "Total"]);
    expect(within(table).getByRole("cell", { name: "10400" })).toHaveClass("text-right");
    await option("Fabrikam");
    const choice = await question();
    expect(
      within(choice)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["Northwind", "Fabrikam"]);
    expect(choice).toHaveTextContent("Tap one, or write your answer below.");
  });

  it("draws each row of a table as a card of its labels and values on a phone", async () => {
    page({ frames: shown(QUOTES) });
    const figure = await screen.findByRole("figure", { name: "Shown by researcher" });
    expect(within(figure).queryByRole("table")).toBeNull();
    const rows = within(figure).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(rows[1]).toHaveTextContent("SupplierFabrikamTotal10400");
  });

  it("sends a tap as the choice alone under the surface's key, and settles only when it streams back", async () => {
    const { seen, push } = page({
      frames: shown(QUOTES),
      send: { status: 202, body: { session_id: SID, message_id: "m-tap", run_id: RUN } },
    });
    await userEvent.click(await option("Fabrikam"));

    await waitFor(() => expect(sends(seen)).toHaveLength(1));
    expect(sends(seen)[0]).toEqual({
      key: `choice-${RUN}-7`,
      choice: { surface: REF, options: [1] },
    });
    // Sent, not yet seen on the stream: still sending, nothing settled on a guess.
    const choice = await question();
    expect(within(choice).getByRole("button", { name: /Fabrikam/ })).toHaveAttribute(
      "aria-busy",
      "true",
    );
    expect(within(choice).getByRole("button", { name: "Northwind" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );

    push(tapped());
    expect(await screen.findByText(/You chose Fabrikam/)).toBeInTheDocument();
    expect(within(await question()).queryByRole("button")).toBeNull();
  });

  it("says why a refused tap was not sent, and offers the options again", async () => {
    page({
      frames: shown(QUOTES),
      send: {
        status: 202,
        body: {
          session_id: SID,
          message_id: NIL,
          unanswered: "a choice of options the surface does not offer",
        },
      },
    });
    await userEvent.click(await option("Northwind"));
    const alert = await within(await question()).findByRole("alert");
    expect(alert).toHaveTextContent("Your choice was not sent: the question does not offer that.");
    expect(within(await question()).getByRole("button", { name: "Northwind" })).not.toHaveAttribute(
      "aria-disabled",
    );
  });

  it.each([
    [403, "only the person this conversation is with answers it, with run:write."],
    [409, "this conversation can't be answered from the dashboard."],
    [401, "sign in again, then tap it again."],
  ])("says what a %i refusal means for a choice", async (status, words) => {
    page({ frames: shown(QUOTES), send: { status, text: "refused" } });
    await userEvent.click(await option("Northwind"));
    expect(await within(await question()).findByRole("alert")).toHaveTextContent(
      `Your choice was not sent: ${words}`,
    );
  });

  it("stops saying it sends when a stored choice never streams back, and says to reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    page({
      frames: shown(QUOTES),
      send: { status: 202, body: { session_id: SID, message_id: "m-tap" } },
    });
    await user.click(await option("Fabrikam"));
    await waitFor(() =>
      expect(
        within(screen.getByRole("group", { name: "Which supplier?" })).getByRole("button", {
          name: /Fabrikam/,
        }),
      ).toHaveAttribute("aria-busy", "true"),
    );
    vi.advanceTimersByTime(STALLED_MS);
    expect(await within(await question()).findByRole("alert")).toHaveTextContent(STALLED);
    expect(within(await question()).getByRole("button", { name: "Fabrikam" })).not.toHaveAttribute(
      "aria-busy",
    );
  });

  it("says a send that failed was not sent, and a tap again sends under the same key", async () => {
    let posts = 0;
    const { seen } = page({
      frames: shown(QUOTES),
      send: () => {
        posts += 1;
        return posts === 1
          ? { status: 503, text: "the database is busy" }
          : { status: 202, body: { session_id: SID, message_id: "m-tap" } };
      },
    });
    await userEvent.click(await option("Fabrikam"));
    expect(await within(await question()).findByRole("alert")).toHaveTextContent(
      "Your choice may not have been sent: the brain did not answer. Tap it again; if the first went through, that one stands.",
    );
    await userEvent.click(await option("Fabrikam"));
    await waitFor(() => expect(posts).toBe(2));
    const [first, again] = sends(seen);
    expect(again?.key).toBe(first?.key);
  });

  it("says a choice starts the run again once it has ended", async () => {
    page({ frames: shown(QUOTES, true) });
    expect(
      await screen.findByText("Choosing now starts researcher again with your answer."),
    ).toBeInTheDocument();
  });

  it("lets a keyboard reach a wide table's scroll box, and moves focus to the rows it opens", async () => {
    wide();
    const rows = Array.from({ length: 12 }, (_, i) => [`#${i + 1}`, String(i)]);
    const long = {
      createSurface: {
        components: [{ id: "root", component: "Table", columns: ["Run", "Tokens"], rows }],
      },
    };
    overflowing();
    page({ frames: shown(long) });
    const box = await scrollBox("Table of Run, Tokens");
    expect(box).toHaveAttribute("tabindex", "0");
    expect(within(box).getAllByRole("row")).toHaveLength(11);
    await userEvent.click(screen.getByRole("button", { name: "Show all 12 rows" }));
    expect(within(box).getAllByRole("row")).toHaveLength(13);
    expect(box).toHaveFocus();
  });

  it("makes a table a keyboard stop once the rows it opens are wider than the pane", async () => {
    wide();
    // Wider than the pane only with all its rows, as a long row further down makes it.
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (
      this: HTMLElement,
    ) {
      return this.querySelectorAll("tr").length > 11 ? 900 : 600;
    });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(600);
    const rows = Array.from({ length: 12 }, (_, i) => [`#${i + 1}`, String(i)]);
    const long = {
      createSurface: {
        components: [{ id: "root", component: "Table", columns: ["Run", "Tokens"], rows }],
      },
    };
    page({ frames: shown(long) });
    const box = await scrollBox("Table of Run, Tokens");
    expect(box).toHaveAttribute("tabindex", "-1");
    await userEvent.click(screen.getByRole("button", { name: "Show all 12 rows" }));
    await waitFor(() => expect(box).toHaveAttribute("tabindex", "0"));
  });

  it("keeps a table that fits out of the keyboard's way", async () => {
    wide();
    page({ frames: shown(QUOTES) });
    const box = await scrollBox("Table of Supplier, Total");
    expect(box).toHaveAttribute("tabindex", "-1");
  });

  it("opens the rest of a table's cards on a phone, and moves focus to them", async () => {
    const rows = Array.from({ length: 12 }, (_, i) => [`#${i + 1}`, String(i)]);
    const long = {
      createSurface: {
        components: [{ id: "root", component: "Table", columns: ["Run", "Tokens"], rows }],
      },
    };
    page({ frames: shown(long) });
    const cards = await screen.findByRole("group", { name: "Table of Run, Tokens" });
    expect(within(cards).getAllByRole("listitem")).toHaveLength(10);
    await userEvent.click(screen.getByRole("button", { name: "Show all 12 rows" }));
    expect(within(cards).getAllByRole("listitem")).toHaveLength(12);
    expect(cards).toHaveFocus();
  });

  it("sends a choice of several as the positions ticked, in order", async () => {
    const extras = {
      createSurface: {
        components: [
          {
            id: "root",
            component: "ChoicePicker",
            label: "Which supplier?",
            variant: "multipleSelection",
            options: [
              { label: "Armrests", value: "a" },
              { label: "Headrests", value: "h" },
              { label: "Assembly", value: "s" },
            ],
          },
        ],
      },
    };
    const { seen } = page({
      frames: shown(extras),
      send: { status: 202, body: { session_id: SID, message_id: "m-tap" } },
    });
    const box = (name: string) =>
      waitFor(() =>
        within(screen.getByRole("group", { name: "Which supplier?" })).getByRole("checkbox", {
          name,
        }),
      );
    await userEvent.click(await box("Assembly"));
    await userEvent.click(await box("Armrests"));
    const send = screen.getByRole("button", { name: "Send 2 choices" });
    expect(send).not.toHaveAttribute("aria-disabled");
    await userEvent.click(send);
    await waitFor(() => expect(sends(seen)).toHaveLength(1));
    expect(sends(seen)[0]?.choice).toEqual({ surface: REF, options: [0, 2] });
  });

  it("announces the settled choice, and moves focus to it from the option tapped", async () => {
    const { push } = page({
      frames: shown(QUOTES),
      send: { status: 202, body: { session_id: SID, message_id: "m-tap" } },
    });
    const fabrikam = await option("Fabrikam");
    await userEvent.click(fabrikam);
    // Held while it sends, not disabled: the tapped option keeps its focus.
    expect(fabrikam).toHaveAttribute("aria-disabled", "true");
    expect(fabrikam).toHaveFocus();
    push(tapped());
    await waitFor(() => expect(screen.getByText(/You chose Fabrikam/)).toHaveFocus());
    expect(screen.getByText(/You chose Fabrikam/)).toHaveAttribute("role", "status");
  });

  // Safari does not focus a button it clicks, and the tapped button is gone
  // once the choice settles: focus is on the page itself.
  it("moves focus to the settled choice from a tap that left focus nowhere", async () => {
    const { push } = page({
      frames: shown(QUOTES),
      send: { status: 202, body: { session_id: SID, message_id: "m-tap" } },
    });
    const fabrikam = await option("Fabrikam");
    await userEvent.click(fabrikam);
    fabrikam.blur();
    expect(document.body).toHaveFocus();
    push(tapped());
    await waitFor(() => expect(screen.getByText(/You chose Fabrikam/)).toHaveFocus());
  });

  // A refused tap, then someone else's choice settles it: focus stays put.
  it("leaves focus alone when a choice settles after the reader's own tap failed", async () => {
    let posts = 0;
    const { push } = page({
      frames: shown(QUOTES),
      send: () => {
        posts += 1;
        return { status: 503, text: "the database is busy" };
      },
    });
    const fabrikam = await option("Fabrikam");
    await userEvent.click(fabrikam);
    await within(await question()).findByRole("alert");
    fabrikam.blur();
    push(tapped("user-meera"));
    await screen.findByText(/meera@team.test chose Fabrikam/);
    expect(posts).toBe(1);
    expect(document.body).toHaveFocus();
  });

  it("does not take a tick of a box, or a click on the question, for a send", async () => {
    const extras = {
      createSurface: {
        components: [
          {
            id: "root",
            component: "ChoicePicker",
            label: "Which supplier?",
            variant: "multipleSelection",
            options: [
              { label: "Armrests", value: "a" },
              { label: "Headrests", value: "h" },
            ],
          },
        ],
      },
    };
    const { push } = page({ frames: shown(extras) });
    const box = await waitFor(() =>
      within(screen.getByRole("group", { name: "Which supplier?" })).getByRole("checkbox", {
        name: "Armrests",
      }),
    );
    await userEvent.click(box);
    box.blur();
    push(tapped("user-meera", ["h"]));
    await screen.findByText(/meera@team.test chose Headrests/);
    expect(document.body).toHaveFocus();
  });

  it("leaves focus where the reader went after a tap", async () => {
    const { push } = page({
      frames: shown(QUOTES),
      send: { status: 202, body: { session_id: SID, message_id: "m-tap" } },
    });
    await userEvent.click(await option("Fabrikam"));
    const reply = await screen.findByRole("textbox", { name: "Reply" });
    reply.focus();
    push(tapped());
    await screen.findByText(/You chose Fabrikam/);
    expect(reply).toHaveFocus();
  });

  it("says a surface it cannot read is not drawn, rather than asking for a reload", async () => {
    page({ frames: shown({ createSurface: { components: [{ id: "x", component: "Divider" }] } }) });
    expect(
      await screen.findByText("What was shown here could not be read, so it is not drawn."),
    ).toBeInTheDocument();
  });

  it("is read-only in a channel's conversation, and says where it is answered", async () => {
    const { seen } = page({
      session: { ...mine, channel_id: "tg", user_id: null, provider_ref: "chat-1" },
      frames: shown(QUOTES),
    });
    await screen.findByText("Waiting for an answer in Telegram. It can be answered only there.");
    expect(within(await question()).queryByRole("button")).toBeNull();
    expect(sends(seen)).toHaveLength(0);
  });

  it("settles a choice made on the channel with who chose it and where", async () => {
    page({
      session: { ...mine, channel_id: "tg", user_id: null, provider_ref: "chat-1" },
      frames: [...shown(QUOTES), tapped("user-meera", ["nw"])],
    });
    expect(
      await screen.findByText(/meera@team.test chose Northwind in Telegram/),
    ).toBeInTheDocument();
  });

  it("says a channel's choice is not answered once the run has ended, rather than waited for", async () => {
    page({
      session: { ...mine, channel_id: "tg", user_id: null, provider_ref: "chat-1" },
      frames: shown(QUOTES, true),
    });
    await screen.findByText("Not answered yet. It can be answered only in Telegram.");
  });

  it("says a conversation with no chat has nowhere to answer, rather than nothing", async () => {
    page({ session: { ...mine, channel_id: null, user_id: null }, frames: shown(QUOTES) });
    await screen.findByText("This conversation has no chat to answer in.");
    expect(within(await question()).queryByRole("button")).toBeNull();
  });

  it("offers and says nothing about answering until the reader's permissions are known", async () => {
    const { seen } = page({
      frames: shown(QUOTES),
      routes: { "GET /teams/{id}/permissions": () => new Promise(() => {}) },
    });
    const choice = await question();
    // Everything else the page reads has come back: only the permissions wait.
    await waitFor(() => expect(seen.some((x) => x.path.endsWith("/channels"))).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(within(choice).queryByRole("button")).toBeNull();
    expect(choice.querySelector("p")).toBeNull();
    expect(screen.queryByText(/Answering takes|Replying takes/)).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Reply" })).toBeNull();
  });

  it("names who answers another member's choice once the run has ended", async () => {
    page({ session: { ...mine, user_id: "user-meera" }, frames: shown(QUOTES, true) });
    await screen.findByText(
      "Not answered yet. Only meera@team.test can answer, in their conversation.",
    );
  });

  it("is read-only in another member's conversation, and names whose it is", async () => {
    page({ session: { ...mine, user_id: "user-meera" }, frames: shown(QUOTES) });
    await screen.findByText(
      "Waiting for meera@team.test. It can be answered only in their conversation.",
    );
    expect(within(await question()).queryByRole("button")).toBeNull();
  });

  // The run that showed it is still at work: it opened just now, whatever
  // time the brain's clock gave it.
  it("names the composer for a field, which the next message answers, and moves focus to it", async () => {
    page({ frames: shown(FIELD, false, "2020-01-01T00:00:00Z") });
    expect(await screen.findByText("Your next message answers this.")).toBeInTheDocument();
    const answer = await screen.findByRole("textbox", { name: "Answer: Which date suits you?" });
    expect(answer).toHaveAttribute("placeholder", "Answer: Which date suits you?");
    await waitFor(() => expect(answer).toHaveFocus());
  });

  // Switching tabs draws the conversation anew: the field it focused before
  // is not focused again.
  it("moves focus for a field once, however often the conversation is drawn anew", async () => {
    page({ frames: shown(FIELD) });
    const answer = await screen.findByRole("textbox", { name: "Answer: Which date suits you?" });
    await waitFor(() => expect(answer).toHaveFocus());
    answer.blur();
    // A press, not a click: the tab changes while focus stays on the page.
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Runs/ }));
    await waitFor(() => expect(screen.queryByRole("textbox", { name: /Answer/ })).toBeNull());
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Conversation" }));
    const again = await screen.findByRole("textbox", { name: "Answer: Which date suits you?" });
    await new Promise((r) => setTimeout(r, 50));
    expect(again).not.toHaveFocus();
  });

  it("leaves focus where the reader is when a field opens", async () => {
    const { push } = page({ frames: [sf("run_started", { run_id: RUN, agent: "researcher" })] });
    const reply = await screen.findByRole("textbox", { name: "Reply" });
    const elsewhere = screen.getByRole("button", { name: "Attach files" });
    elsewhere.focus();
    for (const f of shown(FIELD, false, new Date().toISOString()).slice(1)) push(f);
    await screen.findByRole("textbox", { name: "Answer: Which date suits you?" });
    expect(elsewhere).toHaveFocus();
    expect(reply).not.toHaveFocus();
  });

  // On a phone focus would raise the keyboard over a conversation being read.
  // Showing a field ends the run's turn: one already open was shown by a run
  // that has ended.
  it("leaves focus alone for a field already open when the page was opened", async () => {
    const { push } = page({ frames: [] });
    await screen.findByRole("textbox", { name: "Reply" });
    // Read back as a page opened on it reads it: the field and its run's end at once.
    push(shown(FIELD, true, new Date().toISOString()).join(""));
    const answer = await screen.findByRole("textbox", { name: "Answer: Which date suits you?" });
    await new Promise((r) => setTimeout(r, 50));
    expect(answer).not.toHaveFocus();
  });

  it("lets the composer go back to a reply once someone has written since the field", async () => {
    page({
      frames: [
        ...shown(FIELD),
        sf(
          "message",
          { id: "m2", user_id: ME, parts: [{ type: "text", text: "Friday" }] },
          "2026-12-13T10:05:00Z",
        ),
      ],
    });
    expect(await screen.findByRole("textbox", { name: "Reply" })).toBeInTheDocument();
    expect(screen.queryByText("Your next message answers this.")).toBeNull();
  });
});

/** A surface of one Chart, as the brain stores it. */
function chartOf(fields: Record<string, unknown>, dataModel?: Record<string, unknown>) {
  return {
    version: "1.0",
    createSurface: {
      surfaceId: "call-1",
      catalogId: "urn:openarity:a2ui:catalog:1",
      components: [{ id: "root", component: "Chart", ...fields }],
      ...(dataModel ? { dataModel } : {}),
    },
  };
}

const SPEND = chartOf({
  kind: "bar",
  title: "Spend by agent",
  unit: "USD",
  categories: ["Researcher", "Triage"],
  series: [{ name: "Spend", values: [1140, 412.3] }],
});

const TOKENS = chartOf(
  {
    kind: "line",
    title: "Tokens a day",
    categories: { "@path": "/days" },
    series: [
      { name: "Researcher", values: { "@path": "/r" } },
      { name: "Triage", values: [27000, 31000, 25000] },
    ],
  },
  { days: ["1 Dec", "2 Dec", "3 Dec"], r: [38000, 90000, 61000] },
);

describe("a chart a run shows", () => {
  it("draws bars with each value beside its bar, to scale, and no legend for one series", async () => {
    wide();
    page({ frames: shown(SPEND, true) });
    const chart = await screen.findByRole("group", { name: "Spend by agent" });
    const rows = within(chart).getAllByRole("listitem");
    expect(rows.map((r) => r.textContent)).toEqual(["Researcher1,140", "Triage412.3"]);
    const bar = (row: HTMLElement) => row.querySelector<HTMLElement>("[aria-hidden] > span");
    expect(bar(rows[0] as HTMLElement)?.style.width).toBe("100%");
    expect(Number.parseFloat(bar(rows[1] as HTMLElement)?.style.width ?? "")).toBeCloseTo(36.17, 1);
    expect(bar(rows[0] as HTMLElement)?.style.background).toBe("var(--series-1)");
    expect(within(chart).queryByRole("list", { name: "Legend" })).toBeNull();
    expect(chart).toHaveTextContent("In USD.");
  });

  it("shows every number as a table, a column a series, and goes back to the chart", async () => {
    wide();
    page({ frames: shown(TOKENS, true) });
    const chart = await screen.findByRole("group", { name: "Tokens a day" });
    const user = userEvent.setup();
    await user.click(within(chart).getByRole("button", { name: "Table" }));
    expect(within(chart).getByRole("button", { name: "Table" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    const table = within(chart).getByRole("table");
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Category", "Researcher", "Triage"]);
    expect(table).toHaveAccessibleName("Tokens a day, as a table");
    expect(within(table).getAllByRole("row")[2]).toHaveTextContent("2 Dec90,00031,000");
    expect(within(table).getByRole("cell", { name: "90,000" })).toHaveClass("text-right");
    await user.click(within(chart).getByRole("button", { name: "Chart" }));
    expect(within(chart).queryByRole("table")).toBeNull();
    expect(within(chart).getByRole("slider")).toBeInTheDocument();
  });

  it("names two series in a legend, in the series colours in order, and reads a line from the data model", async () => {
    page({ frames: shown(TOKENS, true) });
    const chart = await screen.findByRole("group", { name: "Tokens a day" });
    const legend = within(chart).getByRole("list", { name: "Legend" });
    const keys = within(legend).getAllByRole("listitem");
    expect(keys.map((k) => k.textContent)).toEqual(["Researcher", "Triage"]);
    // Each key is drawn as its line is, colour and dash, so two lines differ without colour.
    const swatch = (k: HTMLElement) => k.querySelector("line") as SVGLineElement;
    expect(keys.map((k) => swatch(k).getAttribute("stroke"))).toEqual([
      "var(--series-1)",
      "var(--series-2)",
    ]);
    expect(keys.map((k) => swatch(k).getAttribute("stroke-dasharray"))).toEqual([null, "6 3"]);
    const line = within(chart).getByRole("slider", {
      name: "Tokens a day: Researcher, Triage, 1 Dec to 3 Dec. Table shows every number.",
    });
    expect(line).toHaveAttribute("aria-roledescription", "chart");
    expect(line).toHaveAttribute("aria-valuemax", "2");
    const paths = line.querySelectorAll("path");
    expect(paths).toHaveLength(2);
    expect(paths[0]).toHaveAttribute("stroke", "var(--series-1)");
    expect(paths[0]).not.toHaveAttribute("stroke-dasharray");
    expect(paths[1]).toHaveAttribute("stroke-dasharray", "6 3");
    // Three points: a move and two lines; the peak is the highest point drawn.
    const ys = (paths[0]?.getAttribute("d") ?? "").split(" ").map((p) => Number(p.split(",")[1]));
    expect(ys).toHaveLength(3);
    expect(Math.min(...ys)).toBe(ys[1]);
  });

  it("names every series' value at the category hovered, and stops when the pointer leaves", async () => {
    page({ frames: shown(TOKENS, true) });
    const chart = await screen.findByRole("group", { name: "Tokens a day" });
    const plot = chart.querySelector("[role=slider] svg") as SVGSVGElement;
    // The plot runs from its left margin to 640 less its right; the last category is at its right end.
    fireEvent.pointerMove(plot, { clientX: 630 });
    const tip = chart.querySelector("[data-tip]");
    expect(tip).toHaveTextContent("3 DecResearcher61,000Triage25,000");
    expect(tip).toHaveAttribute("aria-hidden");
    fireEvent.pointerLeave(plot);
    expect(chart.querySelector("[data-tip]")).toBeNull();
  });

  it("puts a hovered tip away with Escape, wherever focus is", async () => {
    page({ frames: shown(TOKENS, true) });
    const chart = await screen.findByRole("group", { name: "Tokens a day" });
    const plot = chart.querySelector("[role=slider] svg") as SVGSVGElement;
    fireEvent.pointerMove(plot, { clientX: 630 });
    expect(chart.querySelector("[data-tip]")).not.toBeNull();
    fireEvent.keyDown(document.body, { key: "Enter" });
    expect(chart.querySelector("[data-tip]")).not.toBeNull();
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(chart.querySelector("[data-tip]")).toBeNull();
    expect(chart.querySelector("[data-guide]")).toBeNull();
  });

  it("reads each point with the arrow keys, and stops when focus leaves", async () => {
    page({ frames: shown(TOKENS, true) });
    const chart = await screen.findByRole("group", { name: "Tokens a day" });
    const user = userEvent.setup();
    // Past the view's two buttons, the chart is the next stop.
    await user.click(within(chart).getByRole("button", { name: "Chart" }));
    await user.tab();
    await user.tab();
    const line = within(chart).getByRole("slider");
    expect(line).toHaveFocus();
    // The point read is the slider's value, which a screen reader says as it changes.
    const said = () => line.getAttribute("aria-valuetext");
    expect(said()).toBe("Arrow keys read each point");
    await user.keyboard("{ArrowRight}");
    expect(said()).toBe("1 Dec: Researcher 38,000, Triage 27,000");
    expect(line).toHaveAttribute("aria-valuenow", "0");
    await user.keyboard("{ArrowRight}");
    expect(said()).toBe("2 Dec: Researcher 90,000, Triage 31,000");
    expect(line).toHaveAttribute("aria-valuenow", "1");
    await user.keyboard("{End}");
    expect(said()).toMatch(/^3 Dec:/);
    await user.keyboard("{ArrowRight}");
    expect(said()).toMatch(/^3 Dec:/);
    await user.keyboard("{Home}");
    expect(said()).toMatch(/^1 Dec:/);
    await user.keyboard("{ArrowLeft}");
    expect(said()).toMatch(/^1 Dec:/);
    expect(chart.querySelector("[data-guide]")).not.toBeNull();
    await user.keyboard("{Escape}");
    expect(chart.querySelector("[data-guide]")).toBeNull();
    expect(line).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    expect(chart.querySelector("[data-guide]")).not.toBeNull();
    await user.tab();
    expect(said()).toBe("Arrow keys read each point");
    expect(chart.querySelector("[data-guide]")).toBeNull();
  });

  it("starts from the last point when the first key pressed is the left arrow", async () => {
    page({ frames: shown(TOKENS, true) });
    const chart = await screen.findByRole("group", { name: "Tokens a day" });
    const line = within(chart).getByRole("slider");
    fireEvent.keyDown(line, { key: "ArrowLeft" });
    expect(line.getAttribute("aria-valuetext")).toMatch(/^3 Dec:/);
  });

  it("clips a long category on the axis, keeping it whole in its title", async () => {
    const long = "A category name far too long for an axis";
    page({
      frames: shown(
        chartOf({
          kind: "line",
          categories: ["Mon", long],
          series: [{ name: "Runs", values: [1, 2] }],
        }),
        true,
      ),
    });
    const chart = await screen.findByRole("group", { name: "Line chart" });
    const labels = [...chart.querySelectorAll("svg text")].map((t) => t.textContent ?? "");
    const clippedLabel = labels.find((l) => l.startsWith("A category"));
    expect(clippedLabel).toBe(`${long}A category…`);
    const title = chart.querySelector("svg text title");
    expect(title).toHaveTextContent(long);
    expect(labels).toContain("Mon");
  });

  it("folds bars past ten to show all of them", async () => {
    const many = Array.from({ length: 12 }, (_, i) => `Agent ${i + 1}`);
    page({
      frames: shown(
        chartOf({
          kind: "bar",
          categories: many,
          series: [{ name: "Runs", values: many.map((_, i) => i) }],
        }),
        true,
      ),
    });
    const chart = await screen.findByRole("group", { name: "Bar chart" });
    expect(within(chart).getAllByRole("listitem")).toHaveLength(10);
    await userEvent.setup().click(within(chart).getByRole("button", { name: "Show all 12" }));
    expect(within(chart).getAllByRole("listitem")).toHaveLength(12);
    // The button is gone, so focus moves to the bars rather than the page.
    expect(within(chart).queryByRole("button", { name: /Show all/ })).toBeNull();
    expect(within(chart).getAllByRole("listitem")[0]?.closest("[tabindex]")).toHaveFocus();
  });

  it("draws a bar below zero leftward from the baseline", async () => {
    page({
      frames: shown(
        chartOf({
          kind: "bar",
          categories: ["Up", "Down"],
          series: [{ name: "Change", values: [3, -1] }],
        }),
        true,
      ),
    });
    const chart = await screen.findByRole("group", { name: "Bar chart" });
    const [up, down] = within(chart)
      .getAllByRole("listitem")
      .map((r) => r.querySelector<HTMLElement>("[aria-hidden] > span"));
    expect(up?.style.left).toBe("25%");
    expect(up?.style.width).toBe("75%");
    expect(down?.style.left).toBe("0%");
    expect(down?.style.width).toBe("25%");
  });
});
