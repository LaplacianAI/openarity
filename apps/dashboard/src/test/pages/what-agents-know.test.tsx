/** What agents know of someone: the column, the drawer, and what is known of oneself. */
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { brain, pageOf, type Seen, STAMP, showAt, signedIn, TEAM } from "@/test/brain";
import { axeProblems } from "@/test/helpers";

const { Route } = await import("@/routes/ui.people");
const { Route: UiRoute } = await import("@/routes/ui");
await pageOf(Route);
await pageOf(UiRoute);

const told = vi.spyOn(toast, "info");

afterEach(() => {
  told.mockClear();
  vi.unstubAllGlobals();
  setToken(null);
});

const ALL = ["channel:read", "session:read_all", "memory:read", "memory:write"];
const C1 = "11111111-1111-4111-8111-111111111111";
const account = (ref: string | null) => ({
  channel_id: C1,
  channel_name: "Acme Slack",
  provider: "slack",
  sender_ref: ref,
});
const person = (name: string, more: object = {}) => ({
  user_id: `u-${name}`,
  name,
  email: null,
  subject: null,
  role: "member",
  channel_user: true,
  accounts: [account(`U-${name}`)],
  last_spoke_at: null,
  person_id: `p-${name}`,
  bot: false,
  known: { total: 0, latest: "" },
  ...more,
});
const out = { user_id: null, role: null, channel_user: false, accounts: [account(null)] };
const everyone = [
  person("Raj", { known: { total: 3, latest: "Approves payouts" } }),
  person("TaxDesk", { ...out, bot: true, known: { total: 1, latest: "Answers VAT questions" } }),
  person("Tom", out),
  person("Zoe", { channel_user: false, subject: "7f3a", person_id: null, known: null }),
];

const line = (id: string, text: string, about: object = {}, more: object = {}) => ({
  id,
  text,
  valid_until: null,
  ended: false,
  created_at: STAMP,
  about: {
    person: "Raj",
    chat: "#finance",
    channel: "Acme Slack",
    said_by: "Priya",
    learned_by: "Scout",
    learned_in: "s1",
    ...about,
  },
  ...more,
});
const lines = [
  line("m1", "Approves payouts"),
  line("m2", "One message a day", { learned_by: null, learned_in: null }),
  line("m3", "Away", { chat: null }, { ended: true, valid_until: "2026-01-02" }),
];
const chat = (id: string, name: string, wrote: string | null, more: object = {}) => ({
  person_id: id,
  name: "Raj",
  bot: false,
  left: false,
  last_wrote_at: wrote,
  chat: name,
  channel_id: C1,
  channel: "Acme Slack",
  ...more,
});

function open(actions = ALL, more: object = {}, shell = false, search = "") {
  const seen = brain({
    ...signedIn(actions),
    "GET /teams/{id}/senders/pending": { body: { items: [] } },
    "GET /teams/{id}/channels": { body: { items: [] } },
    "GET /teams/{id}/people": { body: { items: everyone } },
    "GET /teams/{id}/memories": (s: Seen) => ({
      body: { items: s.path.includes("about=p-Raj") ? lines : [] },
    }),
    "GET /teams/{id}/chats/people": {
      body: {
        items: [
          chat("in-sales", "#sales", "2026-01-01T00:00:00Z"),
          chat("in-old", "#old", null, { left: true }),
          chat("in-finance", "#finance", "2026-02-01T00:00:00Z"),
        ],
      },
    },
    ...more,
  });
  if (shell) showAt("/ui", [["/ui", UiRoute]]);
  else showAt(`/ui/people${search}`, [["/ui/people", Route]]);
  return seen;
}

/** The drawer about someone, opened from their row. */
async function about(name: string) {
  await userEvent.click(
    await screen.findByRole("button", { name: new RegExp(`^What agents know about ${name}`) }),
  );
  return screen.findByRole("dialog", { name: `What agents know about ${name}` });
}

const sent = (seen: Seen[], method: string) =>
  seen
    .filter((s) => s.method === method)
    .map((s) => ({ path: s.path, body: s.body ? JSON.parse(s.body as string) : undefined }));

describe("the People page, for a reader of every conversation", () => {
  it("lists bots and people not let in, with what agents know of each", async () => {
    open();
    const table = await screen.findByRole("table", { name: "The team's people" });
    const [raj, tax, tom, zoe] = within(table).getAllByRole("row").slice(1) as HTMLElement[];
    expect(raj).toHaveTextContent("Approves payoutsand 2 more");
    expect(within(tax as HTMLElement).getByText("bot")).toBeInTheDocument();
    expect(tax).toHaveTextContent("Not let in");
    expect(tax).not.toHaveTextContent("more");
    expect(tom).toHaveTextContent("Not let innoneAcme SlackNothing yet");
    // One in no chat has nothing to open; with no email, their sign-in id tells who they are.
    expect(zoe).toHaveTextContent("7f3a");
    expect(zoe).toHaveTextContent("In no chat");
    expect(within(zoe as HTMLElement).queryByRole("button")).toBeNull();
  });

  it("narrows to bots", async () => {
    const seen = open();
    await userEvent.click(await screen.findByRole("button", { name: "Bots" }));
    await waitFor(() => expect(seen.some((s) => s.path.includes("kind=bot"))).toBe(true));
  });

  it("says when no bot is there, and when none matches, not that nobody does", async () => {
    const none = { "GET /teams/{id}/people": { body: { items: [] } } };
    open(ALL, none, false, "?kind=bot");
    expect(await screen.findByText("No bots")).toBeInTheDocument();
    expect(screen.getByText(/once it is in one of the team's chats/)).toBeInTheDocument();
    cleanup();
    open(ALL, none, false, "?kind=bot&q=tax");
    expect(await screen.findByText(/No bot here has that name/)).toBeInTheDocument();
  });

  it("opens a link to the bots as everyone for someone not told of them", async () => {
    const seen = open(["channel:read"], {}, false, "?kind=bot");
    await screen.findByRole("table", { name: "The team's people" });
    expect(seen.some((s) => s.path.includes("/people"))).toBe(true);
    expect(seen.some((s) => s.path.includes("kind="))).toBe(false);
    expect(screen.getByRole("button", { name: "Everyone" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  it.each([
    ["every conversation", ["channel:read", "memory:read"], false],
    ["what agents remember", ["channel:read", "session:read_all"], true],
  ])("shows no column to someone who may not read %s", async (_, actions, bots) => {
    open(actions);
    await screen.findByRole("table", { name: "The team's people" });
    expect(screen.queryByRole("columnheader", { name: "What agents know" })).toBeNull();
    expect(screen.queryByRole("button", { name: /know about Raj/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Bots" }) !== null).toBe(bots);
  });
});

describe("what agents know of someone", () => {
  it("says whose word each line is, where it is used and until when", async () => {
    open();
    const sheet = await about("Raj");
    const [learned, written, ended] = await within(sheet).findAllByRole("listitem");
    expect(learned).toHaveTextContent(/Scout, from what Priya said · #finance, /);
    expect(within(learned as HTMLElement).getByRole("link")).toHaveAttribute(
      "href",
      "/ui/sessions/s1",
    );
    expect(written).toHaveTextContent(/Written by Priya for #finance, .*Agents do not change it/);
    expect(within(written as HTMLElement).queryByRole("link")).toBeNull();
    expect(ended).toHaveTextContent(/a chat in Acme Slack, .* · Ended .*, no longer used/);
    expect(await axeProblems()).toEqual([]);
  });

  it("changes a line, and says it when the brain refuses the words", async () => {
    let refuse = true;
    const seen = open(ALL, {
      "PATCH /teams/{id}/memories/{mid}": () =>
        refuse ? { status: 400, text: "it holds a phone number" } : { body: {} },
    });
    const sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Edit: Approves payouts" }),
    );
    const box = within(sheet).getByRole("textbox", { name: "What agents know" });
    expect(box).toHaveFocus();
    expect(within(sheet).getByRole("button", { name: "Save" })).toBeDisabled();
    await userEvent.type(box, " over 5,000");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent("It holds a phone number.");
    refuse = false;
    await userEvent.type(box, " €");
    expect(within(sheet).queryByRole("alert")).toBeNull();
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(within(sheet).queryByRole("textbox")).toBeNull());
    const last = sent(seen, "PATCH").at(-1);
    expect(last?.path).toBe(`/teams/${TEAM}/memories/m1`);
    expect(last?.body).toEqual({ text: "Approves payouts over 5,000 €" });
  });

  it("leaves what is being written on Escape, and the drawer on the next", async () => {
    open();
    const sheet = await about("Raj");
    const edit = { name: "Edit: Approves payouts" };
    await userEvent.click(await within(sheet).findByRole("button", edit));
    await userEvent.keyboard("{Escape}");
    expect(within(sheet).queryByRole("textbox")).toBeNull();
    expect(within(sheet).getByRole("button", edit)).toHaveFocus();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("counts a line that is nearly too long, and saves none that is", async () => {
    open();
    const sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Edit: Approves payouts" }),
    );
    const box = within(sheet).getByRole("textbox");
    await userEvent.clear(box);
    await userEvent.click(box);
    await userEvent.paste("x".repeat(201));
    expect(within(sheet).getByText("201 of 200")).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("forgets a line where it stands, with a way back", async () => {
    let now = lines;
    const seen = open(ALL, {
      "GET /teams/{id}/memories": () => ({ body: { items: now } }),
      "DELETE /teams/{id}/memories/{mid}": () => {
        now = lines.slice(1);
        return { status: 204 };
      },
      "POST /teams/{id}/memories/{mid}/restore": () => {
        now = lines;
        return { body: {} };
      },
    });
    const sheet = await about("Raj");
    const forget = { name: "Forget: Approves payouts" };
    await userEvent.click(await within(sheet).findByRole("button", forget));
    const undo = await within(sheet).findByRole("button", { name: "Undo" });
    expect(undo).toHaveFocus();
    expect(within(sheet).getByText(/^Forgotten\. Agents no longer see it/)).toBeInTheDocument();
    expect(within(sheet).queryByText("Approves payouts")).toBeNull();
    await userEvent.click(undo);
    await waitFor(() => expect(within(sheet).getByRole("button", forget)).toHaveFocus());
    expect(sent(seen, "DELETE")[0]?.path).toBe(`/teams/${TEAM}/memories/m1`);
    expect(sent(seen, "POST")[0]?.path).toBe(`/teams/${TEAM}/memories/m1/restore`);
  });

  it("asks before forgetting a line that ended, which has no way back", async () => {
    let now = lines;
    const seen = open(ALL, {
      "GET /teams/{id}/memories": () => ({ body: { items: now } }),
      "DELETE /teams/{id}/memories/{mid}": () => {
        now = lines.slice(0, 2);
        return { status: 204 };
      },
    });
    const sheet = await about("Raj");
    await userEvent.click(await within(sheet).findByRole("button", { name: "Forget: Away" }));
    expect(sent(seen, "DELETE")).toHaveLength(0);
    expect(within(sheet).getByText(/It has ended, so there is no Undo/)).toBeInTheDocument();
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget" }));
    expect(await within(sheet).findByText("Forgotten.")).toBeInTheDocument();
    expect(sent(seen, "DELETE")[0]?.path).toBe(`/teams/${TEAM}/memories/m3`);
    expect(within(sheet).queryByRole("button", { name: "Undo" })).toBeNull();
  });

  // Any change to one has them all read again, without those forgotten.
  it("keeps a forgotten line and its way back while others change", async () => {
    let now = lines;
    const seen = open(ALL, {
      "GET /teams/{id}/memories": () => ({ body: { items: now } }),
      "PATCH /teams/{id}/memories/{mid}": () => {
        now = [line("m4", "Two a day"), ...now.filter((l) => l.id !== "m2")];
        return { body: {} };
      },
      "DELETE /teams/{id}/memories/{mid}": (s: Seen) => {
        now = now.filter((l) => !s.path.endsWith(l.id));
        return { status: 204 };
      },
      "POST /teams/{id}/memories/{mid}/restore": () => {
        now = [...now, line("m1", "Approves payouts")];
        return { body: {} };
      },
    });
    const sheet = await about("Raj");
    // Forgotten while another is being written, which goes on.
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Edit: One message a day" }),
    );
    await userEvent.type(within(sheet).getByRole("textbox"), ", two");
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget: Approves payouts" }));
    await within(sheet).findByRole("button", { name: "Undo" });
    expect(within(sheet).getByRole("textbox")).toHaveValue("One message a day, two");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    await within(sheet).findByText("Two a day");
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget: Away" }));
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget" }));
    await within(sheet).findByText("Forgotten.");

    await userEvent.click(within(sheet).getByRole("button", { name: "Undo" }));
    await waitFor(() =>
      expect(within(sheet).getByRole("button", { name: "Forget: Approves payouts" })).toHaveFocus(),
    );
    expect(sent(seen, "POST")[0]?.path).toBe(`/teams/${TEAM}/memories/m1/restore`);
    expect(within(sheet).getAllByText("Approves payouts")).toHaveLength(1);
  });

  it.each([404, 409])("reads them again when the line is gone already (%i)", async (status) => {
    let now = lines;
    open(ALL, {
      "GET /teams/{id}/memories": () => ({ body: { items: now } }),
      "DELETE /teams/{id}/memories/{mid}": () => {
        now = [line("m9", "Approves nothing"), ...lines.slice(1)];
        return { status, text: "memory not found" };
      },
    });
    const sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Forget: Approves payouts" }),
    );
    expect(await within(sheet).findByText("Approves nothing")).toBeInTheDocument();
    expect(within(sheet).queryByText("Approves payouts")).toBeNull();
    expect(within(sheet).queryByRole("alert")).toBeNull();
  });

  it("says why any other failure left the line there", async () => {
    open(ALL, { "DELETE /teams/{id}/memories/{mid}": { status: 500, text: "try again" } });
    const sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Forget: Approves payouts" }),
    );
    expect(await within(sheet).findByRole("alert")).toHaveTextContent("Try again.");
    expect(within(sheet).getByText("Approves payouts")).toBeInTheDocument();
  });

  it("shows a line again that someone else brought back", async () => {
    let now = lines;
    open(ALL, {
      "GET /teams/{id}/memories": () => ({ body: { items: now } }),
      "DELETE /teams/{id}/memories/{mid}": () => {
        now = lines.slice(1);
        return { status: 204 };
      },
      "PATCH /teams/{id}/memories/{mid}": () => {
        now = lines;
        return { body: {} };
      },
    });
    const sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Forget: Approves payouts" }),
    );
    await within(sheet).findByRole("button", { name: "Undo" });
    // Restored elsewhere, and the list read again for a change to another line.
    await userEvent.click(within(sheet).getByRole("button", { name: "Edit: One message a day" }));
    await userEvent.type(within(sheet).getByRole("textbox"), ", two");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    expect(await within(sheet).findByText("Approves payouts")).toBeInTheDocument();
    expect(within(sheet).queryByText(/Forgotten/)).toBeNull();
    // It changed unasked, so it is said; the writing just saved keeps its focus.
    expect(within(sheet).getByText("Brought back since: Approves payouts")).toBeInTheDocument();
    expect(
      within(sheet).getByRole("button", { name: "Forget: Approves payouts" }),
    ).not.toHaveFocus();
  });

  it.each([
    ["has the focus", false],
    ["has lost it to something being written", true],
  ])("shows a line brought back while its Undo %s", async (_, writing) => {
    let go = () => {};
    let gone = false;
    open(ALL, {
      "GET /teams/{id}/memories": async () => {
        if (gone) await new Promise<void>((done) => (go = done));
        return { body: { items: lines } };
      },
      "DELETE /teams/{id}/memories/{mid}": () => {
        gone = true;
        return { status: 204 };
      },
    });
    const sheet = await about("Raj");
    const forget = { name: "Forget: Approves payouts" };
    await userEvent.click(await within(sheet).findByRole("button", forget));
    expect(await within(sheet).findByRole("button", { name: "Undo" })).toHaveFocus();
    if (writing) {
      await userEvent.click(within(sheet).getByRole("button", { name: "Edit: One message a day" }));
    }
    go();
    const back = await within(sheet).findByRole("button", forget);
    // The line takes over the focus of an Undo no longer there, and no other's.
    expect(writing ? within(sheet).getByRole("textbox") : back).toHaveFocus();
  });

  describe("with more to load", () => {
    const more = { body: { items: [line("m9", "From page two")] } };

    /** Forgets the first line of a first page whose next read is the test's. */
    async function forgetFirst(reread: () => Promise<{ status?: number; body?: unknown }>) {
      let gone = false;
      open(ALL, {
        "GET /teams/{id}/memories": (s: Seen) => {
          if (s.path.includes("cursor=")) return more;
          return gone ? reread() : { body: { items: lines, next_cursor: "two" } };
        },
        "DELETE /teams/{id}/memories/{mid}": () => {
          gone = true;
          return { status: 204 };
        },
      });
      const sheet = await about("Raj");
      await userEvent.click(
        await within(sheet).findByRole("button", { name: "Forget: Approves payouts" }),
      );
      await within(sheet).findByRole("button", { name: "Undo" });
      return sheet;
    }

    it.each([
      ["is still being read again", () => new Promise<never>(() => {})],
      ["could not be read again", async () => ({ status: 500, body: "down" })],
    ])("does not show a forgotten line as back while the list %s", async (_, reread) => {
      const sheet = await forgetFirst(reread);
      await userEvent.click(within(sheet).getByRole("button", { name: /Load more/ }));
      expect(await within(sheet).findByText("From page two")).toBeInTheDocument();
      expect(within(sheet).getByRole("button", { name: "Undo" })).toBeInTheDocument();
      expect(within(sheet).queryByText("Approves payouts")).toBeNull();
      // Nor does it move: these were all written at once, so the order is by id.
      const rows = within(sheet).getAllByRole("listitem");
      expect(
        rows.map((r) => /Forgotten|page two|a day|Away/.exec(r.textContent ?? "")?.[0]),
      ).toEqual(["page two", "Away", "a day", "Forgotten"]);
    });
  });

  describe("when an answer comes after something else was begun", () => {
    /** Holds every request of one kind until it is let go. */
    function held(route: string, reply: object) {
      let go = () => {};
      let asked = 0;
      let now = lines;
      open(ALL, {
        "GET /teams/{id}/memories": () => ({ body: { items: now } }),
        "GET /teams/{id}/chats/people": { body: { items: [chat("in-f", "#finance", null)] } },
        [route]: async (s: Seen) => {
          asked += 1;
          await new Promise<void>((done) => (go = done));
          if (s.method === "DELETE") now = now.filter((l) => !s.path.endsWith(l.id));
          return reply;
        },
      });
      return { go: () => go(), asked: () => asked };
    }
    const press = async (sheet: HTMLElement, name: string) =>
      userEvent.click(await within(sheet).findByRole("button", { name }));
    const box = (sheet: HTMLElement) => within(sheet).findByRole("textbox");

    it("keeps another line's draft, though forgetting was left with Keep it", async () => {
      const d = held("DELETE /teams/{id}/memories/{mid}", { status: 204 });
      const sheet = await about("Raj");
      await press(sheet, "Forget: Away");
      await press(sheet, "Forget");
      await press(sheet, "Keep it");
      await press(sheet, "Edit: Approves payouts");
      await userEvent.type(await box(sheet), " daily");
      d.go();
      await waitFor(() => expect(within(sheet).queryByText("Away")).toBeNull());
      expect(await box(sheet)).toHaveValue("Approves payouts daily");
    });

    it("leaves off editing the line that is forgotten", async () => {
      const d = held("DELETE /teams/{id}/memories/{mid}", { status: 204 });
      const sheet = await about("Raj");
      await press(sheet, "Forget: Approves payouts");
      await press(sheet, "Edit: Approves payouts");
      await box(sheet);
      d.go();
      await within(sheet).findByRole("button", { name: "Undo" });
      expect(told).not.toHaveBeenCalled();
      // Nothing is being written any more: Escape closes the drawer at once.
      await userEvent.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    });

    /** Saves a line with the answer held; the brain lists what was saved under a new id. */
    async function saveLate() {
      let go = () => {};
      let now = lines;
      const seen = open(ALL, {
        "GET /teams/{id}/memories": () => ({ body: { items: now } }),
        "PATCH /teams/{id}/memories/{mid}": async (s: Seen) => {
          if (s.path.endsWith("m1")) await new Promise<void>((done) => (go = done));
          const { text } = JSON.parse(s.body as string);
          now = [line("m1b", text), ...lines.slice(1)];
          return { body: now[0] };
        },
      });
      const sheet = await about("Raj");
      await press(sheet, "Edit: Approves payouts");
      await userEvent.type(await box(sheet), " daily");
      await press(sheet, "Save");
      await waitFor(() => expect(sent(seen, "PATCH")).toHaveLength(1));
      await press(sheet, "Cancel");
      await press(sheet, "Edit: Approves payouts");
      const reads = () => sent(seen, "GET").filter((r) => r.path.includes("about=p-Raj")).length;
      const before = reads();
      const land = async () => {
        go();
        await waitFor(() => expect(reads()).toBeGreaterThan(before));
        await new Promise((done) => setTimeout(done, 50));
      };
      return { sheet, seen, land };
    }

    it("keeps a draft of the same line begun after the one saved, and saves it", async () => {
      const { sheet, seen, land } = await saveLate();
      await userEvent.type(await box(sheet), " weekly");
      await land();
      expect(await box(sheet)).toHaveValue("Approves payouts weekly");
      expect(await box(sheet)).toHaveFocus();
      await press(sheet, "Save");
      // Of the line as it is now: the one first opened has been replaced.
      expect(await within(sheet).findByText("Approves payouts weekly")).toBeInTheDocument();
      expect(sent(seen, "PATCH")[1]?.path).toMatch(/m1b$/);
      await userEvent.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    });

    // The line a second save is of is another once the first has landed.
    it("saves nothing more of a line while a save of it is on its way", async () => {
      const { sheet, seen, land } = await saveLate();
      await userEvent.type(await box(sheet), " weekly");
      const save = () => within(sheet).getByRole("button", { name: /Save/ });
      expect(save()).toBeDisabled();
      fireEvent.submit(save().closest("form") as HTMLFormElement);
      await land();
      await waitFor(() => expect(save()).toBeEnabled());
      expect(sent(seen, "PATCH")).toHaveLength(1);
    });

    it("saves the line as it is now, though the list does not show it yet", async () => {
      const seen = open(ALL, {
        "GET /teams/{id}/memories": () =>
          sent(seen, "PATCH").length > 0
            ? new Promise<never>(() => {})
            : { body: { items: lines } },
        "PATCH /teams/{id}/memories/{mid}": (s: Seen) => ({
          body: line(s.path.endsWith("m1") ? "m1b" : "m1c", JSON.parse(s.body as string).text),
        }),
      });
      const sheet = await about("Raj");
      for (const more of [" daily", " weekly"]) {
        await press(sheet, "Edit: Approves payouts");
        await userEvent.type(await box(sheet), more);
        await press(sheet, "Save");
        await waitFor(() => expect(within(sheet).queryByRole("textbox")).toBeNull());
      }
      expect(sent(seen, "PATCH").map((p) => p.path.split("/").pop())).toEqual(["m1", "m1b"]);
    });

    it("keeps the draft when the list shows a save before it has answered", async () => {
      let go = () => {};
      let now = lines;
      const seen = open(ALL, {
        "GET /teams/{id}/memories": () => ({ body: { items: now } }),
        "PATCH /teams/{id}/memories/{mid}": async () => {
          now = [line("m1b", "Approves payouts daily"), ...lines.slice(1)];
          await new Promise<void>((done) => (go = done));
          return { body: now[0] };
        },
        "DELETE /teams/{id}/memories/{mid}": () => {
          now = now.filter((l) => l.id !== "m2");
          return { status: 204 };
        },
      });
      const sheet = await about("Raj");
      await press(sheet, "Edit: Approves payouts");
      await userEvent.type(await box(sheet), " daily");
      await press(sheet, "Save");
      await waitFor(() => expect(sent(seen, "PATCH")).toHaveLength(1));
      await press(sheet, "Cancel");
      await press(sheet, "Edit: Approves payouts");
      await userEvent.type(await box(sheet), " weekly");
      // Another line forgotten has the list read again before the save answers.
      await press(sheet, "Forget: One message a day");
      await waitFor(() =>
        expect(within(sheet).queryByRole("button", { name: "Undo" })).toBeInTheDocument(),
      );
      const reads = () => sent(seen, "GET").filter((r) => r.path.includes("about=p-Raj")).length;
      await waitFor(() => expect(reads()).toBeGreaterThan(1));
      await new Promise((done) => setTimeout(done, 50));
      expect(await box(sheet)).toHaveValue("Approves payouts weekly");
      // It is this line that was saved: not shown beside it, to be changed as another.
      expect(within(sheet).queryByText("Approves payouts daily")).toBeNull();
      expect(within(sheet).getByText(/last change is still being saved/)).toBeInTheDocument();
      const says = () =>
        within(sheet)
          .getAllByRole("status")
          .map((x) => x.textContent);
      expect(says()).not.toContain("The earlier save has finished.");
      go();
      await waitFor(() =>
        expect(within(sheet).queryByText(/last change is still being saved/)).toBeNull(),
      );
      expect(says()).toContain("The earlier save has finished.");
      expect(await box(sheet)).toHaveValue("Approves payouts weekly");
      expect(told).not.toHaveBeenCalled();
      await press(sheet, "Save");
      await waitFor(() => expect(sent(seen, "PATCH")).toHaveLength(2));
      expect(sent(seen, "PATCH")[1]?.path).toMatch(/m1b$/);
    });

    it("leaves the focus where the reader put it when a line is forgotten late", async () => {
      const d = held("DELETE /teams/{id}/memories/{mid}", { status: 204 });
      const sheet = await about("Raj");
      await press(sheet, "Forget: Approves payouts");
      await press(sheet, "Edit: Away");
      await box(sheet);
      await press(sheet, "Cancel");
      const edit = within(sheet).getByRole("button", { name: "Edit: Away" });
      expect(edit).toHaveFocus();
      d.go();
      await within(sheet).findByRole("button", { name: "Undo" });
      expect(edit).toHaveFocus();
    });

    it("shows what was saved in the same line opened again and not yet changed", async () => {
      const { sheet, land } = await saveLate();
      await land();
      expect(await box(sheet)).toHaveValue("Approves payouts daily");
      expect(within(sheet).getByRole("button", { name: "Save" })).toBeDisabled();
    });

    it("says so when the line being changed is gone, and lets the drawer close", async () => {
      let now = lines;
      open(ALL, {
        "GET /teams/{id}/memories": () => ({ body: { items: now } }),
        "DELETE /teams/{id}/memories/{mid}": () => {
          // Someone else changed the first line by now.
          now = [line("m1b", "Approves nothing"), ...lines.slice(2)];
          return { status: 204 };
        },
      });
      const sheet = await about("Raj");
      await press(sheet, "Edit: Approves payouts");
      await press(sheet, "Forget: One message a day");
      expect(await within(sheet).findByText("Approves nothing")).toBeInTheDocument();
      expect(told).toHaveBeenCalledWith(expect.stringMatching(/changed or gone/));
      await userEvent.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    });

    it("leaves the focus where someone is writing when a line is forgotten late", async () => {
      const d = held("DELETE /teams/{id}/memories/{mid}", { status: 204 });
      const sheet = await about("Raj");
      await press(sheet, "Forget: Approves payouts");
      await press(sheet, "Edit: One message a day");
      await userEvent.type(await box(sheet), ", two");
      d.go();
      await within(sheet).findByRole("button", { name: "Undo" });
      expect(await box(sheet)).toHaveFocus();
    });

    it("leaves the focus where someone is writing when a line is brought back late", async () => {
      let go = () => {};
      let now = lines;
      open(ALL, {
        "GET /teams/{id}/memories": () => ({ body: { items: now } }),
        "DELETE /teams/{id}/memories/{mid}": () => {
          now = lines.filter((l) => l.id !== "m2");
          return { status: 204 };
        },
        "POST /teams/{id}/memories/{mid}/restore": async () => {
          await new Promise<void>((done) => (go = done));
          now = lines;
          return { body: {} };
        },
      });
      const sheet = await about("Raj");
      await press(sheet, "Forget: One message a day");
      await press(sheet, "Undo");
      await press(sheet, "Edit: Away");
      await userEvent.type(await box(sheet), ", again");
      go();
      await within(sheet).findByRole("button", { name: "Forget: One message a day" });
      expect(await box(sheet)).toHaveFocus();
    });

    it("gives the focus to the line opened while one below it was being changed", async () => {
      open();
      const sheet = await about("Raj");
      await press(sheet, "Edit: Away");
      await press(sheet, "Edit: Approves payouts");
      expect(await box(sheet)).toHaveFocus();
    });

    it("gives the focus to the line opened while something was being added", async () => {
      open();
      const sheet = await about("Raj");
      await press(sheet, "Add something");
      await box(sheet);
      await press(sheet, "Edit: Approves payouts");
      expect(await box(sheet)).toHaveFocus();
    });

    it("keeps something new begun after the one added", async () => {
      const d = held("POST /teams/{id}/memories", { status: 201, body: {} });
      const sheet = await about("Raj");
      await press(sheet, "Add something");
      await userEvent.type(await box(sheet), "Back in May");
      await press(sheet, "Save");
      await waitFor(() => expect(d.asked()).toBe(1));
      await press(sheet, "Cancel");
      await press(sheet, "Add something");
      await userEvent.type(await box(sheet), "Runs payroll");
      d.go();
      await new Promise((done) => setTimeout(done, 50));
      expect(await box(sheet)).toHaveValue("Runs payroll");
    });
  });

  it("keeps what is being written when a line asked about is forgotten late", async () => {
    let go = () => {};
    let now = lines;
    open(ALL, {
      "GET /teams/{id}/memories": () => ({ body: { items: now } }),
      "DELETE /teams/{id}/memories/{mid}": async () => {
        await new Promise<void>((done) => (go = done));
        now = lines.slice(0, 2);
        return { status: 204 };
      },
    });
    const sheet = await about("Raj");
    await userEvent.click(await within(sheet).findByRole("button", { name: "Forget: Away" }));
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget" }));
    await userEvent.click(within(sheet).getByRole("button", { name: "Edit: Approves payouts" }));
    await userEvent.type(within(sheet).getByRole("textbox"), " daily");
    go();
    expect(await within(sheet).findByText("Forgotten.")).toBeInTheDocument();
    expect(within(sheet).getByRole("textbox")).toHaveValue("Approves payouts daily");
  });

  it("does not show a line forgotten before when opened again", async () => {
    let answer: () => Promise<void> = async () => {};
    let reads = 0;
    open(ALL, {
      "DELETE /teams/{id}/memories/{mid}": { status: 204 },
      "GET /teams/{id}/memories": async () => {
        reads += 1;
        const items = reads > 1 ? lines.slice(1) : lines;
        await answer();
        return { body: { items } };
      },
    });
    let sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Forget: Approves payouts" }),
    );
    await within(sheet).findByRole("button", { name: "Undo" });
    await waitFor(() => expect(reads).toBe(2));
    let go = () => {};
    answer = () => new Promise((done) => (go = done));
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    sheet = await about("Raj");
    await waitFor(() => expect(reads).toBe(3));
    expect(within(sheet).queryByText("Approves payouts")).toBeNull();
    go();
    expect(await within(sheet).findByText("One message a day")).toBeInTheDocument();
  });

  it("keeps what is being written when the page beside it is pressed", async () => {
    open();
    const sheet = await about("Raj");
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Edit: Approves payouts" }),
    );
    await userEvent.type(within(sheet).getByRole("textbox"), " daily");
    const overlay = document.querySelector('[data-slot="sheet-overlay"]') as HTMLElement;
    await userEvent.click(overlay);
    expect(within(sheet).getByRole("textbox")).toHaveValue("Approves payouts daily");
    await userEvent.click(within(sheet).getByRole("button", { name: "Cancel" }));
    await userEvent.click(overlay);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("offers no change without memory:write", async () => {
    open(ALL.filter((a) => a !== "memory:write"));
    const sheet = await about("Raj");
    await within(sheet).findByText("Approves payouts");
    expect(within(sheet).queryByRole("button", { name: /Edit|Forget|Add/ })).toBeNull();
  });
});

describe("adding something about someone", () => {
  it("waits for a chat to be chosen when they are in several", async () => {
    const seen = open(ALL, { "POST /teams/{id}/memories": { status: 201, body: {} } });
    const sheet = await about("Raj");
    await userEvent.click(within(sheet).getByRole("button", { name: "Add something" }));
    await userEvent.type(
      await within(sheet).findByRole("textbox", {
        name: "What Raj does, or how to work with them",
      }),
      "Back on 4 January",
    );
    const save = within(sheet).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    const where = within(sheet).getByRole("combobox", { name: "Where agents may use it" });
    where.focus();
    await userEvent.keyboard("{ArrowDown}");
    // Where they wrote last comes first, and a chat they left is not offered.
    const names = (await screen.findAllByRole("option")).map((o) => o.textContent);
    expect(names.map((n) => n?.replace(/spoke.*/, ""))).toEqual(["#finance", "#sales"]);
    await userEvent.keyboard("{ArrowDown}{Enter}");
    await waitFor(() => expect(where).toHaveTextContent("#sales"));
    await userEvent.click(save);
    await waitFor(() =>
      expect(sent(seen, "POST")[0]?.body).toEqual({
        scope: "about",
        person_id: "in-sales",
        text: "Back on 4 January",
      }),
    );
    await waitFor(() =>
      expect(within(sheet).getByRole("button", { name: "Add something" })).toHaveFocus(),
    );
  });

  it("asks nothing of someone in one chat, and says which", async () => {
    const seen = open(ALL, {
      "GET /teams/{id}/chats/people": { body: { items: [chat("tom-1", "#finance", null)] } },
      "POST /teams/{id}/memories": { status: 201, body: {} },
    });
    const sheet = await about("Tom");
    expect(await within(sheet).findByText("Nothing yet")).toBeInTheDocument();
    await userEvent.click(within(sheet).getByRole("button", { name: "Add something" }));
    expect(
      await within(sheet).findByText(/Agents use it only in #finance, where Tom is/),
    ).toBeInTheDocument();
    expect(within(sheet).queryByRole("combobox")).toBeNull();
    await userEvent.type(within(sheet).getByRole("textbox"), "Keeps the books");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent(seen, "POST")[0]?.body).toMatchObject({ person_id: "tom-1" }));
  });

  it("says so when they have left every chat", async () => {
    open(ALL, {
      "GET /teams/{id}/chats/people": {
        body: { items: [chat("x", "#old", null, { left: true })] },
      },
    });
    const sheet = await about("Raj");
    await userEvent.click(within(sheet).getByRole("button", { name: "Add something" }));
    expect(await within(sheet).findByText(/none of the team's chats now/)).toBeInTheDocument();
    expect(within(sheet).queryByRole("textbox")).toBeNull();
  });
});

describe("what agents know of you", () => {
  it.each([
    ["the account menu", true],
    ["More, on a phone", false],
  ])("is yours to see and forget for good, with no permission at all, from %s", async (_, wide) => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: wide,
      media: query,
      addEventListener() {},
      removeEventListener() {},
    }));
    let mine = lines.slice(0, 1).map((l) => ({ ...l, about: { ...l.about, learned_in: null } }));
    const seen = open(
      [],
      {
        "GET /teams/{id}/me/memories": () => ({ body: { items: mine } }),
        "DELETE /teams/{id}/me/memories/{mid}": () => {
          mine = [];
          return { status: 204 };
        },
      },
      true,
    );
    const opener = await screen.findByRole("button", { name: wide ? "me" : "More" });
    await userEvent.click(opener);
    await userEvent.click(
      await screen.findByRole(wide ? "menuitem" : "button", { name: "What agents know about you" }),
    );
    const sheet = await screen.findByRole("dialog", { name: "What agents know about you" });
    await within(sheet).findByText("Approves payouts");
    // The conversation may not be theirs to open, and nothing else is theirs to change.
    expect(within(sheet).queryByRole("link")).toBeNull();
    expect(within(sheet).queryByRole("button", { name: /Edit|Add/ })).toBeNull();

    const forget = { name: "Forget: Approves payouts" };
    await userEvent.click(within(sheet).getByRole("button", forget));
    expect(sent(seen, "DELETE")).toHaveLength(0);
    expect(within(sheet).getByRole("button", { name: "Keep it" })).toHaveFocus();
    await userEvent.click(within(sheet).getByRole("button", { name: "Keep it" }));
    expect(within(sheet).getByRole("button", forget)).toHaveFocus();

    await userEvent.click(within(sheet).getByRole("button", forget));
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget" }));
    expect(await within(sheet).findByText("Nothing yet")).toBeInTheDocument();
    expect(sent(seen, "DELETE")[0]?.path).toBe(`/teams/${TEAM}/me/memories/m1`);
    expect(seen.some((s) => s.path.includes("/me/memories?scope=about"))).toBe(true);
    expect(seen.some((s) => s.path.startsWith(`/teams/${TEAM}/memories`))).toBe(false);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(opener).toHaveFocus());
  });

  it("keeps the way to more when those loaded are all forgotten", async () => {
    let left = lines.slice(0, 1);
    open(
      [],
      {
        "GET /teams/{id}/me/memories": (s: Seen) => {
          if (s.path.includes("cursor=")) return { body: { items: [line("m9", "From page two")] } };
          return left.length > 0
            ? { body: { items: left, next_cursor: "two" } }
            : { status: 500, text: "down" };
        },
        "DELETE /teams/{id}/me/memories/{mid}": () => {
          left = [];
          return { status: 204 };
        },
      },
      true,
    );
    await userEvent.click(await screen.findByRole("button", { name: "More" }));
    await userEvent.click(
      await screen.findByRole("button", { name: "What agents know about you" }),
    );
    const sheet = await screen.findByRole("dialog", { name: "What agents know about you" });
    await userEvent.click(
      await within(sheet).findByRole("button", { name: "Forget: Approves payouts" }),
    );
    await userEvent.click(within(sheet).getByRole("button", { name: "Forget" }));
    await waitFor(() => expect(within(sheet).queryByText("Approves payouts")).toBeNull());
    expect(within(sheet).queryByText("Nothing yet")).toBeNull();
    await userEvent.click(within(sheet).getByRole("button", { name: /Load more/ }));
    expect(await within(sheet).findByText("From page two")).toBeInTheDocument();
    expect(told).not.toHaveBeenCalled();
  });
});
