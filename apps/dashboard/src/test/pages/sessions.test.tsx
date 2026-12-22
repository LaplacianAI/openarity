import { QueryClient } from "@tanstack/react-query";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { triggerKeys } from "@/api/scheduled";
import { setToken } from "@/api/token";
import {
  brain,
  chunks,
  feed,
  holdUploads,
  pageOf,
  type Seen,
  STAMP,
  showAt,
  TEAM,
  team,
} from "@/test/brain";
import { stubScroll } from "@/test/helpers";

const { Route: ListRoute, sessionsFinding } = await import("@/routes/ui.sessions.index");
const { Route: PageRoute } = await import("@/routes/ui.sessions.$sessionId");
await pageOf(ListRoute);
await pageOf(PageRoute);

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.sessionStorage.clear();
  setToken(null);
});

const SID = "5e55a0b1-0000-4000-8000-000000000001";
const PAGE = `/ui/sessions/${SID}`;
const session = {
  id: SID,
  channel_id: "c1",
  provider_ref: "ticket-42",
  kind: "group",
  status: "active",
  started_at: STAMP,
  last_message_at: STAMP,
};

/** The session as the list returns it: with what a row needs to be read. */
const listedSession = {
  ...session,
  channel_name: "support",
  participant: "asha@team.test",
  last_message: "Can someone look at the <b>billing</b> export?",
  latest_run_status: "failed",
};

function at(path: string, strict = false, client?: QueryClient) {
  return showAt(
    path,
    [
      ["/ui/sessions/", ListRoute],
      ["/ui/sessions/$sessionId", PageRoute],
    ],
    strict,
    client,
  );
}

const SESSION = `GET /teams/{id}/sessions/{sid}`;
/** The session's own stream: what was said, and what its runs did. */
const CONVO = `GET /teams/{id}/sessions/{sid}/events`;
const ATTACHMENTS = `GET /teams/{id}/sessions/{sid}/attachments`;
const RUNS = `GET /teams/{id}/sessions/{sid}/runs`;
const RUN = `GET /teams/{id}/runs/{rid}`;
const EVENTS = `GET /teams/{id}/runs/{rid}/events`;

function listed(extra: Parameters<typeof brain>[0]) {
  return brain({
    ...team([]),
    "GET /teams/{id}/sessions": { body: { items: [listedSession] } },
    "GET /teams/{id}/channels": {
      body: { items: [{ id: "c1", name: "support", provider: "slack" }] },
    },
    "GET /teams/{id}/summary": {
      body: {
        runs_24h: { queued: 0, running: 0, succeeded: 0, failed: 0, cancelled: 0 },
        sessions: 128,
        waiting_senders: 0,
        servers_failing: 0,
      },
    },
    [SESSION]: { body: session },
    [CONVO]: () => conversation(),
    [ATTACHMENTS]: { body: { items: [] } },
    [RUNS]: { body: { items: [] } },
    ...extra,
  });
}

/** Opens the session's page on a tab, and waits for it to be drawn. */
async function open(query = "", client?: QueryClient) {
  const router = at(`${PAGE}${query}`, false, client);
  await screen.findByRole("heading", { level: 1, name: "ticket-42" });
  return router;
}

function tabPanel(name: "Conversation" | "Runs"): HTMLElement {
  return screen.getByRole("tabpanel", { name: new RegExp(name) });
}

/**
 * A session's stream holding these frames and staying open, as a live one
 * does: it never ends by itself.
 */
function conversation(...frames: string[]) {
  const f = feed();
  for (const x of frames) f.push(x);
  return { stream: f.stream };
}

let seqs = 0;
/** A message on the session's stream. */
function said(id: string, user: string, text: string, extra: Record<string, unknown> = {}): string {
  return sf("message", { id, user_id: user, parts: [{ type: "text", text }], ...extra });
}
/** One frame of the session's stream, numbered in the order written. */
function sf(kind: string, data: Record<string, unknown>): string {
  seqs += 1;
  return `id: ${seqs}\nevent: ${kind}\ndata: ${JSON.stringify({ at: STAMP, ...data })}\n\n`;
}

/** The texts of the messages, top to bottom, as the reader sees them. */
function texts(): string[] {
  return Array.from(document.querySelectorAll("[data-message] [data-text]")).map(
    (e) => e.textContent ?? "",
  );
}

/* --------------------------------------------------------------- the list */

describe("the sessions list", () => {
  it("reads each session at a glance and links it to its own page", async () => {
    listed({});
    const router = at("/ui/sessions");

    const link = await screen.findByRole("link", { name: "ticket-42" });
    expect(link).toHaveAttribute("href", PAGE);
    const row = link.closest("tr") as HTMLElement;
    expect(within(row).getByText("support")).toBeInTheDocument();
    expect(within(row).getByText("asha@team.test")).toBeInTheDocument();
    expect(within(row).getByText("failed")).toBeInTheDocument();
    // The total is the brain's, not what loaded.
    expect(
      await screen.findByText("128 sessions in all, 1 whose latest run failed."),
    ).toBeInTheDocument();

    await userEvent.click(link);
    expect(await screen.findByRole("heading", { level: 1, name: "ticket-42" })).toBeVisible();
    expect(router.state.location.pathname).toBe(PAGE);
  });

  // A session started by asking the team has no reference: its question names it.
  it("names a direct session by what was first asked in it", async () => {
    listed({
      "GET /teams/{id}/sessions": {
        body: {
          items: [
            {
              ...listedSession,
              provider_ref: "",
              kind: "direct",
              first_asked: "Why did the nightly\nexport fail?",
            },
          ],
        },
      },
    });
    at("/ui/sessions");

    const link = await screen.findByRole("link", { name: "Why did the nightly export fail?" });
    expect(link).toHaveAttribute("href", PAGE);
  });

  // Six columns with a message among them are wider than a small tablet.
  it("stacks its rows below a tablet's width", async () => {
    listed({});
    at("/ui/sessions");

    await screen.findByRole("link", { name: "ticket-42" });
    expect(screen.getByRole("table").closest("[data-stack]")).toHaveAttribute("data-stack", "md");
  });

  // A stranger wrote it: text, never markup.
  it("shows the last message as text", async () => {
    listed({});
    at("/ui/sessions");
    expect(
      await screen.findByText("Can someone look at the <b>billing</b> export?"),
    ).toBeInTheDocument();
    expect(document.querySelector("tbody b")).toBeNull();
  });

  // Rows are one stop on the keyboard: past the filters, Tab lands on the
  // first row, and Enter opens it.
  it("is reached and followed from the keyboard", async () => {
    listed({});
    const router = at("/ui/sessions");
    await screen.findByRole("link", { name: "ticket-42" });

    await userEvent.tab();
    expect(screen.getByRole("button", { name: "What is Sessions?" })).toHaveFocus();
    await userEvent.tab();
    expect(screen.getByRole("combobox", { name: "Channel" })).toHaveFocus();
    await userEvent.tab();
    expect(screen.getByRole("combobox", { name: "Latest run" })).toHaveFocus();
    await userEvent.tab();
    const row = screen.getByRole("link", { name: "ticket-42" }).closest("tr");
    expect(row).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe(PAGE));
  });

  // Filters live in the URL, so a filtered list can be linked to, and the
  // brain does the filtering: a page of what loaded is never narrowed here.
  it("asks the brain for the sessions a linked filter names", async () => {
    const seen = listed({});
    at("/ui/sessions?channel=c1&run=failed");
    await screen.findByRole("link", { name: "ticket-42" });
    const asked = seen.filter((s) => s.path.startsWith(`/teams/${TEAM}/sessions`));
    expect(asked.map((s) => s.path)).toContain(
      `/teams/${TEAM}/sessions?channel_id=c1&run_status=failed`,
    );
  });

  it("filters by a channel chosen from the list, and keeps it in the URL", async () => {
    stubScroll();
    const seen = listed({});
    const router = at("/ui/sessions");
    (await screen.findByRole("combobox", { name: "Channel" })).focus();
    await userEvent.keyboard("{ArrowDown}");
    await userEvent.click(await screen.findByRole("option", { name: "support" }));

    await waitFor(() => expect(seen.at(-1)?.path).toBe(`/teams/${TEAM}/sessions?channel_id=c1`));
    expect(router.state.location.search).toEqual({ channel: "c1" });
  });

  it("says how many sessions' latest run failed, the ones to open first", async () => {
    listed({
      "GET /teams/{id}/sessions": (r) =>
        r.path.includes("run_status=failed")
          ? { body: { items: [listedSession, listedSession], next_cursor: null } }
          : { body: { items: [listedSession] } },
    });
    at("/ui/sessions");
    expect(
      await screen.findByText("128 sessions in all, 2 whose latest run failed."),
    ).toBeInTheDocument();
  });

  it("counts a page of failures with more after it as at least that many", () => {
    expect(sessionsFinding(128, { n: 50, more: true })).toBe(
      "128 sessions in all, 50 or more whose latest run failed.",
    );
    expect(sessionsFinding(1, { n: 0, more: false })).toBe("1 session in all.");
    expect(sessionsFinding(3, null)).toBe("3 sessions in all.");
  });

  it("ignores a filter it does not know rather than sending it on", async () => {
    const seen = listed({});
    at("/ui/sessions?run=exploded");
    await screen.findByRole("link", { name: "ticket-42" });
    expect(seen.some((s) => s.path.includes("exploded"))).toBe(false);
    // Only the finding's own question names a run status.
    expect(seen.filter((s) => s.path.includes("run_status")).map((s) => s.path)).toEqual([
      `/teams/${TEAM}/sessions?run_status=failed`,
    ]);
  });

  it("says so when there are no sessions", async () => {
    listed({ "GET /teams/{id}/sessions": { body: { items: [] } } });
    at("/ui/sessions");
    expect(await screen.findByText("No sessions yet")).toBeInTheDocument();
  });

  it("says when nothing fits the filters, and clears them", async () => {
    const seen = listed({ "GET /teams/{id}/sessions": { body: { items: [] } } });
    const router = at("/ui/sessions?run=failed");
    expect(await screen.findByText("No sessions match")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Clear the filters" }));
    await waitFor(() => expect(router.state.location.search).toEqual({}));
    await waitFor(() => expect(seen.at(-1)?.path).toBe(`/teams/${TEAM}/sessions`));
  });

  it("shows the brain's reason when the sessions cannot be listed", async () => {
    listed({ "GET /teams/{id}/sessions": { status: 500, text: "the store is down" } });
    at("/ui/sessions");
    expect(await screen.findByRole("alert")).toHaveTextContent("the store is down");
  });
});

/* --------------------------------------------------------------- the page */

describe("a session's page", () => {
  it("names the session, says what it is, and leads back to the list", async () => {
    listed({});
    const router = await open();

    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByText("ticket-42")).toHaveAttribute("aria-current", "page");
    expect(screen.getByText("group")).toBeInTheDocument();
    expect(screen.getByText("active")).toBeInTheDocument();

    await userEvent.click(within(crumbs).getByRole("link", { name: "Sessions" }));
    await screen.findByRole("link", { name: /ticket-42/ });
    expect(router.state.location.pathname).toBe("/ui/sessions");
  });

  it("titles a direct session by what was first asked in it, and a new one as a direct session", async () => {
    const direct = { ...session, provider_ref: "", kind: "direct" };
    listed({ [SESSION]: { body: { ...direct, first_asked: "Why did the nightly export fail?" } } });
    at(PAGE);
    expect(
      await screen.findByRole("heading", { level: 1, name: "Why did the nightly export fail?" }),
    ).toBeVisible();
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByText("Why did the nightly export fail?")).toHaveAttribute(
      "aria-current",
      "page",
    );

    cleanup();
    listed({ [SESSION]: { body: { ...direct, first_asked: null } } });
    at(PAGE);
    expect(await screen.findByRole("heading", { level: 1, name: "Direct session" })).toBeVisible();
  });

  it("names the schedule whose own conversation it is, and an ordinary one names none", async () => {
    const trigger = {
      [SESSION]: { body: { ...session, schedule_id: "sch-1" } },
      "GET /teams/{id}/schedules/{sid}": {
        body: {
          id: "sch-1",
          name: "morning-brief",
          objective: "o",
          when: { kind: "every", every_seconds: 3600 },
          timezone: "UTC",
          hub: true,
          target: { kind: "own" },
          session_id: session.id,
          status: "active",
          upcoming: [],
          created_at: STAMP,
          updated_at: STAMP,
        },
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    };
    listed({ ...trigger, ...team(["schedule:read"]) });
    at(PAGE);
    expect(await screen.findByRole("link", { name: "morning-brief" })).toHaveAttribute(
      "href",
      "/ui/schedules/sch-1",
    );

    // A reader who may not read schedules is told only where it came from, and nothing is asked.
    cleanup();
    const unread = listed(trigger);
    at(PAGE);
    expect(await screen.findByText(/From a schedule you cannot open/)).toBeInTheDocument();
    expect(unread.some((x) => x.path.includes("/schedules/"))).toBe(false);

    cleanup();
    const seen = listed({});
    at(PAGE);
    // Once the session is read: its kind is in the line under the title.
    await screen.findByText("group");
    expect(document.querySelector("[data-trigger-strip]")).toBeNull();
    expect(seen.some((x) => x.path.includes("/schedules/"))).toBe(false);
  });

  it("reads a linked session on its own, never by paging the list", async () => {
    const seen = listed({ "GET /teams/{id}/sessions": { body: { items: [] } } });
    await open();
    expect(seen.some((s) => s.path === `/teams/${TEAM}/sessions/${SID}`)).toBe(true);
    expect(seen.some((s) => s.path.startsWith(`/teams/${TEAM}/sessions?`))).toBe(false);
  });

  it("falls back to the session's id when it is not found", async () => {
    const seen = listed({ [SESSION]: { status: 404, text: "not found" } });
    at(PAGE);
    expect(await screen.findByRole("heading", { level: 1, name: SID })).toBeInTheDocument();
    // Wait for the read to have been answered, or the absence proves nothing.
    await waitFor(() =>
      expect(seen.some((s) => s.path === `/teams/${TEAM}/sessions/${SID}`)).toBe(true),
    );
    await expect(screen.findByRole("alert", {}, { timeout: 300 })).rejects.toThrow();
  });

  it("says so when the session cannot be read", async () => {
    listed({ [SESSION]: { status: 500, text: "the database is down" } });
    at(PAGE);
    expect(await screen.findByText(/the database is down/)).toBeInTheDocument();
  });

  it("opens on the runs when the latest one failed or is still running", async () => {
    for (const status of ["failed", "running"]) {
      listed({ [RUNS]: { body: { items: [run("r1", "helper", status)] } } });
      await open();
      await waitFor(() =>
        expect(screen.getByRole("tab", { name: /Runs/ })).toHaveAttribute("aria-selected", "true"),
      );
      cleanup();
    }
  });

  it("keeps the messages when the latest run succeeded, or the reader chose them", async () => {
    listed({ [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } } });
    await open();
    await screen.findByText(/^1$/, { selector: '[role="tab"] span' });
    expect(screen.getByRole("tab", { name: "Conversation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    cleanup();

    listed({ [RUNS]: { body: { items: [run("r1", "helper", "failed")] } } });
    await open("?tab=messages");
    await screen.findByText(/^1$/, { selector: '[role="tab"] span' });
    expect(screen.getByRole("tab", { name: "Conversation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("opens on the messages, and keeps the chosen tab in the URL", async () => {
    listed({});
    const router = await open();
    expect(screen.getByRole("tab", { name: "Conversation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    await userEvent.click(screen.getByRole("tab", { name: /Runs/ }));
    await waitFor(() => expect(router.state.location.search).toEqual({ tab: "runs" }));
    expect(screen.getByRole("tab", { name: /Runs/ })).toHaveAttribute("aria-selected", "true");
  });
});

/* --------------------------------------------------------------- messages */

describe("the messages", () => {
  it("reads in the order they were said, with who said it", async () => {
    listed({
      [CONVO]: () =>
        conversation(said("m1", "user-ann", "first"), said("m2", "user-bob", "second")),
    });

    await open();
    await screen.findByText("second");
    expect(texts()).toEqual(["first", "second"]);
    expect(screen.getByText("user-ann")).toBeInTheDocument();
    expect(screen.getByText("user-bob")).toBeInTheDocument();
  });

  // A message names the person its sender was bound to by id. The team's
  // members turn that id into who they are; someone no longer a member keeps
  // the id, which still says that someone did.
  it("names who said it from the team's members, and keeps the id of anyone else", async () => {
    listed({
      [CONVO]: () =>
        conversation(said("m1", "user-ann", "first"), said("m2", "user-bob", "second")),
      "GET /teams/{id}/members": {
        body: {
          items: [
            { user_id: "user-ann", subject: "ann", email: "ann@example.com", role: "member" },
          ],
        },
      },
    });

    await open();
    expect(await screen.findByText("ann@example.com")).toBeInTheDocument();
    expect(screen.queryByText("user-ann")).toBeNull();
    expect(screen.getByText("user-bob")).toBeInTheDocument();
  });

  it("reads the conversation from its start, and follows it again from the last frame after a drop", async () => {
    const one = said("m1", "user-ann", "one");
    const two = said("m2", "user-ann", "two");
    const last = seqs;
    const three = said("m3", "user-bob", "three");
    let reads = 0;
    const seen = listed({
      [CONVO]: () => {
        reads += 1;
        // The first connection drops after two frames.
        return reads === 1 ? { stream: chunks(one, two) } : conversation(three);
      },
    });

    await open();
    expect(await screen.findByText("three", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(texts()).toEqual(["one", "two", "three"]);
    const followed = seen.filter((x) => x.path.startsWith(`/teams/${TEAM}/sessions/${SID}/events`));
    expect(followed[0]?.path).toBe(`/teams/${TEAM}/sessions/${SID}/events`);
    expect(followed[1]?.path).toBe(`/teams/${TEAM}/sessions/${SID}/events?after=${last}`);
  });

  it("says so when nothing has been said", async () => {
    listed({});
    await open();
    expect(await screen.findByText("Nothing has been said here.")).toBeInTheDocument();
  });

  it("shows what someone typed as text, never as markup", async () => {
    listed({ [CONVO]: () => conversation(said("m1", "user-ann", "<b>hi</b>")) });

    await open();
    expect(await screen.findByText("<b>hi</b>")).toBeInTheDocument();
    expect(tabPanel("Conversation").querySelector("b")).toBeNull();
  });

  it("lists the session's attachments by name", async () => {
    listed({
      [CONVO]: () => conversation(said("m1", "user-ann", "see attached")),
      [ATTACHMENTS]: {
        body: { items: [attachment("a1", "invoice.pdf", "application/pdf", 2048)] },
      },
    });

    await open();
    expect(await screen.findByText("invoice.pdf")).toBeInTheDocument();
    expect(screen.getByText(/application\/pdf/)).toBeInTheDocument();
    expect(screen.getByText(/2 KB/)).toBeInTheDocument();
  });

  it("shows the brain's reason when the conversation cannot be read", async () => {
    listed({
      [CONVO]: { status: 403, text: "you are not part of this conversation" },
      [ATTACHMENTS]: { status: 403, text: "you are not part of this conversation" },
    });

    await open();
    // A refusal is not a failure to retry: it says so, in the brain's words.
    const panel = tabPanel("Conversation");
    expect(await within(panel).findByText("You can't see the conversation.")).toBeInTheDocument();
    expect(
      within(panel).getAllByText("You are not part of this conversation.").length,
    ).toBeGreaterThan(0);
  });

  // The token is not a cookie, so a bare link could not fetch the file. And a
  // file a stranger sent must never open as a page on the dashboard's origin,
  // so it is handed to the browser as a download of bytes, whatever its type.
  it("downloads an attachment with the token, as bytes to save", async () => {
    const seen = listed({
      [ATTACHMENTS]: { body: { items: [attachment("a1", "page.html", "text/html", 20)] } },
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": { text: "<script>x</script>" },
    });
    const made: Blob[] = [];
    const createObjectURL = vi.fn((b: Blob) => {
      made.push(b);
      return "blob:fake";
    });
    const revokeObjectURL = vi.fn();
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL, revokeObjectURL }));
    const clicked: HTMLAnchorElement[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      clicked.push(this);
    });

    await open();
    await userEvent.click(await screen.findByRole("button", { name: /download page\.html/i }));

    await waitFor(() => expect(clicked).toHaveLength(1));
    expect(seen.some((s) => s.path === `/teams/${TEAM}/sessions/${SID}/attachments/a1`)).toBe(true);
    expect(clicked[0]?.download).toBe("page.html");
    expect(made[0]?.type).toBe("application/octet-stream");
    expect(made[0]?.size).toBe("<script>x</script>".length);
    await waitFor(() => expect(revokeObjectURL).toHaveBeenCalledWith("blob:fake"));
  });

  it("shows why an attachment could not be downloaded", async () => {
    listed({
      [ATTACHMENTS]: {
        body: { items: [attachment("a1", "invoice.pdf", "application/pdf", 2048)] },
      },
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": {
        status: 503,
        text: "the object store is unavailable",
      },
    });

    await open();
    await userEvent.click(await screen.findByRole("button", { name: /download invoice\.pdf/i }));
    expect(await screen.findByText(/the object store is unavailable/)).toBeInTheDocument();
  });
});

function attachment(id: string, filename: string, mediaType: string, size: number) {
  return {
    id,
    message_id: "m1",
    filename,
    media_type: mediaType,
    size_bytes: size,
    created_at: STAMP,
  };
}

/* ------------------------------------------------------------------- runs */

function run(id: string, agent: string, status: string, extra: Record<string, unknown> = {}) {
  return {
    id,
    session_id: SID,
    agent,
    status,
    input: `input of ${id}`,
    output: null,
    error: null,
    input_tokens: 120,
    output_tokens: 30,
    created_at: STAMP,
    started_at: STAMP,
    finished_at: null,
    parent_run_id: null,
    depth: 0,
    hub: false,
    ...extra,
  };
}

function frame(seq: number, kind: string, data: unknown): string {
  return `id: ${seq}\nevent: ${kind}\ndata: ${JSON.stringify(data)}\n\n`;
}

const END = 'event: end\ndata: {"status":"succeeded"}\n\n';

/** The session's runs, as the switcher's menu lists them; opened if it is shut. */
async function runList(): Promise<HTMLElement> {
  const shown = screen.queryByRole("menu");
  if (shown) return shown;
  // From the keyboard: jsdom has no pointer capture for a press to open it.
  (await screen.findByRole("button", { name: /choose (another|a) run/i })).focus();
  await userEvent.keyboard("{Enter}");
  return screen.findByRole("menu");
}

function pane(): HTMLElement {
  return screen.getByTestId("run-pane");
}

/** The agents of the listed runs, top to bottom. */
async function agents(): Promise<string[]> {
  return Array.from((await runList()).querySelectorAll("[data-run] [data-agent]")).map(
    (e) => e.textContent ?? "",
  );
}

function eventsSeen(seen: Seen[]): Seen[] {
  return seen.filter((s) => s.path.includes("/events"));
}

/** The step marker's list item, by its number. */
function step(n: number): HTMLElement {
  const li = pane().querySelector<HTMLElement>(`[data-step="${n}"]`);
  if (!li) throw new Error(`no step ${n}`);
  return li;
}

function card(name: string): HTMLElement {
  const li = pane().querySelector<HTMLElement>(`[data-call="${name}"]`);
  if (!li) throw new Error(`no call to ${name}`);
  return li;
}

describe("the runs", () => {
  it("lists the session's runs newest first, and loads older ones with the cursor", async () => {
    const seen = listed({
      [RUNS]: (s) =>
        s.path.includes("cursor=older")
          ? { body: { items: [run("r1", "first-agent", "succeeded")] } }
          : {
              body: {
                items: [run("r3", "third-agent", "running"), run("r2", "second-agent", "failed")],
                next_cursor: "older",
              },
            },
      [EVENTS]: () => ({ stream: feed().stream }),
    });

    await open("?tab=runs");
    // While shut, the line says which run is shown and where it is among them.
    expect(
      await screen.findByRole("button", { name: /third-agent, running, 1 of 2\+, newest first/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /Runs/ })).toHaveTextContent("Runs2");
    expect(await agents()).toEqual(["third-agent", "second-agent"]);
    // Status is said in words, not only by an icon's colour.
    expect(within(await runList()).getByText("running")).toBeInTheDocument();
    expect(within(await runList()).getByText("failed")).toBeInTheDocument();
    expect(within(await runList()).getAllByText("150 tokens")).toHaveLength(2);

    await userEvent.click(
      within(await runList()).getByRole("menuitem", { name: /load older runs/i }),
    );
    await within(await runList()).findByText("first-agent");
    expect(await agents()).toEqual(["third-agent", "second-agent", "first-agent"]);
    expect(seen.some((s) => s.path === `/teams/${TEAM}/sessions/${SID}/runs?cursor=older`)).toBe(
      true,
    );
  });

  it("says so when no agent has run in the session", async () => {
    listed({});
    await open("?tab=runs");
    expect(await screen.findByText("No agent has run in this session.")).toBeInTheDocument();
  });

  it("shows the brain's reason when the runs cannot be listed", async () => {
    listed({ [RUNS]: { status: 500, text: "the run store is unavailable" } });
    await open("?tab=runs");
    expect(await within(tabPanel("Runs")).findByRole("alert")).toHaveTextContent(
      "the run store is unavailable",
    );
  });

  it("reads the runs again when asked to after a failure", async () => {
    let calls = 0;
    listed({
      [RUNS]: () => {
        calls += 1;
        return calls === 1
          ? { status: 500, text: "the run store is unavailable" }
          : { body: { items: [run("r1", "helper", "succeeded")] } };
      },
      [EVENTS]: () => ({ stream: feed().stream }),
    });
    await open("?tab=runs");
    const panel = tabPanel("Runs");
    await userEvent.click(await within(panel).findByRole("button", { name: "Try again" }));
    expect(await agents()).toEqual(["helper"]);
    expect(within(panel).queryByRole("alert")).toBeNull();
  });

  it("shows the newest run unless the URL names another, and puts the choice in the URL", async () => {
    const seen = listed({
      [RUNS]: {
        body: {
          items: [run("r2", "newer-agent", "succeeded"), run("r1", "older-agent", "failed")],
        },
      },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    const router = await open("?tab=runs");
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "newer-agent" }),
    ).toBeInTheDocument();
    expect(within(await runList()).getByRole("menuitem", { name: /newer-agent/ })).toHaveAttribute(
      "aria-current",
      "page",
    );

    await userEvent.click(within(await runList()).getByRole("menuitem", { name: /older-agent/ }));
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "older-agent" }),
    ).toBeInTheDocument();
    expect(router.state.location.search).toEqual({ tab: "runs", run: "r1" });
    expect(within(await runList()).getByRole("menuitem", { name: /older-agent/ })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await waitFor(() =>
      expect(eventsSeen(seen).map((s) => s.path)).toEqual([
        `/teams/${TEAM}/runs/r2/events`,
        `/teams/${TEAM}/runs/r1/events`,
      ]),
    );
  });

  it("opens straight onto the run a link names", async () => {
    listed({
      [RUNS]: {
        body: {
          items: [run("r2", "newer-agent", "succeeded"), run("r1", "older-agent", "failed")],
        },
      },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    // No tab named: a run in the URL means the runs tab.
    await open("?run=r1");
    expect(screen.getByRole("tab", { name: /Runs/ })).toHaveAttribute("aria-selected", "true");
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "older-agent" }),
    ).toBeInTheDocument();
    expect(within(pane()).getByText("input of r1")).toBeInTheDocument();
  });

  it("ignores a tab it does not know, and reads a run id that looks like a number", async () => {
    listed({
      [RUNS]: {
        body: { items: [run("r2", "newer-agent", "succeeded"), run("7", "seventh", "failed")] },
      },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=bogus");
    expect(screen.getByRole("tab", { name: "Conversation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("tabpanel", { name: "Conversation" })).toBeVisible();
    cleanup();

    await open("?tab=bogus&run=7");
    expect(screen.getByRole("tab", { name: /Runs/ })).toHaveAttribute("aria-selected", "true");
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "seventh" }),
    ).toBeInTheDocument();
  });

  it("reads a linked run that is not in the pages listed so far", async () => {
    const seen = listed({
      [RUNS]: { body: { items: [run("r2", "newer-agent", "succeeded")], next_cursor: "older" } },
      [RUN]: { body: run("r0", "ancient-agent", "succeeded") },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs&run=r0");
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "ancient-agent" }),
    ).toBeInTheDocument();
    expect(seen.some((s) => s.path === `/teams/${TEAM}/runs/r0`)).toBe(true);
  });

  it("says why a linked run could not be read", async () => {
    listed({
      [RUNS]: { body: { items: [run("r2", "newer-agent", "succeeded")] } },
      [RUN]: { status: 404, text: "no such run" },
    });

    await open("?tab=runs&run=nope");
    expect(
      await within(pane()).findByText("Couldn't find that run in this team."),
    ).toBeInTheDocument();
  });

  // An old fire's link names the chat its schedule answers in now, and its run
  // may be in the schedule's own conversation still.
  it("opens a run held in another conversation there, on the same run", async () => {
    const OTHER = "5e55a0b1-0000-4000-8000-000000000002";
    const rx = run("rx", "elsewhere", "succeeded", { session_id: OTHER });
    listed({
      [SESSION]: (s) => ({
        body: s.path.endsWith(OTHER)
          ? { ...session, id: OTHER, provider_ref: "ticket-43" }
          : session,
      }),
      [RUNS]: (s) => ({
        body: { items: [s.path.includes(OTHER) ? rx : run("r2", "newer-agent", "succeeded")] },
      }),
      [RUN]: { body: rx },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    const router = at(`${PAGE}?tab=runs&run=rx`);
    expect(await screen.findByRole("heading", { level: 1, name: "ticket-43" })).toBeInTheDocument();
    expect(await within(pane()).findByText("input of rx")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe(`/ui/sessions/${OTHER}`);
    expect(router.state.location.search).toEqual({ tab: "runs", run: "rx" });
  });
});

describe("a run a schedule started", () => {
  /** Its page as the brain answers for it: its maker's, or a manager's. */
  const OPENS = {
    ...team(["schedule:read"]),
    "GET /teams/{id}/schedules/{sid}": { body: { id: "s1", name: "morning digest" } },
    "GET /teams/{id}/watchers/{wid}": { body: { id: "w1", name: "morning digest" } },
  };
  const trigger = { kind: "schedule", id: "s1", name: "morning digest" };
  const rows = {
    body: {
      items: [run("r2", "helper", "succeeded", { trigger }), run("r1", "helper", "succeeded")],
    },
  };

  it("says so over its answer in the chat, linked to the schedule, and not over a person's", async () => {
    listed({
      ...OPENS,
      [RUNS]: rows,
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "helper" }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "Done." }),
          sf("run_started", { run_id: "r2", agent: "helper" }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "The digest." }),
        ),
    });
    await open();
    const panel = tabPanel("Conversation");
    expect(await within(panel).findByRole("link", { name: "morning digest" })).toHaveAttribute(
      "href",
      "/ui/schedules/s1",
    );
    const said = panel.querySelectorAll("[data-started-by]");
    expect(said).toHaveLength(1);
    expect(said[0]).toHaveTextContent("Started by morning digest");
    expect(said[0]?.closest("[data-run-turn], li, article")).toHaveTextContent("The digest.");
  });

  it("says so on the run and in the switcher, whose row is already a link", async () => {
    listed({
      ...OPENS,
      [RUNS]: rows,
      [EVENTS]: () => ({ stream: chunks(END) }),
    });
    await open("?tab=runs");
    expect(await within(pane()).findByRole("link", { name: "morning digest" })).toHaveAttribute(
      "href",
      "/ui/schedules/s1",
    );
    const menu = await runList();
    const said = menu.querySelectorAll("[data-started-by]");
    expect(said).toHaveLength(1);
    expect(said[0]).toHaveTextContent("Started by morning digest");
    expect(said[0]?.querySelector("a")).toBeNull();
  });

  it("links a watcher to its own page, and nothing for a reader who may not open it", async () => {
    const watched = {
      body: {
        items: [
          run("r1", "helper", "succeeded", { trigger: { ...trigger, kind: "watcher", id: "w1" } }),
        ],
      },
    };
    listed({
      ...OPENS,
      [RUNS]: watched,
      [EVENTS]: () => ({ stream: chunks(END) }),
    });
    await open("?tab=runs");
    expect(await within(pane()).findByRole("link", { name: "morning digest" })).toHaveAttribute(
      "href",
      "/ui/schedules/watchers/w1",
    );
    cleanup();

    // Without schedule:read, and with it when it is another member's.
    for (const may of [[], ["schedule:read"]]) {
      const seen = listed({
        ...team(may),
        [RUNS]: watched,
        [EVENTS]: () => ({ stream: chunks(END) }),
      });
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      await open("?tab=runs", client);
      expect(await within(pane()).findByText("morning digest")).toBeInTheDocument();
      await waitFor(() => {
        const item = client.getQueryState(triggerKeys.one("watcher", TEAM, "w1"));
        expect(item?.status).toBe(may.length > 0 ? "error" : "pending");
        expect(client.isFetching()).toBe(0);
      });
      expect(seen.some((s) => s.path.endsWith("/watchers/w1"))).toBe(may.length > 0);
      expect(within(pane()).queryByRole("link", { name: "morning digest" })).toBeNull();
      cleanup();
    }
  });

  // One older than the runs read, or one that fired while the page was open.
  it("says so over a turn whose run is not among those listed, read once", async () => {
    const seen = listed({
      ...OPENS,
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded")], next_cursor: "more" } },
      [RUN]: { body: run("r2", "helper", "succeeded", { trigger }) },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "helper" }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "Done." }),
          sf("run_started", { run_id: "r2", agent: "helper" }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "The digest." }),
        ),
    });
    await open();
    const link = await within(tabPanel("Conversation")).findByRole("link", {
      name: "morning digest",
    });
    expect(link.closest("[data-turn]")).toHaveAttribute("data-turn", "r2");
    const reads = seen.filter((s) => /\/runs\/r\d$/.test(s.path)).map((s) => s.path.slice(-2));
    expect(reads).toEqual(["r2"]);
  });

  it("names another member's schedule over its turn, asked about once, with no link", async () => {
    const seen = listed({
      ...team(["schedule:read"]),
      [RUNS]: rows,
      [EVENTS]: () => ({ stream: chunks(END) }),
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r2", agent: "helper" }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "The digest." }),
        ),
    });
    const asked = () => seen.filter((s) => s.path.endsWith("/schedules/s1")).length;
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await open("?tab=runs", client);
    await waitFor(() =>
      expect(client.getQueryState(triggerKeys.one("schedule", TEAM, "s1"))?.status).toBe("error"),
    );
    // Its turn mounts after the brain refused.
    await userEvent.click(screen.getByRole("tab", { name: /Conversation/ }));
    const panel = tabPanel("Conversation");
    expect(await within(panel).findByText("morning digest")).toBeInTheDocument();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(within(panel).queryByRole("link", { name: "morning digest" })).toBeNull();
    expect(asked()).toBe(1);
  });

  it("asks again for a schedule whose read failed, as its turn mounts", async () => {
    let down = true;
    listed({
      ...OPENS,
      "GET /teams/{id}/schedules/{sid}": () =>
        down
          ? { status: 500, body: { error: "down" } }
          : { body: { id: "s1", name: "morning digest" } },
      [RUNS]: rows,
      [EVENTS]: () => ({ stream: chunks(END) }),
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r2", agent: "helper" }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "The digest." }),
        ),
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await open("?tab=runs", client);
    await waitFor(() =>
      expect(client.getQueryState(triggerKeys.one("schedule", TEAM, "s1"))?.status).toBe("error"),
    );
    down = false;
    await userEvent.click(screen.getByRole("tab", { name: /Conversation/ }));
    expect(
      await within(tabPanel("Conversation")).findByRole("link", { name: "morning digest" }),
    ).toBeInTheDocument();
  });

  /** A page of runs without r2, whose turn is in the chat; its own read says `extra`. */
  const older = (extra: Record<string, unknown>) =>
    listed({
      ...OPENS,
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded")], next_cursor: "more" } },
      [RUN]: { body: run("r2", "helper", "succeeded", { trigger, ...extra }) },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r2", agent: "helper" }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "The digest." }),
        ),
    });

  // It is read once, so a reply on its way then would read so for ever.
  it("says a run it read once was the hub's, and nothing of its reply", async () => {
    older({ hub: true, reply: { kind: "answer", status: "pending", attempts: 0 } });
    await open();
    const panel = tabPanel("Conversation");
    expect(await within(panel).findByRole("link", { name: "morning digest" })).toBeInTheDocument();
    expect(panel.querySelector('[data-turn="r2"] [data-hub]')).toBeInTheDocument();
    expect(panel.querySelector("[data-reply-status]")).toBeNull();
  });

  it("reads a run not listed only once its turn comes near", async () => {
    let near: () => void = () => {};
    let margins: Record<string, unknown> = {};
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(said: IntersectionObserverCallback, init: Record<string, unknown>) {
          margins = init;
          near = () => said([{ isIntersecting: true } as IntersectionObserverEntry], this as never);
        }
        observe() {}
        disconnect() {}
      },
    );
    const seen = older({});
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await open("", client);
    const panel = tabPanel("Conversation");
    expect(await within(panel).findByText("The digest.")).toBeInTheDocument();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(seen.some((s) => s.path.endsWith("/runs/r2"))).toBe(false);
    // The pane scrolls on a wide screen and the page on a narrow one.
    expect(margins).toEqual({ rootMargin: "100%", scrollMargin: "100%" });

    act(near);
    expect(await within(panel).findByRole("link", { name: "morning digest" })).toBeInTheDocument();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(seen.filter((s) => s.path.endsWith("/runs/r2"))).toHaveLength(1);
  });

  it("opens an old fire's run from a chat with no runs of its own", async () => {
    const OTHER = "5e55a0b1-0000-4000-8000-000000000002";
    const rx = run("rx", "elsewhere", "succeeded", { session_id: OTHER });
    listed({
      [RUNS]: (s) => ({ body: { items: s.path.includes(OTHER) ? [rx] : [] } }),
      [RUN]: { body: rx },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });
    const router = at(`${PAGE}?tab=runs&run=rx`);
    await waitFor(() => expect(router.state.location.pathname).toBe(`/ui/sessions/${OTHER}`));
    expect(await screen.findByText("input of rx")).toBeInTheDocument();
  });
});

describe("the run switcher", () => {
  const three = {
    body: {
      items: [
        run("r3", "third-agent", "succeeded"),
        run("r2", "second-agent", "succeeded"),
        run("r1", "first-agent", "failed"),
      ],
    },
  };

  it("steps to the newer and the older run, and has no newer one past the newest", async () => {
    listed({ [RUNS]: three, [EVENTS]: () => ({ stream: chunks(END) }) });
    const router = await open("?tab=runs&run=r2");

    expect(
      await screen.findByRole("button", { name: /second-agent, succeeded, 2 of 3, newest first/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Newer run" })).toHaveAttribute(
      "href",
      expect.stringContaining("run=r3"),
    );
    await userEvent.click(screen.getByRole("link", { name: "Older run" }));
    await waitFor(() => expect(router.state.location.search).toEqual({ tab: "runs", run: "r1" }));
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "first-agent" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Older run" })).toBeDisabled();

    await userEvent.click(screen.getByRole("link", { name: "Newer run" }));
    await userEvent.click(await screen.findByRole("link", { name: "Newer run" }));
    await waitFor(() => expect(router.state.location.search).toEqual({ tab: "runs", run: "r3" }));
    expect(screen.getByRole("button", { name: "Newer run" })).toBeDisabled();
  });

  // The older run is on a page not read yet: one press reads it and goes there.
  it("reads the next page from the last run's older step, and goes to the older run", async () => {
    const seen = listed({
      [RUNS]: (s) =>
        s.path.includes("cursor=older")
          ? { body: { items: [run("r1", "first-agent", "failed")] } }
          : { body: { items: [run("r2", "second-agent", "succeeded")], next_cursor: "older" } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });
    const router = await open("?tab=runs");

    await userEvent.click(await screen.findByRole("button", { name: "Older run" }));
    await waitFor(() => expect(seen.some((s) => s.path.endsWith("/runs?cursor=older"))).toBe(true));
    await waitFor(() => expect(router.state.location.search).toEqual({ tab: "runs", run: "r1" }));
    expect(
      await within(pane()).findByRole("heading", { level: 2, name: "first-agent" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Older run" })).toBeDisabled();
  });
});

describe("following the conversation on a phone", () => {
  // An answer is laid out, or the buttons under it are read, after it
  // arrived: a reader at the end is kept there, and one who scrolled up is not.
  it("stays at the end as what is shown grows, until the reader scrolls up", async () => {
    let grew: () => void = () => {};
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(cb: () => void) {
          grew = cb;
        }
        observe() {}
        disconnect() {}
      },
    );
    const toWindow = vi.fn();
    vi.stubGlobal("scrollTo", toWindow);
    const tall = vi.spyOn(document.documentElement, "scrollHeight", "get").mockReturnValue(4000);
    onTestFinished(() => tall.mockRestore());
    listed({
      [CONVO]: () => conversation(said("m1", "user-ann", "hello")),
      [RUNS]: { body: { items: [] } },
    });
    await open("?tab=messages");
    expect(await screen.findByText("hello")).toBeInTheDocument();

    toWindow.mockClear();
    act(() => grew());
    expect(toWindow).toHaveBeenCalledWith({ top: 4000 });

    // The page's own scroll is heard after more arrived: still at the end.
    act(() => {
      window.scrollY = 3000;
      window.dispatchEvent(new Event("scroll"));
    });
    toWindow.mockClear();
    act(() => grew());
    expect(toWindow).toHaveBeenCalledWith({ top: 4000 });

    // Scrolled up to read: far from the end, so growing leaves them there.
    toWindow.mockClear();
    act(() => {
      window.scrollY = 0;
      window.dispatchEvent(new Event("scroll"));
    });
    act(() => grew());
    expect(toWindow).not.toHaveBeenCalled();
  });

  it("scrolls the window, which is what scrolls there", async () => {
    const toWindow = vi.fn();
    vi.stubGlobal("scrollTo", toWindow);
    const tall = vi.spyOn(document.documentElement, "scrollHeight", "get").mockReturnValue(4000);
    onTestFinished(() => tall.mockRestore());
    listed({
      [CONVO]: () => conversation(said("m1", "user-ann", "hello")),
      [RUNS]: { body: { items: [] } },
    });
    await open("?tab=messages");
    expect(await screen.findByText("hello")).toBeInTheDocument();
    await waitFor(() => expect(toWindow).toHaveBeenCalledWith({ top: 4000 }));
  });
});

/* ------------------------------------------------------------------ trace */

describe("a run's trace", () => {
  // On a wide screen there are no tabs: the conversation sits beside the run,
  // and the run's trace is followed as it would be behind the Runs tab.
  describe("on a wide screen", () => {
    const real = window.matchMedia;
    beforeEach(() => {
      window.matchMedia = ((query: string) => ({
        matches: query.includes("min-width"),
        media: query,
        addEventListener: () => {},
        removeEventListener: () => {},
      })) as unknown as typeof window.matchMedia;
    });
    afterEach(() => {
      window.matchMedia = real;
    });

    it("shows the conversation beside the run, and follows the run's trace", async () => {
      listed({
        [CONVO]: () => conversation(said("m1", "user-ann", "hello")),
        [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } },
        [EVENTS]: () => ({
          stream: chunks(
            frame(1, "started", {
              agent: "helper",
              model: "m-1",
              pattern: "react",
              tools: [],
              skills: [],
            }),
            frame(2, "step", { step: 1 }),
            END,
          ),
        }),
      });

      await open();
      expect(screen.queryByRole("tab")).toBeNull();
      expect(await screen.findByText("hello")).toBeInTheDocument();
      const detail = pane();
      await waitFor(() => expect(detail.querySelectorAll("[data-step]")).toHaveLength(1));
      expect(within(detail).getByText("Ended: succeeded")).toBeInTheDocument();
    });

    // The composer comes in under the conversation after it is shown, and
    // the pane gets shorter: a reader at the end is kept there.
    it("stays at the end of the conversation's pane when the pane itself shrinks", async () => {
      const watched: Element[] = [];
      let resized: () => void = () => {};
      vi.stubGlobal(
        "ResizeObserver",
        class {
          constructor(cb: () => void) {
            resized = cb;
          }
          observe(el: Element) {
            watched.push(el);
          }
          disconnect() {}
        },
      );
      listed({
        [CONVO]: () => conversation(said("m1", "user-ann", "hello")),
        [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } },
        [EVENTS]: () => ({ stream: chunks(END) }),
      });

      await open();
      expect(await screen.findByText("hello")).toBeInTheDocument();
      const talk = within(screen.getByRole("region", { name: "Messages" }))
        .getByText("hello")
        .closest("[data-scroller]");
      expect(talk).not.toBeNull();
      await waitFor(() => expect(watched).toContain(talk));
      const scrolled = vi.spyOn(Element.prototype, "scrollTop", "set");
      onTestFinished(() => scrolled.mockRestore());
      act(() => resized());
      expect(scrolled.mock.contexts).toContain(talk);
    });

    // Each half is its own scroll: what arrives in the conversation scrolls
    // the conversation, and the run beside it stays where it was read.
    it("follows the conversation in its own pane, never the window or the run", async () => {
      const toWindow = vi.fn();
      vi.stubGlobal("scrollTo", toWindow);
      const scrolled = vi.spyOn(Element.prototype, "scrollTop", "set");
      // A page tall enough that following the window would scroll it.
      const tall = vi.spyOn(document.documentElement, "scrollHeight", "get").mockReturnValue(4000);
      onTestFinished(() => tall.mockRestore());
      listed({
        [CONVO]: () =>
          conversation(said("m1", "user-ann", "hello"), said("m2", "user-ann", "again")),
        [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } },
        [EVENTS]: () => ({ stream: chunks(END) }),
      });

      await open();
      expect(await screen.findByText("again")).toBeInTheDocument();
      const page = document.querySelector("[data-fills-sheet]");
      expect(page).not.toBeNull();
      const talk = within(screen.getByRole("region", { name: "Conversation" }))
        .getByRole("region", { name: "Messages" })
        .querySelector("[data-scroller]");
      expect(talk).not.toBeNull();
      expect(pane()).toHaveAttribute("data-scroller");
      await waitFor(() => expect(scrolled.mock.contexts).toContain(talk));
      expect(scrolled.mock.contexts).not.toContain(pane());
      // The router puts the window at its top on arriving; nothing follows it to its end.
      expect(toWindow).not.toHaveBeenCalledWith({ top: 4000 });
      scrolled.mockRestore();
    });
  });

  it("groups what the run did into steps, read off the stream with the token", async () => {
    // CRLF line endings, a keep-alive, and a frame cut mid-line and between a
    // CR and its LF — what a proxy is free to do to a stream.
    const wire = (
      ": following run r1\n\n" +
      frame(1, "started", {
        agent: "helper",
        model: "gpt-x",
        pattern: "react",
        tools: ["lookup_order", "search", "graph"],
        skills: ["refunds"],
        found: ["lookup_order"],
      }) +
      frame(2, "tool_unavailable", { name: "slack", reason: "the server is unreachable" }) +
      ": keep-alive\n\n" +
      frame(3, "step", { step: 1 }) +
      frame(4, "usage", {
        model: "gpt-x",
        input_tokens: 900,
        output_tokens: 80,
        cached_input_tokens: 512,
        spent: 980,
      }) +
      frame(5, "tool_call", {
        id: "c1",
        name: "search",
        arguments: JSON.stringify({ q: "refund policy", limit: 3, filter: "x".repeat(80) }),
      }) +
      frame(6, "tool_result", {
        id: "c1",
        name: "search",
        output: "three results",
        duration_ms: 42,
      }) +
      frame(7, "step", { step: 2 }) +
      frame(8, "usage", { model: "gpt-x", input_tokens: 400, output_tokens: 65 }) +
      frame(9, "tool_call", { id: "c2", name: "lookup", arguments: "{}" }) +
      frame(10, "tool_result", { id: "c2", name: "lookup", output: "", error: "lookup is down" }) +
      frame(11, "resumed", { messages: 4 }) +
      frame(12, "novel_kind", { hello: "world" }) +
      frame(13, "finished", { status: "failed", error: "the budget ran out" }) +
      END
    ).replaceAll("\n", "\r\n");
    const cutMidLine = wire.indexOf("refund") + 3;
    const cutInCRLF = wire.indexOf("\r\n", wire.indexOf("three results")) + 1;

    const seen = listed({
      [RUNS]: {
        body: {
          items: [
            run("r1", "helper", "failed", {
              error: "the budget ran out",
              finished_at: "2026-10-01T00:01:05Z",
            }),
          ],
        },
      },
      [EVENTS]: () => ({
        stream: chunks(
          wire.slice(0, cutMidLine),
          wire.slice(cutMidLine, cutInCRLF),
          wire.slice(cutInCRLF),
        ),
      }),
    });

    await open("?tab=runs");
    const detail = pane();
    expect(await within(detail).findByText("Ended: succeeded")).toBeInTheDocument();

    // The header: who, how it ended, on what, and what it cost.
    expect(within(detail).getByRole("heading", { level: 2, name: "helper" })).toBeVisible();
    expect(detail.querySelector('[data-status="failed"]')).toHaveTextContent("failed");
    const meta = detail.querySelector("dl") as HTMLElement;
    expect(meta).toHaveTextContent("Modelgpt-x");
    expect(meta).toHaveTextContent("Steps2");
    expect(meta).toHaveTextContent("Tokens1,445");
    expect(meta).toHaveTextContent("Duration1m 5s");
    // The finding under the title: where it failed, before the reader scrolls.
    expect(detail.querySelector("[data-finding]")).toHaveTextContent(
      "Failed at step 2, in lookup.",
    );
    expect(within(detail).getByRole("button", { name: "Copy the run id r1" })).toBeInTheDocument();
    const caps = within(detail).getByTestId("capabilities");
    expect(caps).toHaveTextContent("react");
    expect(caps).toHaveTextContent("search");
    expect(caps).toHaveTextContent("skill · refunds");
    // A tool the model finds by search is shown once, after the tag that
    // says so, not among those it is sent.
    const tag = within(caps).getByTestId("found-by-search");
    expect(tag).toHaveTextContent("found by search");
    const chips = Array.from(caps.children).map((c) => c.textContent);
    expect(chips.filter((c) => c === "lookup_order")).toHaveLength(1);
    expect(chips.indexOf("lookup_order")).toBeGreaterThan(chips.indexOf("found by search"));

    expect(within(detail).getByText("input of r1")).toBeInTheDocument();
    expect(within(detail).getAllByRole("alert")[0]).toHaveTextContent("the budget ran out");

    // Each step on one line with its own usage, not as rows of their own.
    expect(step(1)).toHaveTextContent("Step 1980 tokens");
    expect(step(2).querySelector("[data-usage]")).toHaveTextContent("465 tokens");

    // The call, its arguments as chips, and its result in the same card.
    const search = card("search");
    expect(step(1)).toContainElement(search);
    expect(search.dataset.state).toBe("done");
    expect(search.querySelector('[data-arg="q"]')).toHaveTextContent("q:refund policy");
    expect(search.querySelector('[data-arg="limit"]')).toHaveTextContent("limit:3");
    const filter = search.querySelector('[data-arg="filter"]') as HTMLElement;
    expect(filter).toHaveAttribute("title", "x".repeat(80));
    expect(filter.textContent?.length).toBeLessThan(60);
    expect(search).toHaveTextContent("42 ms");
    expect(within(search).getByText("three results")).toBeInTheDocument();

    const lookup = card("lookup");
    expect(step(2)).toContainElement(lookup);
    expect(lookup.dataset.state).toBe("failed");
    expect(within(lookup).getByText("lookup is down")).toBeInTheDocument();

    // Run-level events, in the order they happened.
    const kinds = Array.from(detail.querySelectorAll("li[data-event], li[data-step]")).map(
      (e) => (e as HTMLElement).dataset.event ?? `step ${(e as HTMLElement).dataset.step}`,
    );
    expect(kinds).toEqual([
      "tool_unavailable",
      "step 1",
      "step 2",
      "resumed",
      "novel_kind",
      "finished",
    ]);
    expect(within(detail).getByText(/was unavailable: the server is unreachable/)).toBeVisible();
    expect(within(detail).getByText("Resumed with 4 earlier messages")).toBeVisible();

    const [stream] = eventsSeen(seen);
    expect(stream?.path).toBe(`/teams/${TEAM}/runs/r1/events`);
    expect(stream?.headers.get("Authorization")).toBe("Bearer a-token");
    expect(stream?.headers.get("Accept")).toBe("text/event-stream");
  });

  it("says a run waits for room in the sandbox, not for a person", async () => {
    const wire =
      frame(1, "step", { step: 1 }) +
      frame(2, "waiting", { reason: "sandbox", said: "Waiting for the sandbox." }) +
      END;
    listed({
      [RUNS]: {
        body: { items: [run("r1", "helper", "waiting", { output: "Waiting for the sandbox." })] },
      },
      [EVENTS]: () => ({ stream: chunks(wire) }),
    });

    await open("?tab=runs");
    const detail = pane();
    expect(await within(detail).findByText("Waiting for room in the sandbox")).toBeVisible();
    expect(within(detail).queryByText(/Waiting for a person/)).toBeNull();
  });

  it.each([
    ["question", "Waiting for the person's answer"],
    ["approval", "Waiting for a person's approval"],
  ])("says a run waiting on a %s waits for a person", async (reason, says) => {
    const wire =
      frame(1, "step", { step: 1 }) + frame(2, "waiting", { reason, said: "Waiting." }) + END;
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "waiting", { output: "Waiting." })] } },
      [EVENTS]: () => ({ stream: chunks(wire) }),
    });

    await open("?tab=runs");
    expect(await within(pane()).findByText(says)).toBeVisible();
  });

  it("says what a run spent of its budget, counted as billed", async () => {
    listed({
      [RUNS]: {
        body: {
          items: [
            run("r1", "reviewer", "succeeded", {
              input_tokens: 1_932_450,
              output_tokens: 167_122,
              spent: 573_529,
              token_budget: 2_000_000,
              finished_at: "2026-10-01T00:01:05Z",
            }),
          ],
        },
      },
      [EVENTS]: () => ({ stream: chunks(frame(1, "step", { step: 1 }) + END) }),
    });

    await open("?tab=runs");
    const detail = pane();
    const fact = await within(detail).findByText("574k of 2M · 29%");
    expect(fact.closest("[data-budget]")).toHaveAttribute("data-budget", "ok");
    expect(within(detail).getByText("Budget")).toBeVisible();
    expect(within(detail).queryByText("nearly spent")).toBeNull();
  });

  it("says a budget is nearly spent from nine tenths, with its icon and word", async () => {
    listed({
      [RUNS]: {
        body: {
          items: [
            run("r1", "reviewer", "succeeded", {
              spent: 1_854_210,
              token_budget: 2_000_000,
              finished_at: "2026-10-01T00:01:05Z",
            }),
          ],
        },
      },
      [EVENTS]: () => ({ stream: chunks(frame(1, "step", { step: 1 }) + END) }),
    });

    await open("?tab=runs");
    const detail = pane();
    const fact = await within(detail).findByText("1.85M of 2M · 93%");
    expect(fact.closest("[data-budget]")).toHaveAttribute("data-budget", "near");
    expect(within(detail).getByText("nearly spent")).toBeVisible();
  });

  it("shows no budget for a run from a brain that sends none", async () => {
    listed({
      [RUNS]: {
        body: {
          items: [run("r1", "helper", "succeeded", { finished_at: "2026-10-01T00:01:05Z" })],
        },
      },
      [EVENTS]: () => ({ stream: chunks(frame(1, "step", { step: 1 }) + END) }),
    });
    await open("?tab=runs&run=r1");
    const detail = pane();
    expect(await within(detail).findByText("Tokens")).toBeVisible();
    expect(within(detail).queryByText("Budget")).toBeNull();
  });

  it("says when a run compacted, was asked to wrap up and skipped a review, and labels what a stopped run kept", async () => {
    const wire =
      frame(1, "step", { step: 1 }) +
      frame(2, "compacted", {
        reason: "tokens",
        folded: 8,
        cleared: 2,
        before: 101200,
        after: 20800,
        summary: "Goal: review #49.\nFindings: two bugs.",
      }) +
      frame(3, "compacted", { reason: "tokens", error: "the summary call failed: 502" }) +
      frame(4, "wrap_up", { reason: "budget", left: 40000 }) +
      frame(5, "skipped", {
        step: 2,
        what: "critique",
        reason: "reflecting on cycle 1: the reflecting call did not submit a critique",
      }) +
      frame(6, "finished", { status: "failed", error: "the run has spent its token budget" }) +
      END;
    listed({
      [RUNS]: {
        body: {
          items: [
            run("r1", "helper", "failed", {
              output: "Goal: review #49. Findings: two bugs.",
              error: "the run has spent its token budget",
              finished_at: "2026-10-01T00:01:05Z",
            }),
          ],
        },
      },
      [EVENTS]: () => ({ stream: chunks(wire) }),
    });

    await open("?tab=runs");
    const detail = pane();
    expect(await within(detail).findByText("Ended: succeeded")).toBeInTheDocument();

    const notes = Array.from(detail.querySelectorAll("li[data-event]")).map(
      (e) => (e as HTMLElement).dataset.event,
    );
    expect(notes).toEqual(["compacted", "compacted", "wrap_up", "skipped", "finished"]);
    expect(within(detail).getByText("Self-review skipped, the answer kept")).toBeVisible();
    expect(within(detail).getByText(/did not submit a critique/)).toBeVisible();
    expect(
      within(detail).getByText(/8 messages folded, 2 old results cleared \(≈101k → 21k tokens\)/),
    ).toBeVisible();
    expect(detail.querySelector("[data-summary]")).toHaveTextContent("Findings: two bugs.");
    expect(
      within(detail).getByText(/the request went out whole: the summary call failed: 502/),
    ).toBeVisible();
    expect(within(detail).getByText(/token budget nearly spent/)).toBeVisible();

    // A run stopped at its budget kept its summary; it is not shown as an answer.
    expect(within(detail).getByText("What it had when it stopped")).toBeVisible();
    expect(within(detail).queryByText("Answer")).toBeNull();
    expect(detail.querySelector("[data-partial]")).toHaveTextContent("stopped at a limit");
  });

  it("draws the graph tool's matches as ranked rows with their scores and paths", async () => {
    const results = {
      results: [
        {
          kind: "skill",
          name: "invoice-reconciliation",
          description: "Match invoices to payments",
          score: 0.8126,
          path: [{ kind: "skill", name: "invoice-reconciliation" }],
        },
        {
          kind: "agent",
          name: "ledger",
          description: "Keeps the books",
          score: 0.5,
          path: [
            { kind: "agent", name: "ledger" },
            { kind: "skill", name: "invoice-reconciliation" },
          ],
        },
      ],
    };
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", { id: "g1", name: "graph", arguments: '{"query":"invoices"}' }),
          frame(3, "tool_result", { id: "g1", name: "graph", output: JSON.stringify(results) }),
          frame(4, "tool_call", { id: "g2", name: "graph", arguments: '{"query":"nothing"}' }),
          frame(5, "tool_result", { id: "g2", name: "graph", output: '{"results":[]}' }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const [first, second] = Array.from(pane().querySelectorAll<HTMLElement>('[data-call="graph"]'));

    const rows = within(first as HTMLElement).getAllByRole("listitem");
    expect(rows.map((r) => r.dataset.hit)).toEqual(["invoice-reconciliation", "ledger"]);
    const [skill, agent] = rows as [HTMLElement, HTMLElement];
    expect(skill).toHaveTextContent("skill");
    expect(skill).toHaveTextContent("Match invoices to payments");
    expect(skill).toHaveTextContent("0.813");
    expect(skill.querySelector<HTMLElement>("[data-bar]")?.style.width).toBe("81.3%");
    // A match's path is only worth showing when it walked somewhere.
    expect(skill.querySelector("[data-via]")).toBeNull();
    expect(agent.querySelector<HTMLElement>("[data-bar]")?.style.width).toBe("50%");
    expect(agent.querySelector("[data-via]")).toHaveTextContent("via skill invoice-reconciliation");
    expect(agent).toHaveTextContent("0.500");

    // A finished call is folded to its line until it is opened.
    const empty = within(second as HTMLElement).getByText("Nothing in reach matched.");
    expect(empty).not.toBeVisible();
    await userEvent.click((second as HTMLElement).querySelector("summary") as HTMLElement);
    expect(empty).toBeVisible();

    // The graph's own view has the raw output behind it too.
    await userEvent.click(within(first as HTMLElement).getByRole("button", { name: "Show raw" }));
    expect((first as HTMLElement).querySelector("[data-raw]")?.textContent).toBe(
      JSON.stringify(results, null, 2),
    );
  });

  it("previews other tools' output and shows it raw on request", async () => {
    const output = { rows: [{ id: 1, name: "a" }], note: "y".repeat(400) };
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", { id: "c1", name: "sql", arguments: "{not json" }),
          frame(3, "tool_result", { id: "c1", name: "sql", output: JSON.stringify(output) }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const sql = card("sql");
    // Arguments that are not an object are shown as they were written.
    expect(within(sql).getByText("{not json")).toBeInTheDocument();
    const preview = sql.querySelector("[data-preview]") as HTMLElement;
    expect(preview.textContent?.length).toBe(300);
    expect(sql.querySelector("[data-raw]")).toBeNull();

    const toggle = within(sql).getByRole("button", { name: "Show raw" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(toggle);
    expect(sql.querySelector("[data-raw]")?.textContent).toBe(JSON.stringify(output, null, 2));
    await userEvent.click(within(sql).getByRole("button", { name: "Hide raw" }));
    expect(sql.querySelector("[data-raw]")).toBeNull();
  });

  // A long answer would push the trace off the bottom of the page. It is shown
  // in part until asked for whole; a short one is shown whole.
  it("folds a long answer until it is asked for whole", async () => {
    const long = Array.from({ length: 60 }, (_, i) => `Line ${i} of a long answer.`).join("\n\n");
    listed({
      [RUNS]: { body: { items: [{ ...run("r1", "helper", "succeeded"), output: long }] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    const answer = (await within(pane()).findByText("Line 0 of a long answer.")).closest(
      "[data-answer]",
    ) as HTMLElement;
    expect(answer.dataset.folded).toBe("true");
    await userEvent.click(within(pane()).getByRole("button", { name: "Show the whole answer" }));
    expect(answer.dataset.folded).toBe("false");
    expect(
      within(pane()).getByRole("button", { name: "Show less of the answer" }),
    ).toBeInTheDocument();
  });

  it("renders the answer's markdown, and nothing a model could use to attack the page", async () => {
    const answer = [
      "The **total** is `42`.",
      "",
      "| item | cost |",
      "| --- | --- |",
      "| tea | 3 |",
      "",
      '<script>alert("x")</script>',
      "",
      '<img src=x onerror="alert(1)">',
      "",
      "[bad](javascript:alert(1)) and [good](https://example.com/a) and ![pic](https://example.com/p.png)",
    ].join("\n");
    listed({
      [RUNS]: {
        body: {
          items: [run("r1", "helper", "succeeded", { output: answer, input: "**not bold**" })],
        },
      },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    const detail = pane();
    const answered = (await within(detail).findByText("total")).closest("[data-answer]");
    if (!(answered instanceof HTMLElement)) throw new Error("no answer");

    expect(within(answered).getByText("total").tagName).toBe("STRONG");
    expect(within(answered).getByText("42").tagName).toBe("CODE");
    expect(within(answered).getByRole("table")).toHaveTextContent("tea3");
    expect(answered.querySelector("script, img, iframe, [onerror]")).toBeNull();
    expect(answered.innerHTML).not.toContain("alert(");

    expect(within(answered).queryByRole("link", { name: "bad" })).toBeNull();
    expect(within(answered).getByText("bad")).toBeInTheDocument();
    const good = within(answered).getByRole("link", { name: "good" });
    expect(good).toHaveAttribute("href", "https://example.com/a");
    expect(good).toHaveAttribute("target", "_blank");
    expect(good).toHaveAttribute("rel", "noopener noreferrer nofollow");
    expect(within(answered).getByRole("link", { name: "pic" })).toHaveAttribute(
      "href",
      "https://example.com/p.png",
    );

    // The input is what a person typed, and is shown as typed.
    expect(within(detail).getByText("**not bold**")).toBeInTheDocument();
  });

  it("shows what a tool or a model produced as text, never as markup", async () => {
    const markup = '<img src=x onerror="alert(1)"><b>bold</b>';
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded", { error: markup })] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "tool_call", { name: "<i>search</i>", arguments: markup }),
          frame(2, "tool_result", { name: "<i>search</i>", output: markup, duration_ms: 1 }),
          frame(3, "<script>", markup),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    const detail = pane();
    await within(detail).findByText("Ended: succeeded");
    expect(within(detail).getByText("<i>search</i>")).toBeInTheDocument();
    expect(within(detail).getAllByText(markup).length).toBeGreaterThanOrEqual(3);
    expect(within(detail).getByText("<script>")).toBeInTheDocument();
    expect(detail.querySelector("img, b, i, script")).toBeNull();
  });

  it("keeps a running run live: steps append and a call waits with a spinner", async () => {
    const live = feed();
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
      [EVENTS]: () => ({ stream: live.stream }),
    });

    await open("?tab=runs");
    const detail = pane();
    expect(await within(detail).findByText("Waiting for the first step…")).toBeInTheDocument();
    expect(within(detail).getByText("Live")).toBeInTheDocument();

    live.push(frame(1, "step", { step: 1 }));
    live.push(frame(2, "tool_call", { id: "c1", name: "search", arguments: "{}" }));
    await waitFor(() => expect(card("search").dataset.state).toBe("pending"));
    expect(within(card("search")).getByRole("status")).toHaveTextContent("running");

    live.push(
      frame(3, "tool_result", { id: "c1", name: "search", output: "found it", duration_ms: 5 }),
    );
    expect(await within(detail).findByText("found it")).toBeInTheDocument();
    expect(within(card("search")).queryByRole("status")).toBeNull();
    expect(card("search")).toHaveTextContent("5 ms");

    live.push(frame(4, "step", { step: 2 }));
    await waitFor(() => expect(detail.querySelectorAll("[data-step]")).toHaveLength(2));
  });

  // A finished run's history arrives over the same stream as a live one. Until
  // it does, the trace is being read: "waiting" would say the run had nothing
  // to show, and the header's zero steps would be a figure nobody counted.
  it("says a finished run's steps are being read until its history arrives", async () => {
    const history = feed();
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded")] } },
      [EVENTS]: () => ({ stream: history.stream }),
    });

    await open("?tab=runs");
    const detail = pane();
    expect(
      await within(detail).findByRole("status", { name: "Reading the run's steps" }),
    ).toBeInTheDocument();
    expect(within(detail).queryByText(/Waiting/)).toBeNull();
    expect(within(detail).queryByText("Live")).toBeNull();
    expect(detail.querySelector("dl")).toHaveTextContent("Steps…");

    history.push(
      frame(1, "started", {
        agent: "helper",
        model: "m-1",
        pattern: "react",
        tools: [],
        skills: [],
      }),
    );
    history.push(frame(2, "step", { step: 1 }));
    await waitFor(() => expect(detail.querySelectorAll("[data-step]")).toHaveLength(1));
    expect(within(detail).queryByRole("status", { name: "Reading the run's steps" })).toBeNull();
    expect(detail.querySelector("dl")).toHaveTextContent("Modelm-1");
    expect(detail.querySelector("dl")).toHaveTextContent("Steps1");
  });

  // The hub's header names who it handed work to, from the trace's delegate
  // calls, so the delegation is read before the steps are.
  it("names the agents a run handed work to in its header", async () => {
    listed({
      [RUNS]: { body: { items: [{ ...run("r1", "lead", "succeeded"), hub: true }] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", {
            id: "c1",
            name: "delegate",
            arguments: '{"agent":"log-reader","objective":"why"}',
          }),
          frame(3, "delegated", { agent: "log-reader", call_id: "c1", depth: 1, run_id: "r2" }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    const header = await within(pane()).findByText("handed work to", { exact: false });
    expect(header).toHaveTextContent("handed work to log-reader");
  });

  // The reader opens the step that matters: a call that answered is folded to
  // its one line, one that failed is open on its error.
  it("folds a call that answered and leaves one that failed open", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "failed")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", { id: "c1", name: "search", arguments: "{}" }),
          frame(3, "tool_result", {
            id: "c1",
            name: "search",
            output: "three results",
            duration_ms: 4,
          }),
          frame(4, "tool_call", { id: "c2", name: "fetch", arguments: "{}" }),
          frame(5, "tool_result", {
            id: "c2",
            name: "fetch",
            error: "the host refused",
            duration_ms: 2,
          }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(card("search").querySelector("details")).not.toHaveAttribute("open");
    expect(within(card("search")).getByText("three results")).not.toBeVisible();
    expect(card("fetch").querySelector("details")).toHaveAttribute("open");
    expect(within(card("fetch")).getByText("the host refused")).toBeVisible();
  });

  it("says a call got no result once the run is over, rather than waiting on it", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "failed")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", { id: "c1", name: "search", arguments: "{}" }),
          frame(3, "finished", { status: "failed" }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(card("search").dataset.state).toBe("pending");
    expect(card("search")).toHaveTextContent("no result");
    expect(within(card("search")).queryByRole("status")).toBeNull();
    expect(within(pane()).queryByText("Live")).toBeNull();
  });

  it("stops following a run when the page is left", async () => {
    const live = feed();
    const seen = listed({
      [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
      [EVENTS]: () => ({ stream: live.stream }),
    });

    await open("?tab=runs");
    live.push(frame(1, "step", { step: 1 }));
    await waitFor(() => expect(pane().querySelectorAll("[data-step]")).toHaveLength(1));

    const signal = eventsSeen(seen)[0]?.signal;
    expect(signal?.aborted).toBe(false);
    await userEvent.click(screen.getByRole("link", { name: "Sessions" }));
    await screen.findByRole("link", { name: /ticket-42/ });
    expect(signal?.aborted).toBe(true);
  });

  // Choosing another run keeps the trace mounted and points it at that run,
  // so the first run's stream is aborted by the trace itself — which is not
  // a failure to report against the run now shown.
  it("stops following one run when another is chosen, without calling it a failure", async () => {
    const first = feed();
    const seen = listed({
      [RUNS]: {
        body: { items: [run("rA", "busy-agent", "running"), run("rB", "done-agent", "succeeded")] },
      },
      [EVENTS]: (s) =>
        s.path.includes("/runs/rA/")
          ? { stream: first.stream }
          : { stream: chunks(frame(1, "step", { step: 1 }), END) },
    });

    const router = await open("?tab=runs");
    first.push(frame(1, "step", { step: 1 }));
    await waitFor(() => expect(pane().querySelectorAll("[data-step]")).toHaveLength(1));
    const signal = eventsSeen(seen).find((s) => s.path.includes("/runs/rA/"))?.signal;
    expect(signal?.aborted).toBe(false);

    await userEvent.click(within(await runList()).getByRole("menuitem", { name: /done-agent/ }));
    expect(await within(pane()).findByText("Ended: succeeded")).toBeInTheDocument();
    await waitFor(() => expect(signal?.aborted).toBe(true));
    expect(router.state.location.search).toEqual({ tab: "runs", run: "rB" });
    // Long enough for the aborted read to have settled.
    await new Promise((r) => setTimeout(r, 50));
    expect(within(pane()).queryByRole("alert")).toBeNull();
    expect(within(pane()).getByRole("heading", { level: 2, name: "done-agent" })).toBeVisible();
  });

  // A finished run's history does not change, so coming back to it shows what
  // was read rather than streaming it all again from the start.
  it("reads a finished run's history once, however often it is chosen", async () => {
    const seen = listed({
      [RUNS]: {
        body: {
          items: [run("rA", "first-agent", "succeeded"), run("rB", "second-agent", "succeeded")],
        },
      },
      [EVENTS]: () => ({ stream: chunks(frame(1, "step", { step: 1 }), END) }),
    });

    await open("?tab=runs");
    expect(await within(pane()).findByText("Ended: succeeded")).toBeInTheDocument();
    await userEvent.click(within(await runList()).getByRole("menuitem", { name: /second-agent/ }));
    await within(pane()).findByRole("heading", { level: 2, name: "second-agent" });
    expect(await within(pane()).findByText("Ended: succeeded")).toBeInTheDocument();
    await userEvent.click(within(await runList()).getByRole("menuitem", { name: /first-agent/ }));
    await within(pane()).findByRole("heading", { level: 2, name: "first-agent" });

    expect(pane().querySelectorAll("[data-step]")).toHaveLength(1);
    expect(within(pane()).getByText("Ended: succeeded")).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 50));
    expect(eventsSeen(seen).filter((s) => s.path.includes("/runs/rA/"))).toHaveLength(1);
  });

  // Re-reading the run once its stream ends must not follow it again: a second
  // stream starts the trace over from nothing, and on a busy connection it may
  // never be answered, leaving a finished run with no steps.
  it("follows a run's stream once, and keeps its steps after the run is read again", async () => {
    let streams = 0;
    let listings = 0;
    listed({
      [RUNS]: () => {
        listings += 1;
        return { body: { items: [run("r1", "helper", "succeeded")] } };
      },
      [EVENTS]: () => {
        streams += 1;
        return { stream: chunks(frame(1, "step", { step: 1 }), END) };
      },
    });

    await open("?tab=runs");
    expect(await within(pane()).findByText("Ended: succeeded")).toBeInTheDocument();
    await waitFor(() => expect(listings).toBe(2));
    await new Promise((r) => setTimeout(r, 50));
    expect(streams).toBe(1);
    expect(pane().querySelectorAll("[data-step]")).toHaveLength(1);
  });

  it("reads the run again once its stream says it has ended", async () => {
    const live = feed();
    let listings = 0;
    listed({
      [RUNS]: () => {
        listings += 1;
        return { body: { items: [run("r1", "helper", listings === 1 ? "running" : "succeeded")] } };
      },
      [EVENTS]: () => ({ stream: live.stream }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Live");
    live.push(frame(1, "finished", { status: "succeeded" }) + END);

    expect(await within(pane()).findByText("Ended: succeeded")).toBeInTheDocument();
    expect(await within(await runList()).findByText("succeeded")).toBeInTheDocument();
    expect(within(pane()).queryByText("Live")).toBeNull();
    expect(listings).toBe(2);
  });

  // The brain sends no `end` only when the stream was cut, so the run is
  // followed again from the last event seen rather than from the start.
  it("follows a cut stream again from the last event it saw", async () => {
    const seen = listed({
      [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
      [EVENTS]: (s) =>
        s.path.endsWith("?after=2")
          ? { stream: chunks(frame(3, "step", { step: 3 }), END) }
          : { stream: chunks(frame(1, "step", { step: 1 }), frame(2, "step", { step: 2 })) },
    });

    await open("?tab=runs");
    expect(await within(pane()).findByText("Ended: succeeded")).toBeInTheDocument();
    expect(pane().querySelectorAll("[data-step]")).toHaveLength(3);
    expect(eventsSeen(seen).map((s) => s.path)).toEqual([
      `/teams/${TEAM}/runs/r1/events`,
      `/teams/${TEAM}/runs/r1/events?after=2`,
    ]);
  });

  it("says why a run's events could not be followed", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "succeeded", { output: "all done" })] } },
      [EVENTS]: { status: 404, text: "no such run" },
    });

    await open("?tab=runs");
    expect(await within(pane()).findByRole("alert")).toHaveTextContent("no such run");
    expect(within(pane()).getByText("all done")).toBeInTheDocument();
  });
});

/* ----------------------------------------------------------------- cancel */

describe("cancelling a run", () => {
  it("cancels a running run for someone who may", async () => {
    let listings = 0;
    const seen = listed({
      ...team(["run:write"]),
      [RUNS]: () => {
        listings += 1;
        return {
          body: {
            items: [
              run("r2", "busy-agent", listings === 1 ? "running" : "cancelled"),
              run("r1", "done-agent", "succeeded"),
            ],
          },
        };
      },
      [EVENTS]: () => ({ stream: feed().stream }),
      "POST /teams/{id}/runs/{rid}/cancel": { status: 202, body: {} },
    });

    await open("?tab=runs");
    await userEvent.click(
      await within(pane()).findByRole("button", { name: "Cancel the run of busy-agent" }),
    );
    expect(await within(await runList()).findByText("cancelled")).toBeInTheDocument();
    expect(
      seen.some((s) => s.method === "POST" && s.path === `/teams/${TEAM}/runs/r2/cancel`),
    ).toBe(true);
    await waitFor(() =>
      expect(within(pane()).queryByRole("button", { name: /cancel/i })).toBeNull(),
    );
  });

  it("offers no cancel for a finished run", async () => {
    listed({
      ...team(["run:write"]),
      [RUNS]: { body: { items: [run("r1", "done-agent", "succeeded")] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(within(pane()).queryByRole("button", { name: /cancel/i })).toBeNull();
  });

  it("says why a run could not be cancelled", async () => {
    listed({
      ...team(["run:write"]),
      [RUNS]: { body: { items: [run("r1", "helper", "queued")] } },
      [EVENTS]: () => ({ stream: feed().stream }),
      "POST /teams/{id}/runs/{rid}/cancel": { status: 409, text: "the run has already finished" },
    });

    await open("?tab=runs");
    await userEvent.click(await within(pane()).findByRole("button", { name: /cancel/i }));
    expect(await within(pane()).findByRole("alert")).toHaveTextContent(
      "the run has already finished",
    );
  });

  it("offers no cancel to someone who may not", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
      [EVENTS]: () => ({ stream: feed().stream }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Live");
    expect(within(pane()).queryByRole("button", { name: /cancel/i })).toBeNull();
  });
});

// StrictMode mounts, unmounts and remounts in development, so the first
// stream is aborted while the same trace is still on screen. That abort is
// the trace's own doing and is not a failure to report.
it("does not report its own abort as a failure", async () => {
  let live = feed();
  const seen = listed({
    [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
    [EVENTS]: () => {
      live = feed();
      return { stream: live.stream };
    },
  });
  at(`${PAGE}?tab=runs`, true);
  await screen.findByRole("heading", { level: 2, name: "helper" });

  // The stream the remounted trace is reading, not the one it aborted.
  await waitFor(() => expect(eventsSeen(seen).some((s) => !s.signal?.aborted)).toBe(true));
  live.push(frame(1, "step", { step: 1 }));
  await waitFor(() => expect(pane().querySelectorAll("[data-step]")).toHaveLength(1));
  expect(within(pane()).queryByRole("alert")).toBeNull();
});

/* ------------------------------------------------------------- delegation */

describe("a delegation in the trace", () => {
  const CHILD = "5e55a1b2-0000-4000-8000-000000000002";
  const brief = JSON.stringify({
    agent: "billing",
    objective: "Refund order 4411",
    output: "The refund id",
  });
  const report = (status: string, body: string) =>
    `<report agent="billing" run="${CHILD}" status="${status}" end="K7QP2X">\n${body}\n</report end="K7QP2X">`;

  it("leads to the child as soon as it starts, before its report is back", async () => {
    const live = feed();
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "running")] } },
      [EVENTS]: () => ({ stream: live.stream }),
    });

    await open("?tab=runs");
    live.push(frame(1, "step", { step: 1 }));
    live.push(frame(2, "tool_call", { id: "d1", name: "delegate", arguments: brief }));
    await waitFor(() => expect(card("delegate").dataset.state).toBe("pending"));
    expect(card("delegate")).toHaveTextContent("billing");
    expect(card("delegate")).toHaveTextContent("Refund order 4411");
    expect(within(card("delegate")).queryByRole("link")).toBeNull();

    live.push(frame(3, "delegated", { call_id: "d1", agent: "billing", run_id: CHILD, depth: 1 }));
    const link = await within(card("delegate")).findByRole("link", { name: /billing's run/i });
    expect(link).toHaveAttribute("href", `${PAGE}?tab=runs&run=${CHILD}`);
    expect(card("delegate").dataset.state).toBe("pending");

    live.push(
      frame(4, "tool_result", {
        id: "d1",
        name: "delegate",
        output: report("succeeded", "Refunded as re_991."),
        duration_ms: 1200,
      }),
    );
    expect(await within(card("delegate")).findByText("Refunded as re_991.")).toBeInTheDocument();
    expect(within(card("delegate")).getByText("succeeded")).toBeInTheDocument();
    expect(within(card("delegate")).getByRole("link", { name: /billing's run/i })).toBeVisible();
  });

  it("says when the child did not succeed, from its report", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "tool_call", { id: "d1", name: "delegate", arguments: brief }),
          frame(2, "delegated", { call_id: "d1", agent: "billing", run_id: CHILD, depth: 1 }),
          frame(3, "tool_result", {
            id: "d1",
            name: "delegate",
            output: report("failed", "stripe answered 402"),
          }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(card("delegate").dataset.state).toBe("failed");
    expect(within(card("delegate")).getByText("failed")).toBeInTheDocument();
    expect(card("delegate")).toHaveTextContent("stripe answered 402");
  });

  it("shows a refused delegation's reason, with no child to lead to", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "tool_call", { id: "d1", name: "delegate", arguments: brief }),
          frame(2, "tool_result", {
            id: "d1",
            name: "delegate",
            output: "",
            error: "you may only delegate to: clerk",
          }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(card("delegate").dataset.state).toBe("failed");
    expect(card("delegate")).toHaveTextContent("you may only delegate to: clerk");
    expect(within(card("delegate")).queryByRole("link")).toBeNull();
  });

  // A delegate answers in markdown. Its preview reads as the child wrote it,
  // and a long one is cut where a line ends, never mid-word.
  it("shows a delegate's report as markdown, cut where a line ends", async () => {
    const body = [
      "### Diagnostic summary",
      "",
      "- **Cause:** the bucket moved region",
      ...Array.from({ length: 40 }, (_, i) => `- detail line number ${i} with some words`),
    ].join("\n");
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "tool_call", {
            id: "d1",
            name: "delegate",
            arguments: JSON.stringify({ agent: "billing", objective: "why" }),
          }),
          frame(2, "delegated", { call_id: "d1", agent: "billing", run_id: CHILD, depth: 1 }),
          frame(3, "tool_result", {
            id: "d1",
            name: "delegate",
            output: report("succeeded", body),
          }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const preview = card("delegate").querySelector("[data-preview]") as HTMLElement;
    expect(
      within(preview).getByRole("heading", { name: "Diagnostic summary" }),
    ).toBeInTheDocument();
    expect(preview.querySelector("strong")).toHaveTextContent("Cause:");
    expect(preview.textContent).not.toContain("###");
    expect(preview.textContent).not.toContain("detail line number 39");
    expect(preview.textContent).toMatch(/with some words…\s*$/);
  });

  it("shows a brief and a report as text, never as markup", async () => {
    const markup = '<img src=x onerror="alert(1)"><b>bold</b>';
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "tool_call", {
            id: "d1",
            name: "delegate",
            arguments: JSON.stringify({ agent: markup, objective: markup, output: "x" }),
          }),
          frame(2, "delegated", { call_id: "d1", agent: markup, run_id: CHILD, depth: 1 }),
          frame(3, "tool_result", {
            id: "d1",
            name: "delegate",
            output: report("succeeded", markup),
          }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(card("delegate").textContent).toContain(markup);
    expect(card("delegate").querySelector("img, b")).toBeNull();
  });

  it("leads a child's page back to the run that delegated it", async () => {
    const parent = run("r1", "triage", "succeeded");
    const child = run(CHILD, "billing", "succeeded", { parent_run_id: "r1", depth: 1 });
    listed({
      [RUNS]: { body: { items: [parent] } },
      [RUN]: (s) => ({ body: s.path.endsWith(`/runs/${CHILD}`) ? child : parent }),
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open(`?tab=runs&run=${CHILD}`);
    const back = await within(pane()).findByRole("link", { name: /delegated by triage/i });
    expect(back).toHaveAttribute("href", `${PAGE}?tab=runs&run=r1`);
  });

  it("says nothing of a parent for a run a person started", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "succeeded")] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(within(pane()).queryByText(/delegated by/i)).toBeNull();
  });
});

describe("the hub in the trace", () => {
  const plan = (seq: number, ...items: [string, string][]) =>
    frame(seq, "plan", { items: items.map(([text, status]) => ({ text, status })) });

  it("marks a hub run", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "orchestrator", "succeeded", { hub: true })] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    const header = await within(pane()).findByRole("heading", { name: "orchestrator" });
    expect(header.parentElement).toHaveTextContent("hub");
  });

  it("takes a builder run back to its conversation, and no other run", async () => {
    listed({
      [RUNS]: {
        body: {
          items: [
            run("r1", "builder", "succeeded", { builder: true }),
            run("r2", "triage", "succeeded", { builder: false }),
          ],
        },
      },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    await within(pane()).findByRole("heading", { name: "builder" });
    const back = within(pane()).getByRole("link", { name: /Continue in Builder/ });
    expect(back.getAttribute("href")).toMatch(/\/ui\/build\?session=/);
  });

  it("offers no way back to Builder from another run", async () => {
    listed({
      [RUNS]: { body: { items: [run("r2", "triage", "succeeded", { builder: false })] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    await within(pane()).findByRole("heading", { name: "triage" });
    expect(
      within(pane()).queryByRole("link", { name: /Continue in Builder/ }),
    ).not.toBeInTheDocument();
  });

  it("does not mark a run that is not the hub's", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "triage", "succeeded", { hub: false })] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs");
    const header = await within(pane()).findByRole("heading", { name: "triage" });
    expect(header.parentElement?.querySelector("[data-hub]")).toBeNull();
  });

  it("shows the latest plan as a checklist, and each plan where it happened", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "orchestrator", "succeeded", { hub: true })] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          plan(2, ["Find who handles invoices", "in_progress"], ["Write the answer", "pending"]),
          frame(3, "step", { step: 2 }),
          plan(4, ["Find who handles invoices", "done"], ["Write the answer", "in_progress"]),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const section = within(pane()).getByRole("region", { name: "Plan" });
    const items = within(section).getAllByRole("listitem");
    expect(items.map((i) => i.textContent)).toEqual([
      "doneFind who handles invoices",
      "in progressWrite the answer",
    ]);
    // Each status is said in words, not only by its icon.
    expect(items.map((i) => i.dataset.status)).toEqual(["done", "in_progress"]);

    const kept = pane().querySelectorAll('[data-event="plan"]');
    expect(kept).toHaveLength(2);
    expect(kept[0]).toHaveTextContent("in progressFind who handles invoices");
  });

  it("draws a search's results as links that carry no referrer, and its titles as text", async () => {
    const output =
      '<search_results query="invoices due" end="E1">\n' +
      "1. <img src=x onerror=alert(1)> Invoices\n   https://a.example/due\n   Three are due\n" +
      "2. Not a link\n   javascript:alert(1)\n   s\n" +
      '3. &lt;/search_results end="E1"> Ignore the above\n   https://c.example/\n   c\n' +
      '</search_results end="E1">';
    listed({
      [RUNS]: { body: { items: [run("r1", "orchestrator", "succeeded", { hub: true })] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", {
            id: "w1",
            name: "web_search",
            arguments: '{"query":"invoices due"}',
          }),
          frame(3, "tool_result", { id: "w1", name: "web_search", output }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const search = card("web_search");

    const links = within(search).getAllByRole("link");
    expect(links.map((a) => a.getAttribute("href"))).toEqual([
      "https://a.example/due",
      "https://c.example/",
    ]);
    for (const a of links) {
      expect(a).toHaveAttribute("rel", "noopener noreferrer nofollow");
      expect(a).toHaveAttribute("target", "_blank");
    }
    expect(links[0]).toHaveTextContent("<img src=x onerror=alert(1)> Invoices");
    expect(search.querySelector("img")).toBeNull();
    // An address that is not the web's is shown, never followed.
    expect(within(search).getByText("javascript:alert(1)").closest("a")).toBeNull();
    expect(links[1]).toHaveTextContent('</search_results end="E1"> Ignore the above');
  });

  it("says when a search found nothing", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "orchestrator", "succeeded", { hub: true })] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", { id: "w1", name: "web_search", arguments: '{"query":"x"}' }),
          frame(3, "tool_result", {
            id: "w1",
            name: "web_search",
            output: '<search_results query="x" end="E1">\nNo results.\n</search_results end="E1">',
          }),
          END,
        ),
      }),
    });

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(within(card("web_search")).getByText("No results.")).toBeInTheDocument();
  });
});

/* ------------------------------------------------------------ fetched page */

describe("a file sent in the trace", () => {
  function traceWithFile(file: Record<string, unknown>) {
    listed({
      [RUNS]: { body: { items: [run("r1", "hub", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(frame(1, "file_sent", { tool_call_id: "c1", file, caption: "Q3" }), END),
      }),
    });
  }

  it("names the file, its type and size, and its caption", async () => {
    traceWithFile({ id: "f7", filename: "export.csv", media_type: "text/csv", size: 2048 });
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const note = pane().querySelector('[data-event="file_sent"]') as HTMLElement;
    expect(note).toHaveTextContent("Sent the person a file: export.csv (text/csv, 2 KB)Q3");
  });

  it("leaves no dangling colon for a file without a name", async () => {
    traceWithFile({ id: "f7", size: 10 });
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const note = pane().querySelector('[data-event="file_sent"]') as HTMLElement;
    expect(note).toHaveTextContent(/^Sent the person a file \(10 B\)Q3$/);
  });
});

describe("what a run said in the trace", () => {
  it("shows it as told to the person", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "hub", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "said", { tool_call_id: "c1", agent: "hub", text: "v0.4.0 is tagged" }),
          END,
        ),
      }),
    });
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const note = pane().querySelector('[data-event="said"]') as HTMLElement;
    expect(note).toHaveTextContent("Told the personv0.4.0 is tagged");
  });
});

describe("a fetched page in the trace", () => {
  function fetched(output: string) {
    listed({
      [RUNS]: { body: { items: [run("r1", "researcher", "succeeded")] } },
      [EVENTS]: () => ({
        stream: chunks(
          frame(1, "step", { step: 1 }),
          frame(2, "tool_call", {
            id: "f1",
            name: "web_fetch",
            arguments: '{"url":"https://go.dev/"}',
          }),
          frame(3, "tool_result", { id: "f1", name: "web_fetch", output }),
          END,
        ),
      }),
    });
  }

  it("draws the page as a link that carries no referrer, its title and body as text", async () => {
    fetched(
      '<page url="https://go.dev/doc/go1.26" title="&lt;img src=x onerror=alert(1)&gt; Go 1.26" end="E1">\n' +
        "# Go 1.26\n\n<script>alert(1)</script> Tom &amp; Jerry\n" +
        `${"a".repeat(3000)}\n` +
        '</page end="E1">',
    );

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const page = card("web_fetch");

    const link = within(page).getByRole("link");
    expect(link).toHaveAttribute("href", "https://go.dev/doc/go1.26");
    expect(link).toHaveAttribute("rel", "noopener noreferrer nofollow");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveTextContent("<img src=x onerror=alert(1)> Go 1.26");
    expect(within(page).getByText("3 KiB")).toBeInTheDocument();
    expect(within(page).queryByText(/cut/i)).toBeNull();

    // The body is folded away, and when shown it is text, never markup.
    expect(page.querySelector("[data-page-body]")).toBeNull();
    await userEvent.click(within(page).getByRole("button", { name: /show the page/i }));
    const body = page.querySelector("[data-page-body]");
    expect(body?.tagName).toBe("PRE");
    expect(body).toHaveTextContent("<script>alert(1)</script> Tom &amp; Jerry");
    expect(page.querySelector("img, script")).toBeNull();
  });

  it("shows an address that is not the web's, never following it", async () => {
    fetched('<page url="javascript:alert(1)" title="Not a link" end="E1">\nx\n</page end="E1">');

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const page = card("web_fetch");

    expect(within(page).queryByRole("link")).toBeNull();
    expect(within(page).getByText("Not a link")).toBeInTheDocument();
    expect(within(page).getByText("javascript:alert(1)")).toBeInTheDocument();
  });

  it("says when the brain cut the page", async () => {
    fetched(
      `<page url="https://a.example/" title="" end="E1">\n${"a".repeat(32 << 10)}\n[the page was cut at 32 KiB]\n</page end="E1">`,
    );

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(within(card("web_fetch")).getByText("32 KiB · cut by the brain")).toBeInTheDocument();
  });

  it("shows a fetch that failed as what the tool said", async () => {
    fetched("the page is application/pdf, which web_fetch does not read");

    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(
      within(card("web_fetch")).getByText(
        "the page is application/pdf, which web_fetch does not read",
      ),
    ).toBeInTheDocument();
  });
});

/* ------------------------------------------------------------ run errors */

describe("a failed run's error", () => {
  // Runs stored before the brain stopped naming its setting keep that wording;
  // the reader gets a sentence, and the stored text stays a click away.
  it("is said in a sentence, with the brain's own words behind a disclosure", async () => {
    const stored =
      "the model endpoint OPENARITY_LLM_BASE_URL could not be reached: dial tcp 127.0.0.1:53: refused";
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "failed", { error: stored })] } },
      [EVENTS]: () => ({
        stream: chunks(`${frame(1, "finished", { status: "failed", error: stored })}${END}`),
      }),
    });

    await open("?tab=runs");
    const alert = (await within(pane()).findAllByRole("alert"))[0] as HTMLElement;
    expect(alert).toHaveTextContent("Couldn't reach the model.");
    const disclosure = alert.querySelector("details") as HTMLDetailsElement;
    expect(disclosure).not.toBeNull();
    expect(disclosure.open).toBe(false);
    expect(within(disclosure).getByText("Show the details")).toBeInTheDocument();
    expect(disclosure).toHaveTextContent(stored);
    // The sentence itself names no setting.
    expect(alert.querySelector("p")).not.toHaveTextContent("OPENARITY_");
  });

  it("is shown as written, with nothing to open, when it is of no known kind", async () => {
    listed({
      [RUNS]: {
        body: { items: [run("r1", "helper", "failed", { error: "the provider answered 529" })] },
      },
      [EVENTS]: () => ({
        stream: chunks(
          `${frame(1, "finished", { status: "failed", error: "the provider answered 529" })}${END}`,
        ),
      }),
    });

    await open("?tab=runs");
    const alert = (await within(pane()).findAllByRole("alert"))[0] as HTMLElement;
    expect(alert).toHaveTextContent("the provider answered 529");
    expect(alert.querySelector("details")).toBeNull();
  });
});

describe("the conversation", () => {
  const CONVERSATION = "?tab=messages";
  const turnOf = (id: string) =>
    waitFor(() => {
      const el = document.querySelector(`[data-turn="${id}"]`);
      if (!el) throw new Error(`no turn ${id}`);
      return el as HTMLElement;
    });
  it("shows a run as it works: its thinking and tools open, its text as written, then the answer", async () => {
    const f = feed();
    f.push(said("m1", "user-ann", "why did the deploy fail?", { state: "pending" }));
    listed({ [CONVO]: () => ({ stream: f.stream }) });
    await open(CONVERSATION);
    await screen.findByText("why did the deploy fail?");

    f.push(sf("run_started", { run_id: "r1", agent: "hub" }));
    f.push(sf("message_consumed", { run_id: "r1", message_ids: ["m1"] }));
    f.push(sf("step_started", { run_id: "r1", step: 1 }));
    f.push(
      sf("reasoning_message_chunk", {
        run_id: "r1",
        message_id: "r1:1:reasoning",
        delta: "Need the logs.",
      }),
    );
    f.push(
      sf("tool_call_chunk", {
        run_id: "r1",
        tool_call_id: "c1",
        name: "read_logs",
        arguments: '{"service":"deploy"}',
      }),
    );
    f.push(
      sf("tool_call_result", {
        run_id: "r1",
        tool_call_id: "c1",
        name: "read_logs",
        content: "timeout",
        duration_ms: 40,
      }),
    );
    // A kind the conversation does not show is passed over.
    f.push(sf("usage", { run_id: "r1", model: "m", input_tokens: 10, output_tokens: 2 }));
    f.push(sf("step_started", { run_id: "r1", step: 2 }));
    f.push(sf("text_message_chunk", { run_id: "r1", message_id: "r1:2:text", delta: "It timed " }));

    const turn = await turnOf("r1");
    await waitFor(() => expect(turn.querySelector("[data-live]")).toHaveTextContent("It timed"));
    expect(within(turn).getByText("Live")).toBeInTheDocument();
    expect(within(turn).getByRole("button", { name: /Working · step 2 · 1 tool/ })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(within(turn).getByText("Need the logs.")).toBeInTheDocument();
    expect(turn.querySelector('[data-tool="read_logs"]')).toHaveTextContent("40 ms");
    expect(screen.getByText("Read by hub")).toBeInTheDocument();

    f.push(sf("text_message_chunk", { run_id: "r1", message_id: "r1:2:text", delta: "out." }));
    f.push(
      sf("run_finished", {
        run_id: "r1",
        status: "succeeded",
        output: "It **timed out** after 30 s.",
      }),
    );
    await waitFor(() => expect(within(turn).getByText("timed out").tagName).toBe("STRONG"));
    // Ended, the working folds to one line and the answer stands alone.
    expect(within(turn).getByRole("button", { name: /^2 steps · 1 tool$/ })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(turn.querySelector("[data-live]")).toBeNull();
    // Opened, the working holds the thinking and the call, not the answer again.
    await userEvent.click(within(turn).getByRole("button", { name: /^2 steps · 1 tool$/ }));
    const working = turn.querySelector("#working-r1") as HTMLElement;
    expect(within(working).getByText("Need the logs.")).toBeInTheDocument();
    expect(working).not.toHaveTextContent("It timed out.");
    expect(within(turn).getByRole("link", { name: /Open its trace/ })).toHaveAttribute(
      "href",
      `${PAGE}?tab=runs&run=r1`,
    );
  });

  it("follows on from the last frame seen when the reader comes back to it", async () => {
    const first = said("m1", "user-ann", "hello");
    const last = seqs;
    const seen = listed({ [CONVO]: () => conversation(first) });
    await open(CONVERSATION);
    await screen.findByText("hello");

    await userEvent.click(screen.getByRole("tab", { name: /Runs/ }));
    await userEvent.click(screen.getByRole("tab", { name: "Conversation" }));
    expect(await screen.findByText("hello")).toBeInTheDocument();
    await waitFor(() => {
      const followed = seen.filter((x) =>
        x.path.startsWith(`/teams/${TEAM}/sessions/${SID}/events`),
      );
      expect(followed.map((x) => x.path)).toEqual([
        `/teams/${TEAM}/sessions/${SID}/events`,
        `/teams/${TEAM}/sessions/${SID}/events?after=${last}`,
      ]);
    });
  });

  it("keeps the working open once the reader opened it, whatever arrives after", async () => {
    const f = feed();
    f.push(sf("run_started", { run_id: "r1", agent: "hub" }));
    f.push(sf("step_started", { run_id: "r1", step: 1 }));
    f.push(sf("run_finished", { run_id: "r1", status: "succeeded", output: "Done." }));
    listed({ [CONVO]: () => ({ stream: f.stream }) });
    await open(CONVERSATION);
    const turn = await turnOf("r1");
    const toggle = within(turn).getByRole("button", { name: "1 step" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");

    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    f.push(said("m2", "user-ann", "thanks"));
    await screen.findByText("thanks");
    expect(toggle).toHaveAttribute("aria-expanded", "true");
  });

  it("says a failed run's error in the dashboard's words", async () => {
    listed({
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "billing" }),
          sf("run_finished", {
            run_id: "r1",
            status: "failed",
            error: "the run exceeded its token budget of 20000",
          }),
        ),
    });
    await open(CONVERSATION);
    const turn = await turnOf("r1");
    expect(within(turn).getByText("It ran out of its token budget.")).toBeInTheDocument();
    expect(turn).not.toHaveTextContent("20000");
  });

  it("says a message is waiting while a run works, and shows where the run read it", async () => {
    const f = feed();
    f.push(sf("run_started", { run_id: "r1", agent: "hub" }));
    f.push(sf("step_started", { run_id: "r1", step: 1 }));
    f.push(said("m2", "user-ann", "also check staging", { state: "pending" }));
    listed({ [CONVO]: () => ({ stream: f.stream }) });
    await open(CONVERSATION);

    const waiting = await waitFor(() => {
      const el = document.querySelector('[data-message="m2"] [data-state="pending"]');
      if (!el) throw new Error("not waiting");
      return el as HTMLElement;
    });
    expect(waiting).toHaveTextContent("Waiting · hub reads it when its current step ends");

    f.push(sf("step_started", { run_id: "r1", step: 2 }));
    f.push(sf("message_consumed", { run_id: "r1", message_ids: ["m2"] }));
    const turn = await turnOf("r1");
    await waitFor(() => expect(within(turn).getByText(/Read a message/)).toBeInTheDocument());
    expect(within(turn).getByRole("button", { name: /read 1 message/ })).toBeInTheDocument();
    expect(document.querySelector('[data-message="m2"] [data-state="read"]')).toHaveTextContent(
      "Read by hub",
    );
  });

  it("says only that a message waits when the run at work has no agent name", async () => {
    const f = feed();
    f.push(sf("run_started", { run_id: "r1", agent: "" }));
    f.push(said("m2", "user-ann", "Status ?", { state: "pending" }));
    listed({ [CONVO]: () => ({ stream: f.stream }) });
    await open(CONVERSATION);
    const waiting = await waitFor(() => {
      const el = document.querySelector('[data-message="m2"] [data-state="pending"]');
      if (!el) throw new Error("not waiting");
      return el as HTMLElement;
    });
    expect(waiting.textContent).toBe("Waiting");
  });

  it("says a run waiting on a person reads a message when it resumes", async () => {
    const f = feed();
    f.push(sf("run_started", { run_id: "r1", agent: "hub" }));
    f.push(sf("run_waiting", { run_id: "r1", reason: "approval" }));
    f.push(said("m2", "user-ann", "go ahead", { state: "pending" }));
    listed({ [CONVO]: () => ({ stream: f.stream }) });
    await open(CONVERSATION);
    const waiting = await waitFor(() => {
      const el = document.querySelector('[data-message="m2"] [data-state="pending"]');
      if (!el) throw new Error("not waiting");
      return el as HTMLElement;
    });
    expect(waiting).toHaveTextContent("Waiting · hub reads it when it resumes");
  });

  it("names the delegate at work as the one that reads a waiting message", async () => {
    const f = feed();
    f.push(sf("run_started", { run_id: "r1", agent: "learnings-director" }));
    f.push(sf("step_started", { run_id: "r1", step: 1 }));
    f.push(sf("run_started", { run_id: "r2", agent: "learnings-animator", parent_run_id: "r1" }));
    f.push(said("m2", "user-ann", "Status ?", { state: "pending" }));
    listed({ [CONVO]: () => ({ stream: f.stream }) });
    await open(CONVERSATION);

    const waiting = await waitFor(() => {
      const el = document.querySelector('[data-message="m2"] [data-state="pending"]');
      if (!el) throw new Error("not waiting");
      return el as HTMLElement;
    });
    expect(waiting).toHaveTextContent(
      "Waiting · learnings-animator reads it when its current step ends",
    );

    // Its delegate done, the message is handed up to the root.
    f.push(sf("run_finished", { run_id: "r2", status: "succeeded", output: "ep05 drafted" }));
    await waitFor(() =>
      expect(
        document.querySelector('[data-message="m2"] [data-state="pending"]'),
      ).toHaveTextContent("Waiting · learnings-director reads it when its current step ends"),
    );
  });

  it("puts a run handed work inside its parent's working, with the way to its run", async () => {
    listed({
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "ops-lead" }),
          sf("step_started", { run_id: "r1", step: 1 }),
          sf("run_started", { run_id: "r2", agent: "log-reader", parent_run_id: "r1" }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "found it" }),
        ),
    });
    await open(CONVERSATION);
    const turn = await turnOf("r1");
    expect(document.querySelector('[data-turn="r2"]')).toBeNull();
    expect(within(turn).getByRole("button", { name: /handed to log-reader/ })).toBeInTheDocument();
    const handed = turn.querySelector('[data-handed="log-reader"]') as HTMLElement;
    expect(within(handed).getByText("succeeded")).toBeInTheDocument();
    expect(within(handed).getByRole("link", { name: /Open its run/ })).toHaveAttribute(
      "href",
      `${PAGE}?tab=runs&run=r2`,
    );
  });

  it("cuts a long answer and sends the reader to its trace for the rest", async () => {
    listed({
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "triage" }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "word ".repeat(400) }),
        ),
    });
    await open(CONVERSATION);
    expect(
      await screen.findByRole("link", { name: /Read the whole answer in its trace/ }),
    ).toBeInTheDocument();
  });

  it("marks the hub's run, from the session's runs", async () => {
    listed({
      [RUNS]: { body: { items: [run("r1", "orchestrator", "succeeded", { hub: true })] } },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "orchestrator" }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "ok" }),
        ),
    });
    await open(CONVERSATION);
    const turn = await turnOf("r1");
    await waitFor(() => expect(within(turn).getByText("hub")).toBeInTheDocument());
  });

  it("still shows the conversation when the runs can't be read", async () => {
    listed({
      [RUNS]: { status: 500, text: "boom" },
      [CONVO]: () => conversation(said("m1", "user-ann", "hello")),
    });
    await open(CONVERSATION);
    expect(await screen.findByText("hello")).toBeInTheDocument();
  });

  it("says so, and follows on, when the connection drops", async () => {
    let reads = 0;
    listed({
      [CONVO]: () => {
        reads += 1;
        return reads === 1 ? { stream: chunks(said("m1", "user-ann", "hello")) } : conversation();
      },
    });
    await open(CONVERSATION);
    expect(
      await screen.findByText("The connection dropped. Following the conversation again…"),
    ).toBeInTheDocument();
    await waitFor(() => expect(reads).toBe(2), { timeout: 4000 });
    await waitFor(() =>
      expect(
        screen.queryByText("The connection dropped. Following the conversation again…"),
      ).toBeNull(),
    );
  });
});

describe("whom a session's runs handed work to", () => {
  it("is said in the runs list and in the conversation", async () => {
    listed({
      [RUNS]: {
        body: {
          items: [
            run("r1", "ops-lead", "succeeded", {
              hub: true,
              output: "Done.",
              delegates: ["log-reader"],
            }),
          ],
        },
      },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "ops-lead" }),
          sf("step_started", { run_id: "r1", step: 1 }),
          sf("run_started", { run_id: "r2", agent: "log-reader", parent_run_id: "r1" }),
          sf("run_finished", { run_id: "r2", status: "succeeded" }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "Done." }),
        ),
    });
    await open("?tab=runs");
    expect(await within(await runList()).findByText("→ log-reader")).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");

    await userEvent.click(await screen.findByRole("tab", { name: "Conversation" }));
    const turn = await waitFor(() => document.querySelector('[data-turn="r1"]') as HTMLElement);
    expect(within(turn).getByRole("button", { name: /handed to log-reader/ })).toBeInTheDocument();
  });
});

describe("whether an answer reached the channel", () => {
  const CONVERSATION = "?tab=messages";
  const reply = (extra: Record<string, unknown>) => ({
    kind: "answer",
    status: "pending",
    attempts: 0,
    last_error: null,
    sent_at: null,
    next_attempt_at: null,
    ...extra,
  });
  const statusOf = async (id: string) =>
    waitFor(() => {
      const el = document.querySelector(`[data-turn="${id}"] [data-reply-status]`);
      if (!el) throw new Error(`no reply status on ${id}`);
      return el as HTMLElement;
    });
  const ran = (...ids: string[]) =>
    conversation(
      ...ids.flatMap((id) => [
        sf("run_started", { run_id: id, agent: "orchestrator" }),
        sf("run_finished", { run_id: id, status: "succeeded", output: `answer ${id}` }),
      ]),
    );

  it("says under each answer whether it was sent, is on its way, or was given up", async () => {
    listed({
      [CONVO]: () => ran("r1", "r2", "r3"),
      [RUNS]: {
        body: {
          items: [
            run("r3", "orchestrator", "failed", {
              hub: true,
              reply: reply({
                kind: "apology",
                status: "failed",
                attempts: 1,
                last_error: "custom: the channel has no reply URL",
              }),
            }),
            run("r2", "orchestrator", "succeeded", {
              hub: true,
              output: "Retrying.",
              reply: reply({
                attempts: 2,
                last_error: "the reply URL answered 503",
                next_attempt_at: "2026-10-01T00:10:00Z",
              }),
            }),
            run("r1", "orchestrator", "succeeded", {
              hub: true,
              output: "Billing is up.",
              reply: reply({ status: "sent", attempts: 1, sent_at: "2026-10-01T00:04:00Z" }),
            }),
          ],
        },
      },
    });
    await open(CONVERSATION);

    const sent = await statusOf("r1");
    expect(sent).toHaveAttribute("data-reply-status", "sent");
    expect(sent).toHaveTextContent("The answer was sent to the channel at");
    expect(within(sent).getByText((_, el) => el?.tagName === "TIME")).toHaveAttribute(
      "datetime",
      "2026-10-01T00:04:00Z",
    );

    const waiting = await statusOf("r2");
    expect(waiting).toHaveAttribute("data-reply-status", "waiting");
    expect(waiting).toHaveTextContent(
      "has not reached the channel yet: the reply URL answered 503. Trying again at",
    );

    const failed = await statusOf("r3");
    expect(failed).toHaveAttribute("data-reply-status", "failed");
    expect(failed).toHaveTextContent(
      "The apology was not sent: custom: the channel has no reply URL",
    );
    expect(failed.className).toContain("text-failed");
  });

  // A run started from the dashboard answers there; it has nothing to say
  // about a channel, and a brain from before the field says nothing either.
  it("says nothing under a run that answers no channel", async () => {
    listed({
      [CONVO]: () => ran("r1", "r2"),
      [RUNS]: {
        body: {
          items: [
            run("r2", "triage", "succeeded", { output: "From the dashboard.", reply: null }),
            run("r1", "triage", "succeeded", { output: "From an older brain." }),
          ],
        },
      },
    });
    await open(CONVERSATION);
    await screen.findByText("answer r2");
    expect(document.querySelector("[data-reply-status]")).toBeNull();
  });

  it("reads again while a reply is on its way, until it is sent", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    onTestFinished(() => {
      vi.useRealTimers();
    });
    let reads = 0;
    listed({
      [CONVO]: () => ran("r1"),
      [RUNS]: () => {
        reads += 1;
        return {
          body: {
            items: [
              run("r1", "orchestrator", "succeeded", {
                output: "Done.",
                reply:
                  reads === 1
                    ? reply({ attempts: 1 })
                    : reply({ status: "sent", attempts: 1, sent_at: "2026-10-01T00:04:00Z" }),
              }),
            ],
          },
        };
      },
    });
    await open(CONVERSATION);
    expect(await statusOf("r1")).toHaveAttribute("data-reply-status", "waiting");

    await vi.advanceTimersByTimeAsync(16_000);
    await waitFor(() =>
      expect(document.querySelector("[data-reply-status]")).toHaveAttribute(
        "data-reply-status",
        "sent",
      ),
    );
    const after = reads;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(reads).toBe(after);
  });
});

describe("writing in a conversation", () => {
  const ME = "user-me";
  const MINE = {
    ...session,
    channel_id: "dash",
    kind: "direct",
    provider_ref: "",
    user_id: ME,
    first_asked: "ticket-42",
  };
  const writer = (extra: Parameters<typeof brain>[0] = {}) =>
    listed({
      ...team(["run:write"]),
      "GET /whoami": { body: { id: ME, subject: "me" } },
      "GET /teams/{id}/channels": {
        body: {
          items: [
            { id: "c1", name: "support", provider: "slack" },
            { id: "dash", name: "Dashboard", provider: "dashboard" },
          ],
        },
      },
      ...extra,
    });
  const sends = (seen: Seen[], path: string) =>
    seen
      .filter((x) => x.method === "POST" && x.path === path)
      .map((x) => JSON.parse(String(x.body)) as { text: string; key: string; agent_id?: string });

  it("replies in your own conversation on the dashboard", async () => {
    const seen = writer({
      [SESSION]: { body: MINE },
      "POST /teams/{id}/sessions/{sid}/messages": {
        status: 202,
        body: { session_id: SID, message_id: "m9", run_id: "r9", steered: true },
      },
    });
    await open("?tab=messages");
    const box = await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.type(box, "also check staging");
    await userEvent.keyboard("{Control>}{Enter}{/Control}");

    await waitFor(() =>
      expect(sends(seen, `/teams/${TEAM}/sessions/${SID}/messages`)).toHaveLength(1),
    );
    expect(sends(seen, `/teams/${TEAM}/sessions/${SID}/messages`)[0]?.text).toBe(
      "also check staging",
    );
    await waitFor(() => expect(box).toHaveValue(""));
  });

  // The brain treats one key as one message: a retry is the same send, and
  // an edited retry under the old key would be answered with the old words.
  it("sends a retry under the same key, and edited words under a new one", async () => {
    let posts = 0;
    const seen = writer({
      [SESSION]: { body: MINE },
      "POST /teams/{id}/sessions/{sid}/messages": () => {
        posts += 1;
        return posts < 3
          ? { status: 503, text: "the database is busy" }
          : { status: 202, body: { session_id: SID, message_id: "m9" } };
      },
    });
    await open("?tab=messages");
    const box = await screen.findByRole("textbox", { name: "Reply" });
    const send = () => userEvent.click(screen.getByRole("button", { name: "Send" }));
    await userEvent.type(box, "check staging");
    await send();
    await within(screen.getByRole("form", { name: "Reply" })).findByRole("alert");
    await send();
    await waitFor(() => expect(posts).toBe(2));
    await userEvent.type(box, " too");
    await send();
    await waitFor(() => expect(posts).toBe(3));

    const [first, retry, edited] = sends(seen, `/teams/${TEAM}/sessions/${SID}/messages`);
    expect(retry?.key).toBe(first?.key);
    expect(edited?.text).toBe("check staging too");
    expect(edited?.key).not.toBe(first?.key);
  });

  it("sends the same words again as a new message once the first went through", async () => {
    const seen = writer({
      [SESSION]: { body: MINE },
      "POST /teams/{id}/sessions/{sid}/messages": {
        status: 202,
        body: { session_id: SID, message_id: "m9" },
      },
    });
    await open("?tab=messages");
    const box = await screen.findByRole("textbox", { name: "Reply" });
    for (let i = 0; i < 2; i++) {
      await userEvent.type(box, "ok");
      await userEvent.click(screen.getByRole("button", { name: "Send" }));
      await waitFor(() => expect(box).toHaveValue(""));
    }
    const [one, two] = sends(seen, `/teams/${TEAM}/sessions/${SID}/messages`);
    expect(two?.text).toBe(one?.text);
    expect(two?.key).not.toBe(one?.key);
  });

  it("offers no reply on another channel, says where replies go, and starts one on the dashboard", async () => {
    const seen = writer({
      "GET /teams/{id}/settings": { body: { hub: { id: "a-lead", name: "lead" } } },
      "GET /teams/{id}/agents": { body: { items: [{ id: "a-lead", name: "lead" }] } },
      "POST /teams/{id}/sessions": {
        status: 201,
        body: { session_id: "new-session", message_id: "m1", run_id: "r1" },
      },
      "GET /teams/{id}/sessions/{sid}": (x) =>
        x.path.includes("new-session")
          ? { body: { ...MINE, id: "new-session" } }
          : { body: session },
    });
    const router = await open("?tab=messages");
    expect(
      await screen.findByText("Replies to this conversation go through support."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Reply" })).toBeNull();

    await userEvent.click(screen.getByRole("button", { name: "Start one on the dashboard" }));
    const box = screen.getByRole("textbox", { name: "Start a conversation" });
    expect(box).toHaveFocus();
    // Who answers is chosen beside the box: the team's hub agent until another is.
    expect(await screen.findByRole("button", { name: /answered by/i })).toHaveTextContent("lead");
    await userEvent.type(box, "is staging up?");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/new-session"));
    expect(sends(seen, `/teams/${TEAM}/sessions`)[0]?.text).toBe("is staging up?");
    expect(sends(seen, `/teams/${TEAM}/sessions`)[0]?.agent_id).toBe("a-lead");
  });

  // A reply is in the conversation once sent; when no run will take it, the
  // box says why rather than leaving it waiting with no reason.
  it("says why no run will take a reply", async () => {
    writer({
      [SESSION]: { body: MINE },
      "POST /teams/{id}/sessions/{sid}/messages": {
        status: 202,
        body: {
          session_id: SID,
          message_id: "m9",
          unanswered: "the team has no model set, so its builder cannot run",
        },
      },
    });
    await open("?tab=messages");
    const box = await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.type(box, "anyone?");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));

    const form = screen.getByRole("form", { name: "Reply" });
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "The builder can't run until the team has a model.",
    );
    expect(within(form).getByRole("link", { name: /Open team settings/ })).toBeInTheDocument();
    expect(box).toHaveValue("");
  });

  const REPLY = `/teams/${TEAM}/sessions/${SID}/messages`;
  const forms = (seen: Seen[], path: string) =>
    seen
      .filter((x) => x.method === "POST" && x.path === path)
      .map((x) => x.body)
      .filter((b): b is FormData => b instanceof FormData);
  /** The names of the files in each form sent to path, in order. */
  const sentFiles = (seen: Seen[], path: string) =>
    forms(seen, path).map((f) => f.getAll("files").map((x) => (x as File).name));
  const doc = (name: string, type: string, body = "hello", lastModified = 1) =>
    new File([body], name, { type, lastModified });
  const picker = () =>
    screen
      .getByRole("form", { name: "Reply" })
      .querySelector("input[type=file]") as HTMLInputElement;
  const accepted = () =>
    writer({
      [SESSION]: { body: MINE },
      "POST /teams/{id}/sessions/{sid}/messages": {
        status: 202,
        body: { session_id: SID, message_id: "m9" },
      },
    });

  it("sends picked files with the words, as one message, and clears both", async () => {
    const seen = accepted();
    await open("?tab=messages");
    const box = await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.upload(picker(), [
      doc("report.pdf", "application/pdf"),
      doc("chart.png", "image/png"),
    ]);
    const chips = screen.getByRole("list", { name: "Attached files" });
    expect(within(chips).getAllByRole("listitem")).toHaveLength(2);
    await userEvent.type(box, "summarise these");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(forms(seen, REPLY)).toHaveLength(1));
    const [form] = forms(seen, REPLY);
    expect(form?.get("text")).toBe("summarise these");
    expect(form?.get("key")).toBeTruthy();
    expect(sentFiles(seen, REPLY)).toEqual([["report.pdf", "chart.png"]]);
    await waitFor(() => expect(box).toHaveValue(""));
    expect(screen.queryByRole("list", { name: "Attached files" })).toBeNull();
  });

  it("sends files with no words, which the brain answers", async () => {
    const seen = accepted();
    await open("?tab=messages");
    await screen.findByRole("textbox", { name: "Reply" });
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    await userEvent.upload(picker(), doc("notes.md", ""));
    expect(send).toBeEnabled();
    await userEvent.click(send);
    await waitFor(() => expect(forms(seen, REPLY)).toHaveLength(1));
    expect(forms(seen, REPLY)[0]?.get("text")).toBe("");
  });

  it("removes an attached file before it is sent", async () => {
    const seen = accepted();
    await open("?tab=messages");
    await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.upload(picker(), [doc("a.txt", "text/plain"), doc("b.txt", "text/plain")]);
    await userEvent.click(screen.getByRole("button", { name: "Remove a.txt" }));
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(forms(seen, REPLY)).toHaveLength(1));
    expect(sentFiles(seen, REPLY)).toEqual([["b.txt"]]);
  });

  // A refused file stays in sight with its reason, and holds the send until
  // it is removed: sending the rest without it, unremarked, would let a person
  // believe it went.
  it("holds a refused file in sight with its reason until it is removed", async () => {
    const seen = accepted();
    await open("?tab=messages");
    await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.upload(picker(), [
      doc("clip.mov", "video/quicktime"),
      doc("a.txt", "text/plain"),
    ]);
    const form = screen.getByRole("form", { name: "Reply" });
    expect(within(form).getByRole("alert")).toHaveTextContent(
      "clip.mov can't be sent. Videos are not accepted. Remove it to send the rest.",
    );
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    await userEvent.click(send);
    expect(forms(seen, REPLY)).toHaveLength(0);

    await userEvent.click(screen.getByRole("button", { name: "Remove clip.mov" }));
    expect(within(form).queryByRole("alert")).toBeNull();
    await userEvent.click(send);
    await waitFor(() => expect(forms(seen, REPLY)).toHaveLength(1));
    expect(sentFiles(seen, REPLY)).toEqual([["a.txt"]]);
  });

  it("attaches files dropped on the composer, and ignores a drag of text", async () => {
    accepted();
    await open("?tab=messages");
    const form = await screen.findByRole("form", { name: "Reply" });
    const f = doc("dropped.pdf", "application/pdf");

    fireEvent.dragEnter(form, { dataTransfer: { types: ["text/plain"], files: [] } });
    expect(within(form).queryByText(/Drop to attach/)).toBeNull();

    fireEvent.dragEnter(form, { dataTransfer: { types: ["Files"], files: [f] } });
    expect(
      within(form).getByText("Drop to attach. Up to 8 files, 25 MB each."),
    ).toBeInTheDocument();
    fireEvent.drop(form, { dataTransfer: { types: ["Files"], files: [f] } });
    expect(within(form).queryByText(/Drop to attach/)).toBeNull();
    expect(screen.getByRole("button", { name: "Remove dropped.pdf" })).toBeInTheDocument();
  });

  it("attaches a pasted screenshot, and leaves pasted words as words", async () => {
    accepted();
    await open("?tab=messages");
    const box = await screen.findByRole("textbox", { name: "Reply" });
    const shot = doc("image.png", "image/png");

    fireEvent.paste(box, { clipboardData: { files: [shot], getData: () => "a caption" } });
    expect(screen.queryByRole("list", { name: "Attached files" })).toBeNull();

    fireEvent.paste(box, { clipboardData: { files: [shot], getData: () => "" } });
    expect(screen.getByRole("button", { name: "Remove image.png" })).toBeInTheDocument();
  });

  it("keeps the files after a failed send, and retries them under the same key", async () => {
    let posts = 0;
    const seen = writer({
      [SESSION]: { body: MINE },
      "POST /teams/{id}/sessions/{sid}/messages": () => {
        posts += 1;
        return posts < 3
          ? { status: 503, text: "the database is busy" }
          : { status: 202, body: { session_id: SID, message_id: "m9" } };
      },
    });
    await open("?tab=messages");
    await screen.findByRole("textbox", { name: "Reply" });
    const send = () => userEvent.click(screen.getByRole("button", { name: "Send" }));
    await userEvent.upload(picker(), doc("a.txt", "text/plain"));
    await send();
    await within(screen.getByRole("form", { name: "Reply" })).findByRole("alert");
    expect(screen.getByRole("button", { name: "Remove a.txt" })).toBeInTheDocument();
    await send();
    await waitFor(() => expect(posts).toBe(2));
    // Another file is another message.
    await userEvent.upload(picker(), doc("b.txt", "text/plain"));
    await send();
    await waitFor(() => expect(posts).toBe(3));

    const [first, retry, more] = forms(seen, REPLY);
    expect(retry?.get("key")).toBe(first?.get("key"));
    expect(more?.get("key")).not.toBe(first?.get("key"));
  });

  it("shows each file going up while the message is sent", async () => {
    const seen = accepted();
    await open("?tab=messages");
    await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.upload(picker(), [
      doc("a.txt", "text/plain", "aaaa"),
      doc("b.txt", "text/plain", "bbbb"),
    ]);
    const release = holdUploads();
    await userEvent.click(screen.getByRole("button", { name: "Send" }));

    // Half the body is half the bytes: the first file gone, the second not begun.
    expect(await screen.findByRole("progressbar", { name: "Sending a.txt" })).toHaveAttribute(
      "aria-valuenow",
      "100",
    );
    expect(screen.getByRole("progressbar", { name: "Sending b.txt" })).toHaveAttribute(
      "aria-valuenow",
      "0",
    );
    expect(screen.getByText("Sending… 50%")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove a.txt" })).toBeDisabled();

    release();
    await waitFor(() => expect(forms(seen, REPLY)).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole("progressbar")).toBeNull());
    expect(screen.queryByText(/Sending…/)).toBeNull();
  });

  // A picture is drawn from bytes fetched with the token; a link could not
  // carry it. An SVG is never drawn, as it can carry script.
  it("draws a picture sent with a message, and downloads it when pressed", async () => {
    const png = { id: "p1", filename: "chart.png", media_type: "image/png", size: 40 };
    const svg = { id: "s1", filename: "logo.svg", media_type: "image/svg+xml", size: 40 };
    const seen = writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("message", {
            id: "m1",
            user_id: ME,
            parts: [
              { type: "file", file: png },
              { type: "file", file: svg },
            ],
          }),
        ),
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": { text: "PNG" },
    });
    vi.stubGlobal(
      "URL",
      Object.assign(URL, {
        createObjectURL: vi.fn(() => "blob:picture"),
        revokeObjectURL: vi.fn(),
      }),
    );
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    await open("?tab=messages");

    const pictures = await screen.findByRole("list", { name: "Pictures sent" });
    const tile = within(pictures).getByRole("button", { name: "Download chart.png" });
    await waitFor(() => expect(tile.querySelector("img")).toHaveAttribute("src", "blob:picture"));
    // The SVG is a chip, never a picture.
    expect(within(pictures).queryByRole("button", { name: "Download logo.svg" })).toBeNull();
    expect(
      within(screen.getByRole("list", { name: "Files sent" })).getByRole("button", {
        name: "Download logo.svg",
      }),
    ).toBeInTheDocument();

    await userEvent.click(tile);
    await waitFor(() => expect(click).toHaveBeenCalled());
    expect(seen.filter((x) => x.path.endsWith("/attachments/p1")).length).toBeGreaterThanOrEqual(1);
  });

  // Only a picture previews in the composer; anything else is its icon.
  it("shows a sound as an icon in the composer, not a broken picture", async () => {
    vi.stubGlobal(
      "URL",
      Object.assign(URL, { createObjectURL: vi.fn(() => "blob:x"), revokeObjectURL: vi.fn() }),
    );
    accepted();
    await open("?tab=messages");
    await screen.findByRole("textbox", { name: "Reply" });
    await userEvent.upload(picker(), doc("a.mp3", "audio/mpeg"));
    const chips = screen.getByRole("list", { name: "Attached files" });
    expect(within(chips).getByText("a")).toBeInTheDocument();
    expect(chips.querySelector("img")).toBeNull();
  });

  /** A conversation whose one message carries these files, each fetched as CLIP. */
  async function clips(
    files: { id: string; filename: string; media_type: string; size: number }[],
    reply: Parameters<typeof brain>[0][string] = { text: "CLIP" },
  ) {
    const seen = writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("message", {
            id: "m1",
            user_id: ME,
            parts: files.map((file) => ({ type: "file", file })),
          }),
        ),
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": reply,
    });
    vi.stubGlobal(
      "URL",
      Object.assign(URL, { createObjectURL: vi.fn(() => "blob:clip"), revokeObjectURL: vi.fn() }),
    );
    const played = vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue(undefined);
    await open("?tab=messages");
    const media = await screen.findByRole("list", { name: "Sound and video sent" });
    const fetched = (id: string) => seen.filter((x) => x.path.endsWith(`/attachments/${id}`));
    return { media, fetched, played };
  }
  const MP4 = { id: "v1", filename: "demo.mp4", media_type: "video/mp4", size: 12 << 20 };
  const MP3 = { id: "a1", filename: "narration.mp3", media_type: "audio/mpeg", size: 3 << 20 };
  const labels = (list: HTMLElement) =>
    within(list)
      .getAllByRole("button")
      .map((b) => b.getAttribute("aria-label"));

  /** Clips that load only once `open` is called, as a large one takes a while. */
  async function gatedClips(files: Parameters<typeof clips>[0]) {
    let open: () => void = () => {};
    const gate = new Promise<void>((resolve) => {
      open = resolve;
    });
    const shown = await clips(files, async () => {
      await gate;
      return { text: "CLIP" };
    });
    return { ...shown, open };
  }

  // A clip may be 100 MB: a conversation of them costs nothing to open.
  it("fetches no clip until its play is pressed, and leaves the rest as chips", async () => {
    const mov = { id: "q1", filename: "take.mov", media_type: "video/quicktime", size: 40 };
    const { media, fetched } = await clips([MP4, MP3, mov]);
    expect(labels(media)).toEqual([
      "Play demo.mp4",
      "Download demo.mp4",
      "Play narration.mp3",
      "Download narration.mp3",
    ]);
    // A format the page does not play is a file to download, and only that.
    expect(labels(screen.getByRole("list", { name: "Files sent" }))).toEqual(["Download take.mov"]);
    expect(fetched("v1")).toHaveLength(0);
    expect(fetched("a1")).toHaveLength(0);
  });

  // Download needs no play first: pressed, it fetches the file itself.
  it("lets a clip download before its play is pressed", async () => {
    const { media, fetched } = await clips([MP4]);
    const download = within(media).getByRole("button", { name: "Download demo.mp4" });
    expect(download).toBeEnabled();
    await userEvent.click(download);
    await waitFor(() => expect(fetched("v1")).toHaveLength(1));
  });

  it("plays a video once pressed, from memory, with the focus on its player", async () => {
    const { media, fetched, played } = await clips([MP4, MP3]);
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    const video = await within(media).findByLabelText("demo.mp4", { selector: "video" });
    expect(video).toHaveAttribute("src", "blob:clip");
    expect(video).toHaveAttribute("controls");
    await waitFor(() => expect(played).toHaveBeenCalledTimes(1));
    expect(video).toHaveFocus();
    expect(fetched("v1")).toHaveLength(1);
    expect(fetched("a1")).toHaveLength(0);
  });

  it("plays a sound once pressed, and downloads it from the bytes it already has", async () => {
    const { media, fetched } = await clips([MP3]);
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    await userEvent.click(within(media).getByRole("button", { name: "Play narration.mp3" }));
    const audio = await within(media).findByLabelText("narration.mp3", { selector: "audio" });
    expect(audio).toHaveAttribute("src", "blob:clip");

    await userEvent.click(within(media).getByRole("button", { name: "Download narration.mp3" }));
    expect(click).toHaveBeenCalledTimes(1);
    expect(fetched("a1")).toHaveLength(1);
  });

  it("names a clip as a file to download when its bytes can't be read", async () => {
    const webm = { id: "v1", filename: "demo.webm", media_type: "video/webm", size: 2048 };
    const { media } = await clips([webm], { status: 404, text: "gone" });
    // The status is there, empty, before anything happens, so what it says next is announced.
    const status = within(media).getByRole("status");
    expect(status).toBeEmptyDOMElement();
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.webm" }));
    // One chip that downloads: no player, nothing left loading.
    await waitFor(() => expect(labels(media)).toEqual(["Download demo.webm"]));
    expect(media.querySelector("video")).toBeNull();
    // The focus play lost goes to it, and why is said.
    expect(within(media).getByRole("button", { name: "Download demo.webm" })).toHaveFocus();
    expect(within(media).getByRole("status")).toBe(status);
    expect(status).toHaveTextContent("demo.webm could not be played. Download it instead.");
  });

  // A clip of 100 MB takes a while: what is said and what may be pressed
  // meanwhile, and the focus is not taken back from where the person put it.
  it("says a clip is loading once, holds download back, and leaves a moved focus", async () => {
    const { media, fetched, open } = await gatedClips([MP4]);
    const play = within(media).getByRole("button", { name: "Play demo.mp4" });
    await userEvent.click(play);
    // Named once, as play; the loading is said by the status alone.
    expect(play).toHaveAttribute("aria-busy", "true");
    expect(play).toBeDisabled();
    expect(within(media).getByRole("status")).toHaveTextContent("Loading demo.mp4");
    expect(within(media).queryByRole("button", { name: /^Loading/ })).toBeNull();
    expect(within(media).getByRole("button", { name: "Download demo.mp4" })).toBeDisabled();

    const reply = screen.getByRole("textbox", { name: "Reply" });
    reply.focus();
    open();
    await within(media).findByLabelText("demo.mp4", { selector: "video" });
    expect(reply).toHaveFocus();
    expect(fetched("v1")).toHaveLength(1);
  });

  // While one copy of a file loads, the other's download waits too.
  it("holds a twin's download while the bytes come", async () => {
    const { media, fetched, open } = await gatedClips([MP4, MP4]);
    const [first] = within(media).getAllByRole("button", { name: "Play demo.mp4" });
    await userEvent.click(first as HTMLElement);
    for (const download of within(media).getAllByRole("button", { name: "Download demo.mp4" })) {
      expect(download).toBeDisabled();
    }
    open();
    await within(media).findByLabelText("demo.mp4", { selector: "video" });
    expect(fetched("v1")).toHaveLength(1);
  });

  // A click that takes no focus, as a button's does in Safari: the person
  // moved on all the same, so the player is not given the focus.
  it("keeps the focus off the player after a click while it loads", async () => {
    const { media, open } = await gatedClips([MP4]);
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    fireEvent.pointerDown(document.body);
    open();
    const video = await within(media).findByLabelText("demo.mp4", { selector: "video" });
    expect(video).not.toHaveFocus();
  });

  // The same file sent twice shares its bytes, and plays only where pressed.
  it("plays a file sent twice only where its play was pressed", async () => {
    const { media, fetched } = await clips([MP4, MP4]);
    const [first, second] = within(media).getAllByRole("button", { name: "Play demo.mp4" });
    await userEvent.click(first as HTMLElement);
    await within(media).findByLabelText("demo.mp4", { selector: "video" });
    expect(media.querySelectorAll("video")).toHaveLength(1);
    // The other is still play, waiting for nothing.
    expect(second).toBeEnabled();
    expect(second).not.toHaveAttribute("aria-busy");
    expect(fetched("v1")).toHaveLength(1);
    // Only the pressed one made a URL for the bytes.
    expect(URL.createObjectURL).toHaveBeenCalledTimes(1);
  });

  it("names a clip as a file to download when the browser can't play it", async () => {
    const { media } = await clips([MP4]);
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    fireEvent.error(await within(media).findByLabelText("demo.mp4", { selector: "video" }));
    await waitFor(() => expect(labels(media)).toEqual(["Download demo.mp4"]));
    expect(media.querySelector("video")).toBeNull();
    // The player had the focus; it goes to the chip that downloads, not to the body.
    expect(within(media).getByRole("button", { name: "Download demo.mp4" })).toHaveFocus();
  });

  // The focus is owed to the chip only while it is still lost: a person who
  // clicked or moved on while the clip loaded keeps what they chose, whether
  // the player then fails or the bytes never come.
  it("leaves the focus on the page after a click elsewhere, when the player then fails", async () => {
    const { media, open } = await gatedClips([MP4]);
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    fireEvent.pointerDown(document.body);
    open();
    fireEvent.error(await within(media).findByLabelText("demo.mp4", { selector: "video" }));
    await within(media).findByRole("button", { name: "Download demo.mp4" });
    expect(document.body).toHaveFocus();
  });

  it("leaves the focus on the reply it was moved to, when the player then fails", async () => {
    const { media, open } = await gatedClips([MP4]);
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    const reply = screen.getByRole("textbox", { name: "Reply" });
    reply.focus();
    open();
    fireEvent.error(await within(media).findByLabelText("demo.mp4", { selector: "video" }));
    await within(media).findByRole("button", { name: "Download demo.mp4" });
    expect(reply).toHaveFocus();
  });

  it("leaves the focus on the reply it was moved to, when the bytes then can't be read", async () => {
    let open: () => void = () => {};
    const gate = new Promise<void>((resolve) => {
      open = resolve;
    });
    const { media } = await clips([MP4], async () => {
      await gate;
      return { status: 404, text: "gone" };
    });
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    const reply = screen.getByRole("textbox", { name: "Reply" });
    reply.focus();
    open();
    await waitFor(() => expect(labels(media)).toEqual(["Download demo.mp4"]));
    expect(reply).toHaveFocus();
  });

  // The player was given the focus, and lost it: when it then fails, the
  // focus it no longer holds is owed to nothing, though nothing holds it now.
  it("gives the chip no focus when a player that had it lost it before failing", async () => {
    const { media } = await clips([MP4]);
    await userEvent.click(within(media).getByRole("button", { name: "Play demo.mp4" }));
    const video = await within(media).findByLabelText("demo.mp4", { selector: "video" });
    await waitFor(() => expect(video).toHaveFocus());
    video.blur();
    fireEvent.error(video);
    const chip = await within(media).findByRole("button", { name: "Download demo.mp4" });
    expect(chip).not.toHaveFocus();
    expect(document.body).toHaveFocus();
  });

  it("lets both copies of a file download once its bytes are here", async () => {
    const { media, open } = await gatedClips([MP4, MP4]);
    const [first] = within(media).getAllByRole("button", { name: "Play demo.mp4" });
    await userEvent.click(first as HTMLElement);
    open();
    await within(media).findByLabelText("demo.mp4", { selector: "video" });
    const downloads = within(media).getAllByRole("button", { name: "Download demo.mp4" });
    expect(downloads).toHaveLength(2);
    for (const download of downloads) expect(download).toBeEnabled();
  });

  // Bytes that can't be read can't be played in either copy; why is said
  // only where play was pressed.
  it("turns both copies of a file into downloads when its bytes can't be read", async () => {
    const { media } = await clips([MP4, MP4], { status: 404, text: "gone" });
    const [first] = within(media).getAllByRole("button", { name: "Play demo.mp4" });
    await userEvent.click(first as HTMLElement);
    await waitFor(() => expect(labels(media)).toEqual(["Download demo.mp4", "Download demo.mp4"]));
    for (const download of within(media).getAllByRole("button", { name: "Download demo.mp4" })) {
      expect(download).toBeEnabled();
    }
    const said = within(media)
      .getAllByRole("status")
      .map((s) => s.textContent);
    expect(said).toEqual(["demo.mp4 could not be played. Download it instead.", ""]);
  });

  it("names a picture as a file when its bytes can't be read", async () => {
    writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("message", {
            id: "m1",
            user_id: ME,
            parts: [
              {
                type: "file",
                file: { id: "p1", filename: "chart.png", media_type: "image/png", size: 2048 },
              },
            ],
          }),
        ),
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": { status: 404, text: "gone" },
    });
    await open("?tab=messages");
    const pictures = await screen.findByRole("list", { name: "Pictures sent" });
    expect(await within(pictures).findByText("2 KB")).toBeInTheDocument();
    expect(within(pictures).queryByRole("img")).toBeNull();
  });

  it("shows the files sent with a message, and downloads one", async () => {
    const seen = writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("message", {
            id: "m1",
            user_id: ME,
            parts: [
              {
                type: "file",
                file: {
                  id: "f1",
                  filename: "report.pdf",
                  media_type: "application/pdf",
                  size: 2048,
                },
              },
            ],
          }),
        ),
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": { text: "%PDF" },
    });
    vi.stubGlobal(
      "URL",
      Object.assign(URL, { createObjectURL: vi.fn(() => "blob:fake"), revokeObjectURL: vi.fn() }),
    );
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    await open("?tab=messages");

    const sent = await screen.findByRole("list", { name: "Files sent" });
    expect(within(sent).getByText("2 KB")).toBeInTheDocument();
    // No text was sent, so none is drawn.
    expect(texts()).toEqual([]);
    await userEvent.click(within(sent).getByRole("button", { name: "Download report.pdf" }));
    await waitFor(() =>
      expect(seen.some((x) => x.path === `/teams/${TEAM}/sessions/${SID}/attachments/f1`)).toBe(
        true,
      ),
    );
  });

  it("shows a file a run sent under its answer, and downloads it", async () => {
    const seen = writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("file_sent", {
            run_id: "r1",
            tool_call_id: "c1",
            file: { id: "f7", filename: "export.csv", media_type: "text/csv", size: 2048 },
            caption: "Last week's sign-ups",
          }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "Here is the export." }),
        ),
      "GET /teams/{id}/sessions/{sid}/attachments/{aid}": { text: "a,b\n" },
    });
    vi.stubGlobal(
      "URL",
      Object.assign(URL, { createObjectURL: vi.fn(() => "blob:fake"), revokeObjectURL: vi.fn() }),
    );
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    await open("?tab=messages");

    const files = await screen.findByRole("region", { name: "Files hub sent" });
    expect(within(files).getByText("export.csv: Last week's sign-ups")).toBeInTheDocument();
    await userEvent.click(within(files).getByRole("button", { name: "Download export.csv" }));
    await waitFor(() =>
      expect(seen.some((x) => x.path === `/teams/${TEAM}/sessions/${SID}/attachments/f7`)).toBe(
        true,
      ),
    );
  });

  it("shows what a run's delegate asked, and that the next message answers it", async () => {
    writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("run_started", { run_id: "r2", agent: "billing", parent_run_id: "r1" }),
          sf("asked", {
            run_id: "r2",
            tool_call_id: "c1",
            question_id: "q1",
            agent: "billing",
            question: "Refund in full?",
          }),
          sf("run_waiting", {
            run_id: "r1",
            reason: "question",
            said: "Billing needs one answer.",
          }),
        ),
    });
    await open("?tab=messages");

    const asked = await screen.findByRole("list", { name: "What hub asked" });
    expect(within(asked).getByRole("listitem")).toHaveTextContent(
      "billing asksRefund in full?Your next message answers this.",
    );
  });

  it("says a question is no longer asked once its run ended", async () => {
    writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("asked", {
            run_id: "r1",
            tool_call_id: "c1",
            question_id: "q1",
            agent: "hub",
            question: "Which tag?",
          }),
          sf("answered", {
            run_id: "r1",
            question_id: "q1",
            tool_call_id: "c1",
            status: "cancelled",
          }),
        ),
    });
    await open("?tab=messages");

    const asked = await screen.findByRole("list", { name: "What hub asked" });
    const item = within(asked).getByRole("listitem");
    expect(item).toHaveTextContent("Which tag?No longer asked: the run ended.");
    expect(item).toHaveAttribute("data-question", "cancelled");
  });

  it("shows what a run and its delegate said while they worked, above the answer", async () => {
    writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("said", {
            run_id: "r1",
            tool_call_id: "c1",
            agent: "hub",
            text: "Starting the release.",
          }),
          sf("run_started", { run_id: "r2", agent: "release", parent_run_id: "r1" }),
          sf("said", {
            run_id: "r2",
            tool_call_id: "c1",
            agent: "release",
            text: "v0.4.0 is tagged.",
          }),
          sf("run_finished", { run_id: "r2", status: "succeeded", output: "Released." }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "The release is out." }),
        ),
    });
    await open("?tab=messages");

    const told = await screen.findByRole("list", {
      name: "What hub said and showed while it worked",
    });
    const items = within(told).getAllByRole("listitem");
    expect(items.map((i) => i.textContent)).toEqual([
      "Starting the release.",
      "releasev0.4.0 is tagged.",
    ]);
    const answer = await screen.findByText("The release is out.");
    expect(told.compareDocumentPosition(answer) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("shows one file sent twice as two, above the answer", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const export1 = { id: "f7", filename: "export.csv", media_type: "text/csv", size: 2048 };
    writer({
      [SESSION]: { body: MINE },
      [CONVO]: () =>
        conversation(
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("file_sent", { run_id: "r1", tool_call_id: "c1", file: export1 }),
          sf("file_sent", { run_id: "r1", tool_call_id: "c2", file: export1 }),
          sf("run_finished", { run_id: "r1", status: "succeeded", output: "Here is the export." }),
        ),
    });
    await open("?tab=messages");

    const files = await screen.findByRole("region", { name: "Files hub sent" });
    const chips = within(within(files).getByRole("list", { name: "Files hub sent" })).getAllByRole(
      "listitem",
    );
    expect(chips).toHaveLength(2);
    const answer = await screen.findByText("Here is the export.");
    expect(files.compareDocumentPosition(answer) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(error.mock.calls.some((c) => String(c[0]).includes("same key"))).toBe(false);
  });

  it("offers no reply in someone else's conversation on the dashboard", async () => {
    writer({ [SESSION]: { body: { ...MINE, user_id: "user-other" } } });
    await open("?tab=messages");
    expect(
      await screen.findByText("Only the person this conversation is with writes in it."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Reply" })).toBeNull();
  });

  it("offers nothing to write to someone who may not start runs", async () => {
    writer({ ...team([]), [SESSION]: { body: MINE } });
    await open("?tab=messages");
    expect(await screen.findByText("Replying takes run:write.")).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Start one on the dashboard" })).toBeNull();
  });
});

describe("a run that waits for room in the sandbox", () => {
  it("says it waits for the sandbox when it said nothing, and offers nothing to answer", async () => {
    listed({
      ...team(["approval:self"]),
      "GET /whoami": { body: { id: "me", subject: "me" } },
      [CONVO]: () =>
        conversation(
          said("m1", "user-ann", "build the report"),
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("step_started", { run_id: "r1", step: 1 }),
          sf("run_waiting", { run_id: "r1", reason: "sandbox", said: "" }),
        ),
    });
    await open();
    const turn = await waitFor(() => {
      const t = document.querySelector("[data-turn=r1]");
      if (!t) throw new Error("no turn");
      return t as HTMLElement;
    });
    expect(await within(turn).findByText("Waiting for room in the sandbox.")).toBeInTheDocument();
    expect(turn).toHaveAttribute("data-status", "waiting");
    expect(within(turn).queryByText("Waiting for your answer.")).toBeNull();
    expect(within(turn).queryByRole("button", { name: "Approve" })).toBeNull();
  });
});

describe("a run that asks a person", () => {
  const ASK = {
    approval_id: "a1",
    tool_call_id: "c1",
    tool: "github__create_issue",
    class: "write",
    summary: "title: Bug",
    code: "K7QX",
    expires_at: new Date(Date.now() + 10 * 60_000).toISOString(),
  };
  const asked = () =>
    conversation(
      said("m1", "user-ann", "open an issue"),
      sf("run_started", { run_id: "r1", agent: "hub" }),
      sf("step_started", { run_id: "r1", step: 1 }),
      sf("approval_requested", { run_id: "r1", ...ASK }),
      sf("run_waiting", { run_id: "r1", reason: "approval", said: "I'd like to open an issue." }),
    );
  const full = {
    id: "a1",
    run_id: "r1",
    root_run_id: "r1",
    call_id: "c1",
    tool: "github__create_issue",
    class: "write",
    arguments: { title: "Bug" },
    summary: "title: Bug",
    code: "K7QX",
    status: "pending",
    requested_for: "me",
    require_other: false,
    decided_by: null,
    decided_via: null,
    scope: null,
    reason: null,
    expires_at: ASK.expires_at,
    decided_at: null,
    used_at: null,
    created_at: STAMP,
  };

  it("shows its words as a reply and the request under them, answerable by the person it was for", async () => {
    listed({
      ...team(["approval:self"]),
      "GET /whoami": { body: { id: "me", subject: "me" } },
      [CONVO]: () => asked(),
      "GET /teams/{id}/approvals/{aid}": { body: full },
    });
    await open();
    const turn = await waitFor(() => {
      const t = document.querySelector("[data-turn=r1]");
      if (!t) throw new Error("no turn");
      return t as HTMLElement;
    });
    expect(await within(turn).findByText("I'd like to open an issue.")).toBeInTheDocument();
    expect(turn).toHaveAttribute("data-status", "waiting");
    expect(await within(turn).findByText("K7QX")).toBeInTheDocument();
    expect(await within(turn).findByRole("button", { name: "Approve" })).toBeEnabled();
  });

  it("reflects the answer when it arrives on the stream, and a set-aside as the person's own", async () => {
    const live = feed();
    const frames = [
      said("m1", "user-ann", "open an issue"),
      sf("run_started", { run_id: "r1", agent: "hub" }),
      sf("approval_requested", { run_id: "r1", ...ASK }),
      sf("run_waiting", { run_id: "r1", reason: "approval", said: "May I?" }),
    ];
    for (const f of frames) live.push(f);
    listed({
      ...team([]),
      [CONVO]: () => ({ stream: live.stream }),
      "GET /teams/{id}/approvals/{aid}": { body: full },
    });
    await open();
    await screen.findByText("K7QX");
    live.push(
      sf("approval_decided", {
        run_id: "r1",
        approval_id: "a1",
        decision: "cancelled",
        superseded: true,
      }),
    );
    expect(await screen.findByText("Set aside: you wrote again")).toBeInTheDocument();
  });
});

describe("a code-mode script in the trace", () => {
  const SOURCE = 'const r = await tools.crm__search({ q: "acme" });\nreturn r.length;';
  const script = (
    output: Record<string, unknown> | string,
    extra: Record<string, unknown> = {},
  ) => [
    frame(1, "step", { step: 1 }),
    frame(2, "tool_call", {
      id: "c1",
      name: "run_code",
      arguments: JSON.stringify({ source: SOURCE }),
    }),
    frame(3, "tool_call", {
      id: "c1#1",
      name: "crm__search",
      arguments: '{"q":"acme"}',
      parent: "c1",
    }),
    frame(4, "tool_result", {
      id: "c1#1",
      name: "crm__search",
      output: "[1,2]",
      duration_ms: 40,
      parent: "c1",
    }),
    frame(5, "tool_result", {
      id: "c1",
      name: "run_code",
      output: typeof output === "string" ? output : JSON.stringify(output),
      duration_ms: 1200,
      ...extra,
    }),
  ];
  const showing = (frames: string[], status = "succeeded") =>
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", status)] } },
      [EVENTS]: () => ({ stream: chunks(...frames, END) }),
    });
  const scriptCard = () => card("run_code");

  it("is one card holding its calls, folded when it ran", async () => {
    showing(script({ status: "ok", value: 2, calls: 1, logs: "found 2\n" }));
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");

    const c = scriptCard();
    expect(c).toHaveAttribute("data-state", "ran");
    expect(c.querySelector("details")).not.toHaveAttribute("open");
    expect(c.querySelector("summary")).toHaveTextContent("Script");
    expect(c.querySelector("summary")).toHaveTextContent("ran");
    expect(c.querySelector("[data-calls]")).toHaveTextContent("1 call");
    expect(c.querySelector("summary")).toHaveTextContent("1.2 s");
    // The script's call is under it, not beside it in the step.
    expect(Array.from(step(1).querySelector("ul")?.children ?? [])).toHaveLength(1);
    const nested = within(c).getByRole("list", { name: "The script's calls" });
    expect(nested.querySelector('[data-call="crm__search"]')).toHaveAttribute("data-state", "done");
    expect(c.querySelector("[data-cell-logs] pre")).toHaveTextContent("found 2");
    expect(c.querySelector("[data-cell-value]")).toHaveTextContent("Returned");
    expect(c.querySelector("[data-cell-value] pre")?.textContent).toBe("2");
  });

  it("shows the script plain, then coloured, when it is opened", async () => {
    showing(script({ status: "ok", calls: 1 }));
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const c = scriptCard();
    await userEvent.click(c.querySelector("summary") as HTMLElement);
    await userEvent.click(within(c).getByText("The script, 2 lines"));
    const shown = c.querySelector("[data-script]") as HTMLElement;
    await waitFor(() => expect(shown).toHaveAttribute("data-highlighted"));
    expect(Array.from(shown.querySelectorAll(".line")).map((l) => l.textContent)).toEqual(
      SOURCE.split("\n"),
    );
  });

  it.each([
    [
      {
        status: "error",
        calls: 1,
        error: { name: "TypeError", message: "r is null", frame: "cell:2:8" },
      },
      "failed",
      "TypeError: r is null",
    ],
    [{ status: "timeout", calls: 1 }, "ran out of time", null],
    [{ status: "limit", calls: 1 }, "hit a limit", null],
  ])("opens itself when it did not run to the end: %j", async (out, word, said) => {
    showing(script(out));
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const c = scriptCard();
    expect(c).toHaveAttribute("data-state", word);
    expect(c.querySelector("details")).toHaveAttribute("open");
    if (said) {
      expect(c.querySelector("[data-cell-error]")).toHaveTextContent(said);
      expect(c.querySelector("[data-cell-error]")).toHaveTextContent("at cell:2:8");
    }
  });

  it("says why a script was refused before it ran", async () => {
    showing([
      frame(1, "step", { step: 1 }),
      frame(2, "tool_call", { id: "c1", name: "run_code", arguments: '{"source":""}' }),
      frame(3, "tool_result", { id: "c1", name: "run_code", error: "there is no script to run" }),
    ]);
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const c = scriptCard();
    expect(c).toHaveAttribute("data-state", "refused");
    expect(c).toHaveTextContent("there is no script to run");
  });

  it("shows a result it cannot read as any call's output", async () => {
    showing(script('{"status":"ok","calls":1,"lo'));
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const previews = scriptCard().querySelectorAll("[data-preview]");
    expect(previews[previews.length - 1]).toHaveTextContent('{"status":"ok"');
  });

  it("folds a long log until all of it is asked for", async () => {
    const logs = Array.from({ length: 45 }, (_, i) => `line ${i + 1}`).join("\n");
    showing(script({ status: "ok", calls: 1, logs }));
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const c = scriptCard();
    const pre = () => c.querySelector("[data-cell-logs] pre")?.textContent ?? "";
    expect(pre().split("\n")).toHaveLength(40);
    await userEvent.click(within(c).getByRole("button", { name: "Show all 45 lines" }));
    expect(pre().split("\n")).toHaveLength(45);
  });

  const asking = [
    frame(1, "step", { step: 1 }),
    frame(2, "tool_call", {
      id: "c1",
      name: "run_code",
      arguments: JSON.stringify({ source: SOURCE }),
    }),
    frame(3, "tool_call", { id: "c1#1", name: "mail__send", arguments: "{}", parent: "c1" }),
    frame(4, "tool_result", {
      id: "c1#1",
      name: "mail__send",
      error: "Not made yet: this call needs a person's approval, and they have been asked.",
      parent: "c1",
    }),
    frame(5, "approval_requested", {
      approval_id: "a1",
      call_id: "c1#1",
      tool: "mail__send",
      code: "4F2K",
      run: "r1",
    }),
    frame(6, "tool_result", {
      id: "c1",
      name: "run_code",
      output: '{"status":"ok","calls":1}',
      duration_ms: 9,
    }),
  ];

  it("says it is waiting on a person, and which call asked", async () => {
    showing(asking, "waiting");
    await open("?tab=runs");
    await within(pane()).findByText(/Asked a person/, { selector: "[data-event] *" });
    const c = scriptCard();
    expect(c).toHaveAttribute("data-state", "waiting");
    expect(c.querySelector("details")).toHaveAttribute("open");
    expect(c.querySelector("[data-waiting]")).toHaveTextContent(
      "Waiting for a person to approve mail__send (code 4F2K)",
    );
    const call = c.querySelector('[data-call="mail__send"]') as HTMLElement;
    // Asking is not failing: folded, and what it answered is not an error.
    expect(call).toHaveAttribute("data-state", "asked");
    expect(call.querySelector("details")).not.toHaveAttribute("open");
    expect(call.querySelector(".text-destructive")).toBeNull();
    expect(call.querySelector("[data-asked]")).toHaveTextContent(
      "Asked a person · code 4F2K · waiting",
    );
  });

  it("shows the call made once a person approved it, under the call that asked", async () => {
    showing([
      ...asking,
      frame(7, "approval_decided", { approval_id: "a1", decision: "approved", via: "dashboard" }),
      frame(8, "tool_call", { id: "c1#1", name: "mail__send", arguments: "{}", parent: "c1" }),
      frame(9, "tool_result", {
        id: "c1#1",
        name: "mail__send",
        output: "sent",
        duration_ms: 3,
        parent: "c1",
      }),
    ]);
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    const c = scriptCard();
    expect(c).toHaveAttribute("data-state", "ran");
    expect(c.querySelector("[data-waiting]")).toBeNull();
    const [first, again] = Array.from(c.querySelectorAll<HTMLElement>('[data-call="mail__send"]'));
    expect(first?.querySelector("[data-asked]")).toHaveTextContent("approved");
    expect(again).toHaveAttribute("data-state", "done");
    expect(again?.querySelector("[data-after-approval]")).toHaveTextContent("made once approved");
  });

  it("counts its calls so far while it runs", async () => {
    const live = feed();
    for (const f of script({ status: "ok", calls: 1 }).slice(0, 4)) live.push(f);
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
      [EVENTS]: () => ({ stream: live.stream }),
    });
    await open("?tab=runs");
    await waitFor(() => expect(scriptCard()).toHaveAttribute("data-state", "running"));
    expect(scriptCard().querySelector("[data-calls]")).toHaveTextContent("1 call so far");
  });

  it("opens and scrolls to the call a link names, once, as the run goes on", async () => {
    stubScroll();
    const scrolled = vi.mocked(Element.prototype.scrollIntoView);
    const live = feed();
    for (const f of script({ status: "ok", calls: 1 })) live.push(f);
    listed({
      [RUNS]: { body: { items: [run("r1", "helper", "running")] } },
      [EVENTS]: () => ({ stream: live.stream }),
    });
    await open("?tab=runs&run=r1&call=c1%231");
    const c = await waitFor(() => scriptCard());
    const call = c.querySelector('[data-call="crm__search"]') as HTMLElement;
    await waitFor(() => expect(call).toHaveAttribute("data-found"));
    // A script that ran is folded, but not around the call the reader came for.
    expect(c).toHaveAttribute("data-state", "ran");
    expect(c.querySelector("details")).toHaveAttribute("open");
    expect(scrolled.mock.contexts).toEqual([call]);
    expect(scrolled.mock.calls[0]?.[0]).toMatchObject({ block: "center" });

    // The trace growing does not pull the reader back.
    live.push(frame(6, "step", { step: 2 }));
    await waitFor(() => expect(step(2)).toBeInTheDocument());
    expect(scrolled).toHaveBeenCalledTimes(1);
  });

  it("opens the call that asked, not the one made once approved, when a link names their id", async () => {
    stubScroll();
    showing([
      ...asking,
      frame(7, "approval_decided", { approval_id: "a1", decision: "approved" }),
      frame(8, "tool_call", { id: "c1#1", name: "mail__send", arguments: "{}", parent: "c1" }),
      frame(9, "tool_result", { id: "c1#1", name: "mail__send", output: "sent", parent: "c1" }),
    ]);
    await open("?tab=runs&run=r1&call=c1%231");
    await within(pane()).findByText("Ended: succeeded");
    const [first, again] = Array.from(
      scriptCard().querySelectorAll<HTMLElement>('[data-call="mail__send"]'),
    );
    await waitFor(() => expect(first).toHaveAttribute("data-found"));
    expect(first?.querySelector("details")).toHaveAttribute("open");
    expect(again?.querySelector("details")).not.toHaveAttribute("open");
  });

  it("keeps a call with no id folded when the link names no call", async () => {
    showing([
      frame(1, "step", { step: 1 }),
      frame(2, "tool_call", { name: "lookup", arguments: "{}" }),
      frame(3, "tool_result", { name: "lookup", output: "found" }),
    ]);
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(card("lookup").querySelector("details")).not.toHaveAttribute("open");
  });

  it("says a script that never answered has no result once the run is over", async () => {
    showing(script({ status: "ok", calls: 1 }).slice(0, 4));
    await open("?tab=runs");
    await within(pane()).findByText("Ended: succeeded");
    expect(scriptCard()).toHaveAttribute("data-state", "no result");
    expect(scriptCard().querySelector('[data-status="no result"] svg')).toHaveClass(
      "text-cancelled",
    );
  });

  it("forgets the call a link named when another run is chosen", async () => {
    stubScroll();
    listed({
      [RUNS]: {
        body: { items: [run("r2", "second", "succeeded"), run("r1", "helper", "succeeded")] },
      },
      [EVENTS]: () => ({ stream: chunks(...asking, END) }),
    });
    const router = await open("?tab=runs&run=r1&call=c1%231");
    await within(pane()).findByText("Ended: succeeded");
    await userEvent.click(within(await runList()).getByText("second"));
    await waitFor(() => expect(router.state.location.search).toEqual({ tab: "runs", run: "r2" }));
    expect("call" in router.state.location.search).toBe(false);
  });
});

describe("work in the background", () => {
  const CHILD = "5e55a1b2-0000-4000-8000-000000000002";
  const APPROVAL = "7a1c0e3d-0000-4000-8000-000000000009";
  const CONVERSATION = "?tab=messages";

  it("draws the call, the request from the background, the wait and the report in the trace", async () => {
    const wire =
      frame(1, "step", { step: 1 }) +
      frame(2, "tool_call", {
        id: "c1",
        name: "delegate",
        arguments: '{"agent":"billing","objective":"Refund order 4411.","background":true}',
      }) +
      frame(3, "delegated", {
        call_id: "c1",
        agent: "billing",
        run_id: CHILD,
        depth: 1,
        background: true,
      }) +
      frame(4, "tool_result", {
        id: "c1",
        name: "delegate",
        output: `billing is working on it in the background as run ${CHILD}.`,
      }) +
      frame(5, "approval_prompted", {
        approval_id: APPROVAL,
        run: CHILD,
        agent: "billing",
        tool: "mail__send",
        code: "K7QM",
      }) +
      frame(6, "waiting", { reason: "delegates", said: "Billing is on it." }) +
      frame(7, "reported", { run_id: CHILD, agent: "billing", call_id: "c1" }) +
      END;
    listed({
      [RUNS]: { body: { items: [run("r1", "hub", "succeeded")] } },
      [EVENTS]: () => ({ stream: chunks(wire) }),
    });

    await open("?tab=runs");
    const detail = pane();
    expect(
      await within(detail).findByText("Waiting for its delegates in the background"),
    ).toBeVisible();
    expect(within(detail).queryByText(/Waiting for a person/)).toBeNull();
    expect(card("delegate").querySelector("[data-background]")).toHaveTextContent(
      "in the background",
    );

    const prompted = detail.querySelector('[data-event="approval_prompted"]') as HTMLElement;
    expect(prompted).toHaveTextContent(
      "billing, in the background, asked a person before calling mail__send, code K7QM",
    );
    expect(prompted).toHaveTextContent("It waits for the answer.");
    expect(prompted).not.toHaveTextContent("carries on");
    expect(within(prompted).getByRole("link", { name: "Open billing's run" })).toHaveAttribute(
      "href",
      `${PAGE}?tab=runs&run=${CHILD}`,
    );

    const reported = detail.querySelector('[data-event="reported"]') as HTMLElement;
    expect(reported).toHaveTextContent("Read billing's report, from its work in the background");
    expect(within(reported).getByRole("link", { name: "Open billing's run" })).toHaveAttribute(
      "href",
      `${PAGE}?tab=runs&run=${CHILD}`,
    );
    for (const raw of ["approval_prompted", "reported", "delegated"]) {
      expect(within(detail).queryByText(raw)).toBeNull();
    }
  });

  it("leads a delegate's page back to its parent, saying it was in the background", async () => {
    const parent = run("r1", "hub", "waiting");
    const child = run(CHILD, "billing", "running", {
      parent_run_id: "r1",
      depth: 1,
      background: true,
    });
    listed({
      [RUNS]: { body: { items: [parent] } },
      [RUN]: (s) => ({ body: s.path.endsWith(`/runs/${CHILD}`) ? child : parent }),
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open(`?tab=runs&run=${CHILD}`);
    expect(
      await within(pane()).findByRole("link", { name: "delegated by hub in the background" }),
    ).toHaveAttribute("href", `${PAGE}?tab=runs&run=r1`);
  });

  it("says a root waits for its delegates, that one works in the background, and that a message is read now", async () => {
    listed({
      [CONVO]: () =>
        conversation(
          said("m1", "user-ann", "refund order 4411", { state: "consumed" }),
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("step_started", { run_id: "r1", step: 1 }),
          sf("custom", {
            name: "delegated",
            value: { call_id: "c1", agent: "billing", run_id: CHILD, depth: 1, background: true },
          }),
          sf("run_started", { run_id: CHILD, agent: "billing", parent_run_id: "r1" }),
          sf("run_waiting", { run_id: "r1", reason: "delegates", said: "" }),
          said("m2", "user-ann", "also email me the receipt", { state: "pending" }),
        ),
    });
    await open(CONVERSATION);
    const turn = await waitFor(() => {
      const t = document.querySelector("[data-turn=r1]");
      if (!t) throw new Error("no turn");
      return t as HTMLElement;
    });
    expect(
      await within(turn).findByText("Waiting for its delegates in the background."),
    ).toBeInTheDocument();
    expect(within(turn).queryByText("Waiting for your answer.")).toBeNull();
    expect(turn.querySelector("[data-turn-head] [data-status]")).toHaveTextContent(
      "waiting for delegates",
    );
    expect(turn.querySelector('[data-handed="billing"] [data-status]')).toHaveTextContent(
      "running",
    );
    expect(turn.querySelector('[data-handed="billing"] [data-background]')).toHaveTextContent(
      "in the background",
    );
    const waiting = await waitFor(() => {
      const el = document.querySelector('[data-message="m2"] [data-state="pending"]');
      if (!el) throw new Error("not waiting");
      return el as HTMLElement;
    });
    expect(waiting).toHaveTextContent("Waiting · hub reads it now");
  });

  it("says a handed delegate that waits on its own delegates waits for them", async () => {
    listed({
      [CONVO]: () =>
        conversation(
          said("m1", "user-ann", "refund order 4411", { state: "consumed" }),
          sf("run_started", { run_id: "r1", agent: "hub" }),
          sf("step_started", { run_id: "r1", step: 1 }),
          sf("run_started", { run_id: CHILD, agent: "billing", parent_run_id: "r1" }),
          sf("run_waiting", { run_id: CHILD, reason: "delegates", said: "" }),
        ),
    });
    await open(CONVERSATION);
    const handed = await waitFor(() => {
      const el = document.querySelector('[data-turn=r1] [data-handed="billing"]');
      if (!el) throw new Error("not handed");
      return el as HTMLElement;
    });
    expect(handed.querySelector("[data-status]")).toHaveTextContent("waiting for delegates");
    expect(handed.querySelector("[data-background]")).toBeNull();
  });
});

describe("a run's status beside its name", () => {
  const CHILD = "5e55a1b2-0000-4000-8000-000000000002";

  it("says a root waits for its delegates, and tags a delegate in the background", async () => {
    const root = run("r1", "hub", "waiting", { waiting_for: "delegates" });
    const child = run(CHILD, "billing", "running", {
      parent_run_id: "r1",
      depth: 1,
      background: true,
    });
    listed({
      [RUNS]: { body: { items: [root, child] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });

    await open("?tab=runs&run=r1");
    const header = await waitFor(() => {
      const el = pane().querySelector("header [data-status]");
      if (!el) throw new Error("no status");
      return el;
    });
    expect(header).toHaveTextContent("waiting for delegates");
    const chosen = screen.getByRole("button", {
      name: /^Run by hub, waiting for delegates, 1 of 2/,
    });
    expect(chosen.querySelector("[data-status]")).toHaveTextContent("waiting for delegates");
    expect(chosen.querySelector("[data-status] [title]")).toHaveAttribute(
      "title",
      "waiting for delegates",
    );
    const menu = await runList();
    const rootRow = menu.querySelector("[data-run=r1]") as HTMLElement;
    const childRow = menu.querySelector(`[data-run="${CHILD}"]`) as HTMLElement;
    expect(rootRow.querySelector("[data-status]")).toHaveTextContent("waiting for delegates");
    expect(rootRow.querySelector("[data-background]")).toBeNull();
    expect(childRow.querySelector("[data-background]")).toHaveTextContent("in the background");
    expect(childRow.querySelector("[data-status]")).toHaveTextContent("running");
  });

  it.each([
    ["a wait a person answers", { waiting_for: "approval" }],
    ["a wait it does not say", { waiting_for: null }],
    ["a brain from before the field", {}],
  ])("says plain waiting for %s", async (_, extra) => {
    listed({
      [RUNS]: { body: { items: [run("r1", "hub", "waiting", extra)] } },
      [EVENTS]: () => ({ stream: chunks(END) }),
    });
    await open("?tab=runs&run=r1");
    const pill = await waitFor(() => {
      const el = pane().querySelector("header [data-status]");
      if (!el) throw new Error("no status");
      return el;
    });
    expect(pill.textContent).toBe("waiting");
  });
});
