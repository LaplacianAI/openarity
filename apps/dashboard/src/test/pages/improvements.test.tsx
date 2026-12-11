import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { setToken } from "@/api/token";
import type { Improvement } from "@/api/types";
import { MEMORY_EXPECTS } from "@/lib/improvements";
import { brain, choose, pageOf, type Seen, showAt, TEAM, team } from "@/test/brain";

const { Route } = await import("@/routes/ui.improvements");
await pageOf(Route);
const { Route: SessionRoute } = await import("@/routes/ui.sessions.$sessionId");

function at(path = "/ui/improvements") {
  return showAt(path, [
    ["/ui/improvements", Route],
    ["/ui/sessions/$sessionId", SessionRoute],
  ]);
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const LIST = "GET /teams/{id}/improvements";
const DECIDE = "POST /teams/{id}/improvements/{id}/decision";

function proposal(id: string, extra: Partial<Improvement> = {}): Improvement {
  return {
    id,
    kind: "instructions",
    status: "waiting",
    agent: { id: "a1", name: "support-bot" },
    skill: null,
    why: `Closed the ticket before confirming the order id (${id}).`,
    hypothesis: "tickets close only after the order id is confirmed.",
    scope: "invariant",
    marks: [],
    reaches: [],
    changes: [
      {
        field: "instructions",
        type: "text",
        before: "Be brief.\nAnswer the customer, then close the ticket.",
        after: "Be brief.\nConfirm the order id with the customer before closing the ticket.",
      },
    ],
    runs: [],
    outsider: false,
    created_at: "2026-11-17T00:00:00Z",
    ...extra,
  };
}

const APPROVER = ["improvement:approve", "agent:write", "skill:write"];

const agents = {
  "GET /teams/{id}/agents": {
    body: {
      items: [
        { id: "a1", name: "support-bot" },
        { id: "a2", name: "triage" },
      ],
    },
  },
};

/** A tab's name without the flagged count beside it. */
function tabName(tab: HTMLElement): string {
  return (tab.textContent ?? "").replace(/\d+\+? flagged$/, "");
}

function lists(items: Improvement[]) {
  return { ...agents, [LIST]: { body: { items } } };
}

describe("the tabs", () => {
  it("offers an approver every tab, opening on Waiting, and asks for what each holds", async () => {
    const seen = brain({ ...team(APPROVER), ...lists([proposal("p1")]) });
    const router = at();
    await screen.findByText(/Closed the ticket/);
    expect(screen.getAllByRole("tab").map(tabName)).toEqual([
      "Waiting",
      "Applied",
      "Flagged",
      "Closed",
      "Passes",
    ]);
    expect(seen.some((s) => s.path.includes("status=waiting"))).toBe(true);

    await userEvent.click(screen.getByRole("tab", { name: "Applied" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ tab: "applied" }));
    await waitFor(() => expect(seen.some((s) => s.path.includes("status=applied"))).toBe(true));

    await userEvent.click(screen.getByRole("tab", { name: "Closed" }));
    await waitFor(() =>
      expect(
        seen.some(
          (s) =>
            s.path.includes("status=rejected") &&
            s.path.includes("status=reverted") &&
            s.path.includes("status=withdrawn"),
        ),
      ).toBe(true),
    );
  });

  it("shows a member Applied and Flagged, and never asks for what waits", async () => {
    const seen = brain({
      ...team([]),
      ...lists([proposal("p1", { status: "applied" })]),
    });
    // The address names a tab a member may not open.
    at("/ui/improvements?tab=waiting");
    await screen.findByText(/Closed the ticket/);
    expect(screen.getAllByRole("tab").map(tabName)).toEqual(["Applied", "Flagged"]);
    const asked = seen.filter((s) => s.path.includes("/improvements"));
    expect(asked.length).toBeGreaterThan(0);
    expect(
      asked.every((s) => s.path.includes("status=applied") || s.path.includes("status=flagged")),
    ).toBe(true);
    expect(screen.queryByText(/wait for approval/)).toBeNull();
  });

  it("says in one line what waits and for how long", async () => {
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", { created_at: new Date(Date.now() - 86_400_000).toISOString() }),
        proposal("p2", { created_at: new Date(Date.now() - 3 * 86_400_000).toISOString() }),
      ]),
    });
    at();
    expect(
      await screen.findByText("2 changes wait for approval; the oldest for 3 days."),
    ).toBeInTheDocument();
  });

  it("says when nothing waits, and draws the empty tab", async () => {
    brain({ ...team(APPROVER), ...lists([]) });
    at();
    expect(await screen.findByText("No changes wait for approval.")).toBeInTheDocument();
    expect(screen.getByText("Nothing is waiting")).toBeInTheDocument();
  });

  it("narrows by agent and by words, in the address and in the request", async () => {
    const seen = brain({ ...team(APPROVER), ...lists([proposal("p1")]) });
    const router = at();
    await screen.findByText(/Closed the ticket/);

    await choose(screen.getByRole("combobox"), "triage");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ agent: "a2" }));
    await waitFor(() => expect(seen.some((s) => s.path.includes("agent=a2"))).toBe(true));

    await userEvent.type(screen.getByRole("searchbox"), "order");
    await waitFor(() => expect(seen.some((s) => s.path.includes("q=order"))).toBe(true));
    expect(router.state.location.search).toMatchObject({ q: "order" });
  });

  it("says what it could not read, and does not offer the list to a refused caller", async () => {
    brain({ ...team(APPROVER), ...agents, [LIST]: { status: 500, text: "the database is busy" } });
    at();
    expect(await screen.findByText(/the database is busy/)).toBeInTheDocument();
  });

  it("pages with the cursor", async () => {
    const seen = brain({
      ...team(APPROVER),
      ...agents,
      [LIST]: (s: Seen) =>
        s.path.includes("cursor=c2")
          ? { body: { items: [proposal("z9", { why: "second page" })] } }
          : { body: { items: [proposal("p1")], next_cursor: "c2" } },
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: "Load more" }));
    expect(await screen.findByText("second page")).toBeInTheDocument();
    expect(seen.some((s) => s.path.includes("cursor=c2"))).toBe(true);
  });
});

describe("a proposal", () => {
  it("says who, what kind and how wide, why, and what it expects", async () => {
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", { kind: "tools_narrow", scope: "domain", why: "It read the wrong tool." }),
      ]),
    });
    at();
    const card = (await screen.findByText("It read the wrong tool.")).closest("[data-improvement]");
    expect(card).not.toBeNull();
    const c = within(card as HTMLElement);
    expect(c.getByText("support-bot")).toBeInTheDocument();
    expect(c.getByText(/Tool limits · domain/)).toBeInTheDocument();
    expect(
      c.getByText("Expects: tickets close only after the order id is confirmed."),
    ).toBeInTheDocument();
  });

  it("warns of an outside sender, and says nothing otherwise", async () => {
    brain({
      ...team(APPROVER),
      ...lists([proposal("p1", { outsider: true }), proposal("p2", { why: "calm one" })]),
    });
    at();
    await screen.findByText("calm one");
    expect(screen.getAllByText(/Outside sender/)).toHaveLength(1);
  });

  it("labels what it widens, and whom a skill edit reaches", async () => {
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", {
          kind: "skill_edit",
          skill: { id: "s1", name: "refunds" },
          marks: [
            "widens_access",
            "widens_reach",
            "raises_cost",
            "changes_code",
            "changes_discovery",
            "changes_behaviour",
          ],
          reaches: [
            { id: "a1", name: "support-bot" },
            { id: "a2", name: "triage" },
          ],
        }),
      ]),
    });
    at();
    const marks = await screen.findByRole("list", { name: "What kind of change" });
    expect(
      within(marks)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual([
      "widens access",
      "widens reach",
      "raises cost",
      "changes code",
      "changes how it is found",
      "changes how it works",
      "Reaches 2 agents: support-bot, triage",
    ]);
    expect(screen.getByText(/Skill edit of refunds/)).toBeInTheDocument();
  });

  it("draws a text change as a line diff, the unchanged line as it stood", async () => {
    brain({ ...team(APPROVER), ...lists([proposal("p1")]) });
    at();
    const del = await screen.findByText("Answer the customer, then close the ticket.");
    expect(del.closest("del")).not.toBeNull();
    const ins = screen.getByText(
      "Confirm the order id with the customer before closing the ticket.",
    );
    expect(ins.closest("ins")).not.toBeNull();
    expect(screen.getByText("Be brief.").closest("ins")).toBeNull();
    expect(screen.getByText("Be brief.").closest("del")).toBeNull();
  });

  it("folds a long unchanged stretch of text, but never a script", async () => {
    const lines = Array.from({ length: 20 }, (_, i) => `line ${i}`);
    const edited = lines.map((l) => (l === "line 10" ? "CHANGED" : l)).join("\n");
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", {
          changes: [
            { field: "body", type: "text", before: lines.join("\n"), after: edited },
            {
              field: "files/scripts/fetch.py",
              type: "text",
              before: lines.join("\n"),
              after: edited,
            },
          ],
        }),
      ]),
    });
    at();
    await screen.findByText("scripts/fetch.py");
    // The body folds its far lines: only one "line 0" would be in view if it were drawn,
    // and it is drawn once, by the script.
    expect(screen.getAllByText("line 0")).toHaveLength(1);
    expect(screen.getAllByText("line 19")).toHaveLength(1);
    expect(screen.getAllByText("CHANGED")).toHaveLength(2);
    expect(screen.getAllByText(/unchanged lines/).length).toBeGreaterThan(0);
  });

  it("draws a list change as the names removed and added, and a value as before then after", async () => {
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", {
          changes: [
            { field: "skills", type: "list", before: ["pdf", "csv"], after: ["csv", "refunds"] },
            { field: "max_steps", type: "value", before: "5", after: "8" },
          ],
        }),
      ]),
    });
    at();
    const removed = await screen.findByText("pdf");
    expect(removed.tagName).toBe("DEL");
    expect(screen.getByText("refunds").tagName).toBe("INS");
    // The name kept is shown for context, neither taken away nor added.
    expect(screen.getByText("csv").closest("del, ins")).toBeNull();
    expect(screen.getByText("5").tagName).toBe("DEL");
    expect(screen.getByText("8").tagName).toBe("INS");
  });

  it("links a run only when it can be opened", async () => {
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", {
          runs: [
            { id: "7f3a0000-0000", readable: true, session_id: "s1" },
            { id: "91c00000-0000", readable: false },
          ],
        }),
      ]),
    });
    at();
    const link = await screen.findByRole("link", { name: "Run 7f3a0000" });
    expect(link).toHaveAttribute("href", expect.stringContaining("/ui/sessions/s1"));
    expect(screen.getByText("a run you cannot open")).toBeInTheDocument();
    expect(screen.getAllByRole("link")).toHaveLength(1);
  });
});

describe("deciding", () => {
  const decided = (item: Improvement, status: Improvement["status"]) => ({
    body: { ...item, status },
  });

  it("rejects and approves a waiting proposal, and refreshes the list", async () => {
    const item = proposal("p1");
    let answered = false;
    const seen = brain({
      ...team(APPROVER),
      ...agents,
      [LIST]: () => ({ body: { items: answered ? [] : [item] } }),
      [DECIDE]: () => {
        answered = true;
        return decided(item, "applied");
      },
    });
    at();
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    expect(within(card).getByRole("button", { name: "Reject" })).toBeEnabled();
    await userEvent.click(within(card).getByRole("button", { name: "Approve" }));

    await waitFor(() => expect(screen.queryByText(/Closed the ticket/)).toBeNull());
    const post = seen.find((s) => s.method === "POST");
    expect(post?.path).toBe(`/teams/${TEAM}/improvements/p1/decision`);
    expect(JSON.parse(String(post?.body))).toEqual({ action: "approve" });
  });

  it("sends reject for Reject", async () => {
    const item = proposal("p1");
    const seen = brain({
      ...team(APPROVER),
      ...lists([item]),
      [DECIDE]: decided(item, "rejected"),
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: "Reject" }));
    expect(screen.getByText("Reject this change?")).toBeInTheDocument();
    expect(seen.some((s) => s.method === "POST")).toBe(false);
    await userEvent.click(screen.getByRole("button", { name: "Reject" }));
    await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
    expect(JSON.parse(String(seen.find((s) => s.method === "POST")?.body))).toEqual({
      action: "reject",
    });
  });

  it("offers Revert on an applied proposal, and sends it", async () => {
    const item = proposal("p1", { status: "applied" });
    const seen = brain({
      ...team(APPROVER),
      ...lists([item]),
      [DECIDE]: decided(item, "reverted"),
    });
    at("/ui/improvements?tab=applied");
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    expect(within(card).queryByRole("button", { name: "Approve" })).toBeNull();
    await userEvent.click(within(card).getByRole("button", { name: "Revert" }));
    expect(within(card).getByRole("button", { name: "Revert" })).toHaveFocus();
    await userEvent.click(within(card).getByRole("button", { name: "Revert" }));
    await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
    expect(JSON.parse(String(seen.find((s) => s.method === "POST")?.body))).toEqual({
      action: "revert",
    });
  });

  it("lets a person change their mind at the confirmation, with focus back where it was", async () => {
    const seen = brain({ ...team(APPROVER), ...lists([proposal("p1")]) });
    at();
    await userEvent.click(await screen.findByRole("button", { name: "Reject" }));
    await userEvent.click(screen.getByRole("button", { name: "Keep it" }));
    expect(screen.queryByText("Reject this change?")).toBeNull();
    expect(screen.getByRole("button", { name: "Reject" })).toHaveFocus();
    expect(seen.some((s) => s.method === "POST")).toBe(false);
  });

  it("shows a 409's reason on the card, focused, and reads the list again", async () => {
    const reason = "the agent changed since this was proposed, so it cannot be applied; reject it";
    const seen = brain({
      ...team(APPROVER),
      ...lists([proposal("p1")]),
      [DECIDE]: { status: 409, text: reason },
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: "Approve" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(reason);
    expect(alert).toHaveFocus();
    expect(screen.getByText(/Closed the ticket/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled();
    // The card may be stale (withdrawn by another approval), so the list is read again.
    await waitFor(() =>
      expect(
        seen.filter((x) => x.method === "GET" && x.path.includes("status=waiting")).length,
      ).toBeGreaterThan(1),
    );
  });

  it("reads each diff line to a screen reader as added or removed", async () => {
    brain({ ...team(APPROVER), ...lists([proposal("p1")]) });
    at();
    const del = await screen.findByText("Answer the customer, then close the ticket.");
    expect(del.closest("del")).toHaveTextContent(
      "removed: Answer the customer, then close the ticket.",
    );
    const ins = screen.getByText(
      "Confirm the order id with the customer before closing the ticket.",
    );
    expect(ins.closest("ins")).toHaveTextContent("added: Confirm the order id");
  });

  it("offers nothing to decide to a member, who may only read what was applied", async () => {
    brain({ ...team(["agent:write"]), ...lists([proposal("p1", { status: "applied" })]) });
    at();
    await screen.findByText(/Closed the ticket/);
    expect(screen.queryByRole("button", { name: "Revert" })).toBeNull();
    expect(screen.queryByText(/this takes/)).toBeNull();
  });

  it.each([
    ["instructions", ["improvement:approve", "skill:write"], "agent:write"],
    ["skill_edit", ["improvement:approve", "agent:write"], "skill:write"],
    ["skill_new", ["improvement:approve", "agent:write"], "skill:write"],
    ["skill_new", ["improvement:approve", "skill:write"], "agent:write"],
  ] as const)("a %s needs %s... and names the one missing: %s", async (kind, actions, missing) => {
    brain({ ...team([...actions]), ...lists([proposal("p1", { kind })]) });
    at();
    const note = await screen.findByText(/Approving this takes/);
    expect(note).toHaveTextContent(missing);
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
    // Rejecting writes nothing, so the approve permission is enough for it.
    expect(screen.getByRole("button", { name: "Reject" })).toBeEnabled();
  });

  it("withholds Revert, and offers nothing else, without the write it undoes", async () => {
    brain({
      ...team(["improvement:approve"]),
      ...lists([proposal("p1", { status: "applied" })]),
    });
    at("/ui/improvements?tab=applied");
    expect(await screen.findByText(/Reverting this takes/)).toHaveTextContent("agent:write");
    expect(screen.queryByRole("button", { name: "Revert" })).toBeNull();
  });

  it("offers a skill edit with skill:write alone, without agent:write", async () => {
    brain({
      ...team(["improvement:approve", "skill:write"]),
      ...lists([proposal("p1", { kind: "skill_edit" })]),
    });
    at();
    expect(await screen.findByRole("button", { name: "Approve" })).toBeEnabled();
  });
});

describe("watching", () => {
  const flagged = (extra: Partial<Improvement> = {}) =>
    proposal("p1", {
      status: "applied",
      watch: {
        status: "flagged",
        flag: "worse",
        needed: 10,
        baseline_runs: 20,
        baseline_bad: 2,
        bar: 5,
        before: { runs: 10, bad: 2, up: 0, down: 0, tokens: 1000, steps: 4, signature: 3 },
        after: { runs: 10, bad: 7, up: 0, down: 1, tokens: 1200, steps: 5, signature: 0 },
        overlapping: ["p2"],
        started_at: "2026-11-01T00:00:00Z",
      },
      ...extra,
    });

  it("says how a flagged change went, in words, and counts the tab", async () => {
    const seen = brain({ ...team(APPROVER), ...lists([flagged()]) });
    at("/ui/improvements?tab=flagged");
    expect(await screen.findByRole("tab", { name: /Flagged/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await waitFor(() =>
      expect(
        seen.some((s) => s.path.includes("status=flagged") && !s.path.includes("limit=100")),
      ).toBe(true),
    );
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    const watch = within(card).getByRole("region", { name: "How it went" });
    expect(watch).toHaveTextContent(
      "Flagged, its runs went worse: 7 of 10 went wrong after, 2 of 10 before",
    );
    expect(watch).toHaveTextContent("Usually 2 of 20 went wrong; flagged at 5 of 10.");
    expect(watch).toHaveTextContent("Tokens a run 1,000 → 1,200 · steps 4 → 5");
    expect(watch).toHaveTextContent("1 other change applied to the same agents meanwhile");
    expect(await screen.findByRole("tab", { name: /Flagged/ })).toHaveTextContent("1 flagged");
  });

  it("says what an efficiency change saves, and how its good runs went when it saved nothing", async () => {
    const item = flagged({
      goal: "efficiency",
      saves: ["cost", "time"],
      watch: {
        status: "flagged",
        flag: "no_saving",
        needed: 10,
        baseline_runs: 20,
        baseline_bad: 2,
        bar: 4,
        before: { runs: 10, bad: 1, up: 0, down: 0, tokens: 18_400, steps: 9, work_ms: 41_000 },
        after: { runs: 10, bad: 1, up: 0, down: 0, tokens: 19_000, steps: 9, work_ms: 65_000 },
        overlapping: [],
        started_at: "2026-11-01T00:00:00Z",
      },
    });
    brain({ ...team(APPROVER), ...lists([item]) });
    at("/ui/improvements?tab=flagged");
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    const kinds = within(card).getByRole("list", { name: "What kind of change" });
    expect(within(kinds).getByText("Saves cost")).toBeInTheDocument();
    expect(within(kinds).getByText("Saves time")).toBeInTheDocument();
    const watch = within(card).getByRole("region", { name: "How it went" });
    expect(watch).toHaveTextContent(
      "Flagged, its good runs did not get both cheaper and quicker, as it expected",
    );
    expect(watch).toHaveTextContent("Tokens a good run 18,400 → 19,000 · steps 9 → 9");
    expect(watch).toHaveTextContent("Work time a good run 41 s → 1 min 5 s");
  });

  it("says nothing of savings on a quality change", async () => {
    brain({ ...team(APPROVER), ...lists([flagged({ goal: "quality", saves: [] })]) });
    at("/ui/improvements?tab=flagged");
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    expect(within(card).queryByText(/Saves (cost|time)/)).toBeNull();
    expect(within(card).queryByText(/Work time/)).toBeNull();
  });

  it("offers Clear flag beside Revert, and sends clear", async () => {
    const item = flagged();
    const seen = brain({ ...team(APPROVER), ...lists([item]), [DECIDE]: { body: item } });
    at("/ui/improvements?tab=flagged");
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    expect(within(card).getByRole("button", { name: "Revert" })).toBeEnabled();
    await userEvent.click(within(card).getByRole("button", { name: "Clear flag" }));
    await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
    expect(JSON.parse(String(seen.find((s) => s.method === "POST")?.body))).toEqual({
      action: "clear",
    });
  });

  it("offers Clear flag with the approve permission alone, but not Revert", async () => {
    brain({ ...team(["improvement:approve"]), ...lists([flagged()]) });
    at("/ui/improvements?tab=flagged");
    expect(await screen.findByRole("button", { name: "Clear flag" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Revert" })).toBeNull();
  });

  it("offers no Clear flag on a change that is only being watched", async () => {
    brain({
      ...team(APPROVER),
      ...lists([
        proposal("p1", {
          status: "applied",
          watch: {
            status: "watching",
            needed: 10,
            baseline_runs: 0,
            baseline_bad: 0,
            before: { runs: 0, bad: 0, up: 0, down: 0 },
            after: { runs: 3, bad: 1, up: 0, down: 0 },
            overlapping: [],
            started_at: "2026-11-01T00:00:00Z",
          },
        }),
      ]),
    });
    at("/ui/improvements?tab=applied");
    expect(await screen.findByText("Watching: 3 of 10 runs so far")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Clear flag" })).toBeNull();
  });
});

describe("tried on past runs", () => {
  const runOf = (id: string, original: "good" | "bad", replayed: "good" | "bad", extra = {}) => ({
    run: { id, readable: true, session_id: "s1" },
    chosen: original === "bad" ? ("cited" as const) : ("good" as const),
    status: "done" as const,
    original,
    replayed,
    outcome:
      original === "bad"
        ? replayed === "good"
          ? ("fixed" as const)
          : ("still_bad" as const)
        : replayed === "good"
          ? ("kept" as const)
          : ("broke" as const),
    request: `request ${id}`,
    withheld: false,
    diverged: false,
    recorded: 2,
    live: 0,
    not_made: 0,
    before: { tokens: 18_400, steps: 9, work_ms: 41_000 },
    after: { tokens: 12_000, steps: 5, work_ms: 20_000 },
    ...extra,
  });

  it("reads a change again while it is being tried, until its tries are done", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    onTestFinished(() => {
      vi.useRealTimers();
    });
    let finished = false;
    const now = new Date().toISOString();
    const trying = proposal("p1", {
      replay: {
        status: "trying",
        runs: [
          runOf("r1", "bad", "good", { started_at: now, finished_at: now }),
          {
            ...runOf("r2", "good", "good"),
            status: "trying",
            outcome: null,
            after: null,
            started_at: now,
          },
        ],
      },
    });
    const done = proposal("p1", {
      replay: { status: "done", runs: [runOf("r1", "bad", "good"), runOf("r2", "good", "good")] },
    });
    brain({
      ...team(APPROVER),
      ...agents,
      [LIST]: () => ({ body: { items: [finished ? done : trying] } }),
    });
    at();
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    const region = () => within(card).getByRole("region", { name: "Tried on past runs" });
    expect(region()).toHaveTextContent("Trying on past runs… 1 of 2 tried");
    expect(region()).not.toHaveTextContent("stopped checking");

    finished = true;
    await vi.advanceTimersByTimeAsync(6_000);
    await waitFor(() => expect(region()).toHaveTextContent("Tried on 2 past runs"));
  });

  it("stops reading a change whose tries stopped moving, and says so", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    onTestFinished(() => {
      vi.useRealTimers();
    });
    const long = new Date(Date.now() - 2 * 60 * 60_000).toISOString();
    const stuck = proposal("p1", {
      created_at: long,
      replay: {
        status: "trying",
        runs: [
          {
            ...runOf("r1", "bad", "good"),
            status: "trying",
            outcome: null,
            after: null,
            started_at: long,
          },
        ],
      },
    });
    const seen = brain({ ...team(APPROVER), ...agents, [LIST]: { body: { items: [stuck] } } });
    at();
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    expect(within(card).getByRole("region", { name: "Tried on past runs" })).toHaveTextContent(
      "No try has moved for a while, so this page stopped checking",
    );
    const reads = () =>
      seen.filter((s) => s.path.includes("status=waiting") && !s.path.includes("limit=")).length;
    const before = reads();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(reads()).toBe(before);
  });

  it("says how a waiting change fared, warns when one that went well now goes wrong, and shows a try's steps", async () => {
    const item = proposal("p1", {
      replay: {
        status: "done",
        runs: [
          runOf("r1", "bad", "good", { diverged: true, not_made: 1 }),
          runOf("r2", "good", "bad"),
          {
            ...runOf("r3", "good", "good"),
            request: null,
            withheld: true,
            run: { id: "r3", readable: false },
          },
        ],
      },
    });
    brain({
      ...team(APPROVER),
      ...lists([item]),
      "GET /teams/{id}/improvements/{id}/replays/{id}": {
        body: {
          run: { id: "r1", readable: true },
          answer: "Refunded order 42.",
          calls: [
            { name: "orders__lookup", how: "recorded", arguments: "{}", output: "order 42: paid" },
            { name: "orders__refund", how: "not_made", arguments: "{}", error: "Not made" },
          ],
        },
      },
    });
    at();
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    // A result, beside the status: not among the kinds of change.
    expect(within(card).getByText("Worse on past runs")).toBeInTheDocument();
    const kinds = within(card).queryByRole("list", { name: "What kind of change" });
    expect(kinds?.textContent ?? "").not.toContain("Worse on past runs");
    const tried = within(card).getByRole("region", { name: "Tried on past runs" });
    expect(tried).toHaveTextContent(
      "Tried on 3 past runs: 1 that went wrong now done · 1 that went well still do · 1 that went well now go wrong",
    );
    expect(tried).toHaveTextContent("Went wrong, now done");
    expect(tried).toHaveTextContent("18,400 → 12,000 tokens · 9 → 5 steps · 41 s → 20 s");
    expect(tried).toHaveTextContent("Went a different way: 1 step was skipped");
    expect(tried).toHaveTextContent("A conversation you cannot read");
    // A withheld try offers no steps.
    expect(within(tried).getAllByRole("button", { name: "See the steps" })).toHaveLength(2);

    await userEvent.click(
      within(tried).getAllByRole("button", { name: "See the steps" })[0] as HTMLElement,
    );
    expect(await within(tried).findByText("Refunded order 42.")).toBeInTheDocument();
    expect(tried).toHaveTextContent("As in the past run");
    expect(tried).toHaveTextContent("Skipped");
  });

  it("says nothing of a change never tried", async () => {
    brain({
      ...team(APPROVER),
      ...lists([proposal("p1", { replay: { status: "off", runs: [] } })]),
    });
    at();
    const card = (await screen.findByText(/Closed the ticket/)).closest(
      "[data-improvement]",
    ) as HTMLElement;
    expect(within(card).queryByRole("region", { name: "Tried on past runs" })).toBeNull();
    expect(within(card).queryByText("Worse on past runs")).toBeNull();
  });
});

describe("a memory proposal", () => {
  /** What an element reads, its whitespace collapsed, as a person hears it. */
  const words = (el: Element | null | undefined) => el?.textContent?.replace(/\s+/g, " ").trim();
  /** What a screen reader hears of an element: the arrows it skips left out. */
  const spoken = (el: Element | null | undefined) => {
    if (!el) return undefined;
    const copy = el.cloneNode(true) as Element;
    for (const hidden of copy.querySelectorAll("[aria-hidden]")) hidden.remove();
    return words(copy);
  };
  /** The value beside a label in a list of terms, as it is heard. */
  const termValue = (label: string) =>
    spoken(screen.getByText(label, { selector: "dt" }).nextElementSibling);

  const memoryProposal = (id: string, extra: Partial<Improvement>) =>
    proposal(id, {
      kind: "memory_new",
      agent: null,
      scope: null,
      why: "Said in the release thread.",
      hypothesis: MEMORY_EXPECTS,
      changes: [
        { field: "text", type: "text", before: null, after: "Prod runs on GKE." },
        { field: "always", type: "value", before: "off", after: "on" },
      ],
      memory: {
        text: "Prod runs on GKE.",
        scope: "team",
        owner: null,
        always: true,
        valid_until: null,
      },
      speaker: { id: "u1", name: "Priya" },
      conversation: { id: "s1", kind: "group", channel: "#release", readable: true },
      ...extra,
    });

  const approver = () => team([...APPROVER, "memory:write"]);

  it("renders with no agent and no scope, naming whose memory it becomes", async () => {
    brain({ ...approver(), ...lists([memoryProposal("m0", {})]) });
    at();
    await screen.findByText(/Said in the release thread/);
    expect(screen.getByText("The team's memory")).toBeTruthy();
    expect(screen.getByText(/New memory/)).toBeTruthy();
    expect(screen.queryByText(/general/)).toBeNull();
    expect(screen.getByRole("button", { name: /Approve/ })).toBeTruthy();
  });

  it("reads a new fact as prose, says how it is used and who said it where, and leaves out the usual expectation", async () => {
    brain({ ...approver(), ...lists([memoryProposal("m1", {})]) });
    at();
    const fact = await screen.findByText("Prod runs on GKE.");
    // A fact is read as a sentence: never in mono, never in a diff.
    expect(fact.closest("pre, code, .font-mono")).toBeNull();
    // The label names the fact it stands over.
    expect(fact.tagName).toBe("DD");
    expect(words(fact.previousElementSibling)).toBe("Remembers");
    expect(termValue("Used")).toBe("In every prompt");
    expect(screen.queryByText("Holds until")).toBeNull();
    expect(screen.queryByText(/Expects:/)).toBeNull();
    const said = screen.getByText(/Said by/);
    expect(words(said)).toBe("Said by Priya in a group conversation on #release");
    expect(
      within(said)
        .getByRole("link", { name: "a group conversation on #release" })
        .getAttribute("href"),
    ).toBe("/ui/sessions/s1");
  });

  it("shows an expectation that is the proposer's own", async () => {
    brain({
      ...approver(),
      ...lists([memoryProposal("m1b", { hypothesis: "Billing questions stop going to support." })]),
    });
    at();
    expect(
      await screen.findByText(/Expects: Billing questions stop going to support/),
    ).toBeTruthy();
  });

  it("puts an edit's old fact above its new one, and says what its use was", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m2", {
          kind: "memory_edit",
          changes: [
            {
              field: "text",
              type: "text",
              before: "Prod runs on EKS.",
              after: "Prod runs on GKE.",
            },
            { field: "always", type: "value", before: "off", after: "on" },
            { field: "valid_until", type: "value", before: "none", after: "2026-12-31" },
          ],
          memory: {
            text: "Prod runs on GKE.",
            scope: "team",
            owner: null,
            always: true,
            valid_until: "2026-12-31",
          },
        }),
      ]),
    });
    at();
    const now = await screen.findByText("Prod runs on EKS.");
    const becomes = screen.getByText("Prod runs on GKE.");
    expect(now.compareDocumentPosition(becomes) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(words(now.previousElementSibling)).toBe("Now");
    expect(words(becomes.previousElementSibling)).toBe("Becomes");
    expect(termValue("Used")).toBe("was Found by search, now In every prompt");
    expect(termValue("Holds until")).toBe("was no last day, now 31 Dec 2026");
  });

  it("shows the fact an edit keeps the wording of, when it changes only how it is used", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m6", {
          kind: "memory_edit",
          changes: [{ field: "always", type: "value", before: "on", after: "off" }],
          memory: {
            text: "Releases ship on Tuesdays.",
            scope: "team",
            owner: null,
            always: false,
            valid_until: null,
          },
        }),
      ]),
    });
    at();
    const fact = await screen.findByText("Releases ship on Tuesdays.");
    expect(words(fact.previousElementSibling)).toBe("Keeps the wording");
    expect(screen.queryByText("Now")).toBeNull();
    expect(screen.queryByText("Becomes")).toBeNull();
    expect(termValue("Used")).toBe("was In every prompt, now Found by search");
  });

  it("names the fact a drop forgets, and says nothing of a use it is losing", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m3", {
          kind: "memory_drop",
          changes: [
            { field: "text", type: "text", before: "Deploys freeze on Fridays.", after: null },
            { field: "always", type: "value", before: "on", after: "off" },
          ],
          memory: {
            text: "Deploys freeze on Fridays.",
            scope: "team",
            owner: null,
            always: true,
            valid_until: null,
          },
        }),
      ]),
    });
    at();
    const fact = await screen.findByText("Deploys freeze on Fridays.");
    expect(words(fact.previousElementSibling)).toBe("Forgets");
    expect(screen.getByText(/Memory dropped/)).toBeTruthy();
    expect(screen.queryByText("Used")).toBeNull();
  });

  it("says only where it was asked with no speaker, naming a conversation it cannot open", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m4", {
          speaker: null,
          // An id with readable false is still not a link: readable decides.
          conversation: { id: "s9", kind: "direct", readable: false },
        }),
      ]),
    });
    at();
    const asked = await screen.findByText(/Asked in/);
    expect(words(asked)).toBe("Asked in a direct conversation");
    expect(within(asked).queryByRole("link")).toBeNull();
    expect(screen.queryByText(/Said by/)).toBeNull();
  });

  it("takes a blank speaker for none", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m7", {
          speaker: { id: "u2", name: "  " },
          conversation: { kind: "direct", readable: false },
        }),
      ]),
    });
    at();
    expect(words(await screen.findByText(/Asked in/))).toBe("Asked in a direct conversation");
    expect(screen.queryByText(/Said by/)).toBeNull();
  });

  it("names the conversation a conversation's own memory belongs to", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m8", {
          speaker: null,
          memory: {
            text: "Prod runs on GKE.",
            scope: "conversation",
            always: false,
            valid_until: null,
          },
        }),
      ]),
    });
    at();
    const where = await screen.findByText(/Belongs to/);
    expect(words(where)).toBe("Belongs to a group conversation on #release");
    expect(screen.getByText("A conversation's memory")).toBeTruthy();
  });

  it("names the speaker alone with no conversation, and says nothing with neither", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m9", { conversation: null }),
        memoryProposal("m10", { why: "Asked by nobody.", speaker: null, conversation: null }),
      ]),
    });
    at();
    expect(words(await screen.findByText(/Said by/))).toBe("Said by Priya");
    const alone = (await screen.findByText(/Asked by nobody/)).closest("[data-improvement]");
    expect(within(alone as HTMLElement).queryByText(/Said by|Asked in|Belongs to/)).toBeNull();
  });

  it("names a conversation it may open but has no id for, without a link", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m11", {
          conversation: { kind: "thread", channel: "#ops", readable: true },
        }),
      ]),
    });
    at();
    const said = await screen.findByText(/Said by/);
    expect(words(said)).toBe("Said by Priya in a thread on #ops");
    expect(within(said).queryByRole("link")).toBeNull();
  });

  it("names the speaker of a conversation's own memory, and where they said it", async () => {
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m12", {
          memory: {
            text: "Prod runs on GKE.",
            scope: "conversation",
            always: false,
            valid_until: null,
          },
        }),
      ]),
    });
    at();
    expect(words(await screen.findByText(/Said by/))).toBe(
      "Said by Priya in a group conversation on #release",
    );
    expect(screen.queryByText(/Belongs to/)).toBeNull();
  });

  it("keeps a fact's lines and shows its markup as text", async () => {
    const raw = "<script>alert(1)</script>\nDeploys freeze on Fridays.";
    brain({
      ...approver(),
      ...lists([
        memoryProposal("m13", {
          changes: [{ field: "text", type: "text", before: null, after: raw }],
          memory: { text: raw, scope: "team", always: false, valid_until: null },
        }),
      ]),
    });
    at();
    const fact = await screen.findByText((_, el) => el?.tagName === "DD" && el.textContent === raw);
    expect(fact.querySelector("script")).toBeNull();
    expect(fact.className).toContain("whitespace-pre-wrap");
  });

  it("withholds Approve without memory:write, and an agent's without agent:write too", async () => {
    brain({
      ...team(["improvement:approve"]),
      ...lists([
        memoryProposal("m5", {
          agent: { id: "a1", name: "support-bot" },
          memory: {
            text: "Prod runs on GKE.",
            scope: "agent",
            owner: { id: "a1", name: "support-bot" },
            always: false,
          },
        }),
      ]),
    });
    at();
    const note = await screen.findByText(/Approving this takes/);
    expect(note.textContent).toContain("memory:write and agent:write");
    expect(screen.queryByRole("button", { name: /Approve/ })).toBeNull();
    expect(screen.getByRole("button", { name: /Reject/ })).toBeTruthy();
  });
});
