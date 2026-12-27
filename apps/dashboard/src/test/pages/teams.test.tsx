import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { brain, pageOf, type Seen, show, TEAM, team } from "@/test/brain";
import { stubScroll } from "@/test/helpers";

const { Route, adminFinding, noAdmin, onlyAdmin } = await import("@/routes/ui.teams.index");
const Teams = await pageOf(Route);

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const alice = { user_id: "u1", subject: "alice", role: "admin" };
// A second admin, so alice may be removed: the only admin may not.
const carol = { user_id: "u3", subject: "carol", role: "admin" };
const people = {
  "GET /teams/{id}/members": { body: { items: [alice, carol] } },
  "GET /users": {
    body: {
      items: [
        { id: "u1", issuer: "idp", subject: "alice" },
        { id: "u2", issuer: "idp", subject: "bala", email: "bala@example.com" },
      ],
    },
  },
};

async function choose(combobox: string, option: string) {
  screen.getByRole("combobox", { name: combobox }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: option }));
}

async function addSheet(): Promise<HTMLElement> {
  await userEvent.click(await screen.findByRole("button", { name: /^add member$/i }));
  return screen.findByRole("dialog", { name: /add a member to platform/i });
}

function requestsWith(seen: Seen[], method: string) {
  return seen.filter((s) => s.method === method);
}

describe("a team with no admin", () => {
  const page = (items: { role: string }[], next_cursor?: string) =>
    ({ items: items.map((m, i) => ({ ...alice, user_id: `u${i}`, ...m })), next_cursor }) as never;

  it.each([
    [[{ role: "member" }], undefined, true],
    [[{ role: "member" }, { role: "admin" }], undefined, false],
    // The admin may be on the next page.
    [[{ role: "member" }], "more", false],
    [[], undefined, true],
  ])("%o with cursor %s has none: %s", (items, cursor, said) => {
    expect(noAdmin(page(items, cursor))).toBe(said);
  });

  it("is not claimed before its members are read", () => {
    expect(noAdmin(undefined)).toBe(false);
  });

  it.each([
    [[], null],
    [[{ id: "t1", name: "platform" }], "platform has no admin."],
    [
      [
        { id: "t1", name: "platform" },
        { id: "t2", name: "ops" },
      ],
      "2 teams have no admin.",
    ],
  ])("%o reads %s", (teams, said) => {
    expect(adminFinding(teams)).toBe(said);
  });

  it("is named at the top, and marked on the team", async () => {
    brain({
      ...team([]),
      ...people,
      "GET /teams/{id}/members": { body: { items: [{ ...alice, role: "member" }] } },
    });
    show(Teams);

    expect(await screen.findByText("platform has no admin.")).toBeInTheDocument();
    expect(screen.getByText("No admin")).toBeInTheDocument();
  });

  it("is not claimed of a team that has one", async () => {
    brain({ ...team([]), ...people });
    show(Teams);

    await screen.findByText("alice");
    expect(screen.queryByText(/no admin/i)).not.toBeInTheDocument();
  });
});

describe("the members", () => {
  // Adding and removing people is membership:write in the team. A member
  // without it still sees who is in the team.
  it("offers no membership controls without membership:write", async () => {
    brain({ ...team(["agent:write"]), ...people });
    show(Teams);

    const table = await screen.findByRole("table", { name: "Members of platform" });
    expect(within(table).getByText("alice")).toBeInTheDocument();
    expect(within(table).getAllByText("admin")).toHaveLength(2);
    expect(screen.queryByRole("button", { name: /^remove/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /add member/i })).not.toBeInTheDocument();
  });

  // Roles are given here, and a name is its owner's to choose: whose account it
  // is stays under it.
  it("names each by their name, over whose account it is", async () => {
    const row = (r: object) => ({ role: "member", subject: "7f3a", ...r });
    brain({
      ...team(["membership:write"]),
      ...people,
      "GET /teams/{id}/members": {
        body: {
          items: [
            row({ user_id: "u1", name: "Priya Nair", email: "priya@acme.test", role: "admin" }),
            row({ user_id: "u2", name: "Raj", subject: "9c1e" }),
            row({ user_id: "u3", email: "kei@acme.test" }),
            row({ user_id: "u4", name: "Asha", channel_user: true }),
            row({ user_id: "u5", role: "admin" }),
          ],
        },
      },
    });
    show(Teams);

    const table = await screen.findByRole("table", { name: "Members of platform" });
    expect(
      within(table)
        .getAllByRole("row")
        .slice(1)
        .map((r) => {
          const lines =
            within(r).getAllByRole("cell")[0]?.querySelectorAll(".truncate, .text-xs.block") ?? [];
          return [...lines].map((l) => l.textContent);
        }),
    ).toEqual([
      ["Priya Nair", "priya@acme.test"],
      ["Raj", "9c1e"],
      ["kei@acme.test", "No name yet"],
      ["Asha", "Let in from a channel; never logs in"],
      ["7f3a", "No name yet"],
    ]);
    // Two of one name are told apart by the account, with no email too.
    expect(within(table).getByRole("button", { name: "Remove Raj (9c1e)" })).toBeInTheDocument();
    expect(within(table).getByRole("combobox", { name: "Role of Raj (9c1e)" })).toBeInTheDocument();
    const remove = { name: "Remove Priya Nair (priya@acme.test)" };
    await userEvent.click(within(table).getByRole("button", remove));
    expect(
      await screen.findByText("Remove Priya Nair (priya@acme.test) from platform?"),
    ).toBeInTheDocument();
  });

  it("offers them with membership:write", async () => {
    brain({ ...team(["membership:write"]), ...people });
    show(Teams);

    expect(await screen.findByRole("button", { name: "Remove alice" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /add member/i })).toBeInTheDocument();
  });

  // Removing them would leave no one to manage the team but a super admin.
  it("offers no Remove on the only admin, and says why", async () => {
    brain({
      ...team(["membership:write"]),
      ...people,
      "GET /teams/{id}/members": {
        body: { items: [alice, { user_id: "u2", subject: "bala", role: "member" }] },
      },
    });
    show(Teams);

    expect(await screen.findByRole("button", { name: "Remove bala" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove alice" })).toBeNull();
    const row = screen.getByText("alice").closest("tr") as HTMLElement;
    expect(within(row).getByText("The only admin")).toBeVisible();
  });

  it.each([
    ["one admin, read whole", [alice], undefined, true],
    ["two admins", [alice, carol], undefined, false],
    // Another admin may be on the next page.
    ["one admin on a page with more", [alice], "more", false],
  ])("judges %s", (_, items, next_cursor, said) => {
    expect(onlyAdmin({ items, next_cursor } as never, alice as never)).toBe(said);
  });

  it("never calls a member the only admin", () => {
    const bala = { user_id: "u2", subject: "bala", role: "member" };
    expect(onlyAdmin({ items: [alice, bala] } as never, bala as never)).toBe(false);
    expect(onlyAdmin(undefined, alice as never)).toBe(false);
  });

  it("shows the brain's error with a way to try again", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/members": { status: 500, text: "the store is down" },
    });
    show(Teams);

    expect(await screen.findByText(/the store is down/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /try again/i })).toBeInTheDocument();
  });

  it("removes someone once it is confirmed, and shows the brain's refusal", async () => {
    let refused = true;
    const seen = brain({
      ...team(["membership:write"]),
      ...people,
      "DELETE /teams/{id}/members/{userID}": () =>
        refused ? { status: 409, text: "the last admin cannot leave" } : { status: 204 },
    });
    show(Teams);

    await userEvent.click(await screen.findByRole("button", { name: "Remove alice" }));
    expect(requestsWith(seen, "DELETE")).toEqual([]);

    const confirm = await screen.findByRole("dialog", { name: "Remove alice from platform?" });
    await userEvent.click(within(confirm).getByRole("button", { name: /^remove$/i }));
    expect(await within(confirm).findByRole("alert")).toHaveTextContent(
      "the last admin cannot leave",
    );

    refused = false;
    await userEvent.click(within(confirm).getByRole("button", { name: /^remove$/i }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(requestsWith(seen, "DELETE").map((s) => s.path)).toEqual([
      `/teams/${TEAM}/members/u1`,
      `/teams/${TEAM}/members/u1`,
    ]);
    // The members are read again.
    expect(
      requestsWith(seen, "GET").filter((s) => s.path.includes("/members")).length,
    ).toBeGreaterThan(1);
  });
});

describe("adding a member", () => {
  // The brain ships three roles, nested: member, then approver (who also lets
  // waiting senders in), then admin. Each one must be grantable from here.
  it("offers every role the brain ships", async () => {
    stubScroll();
    brain({ ...team(["membership:write"]), ...people });
    show(Teams);

    await addSheet();
    screen.getByRole("combobox", { name: "Role" }).focus();
    await userEvent.keyboard("{ArrowDown}");
    const offered = (await screen.findAllByRole("option")).map((o) => o.textContent);
    expect(offered).toEqual(["guest", "member", "approver", "admin"]);
  });

  it("offers only people not already in the team, and sends who and what role", async () => {
    stubScroll();
    const seen = brain({
      ...team(["membership:write"]),
      ...people,
      "POST /teams/{id}/members": { status: 204 },
    });
    show(Teams);

    await addSheet();
    screen.getByRole("combobox", { name: "Person" }).focus();
    await userEvent.keyboard("{ArrowDown}");
    const offered = (await screen.findAllByRole("option")).map((o) => o.textContent);
    expect(offered).toEqual(["bala@example.com"]);
    await userEvent.click(screen.getByRole("option", { name: "bala@example.com" }));
    await choose("Role", "approver");
    await userEvent.click(screen.getByRole("button", { name: /^add$/i }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const [post] = requestsWith(seen, "POST");
    expect(post?.path).toBe(`/teams/${TEAM}/members`);
    expect(JSON.parse(String(post?.body))).toEqual({ user_id: "u2", role: "approver" });
  });

  it("keeps the sheet open with the brain's refusal", async () => {
    stubScroll();
    brain({
      ...team(["membership:write"]),
      ...people,
      "POST /teams/{id}/members": { status: 409, text: "already a member" },
    });
    show(Teams);

    const sheet = await addSheet();
    await choose("Person", "bala@example.com");
    await userEvent.click(within(sheet).getByRole("button", { name: /^add$/i }));

    expect(await within(sheet).findByRole("alert")).toHaveTextContent("already a member");
    expect(screen.getByRole("dialog", { name: /add a member/i })).toBeInTheDocument();
  });

  // The directory is user:read; managing members is not. Someone who may
  // add people but not browse them names the person instead.
  it("names the person when the directory cannot be read", async () => {
    const seen = brain({
      ...team(["membership:write"]),
      ...people,
      "GET /users": { status: 403, text: "forbidden" },
      "POST /teams/{id}/members": { status: 204 },
    });
    show(Teams);

    const sheet = await addSheet();
    expect(within(sheet).queryByRole("combobox", { name: "Person" })).not.toBeInTheDocument();
    await userEvent.type(await within(sheet).findByLabelText(/sign-in name/i), " bala ");
    await userEvent.click(within(sheet).getByRole("button", { name: /^add$/i }));

    await waitFor(() => expect(requestsWith(seen, "POST")).toHaveLength(1));
    expect(JSON.parse(String(requestsWith(seen, "POST")[0]?.body))).toEqual({
      subject: "bala",
      role: "member",
    });
  });
});

describe("a new team", () => {
  it("is offered to a super admin", async () => {
    brain({ ...team([], true), ...people });
    show(Teams);

    expect(await screen.findByRole("button", { name: /new team/i })).toBeInTheDocument();
  });

  it("is not offered to a member of a team", async () => {
    brain({ ...team(["membership:write"]), ...people });
    show(Teams);

    await screen.findByText("alice");
    expect(screen.queryByRole("button", { name: /new team/i })).not.toBeInTheDocument();
  });

  // On a fresh install the first person to sign in is a super admin with no
  // team to be told so by.
  it("is offered to someone in no team, and says why it is refused", async () => {
    const seen = brain({
      "GET /teams": { body: { items: [] } },
      "POST /teams": { status: 403, text: "forbidden" },
    });
    show(Teams);

    await userEvent.click(await screen.findByRole("button", { name: /new team/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), " ops ");
    await userEvent.click(screen.getByRole("button", { name: /^create$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Creating a team requires super admin.",
    );
    expect(JSON.parse(String(requestsWith(seen, "POST")[0]?.body))).toEqual({ name: "ops" });
  });

  it("becomes the current team once created", async () => {
    let created = false;
    brain({
      "GET /teams": () => ({
        body: {
          items: created
            ? [
                { id: TEAM, name: "platform", role: "member" },
                { id: "t2", name: "ops", role: "admin" },
              ]
            : [{ id: TEAM, name: "platform", role: "member" }],
        },
      }),
      "GET /teams/{id}/permissions": { body: { actions: [], super_admin: true } },
      ...people,
      "POST /teams": () => {
        created = true;
        return { status: 201, body: { id: "t2", name: "ops" } };
      },
    });
    show(Teams);

    await userEvent.click(await screen.findByRole("button", { name: /new team/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "ops");
    await userEvent.click(screen.getByRole("button", { name: /^create$/i }));

    const ops = await screen.findByRole("region", { name: "ops" });
    expect(within(ops).getByText("Current team")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Switch to platform" })).toBeInTheDocument();
  });
});

describe("changing a member's role", () => {
  it("changes it in place from the member's row", async () => {
    stubScroll();
    const seen = brain({
      ...team(["membership:write"]),
      ...people,
      "PATCH /teams/{id}/members/{uid}": { status: 204 },
    });
    show(Teams);

    (await screen.findByRole("combobox", { name: "Role of carol" })).focus();
    await userEvent.keyboard("{ArrowDown}");
    await userEvent.click(await screen.findByRole("option", { name: "member" }));

    await waitFor(() => expect(seen.some((s) => s.method === "PATCH")).toBe(true));
    const patch = seen.find((s) => s.method === "PATCH");
    expect(patch?.path).toBe(`/teams/${TEAM}/members/u3`);
    expect(JSON.parse(String(patch?.body))).toEqual({ role: "member" });
  });

  // The brain keeps the last admin's role; the row says so rather than offering it.
  it("offers no role menu on the only admin", async () => {
    brain({
      ...team(["membership:write"]),
      ...people,
      "GET /teams/{id}/members": {
        body: { items: [alice, { user_id: "u2", subject: "bala", role: "member" }] },
      },
    });
    show(Teams);

    expect(await screen.findByRole("combobox", { name: "Role of bala" })).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Role of alice" })).toBeNull();
  });

  it("offers no role menu without membership:write", async () => {
    brain({ ...team([]), ...people });
    show(Teams);

    await screen.findByText("carol");
    expect(screen.queryByRole("combobox", { name: /^Role of/ })).toBeNull();
  });

  it("names a channel user by their name, and says they never log in", async () => {
    brain({
      ...team([]),
      ...people,
      "GET /teams/{id}/members": {
        body: {
          items: [
            alice,
            { user_id: "u9", subject: "c:9198", role: "guest", name: "Ravi", channel_user: true },
          ],
        },
      },
    });
    show(Teams);

    expect(await screen.findByText("Ravi")).toBeInTheDocument();
    expect(screen.getByText("Let in from a channel; never logs in")).toBeInTheDocument();
  });
});
