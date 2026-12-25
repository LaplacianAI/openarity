import { QueryClient } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { brain, pageOf, showAt, TEAM, team } from "@/test/brain";
import { axeProblems, failedLines, stubScroll } from "@/test/helpers";

const { Route } = await import("@/routes/ui.approvals");
const { Route: ChannelsRoute } = await import("@/routes/ui.channels.index");
await pageOf(Route);
await pageOf(ChannelsRoute);

/** The page under a router: which list it shows is in the URL. */
function at(path = "/ui/approvals") {
  return showAt(path, [["/ui/approvals", Route]]);
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const HOUR = 60 * 60 * 1000;
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

/** A waiting sender as the team's queue returns it, on a channel of its own. */
function waiting(ref: string, name: string, channel: string, waitedMs: number) {
  return {
    sender_ref: ref,
    sender_name: name,
    seen_count: 2,
    first_seen: ago(waitedMs),
    last_seen: ago(HOUR / 2),
    channel_id: `id-${channel}`,
    channel_name: channel,
    channel_provider: "slack",
  };
}

const QUEUE = "GET /teams/{id}/senders/pending";

// Oldest first, as the brain serves it, across two channels.
const queue = {
  [QUEUE]: {
    body: {
      items: [
        waiting("U01ABC", "Asha", "sales", 50 * HOUR),
        waiting("U02DEF", "Bala", "support", 3 * HOUR),
      ],
    },
  },
  "GET /teams/{id}/summary": {
    body: {
      runs_24h: { queued: 0, running: 0, succeeded: 0, failed: 0, cancelled: 0 },
      sessions: 0,
      waiting_senders: 2,
      servers_failing: 0,
    },
  },
  "GET /teams/{id}/members": {
    body: {
      items: [
        { user_id: "u-bala", subject: "bala", email: "bala@team.test", role: "member" },
        { user_id: "u-chen", subject: "chen", role: "approver" },
      ],
    },
  },
};

function rowOf(name: string): HTMLElement {
  return screen.getByText(name).closest("tr") as HTMLElement;
}

// The queue is a stranger's text, behind channel:read. Without it the page
// says which permission it takes rather than showing a bare refusal, and asks
// the brain for nothing it would refuse.
it("says what it takes to see the queue, and does not ask for it", async () => {
  const seen = brain({ ...team(["agent:write"]), ...queue });
  at();

  expect(await screen.findByText(/You can't see who is waiting/)).toBeInTheDocument();
  expect(screen.getByText("channel:read")).toBeInTheDocument();
  expect(seen.some((s) => s.path.includes("/senders/pending"))).toBe(false);
});

// One queue for every channel, read once: the brain orders it, the longest
// waiting first, and each row says where they wrote in and for how long.
it("lists everyone waiting on any channel, the longest waiting first", async () => {
  const seen = brain({ ...team(["channel:read"]), ...queue });
  at();

  await screen.findByText("Asha");
  const names = screen.getAllByText(/^(Asha|Bala)$/).map((e) => e.textContent);
  expect(names).toEqual(["Asha", "Bala"]);
  expect(within(rowOf("Asha")).getByText("sales · slack")).toBeInTheDocument();
  expect(within(rowOf("Asha")).getByText("2 days")).toBeInTheDocument();
  expect(within(rowOf("Bala")).getByText("3 hours")).toBeInTheDocument();

  expect(seen.filter((s) => s.path.includes("/senders/pending")).map((s) => s.path)).toEqual([
    `/teams/${TEAM}/senders/pending`,
  ]);
  expect(seen.some((s) => s.path.includes("/channels/"))).toBe(false);
});

// Six columns and a bind control do not fit a tablet: the rows stack below a desktop.
it("stacks its rows below a desktop's width", async () => {
  brain({ ...team(["channel:read", "sender:approve"]), ...queue });
  at();

  await screen.findByText("Asha");
  expect(screen.getByRole("table").closest("[data-stack]")).toHaveAttribute("data-stack", "lg");
});

it("says under its title how many are waiting, and for how long the longest has", async () => {
  brain({ ...team(["channel:read"]), ...queue });
  at();
  expect(
    await screen.findByText("2 people are waiting; the longest, for 2 days."),
  ).toBeInTheDocument();
});

// An approver holds sender:approve and not user:read. A sender is bound to a
// member of the team, which is all the brain accepts anyway, so the choices
// come from the team's members and the directory is never asked.
it("offers the team's members to bind a sender to, without the directory", async () => {
  stubScroll();
  const seen = brain({ ...team(["channel:read", "sender:approve"]), ...queue });
  at();

  await screen.findByText("Asha");
  within(rowOf("Asha")).getByRole("combobox", { name: "Bind this sender to" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  const offered = (await screen.findAllByRole("option")).map((o) => o.textContent);

  expect(offered).toEqual(["Someone new, as a guest", "bala@team.test", "chen"]);
  expect(seen.some((s) => s.path === "/users" || s.path.startsWith("/users?"))).toBe(false);
});

// What agents know of an account is then theirs, so only a reader of every
// conversation lets one in as themselves: the rest see who can, not a refusal.
it.each([
  ["an approver", ["channel:read", "sender:approve"], true],
  ["an admin", ["channel:read", "sender:approve", "session:read_all"], false],
])("offers %s themselves only when it is theirs to do", async (_, actions, barred) => {
  stubScroll();
  brain({
    ...team(actions),
    ...queue,
    ...guestLetIn,
    "GET /whoami": { body: { id: "u-chen", subject: "chen", teams: [] } },
  });
  at();
  await screen.findByText("Asha");
  await waitFor(() =>
    expect(
      within(rowOf("Asha")).getByRole("combobox", { name: "Bind this sender to" }),
    ).toBeEnabled(),
  );
  within(rowOf("Asha")).getByRole("combobox", { name: "Bind this sender to" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  const mine = async () => screen.findByRole("option", { name: /^chen/ });
  const says = barred ? "chen (you: ask an admin)" : "chen";
  await waitFor(async () =>
    expect(await mine()).toHaveTextContent(new RegExp(`${says.replace(/[()]/g, "\\$&")}$`)),
  );
  expect((await mine()).hasAttribute("data-disabled")).toBe(barred);
  await userEvent.keyboard("{Escape}");

  await userEvent.click(screen.getByRole("tab", { name: "Let in" }));
  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  within(await screen.findByRole("dialog"))
    .getByRole("combobox", { name: "Speaks as" })
    .focus();
  await userEvent.keyboard("{ArrowDown}");
  expect((await mine()).hasAttribute("data-disabled")).toBe(barred);
  expect(screen.getByRole("option", { name: "bala@team.test" })).not.toHaveAttribute(
    "data-disabled",
  );
});

// Approving happens on the channel the sender wrote in on, so a queue of
// many channels must send each approval to that row's own channel, and the
// queue and the count are read again afterwards.
it("approves a sender on their own channel, and reads the queue and the count again", async () => {
  stubScroll();
  const seen = brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    "POST /teams/{id}/channels/{cid}/senders": { status: 201, body: {} },
  });
  at();

  await screen.findByText("Bala");
  const row = rowOf("Bala");
  within(row).getByRole("combobox", { name: "Bind this sender to" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: "chen" }));
  await userEvent.click(within(row).getByRole("button", { name: "Approve" }));

  await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
  const post = seen.find((s) => s.method === "POST");
  expect(post?.path).toBe(`/teams/${TEAM}/channels/id-support/senders`);
  expect(JSON.parse(String(post?.body))).toEqual({ sender_ref: "U02DEF", user_id: "u-chen" });

  await waitFor(() => {
    const after = seen.slice(seen.findIndex((s) => s.method === "POST"));
    expect(after.some((s) => s.path.includes("/senders/pending"))).toBe(true);
    expect(after.some((s) => s.path.endsWith("/summary"))).toBe(true);
  });
});

// Someone new is a guest of their own: no member is named, so none is bound.
it("lets a sender in as someone new, a guest, naming no member", async () => {
  stubScroll();
  const seen = brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    "POST /teams/{id}/channels/{cid}/senders": { status: 204 },
  });
  at();

  await screen.findByText("Bala");
  const row = rowOf("Bala");
  within(row).getByRole("combobox", { name: "Bind this sender to" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: "Someone new, as a guest" }));
  await userEvent.click(within(row).getByRole("button", { name: "Approve" }));

  await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
  const post = seen.find((s) => s.method === "POST");
  expect(JSON.parse(String(post?.body))).toEqual({ sender_ref: "U02DEF", new: { role: "guest" } });
});

// The name is the stranger's to choose, so a match is a hint, never a choice:
// otherwise a sender could name themselves after an admin to be bound to one.
it("lists the member whose name fits first and marks them, but chooses no one", async () => {
  stubScroll();
  const seen = brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    // The match last, so being listed first is the hint's doing.
    "GET /teams/{id}/members": {
      body: {
        items: [
          { user_id: "u-chen", subject: "chen", role: "approver" },
          { user_id: "u-bala", subject: "bala", email: "bala@team.test", role: "member" },
        ],
      },
    },
  });
  at();

  await screen.findByText("Bala");
  const row = rowOf("Bala");
  const bind = within(row).getByRole("combobox", { name: "Bind this sender to" });
  bind.focus();
  await userEvent.keyboard("{ArrowDown}");
  const offered = (await screen.findAllByRole("option")).map((o) => o.textContent);
  expect(offered).toEqual([
    "Someone new, as a guest",
    "bala@team.test (matches their name)",
    "chen",
  ]);
  await userEvent.keyboard("{Escape}");

  expect(bind).toHaveTextContent("Bind to a member…");
  await userEvent.click(within(row).getByRole("button", { name: "Approve" }));
  expect(within(row).getByRole("alert")).toHaveTextContent(
    "Choose which member they are, or someone new, first.",
  );
  expect(seen.some((s) => s.method === "POST")).toBe(false);
});

it("says to choose a member when Approve is pressed with none, and sends nothing", async () => {
  const seen = brain({ ...team(["channel:read", "sender:approve"]), ...queue });
  at();

  await screen.findByText("Asha");
  const row = rowOf("Asha");
  const approve = within(row).getByRole("button", { name: "Approve" });
  await waitFor(() => expect(approve).toBeEnabled());
  await userEvent.click(approve);

  expect(within(row).getByRole("alert")).toHaveTextContent(
    "Choose which member they are, or someone new, first.",
  );
  expect(
    within(row).getByRole("combobox", { name: "Bind this sender to" }),
  ).toHaveAccessibleDescription("Choose which member they are, or someone new, first.");
  expect(seen.some((s) => s.method === "POST")).toBe(false);
});

// A role may read the queue without approving: the shipped ones pair the two,
// an operator's own need not. The queue is shown, the controls are not.
it("shows the queue without the controls to someone who may not approve", async () => {
  const seen = brain({ ...team(["channel:read"]), ...queue });
  at();

  expect(await screen.findByText("Asha")).toBeInTheDocument();
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument(),
  );
  expect(screen.queryByRole("combobox", { name: "Bind this sender to" })).not.toBeInTheDocument();
  expect(seen.some((s) => s.path.endsWith("/members"))).toBe(false);
});

// A name is whatever the stranger typed into their profile.
it("shows a sender's name as text, never as markup", async () => {
  brain({
    ...team(["channel:read"]),
    ...queue,
    [QUEUE]: { body: { items: [waiting("U9", "<img src=x onerror=alert(1)>", "sales", HOUR)] } },
  });
  at();
  expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
  expect(document.querySelector("tbody img")).toBeNull();
});

it("says no one is waiting, in the queue's own frame", async () => {
  brain({ ...team(["channel:read"]), ...queue, [QUEUE]: { body: { items: [] } } });
  at();
  expect(await screen.findByText("No one is waiting")).toBeInTheDocument();
});

it("says why the queue could not be read, and reads it again on request", async () => {
  let fail = true;
  brain({
    ...team(["channel:read"]),
    ...queue,
    [QUEUE]: () => (fail ? { status: 500, text: "the store is down" } : { body: { items: [] } }),
  });
  at();

  const why = (await screen.findByText(/Couldn't load who is waiting/)).closest(
    "[role=status]",
  ) as HTMLElement;
  expect(why).toHaveTextContent("the store is down");
  fail = false;
  await userEvent.click(within(why).getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("No one is waiting")).toBeInTheDocument();
  // Focus goes to the tab it read again, never to the page.
  expect(document.activeElement).not.toBe(document.body);
  expect(document.activeElement).toContainElement(screen.getByText("No one is waiting"));
});

/* ---------------------------------------------------------------- let in */

const letIn = {
  "GET /teams/{id}/channels": {
    body: {
      items: [
        { id: "id-sales", name: "sales", provider: "custom" },
        { id: "id-ops", name: "ops", provider: "custom" },
      ],
    },
  },
  "GET /teams/{id}/channels/{cid}/senders": (r: { path: string }) =>
    r.path.includes("id-sales")
      ? {
          body: {
            items: [
              {
                sender_ref: "U09XYZ",
                user_id: "u-bala",
                email: "bala@team.test",
                subject: "bala-1",
                created_at: ago(2 * HOUR),
              },
              {
                sender_ref: "U08OLD",
                user_id: "u-gone",
                subject: "gone-1",
                role: "",
                created_at: ago(9 * HOUR),
              },
            ],
          },
        }
      : { body: { items: [] } },
};

it("opens on who is let in when the URL says so, channel by channel", async () => {
  brain({ ...team(["channel:read", "sender:approve"]), ...queue, ...letIn });
  at("/ui/approvals?show=let-in");

  expect(await screen.findByRole("tab", { name: "Let in" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  const sales = await screen.findByRole("region", { name: "sales" });
  const bala = (await within(sales).findByText("U09XYZ")).closest("tr") as HTMLElement;
  expect(await within(bala).findByText("bala@team.test")).toBeInTheDocument();
  // Someone bound to a person since removed from the team is still named, and said to be out.
  const old = within(sales).getByText("U08OLD").closest("tr") as HTMLElement;
  expect(within(old).getByText("gone-1")).toBeInTheDocument();
  expect(within(old).getByText("not in the team")).toBeInTheDocument();
  const ops = screen.getByRole("region", { name: "ops" });
  expect(
    await within(ops).findByText("No one has been let in on this channel."),
  ).toBeInTheDocument();
});

it.each([
  ["a member by their account", false, "bala@team.test"],
  ["someone let in as themselves by their name", true, "Priya Nair"],
])("says %s, whatever name the sender carries", async (_, channelUser, shown) => {
  brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...letIn,
    "GET /teams/{id}/channels/{cid}/senders": {
      body: {
        items: [
          {
            sender_ref: "U09XYZ",
            user_id: "u-bala",
            name: "Priya Nair",
            channel_user: channelUser,
            ...(channelUser ? {} : { email: "bala@team.test", subject: "bala-1" }),
            created_at: ago(HOUR),
          },
        ],
      },
    },
  });
  at("/ui/approvals?show=let-in");

  const sales = await screen.findByRole("region", { name: "sales" });
  const row = (await within(sales).findByText("U09XYZ")).closest("tr") as HTMLElement;
  expect(await within(row).findByText(shown)).toBeInTheDocument();

  await userEvent.click(within(row).getByRole("button", { name: "Edit U09XYZ" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByRole("combobox", { name: "Speaks as" })).toHaveTextContent(shown);
});

// A name alone could be anyone's: with no email, the sign-in id stands beside it.
it("says whose account a sender speaks as when it has no email", async () => {
  brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...letIn,
    "GET /teams/{id}/channels/{cid}/senders": {
      body: {
        items: [
          {
            sender_ref: "U09XYZ",
            user_id: "u-far",
            name: "Priya Nair",
            subject: "7f3a",
            created_at: ago(HOUR),
          },
        ],
      },
    },
  });
  at("/ui/approvals?show=let-in");
  const sales = await screen.findByRole("region", { name: "sales" });
  expect(await within(sales).findByText("Priya Nair (7f3a)")).toBeInTheDocument();
});

it("keeps the chosen list in the URL", async () => {
  brain({ ...team(["channel:read", "sender:approve"]), ...queue, ...letIn });
  const router = at();
  await userEvent.click(await screen.findByRole("tab", { name: "Let in" }));
  await waitFor(() => expect(router.state.location.search).toEqual({ show: "let-in" }));
  await userEvent.click(screen.getByRole("tab", { name: "Waiting" }));
  await waitFor(() => expect(router.state.location.search).toEqual({}));
});

it("stops letting someone in once it is confirmed, on their own channel", async () => {
  const seen = brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...letIn,
    "DELETE /teams/{id}/channels/{cid}/senders": { status: 204 },
  });
  at("/ui/approvals?show=let-in");

  await userEvent.click(await screen.findByRole("button", { name: "Remove U09XYZ" }));
  expect(seen.some((s) => s.method === "DELETE")).toBe(false);
  const confirm = await screen.findByRole("dialog", {
    name: "Stop letting U09XYZ in on sales?",
  });
  await userEvent.click(within(confirm).getByRole("button", { name: "Remove" }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(seen.filter((s) => s.method === "DELETE").map((s) => s.path)).toEqual([
    `/teams/${TEAM}/channels/id-sales/senders?ref=U09XYZ`,
  ]);
});

it("shows the brain's refusal in the confirm, and stays", async () => {
  brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...letIn,
    "DELETE /teams/{id}/channels/{cid}/senders": {
      status: 409,
      text: "the sender was bound to someone else meanwhile",
    },
  });
  at("/ui/approvals?show=let-in");

  await userEvent.click(await screen.findByRole("button", { name: "Remove U09XYZ" }));
  const confirm = await screen.findByRole("dialog");
  await userEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
  expect(await within(confirm).findByRole("alert")).toHaveTextContent(
    "the sender was bound to someone else meanwhile",
  );
});

it("lists who is let in without Remove to someone who may not approve", async () => {
  brain({ ...team(["channel:read"]), ...queue, ...letIn });
  at("/ui/approvals?show=let-in");
  await screen.findByText("U09XYZ");
  expect(screen.queryByRole("button", { name: /^remove/i })).toBeNull();
});

// --- editing who a sender is ---

const guestLetIn = {
  ...letIn,
  "GET /teams/{id}/channels/{cid}/senders": (r: { path: string }) =>
    r.path.includes("id-sales")
      ? {
          body: {
            items: [
              {
                sender_ref: "919800000001",
                user_id: "u-ravi",
                created_at: ago(2 * HOUR),
                name: "Ravi",
                role: "guest",
                channel_user: true,
              },
            ],
          },
        }
      : { body: { items: [] } },
};

it("says who each sender speaks as, and in what role", async () => {
  brain({ ...team(["channel:read"]), ...queue, ...guestLetIn });
  at("/ui/approvals?show=let-in");

  const row = (await screen.findByText("919800000001")).closest("tr") as HTMLElement;
  expect(within(row).getByText("Ravi")).toBeInTheDocument();
  expect(within(row).getByText("their own")).toBeInTheDocument();
  expect(within(row).getByText("guest")).toBeInTheDocument();
});

it("changes a guest's role in place from Edit, keeping who they speak as", async () => {
  stubScroll();
  const seen = brain({
    ...team(["channel:read", "sender:approve", "membership:write"]),
    ...queue,
    ...guestLetIn,
    "PATCH /teams/{id}/members/{uid}": { status: 204 },
  });
  at("/ui/approvals?show=let-in");

  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  const sheet = await screen.findByRole("dialog");
  within(sheet).getByRole("combobox", { name: "Role" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: "member" }));
  await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));

  await waitFor(() => expect(seen.some((s) => s.method === "PATCH")).toBe(true));
  const patch = seen.find((s) => s.method === "PATCH");
  expect(patch?.path).toBe(`/teams/${TEAM}/members/u-ravi`);
  expect(JSON.parse(String(patch?.body))).toEqual({ role: "member" });
  expect(seen.some((s) => s.method === "POST")).toBe(false);
});

it("warns before moving a sender off their own identity, then moves them", async () => {
  stubScroll();
  const seen = brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...guestLetIn,
    "POST /teams/{id}/channels/{cid}/senders": { status: 204 },
  });
  at("/ui/approvals?show=let-in");

  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  const sheet = await screen.findByRole("dialog");
  within(sheet).getByRole("combobox", { name: "Speaks as" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: "bala@team.test" }));

  expect(within(sheet).getByRole("alert")).toHaveTextContent(
    "Ravi's own identity is deleted, with anything they own.",
  );
  await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));

  await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
  const post = seen.find((s) => s.method === "POST");
  expect(JSON.parse(String(post?.body))).toEqual({ sender_ref: "919800000001", user_id: "u-bala" });
});

// Moving a sender is sender:approve; a role is membership:write, which an
// approver does not hold, so the sheet offers no role to change.
it("offers an approver no role to change", async () => {
  brain({ ...team(["channel:read", "sender:approve"]), ...queue, ...guestLetIn });
  at("/ui/approvals?show=let-in");

  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  const sheet = await screen.findByRole("dialog");
  expect(within(sheet).getByRole("combobox", { name: "Speaks as" })).toBeInTheDocument();
  expect(within(sheet).queryByRole("combobox", { name: "Role" })).toBeNull();
});

it("shows the brain's refusal in the sheet, and stays", async () => {
  stubScroll();
  brain({
    ...team(["channel:read", "sender:approve", "membership:write"]),
    ...queue,
    ...guestLetIn,
    "PATCH /teams/{id}/members/{uid}": {
      status: 409,
      text: "the team's last admin keeps their role",
    },
  });
  at("/ui/approvals?show=let-in");

  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  const sheet = await screen.findByRole("dialog");
  within(sheet).getByRole("combobox", { name: "Role" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: "admin" }));
  await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));

  expect(await within(sheet).findByRole("alert")).toHaveTextContent("last admin keeps their role");
});

/* ------------------------------------------------- let in, read and again */

it("says so while the team's channels are read for who is let in", async () => {
  brain({
    ...team(["channel:read"]),
    ...queue,
    ...letIn,
    "GET /teams/{id}/channels": () => new Promise<never>(() => {}),
  });
  at("/ui/approvals?show=let-in");
  expect(await screen.findByRole("status", { name: "Loading channels" })).toBeInTheDocument();
});

// A read that fails again keeps what it read, and an Edit open on it; a line
// above says it could not be refreshed.
it("keeps who is let in, and an open Edit, when a later read fails", async () => {
  let down = false;
  const failing = (ok: (r: { path: string }) => object) => (r: { path: string }) =>
    down ? { status: 500, text: "the database went away" } : ok(r);
  brain({
    ...team(["channel:read", "sender:approve", "membership:write"]),
    ...queue,
    ...guestLetIn,
    "GET /teams/{id}/channels": failing(() => letIn["GET /teams/{id}/channels"]),
    "GET /teams/{id}/channels/{cid}/senders": failing(
      guestLetIn["GET /teams/{id}/channels/{cid}/senders"],
    ),
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  showAt("/ui/approvals?show=let-in", [["/ui/approvals", Route]], false, client);
  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  const sheet = await screen.findByRole("dialog");

  down = true;
  await act(() => client.refetchQueries());
  await waitFor(() => expect(failedLines(true).length).toBeGreaterThanOrEqual(2));
  expect(sheet).toBeInTheDocument();
  expect(screen.getByText("919800000001", { ignore: "[role=dialog] *" })).toBeInTheDocument();
  const said = failedLines(true);
  expect(said).toEqual(
    expect.arrayContaining([
      expect.stringContaining("Couldn't refresh the team's channels"),
      expect.stringContaining("Couldn't refresh who is let in on sales"),
    ]),
  );
});

it("says when the team's members can't be read", async () => {
  brain({
    ...team(["channel:read"]),
    ...queue,
    ...letIn,
    "GET /teams/{id}/members": { status: 500, text: "the directory is down" },
  });
  at("/ui/approvals?show=let-in");
  expect(
    await screen.findByText(/Couldn't read the team's members, who senders speak as\./),
  ).toBeInTheDocument();
});

/* ------------------------------------------------ waiting, read and again */

// Letting someone in here reads the queues again, the channel list's counts
// with them: back on the list, the one let in is no longer counted.
it("counts one fewer waiting on the channel list once someone is let in", async () => {
  stubScroll();
  let approved = false;
  brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    [QUEUE]: () => ({
      body: {
        items: approved
          ? [waiting("U01ABC", "Asha", "sales", 50 * HOUR)]
          : [
              waiting("U01ABC", "Asha", "sales", 50 * HOUR),
              waiting("U02DEF", "Bala", "support", 3 * HOUR),
            ],
      },
    }),
    "GET /teams/{id}/channels": {
      body: {
        items: [
          {
            id: "id-support",
            team_id: TEAM,
            provider: "slack",
            name: "support",
            last_message_at: null,
            sessions_24h: 0,
            bot_count: 1,
            bot_agents: ["Scout"],
          },
        ],
      },
    },
    "POST /teams/{id}/channels/{cid}/senders": () => {
      approved = true;
      return { status: 201, body: {} };
    },
  });
  const router = showAt("/ui/channels/", [
    ["/ui/approvals", Route],
    ["/ui/channels/", ChannelsRoute],
  ]);
  expect(
    await screen.findByRole("link", { name: "1 person waiting on support" }),
  ).toBeInTheDocument();

  await router.navigate({ to: "/ui/approvals" });
  const row = (await screen.findByText("Bala")).closest("tr") as HTMLElement;
  within(row).getByRole("combobox", { name: "Bind this sender to" }).focus();
  await userEvent.keyboard("{ArrowDown}");
  await userEvent.click(await screen.findByRole("option", { name: "chen" }));
  await userEvent.click(within(row).getByRole("button", { name: "Approve" }));
  await waitFor(() => expect(screen.queryByText("Bala")).toBeNull());

  await router.navigate({ to: "/ui/channels" });
  await screen.findByText("support");
  await waitFor(() =>
    expect(screen.queryByRole("link", { name: /waiting on support/ })).toBeNull(),
  );
});

it("keeps who is waiting when a later read fails, and says so", async () => {
  let down = false;
  brain({
    ...team(["channel:read"]),
    ...queue,
    [QUEUE]: () =>
      down
        ? { status: 500, text: "the queue is down" }
        : { body: { items: [waiting("U01ABC", "Asha", "sales", 50 * HOUR)] } },
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  showAt("/ui/approvals", [["/ui/approvals", Route]], false, client);
  await screen.findByText("Asha");
  down = true;
  await act(() => client.refetchQueries());
  await waitFor(() => expect(failedLines()).not.toEqual([]));
  expect(screen.getByText("Asha")).toBeInTheDocument();
  // The count under the title stays too.
  expect(screen.getByText(/are waiting; the longest/)).toBeInTheDocument();
  expect(failedLines()).toEqual([
    expect.stringContaining("Couldn't refresh who is waiting: what is shown may be out of date."),
  ]);
  expect(screen.queryByText(/^Couldn't load/)).toBeNull();
});

it("has nothing axe finds wrong in editing or removing someone let in", async () => {
  stubScroll();
  brain({
    ...team(["channel:read", "sender:approve", "membership:write"]),
    ...queue,
    ...guestLetIn,
  });
  at("/ui/approvals?show=let-in");
  await userEvent.click(await screen.findByRole("button", { name: "Edit 919800000001" }));
  await screen.findByRole("dialog");
  expect(await axeProblems()).toEqual([]);
  await userEvent.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await userEvent.click(screen.getByRole("button", { name: "Remove 919800000001" }));
  await screen.findByRole("dialog", { name: /Stop letting 919800000001 in/ });
  expect(await axeProblems()).toEqual([]);
});

// Whoever is no longer let in waits again when they write: the queue is read again.
it("reads who is waiting again once someone is no longer let in", async () => {
  const seen = brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...letIn,
    "DELETE /teams/{id}/channels/{cid}/senders": { status: 204 },
  });
  at("/ui/approvals?show=let-in");
  await userEvent.click(await screen.findByRole("button", { name: "Remove U09XYZ" }));
  const confirm = await screen.findByRole("dialog", { name: "Stop letting U09XYZ in on sales?" });
  await userEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const removed = seen.findIndex((s) => s.method === "DELETE");
  await waitFor(() =>
    expect(seen.slice(removed).some((s) => s.path.endsWith("/senders/pending"))).toBe(true),
  );
});

/* ------------------------------------------------- failures, at the edges */

// The next page of the queue fails: the first stays, the line under it says
// so, and Load more alone reads that page again.
it("says a next page of the queue didn't load, and reads only that page again", async () => {
  let down = true;
  const seen = brain({
    ...team(["channel:read"]),
    ...queue,
    [QUEUE]: (r: { path: string }) =>
      r.path.includes("cursor=q2")
        ? down
          ? { status: 500, text: "page two is down" }
          : { body: { items: [waiting("U03GHI", "Chen", "ops", HOUR)] } }
        : {
            body: {
              items: [waiting("U01ABC", "Asha", "sales", 50 * HOUR)],
              next_cursor: "q2",
            },
          },
  });
  at();
  await screen.findByText("Asha");
  await userEvent.click(screen.getByRole("button", { name: "Load more" }));
  await waitFor(() =>
    expect(failedLines()).toEqual([
      "Couldn't load the next page; Load more tries again. The brain said: page two is down.",
    ]),
  );
  expect(screen.getByText("Asha")).toBeInTheDocument();
  const firsts = () => seen.filter((s) => s.path.endsWith("/senders/pending")).length;
  const before = firsts();
  down = false;
  await userEvent.click(screen.getByRole("button", { name: "Load more" }));
  expect(await screen.findByText("Chen")).toBeInTheDocument();
  expect(failedLines()).toEqual([]);
  expect(firsts()).toBe(before);
});

// An empty queue read again that fails still says so, above "No one is waiting".
it("says a failed refresh above an empty queue", async () => {
  let down = false;
  brain({
    ...team(["channel:read"]),
    ...queue,
    [QUEUE]: () => (down ? { status: 500, text: "the queue is down" } : { body: { items: [] } }),
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  showAt("/ui/approvals", [["/ui/approvals", Route]], false, client);
  await screen.findByText("No one is waiting");
  down = true;
  await act(() => client.refetchQueries({ queryKey: ["pending"] }));
  await waitFor(() => expect(failedLines()).not.toEqual([]));
  expect(screen.getByText("No one is waiting")).toBeInTheDocument();
  expect(failedLines()).toEqual([
    expect.stringContaining("Couldn't refresh who is waiting: what is shown may be out of date."),
  ]);
});

// No channels, read again and failing: it says so above "No channels yet".
it("says a failed refresh above no channels, under Let in", async () => {
  let down = false;
  brain({
    ...team(["channel:read"]),
    ...queue,
    "GET /teams/{id}/channels": () =>
      down ? { status: 500, text: "the brain is down" } : { body: { items: [] } },
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  showAt("/ui/approvals?show=let-in", [["/ui/approvals", Route]], false, client);
  await screen.findByText("No channels yet");
  down = true;
  await act(() => client.refetchQueries({ queryKey: ["channels"] }));
  await waitFor(() => expect(failedLines()).not.toEqual([]));
  expect(screen.getByText("No channels yet")).toBeInTheDocument();
  expect(failedLines()).toEqual([expect.stringContaining("Couldn't refresh the team's channels")]);
});

describe("the team's members, unread", () => {
  const down = { "GET /teams/{id}/members": { status: 500, text: "the directory is down" } };

  // The list says whose account each sender speaks as, so it needs no members read.
  it("still says whom each sender speaks as, under Let in", async () => {
    brain({ ...team(["channel:read"]), ...queue, ...letIn, ...down });
    at("/ui/approvals?show=let-in");
    const sales = await screen.findByRole("region", { name: "sales" });
    const bala = (await within(sales).findByText("U09XYZ")).closest("tr") as HTMLElement;
    expect(within(bala).getByText("bala@team.test")).toBeInTheDocument();
  });

  // The picker can only offer someone new: the page says why there is no one else.
  it("says why no member is offered to let a sender in as", async () => {
    brain({ ...team(["channel:read", "sender:approve"]), ...queue, ...down });
    at();
    await screen.findByText("Asha");
    await waitFor(() =>
      expect(failedLines()).toEqual([
        expect.stringContaining(
          "Couldn't read the team's members, whom a sender is let in as. The brain said: the directory is down.",
        ),
      ]),
    );
  });

  // Edit keeps whom they speak as shown, says why it can't be moved, and offers no blank choice.
  it("says in Edit why the sender can't be moved, showing whom they speak as", async () => {
    stubScroll();
    brain({ ...team(["channel:read", "sender:approve"]), ...queue, ...letIn, ...down });
    at("/ui/approvals?show=let-in");
    await userEvent.click(await screen.findByRole("button", { name: "Edit U09XYZ" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit U09XYZ on sales" });
    const choice = within(dialog).getByRole("combobox", { name: "Speaks as" });
    expect(choice).toHaveTextContent("bala@team.test");
    expect(choice).toBeDisabled();
    expect(choice).toHaveAccessibleDescription(
      "The team's members couldn't be read, so they can't be moved to someone else here.",
    );
    expect(await axeProblems()).toEqual([]);
  });
});

// Someone bound to a member since gone shows as that in Edit, never blank.
it("names in Edit whom a sender speaks as when they have left the team", async () => {
  stubScroll();
  brain({ ...team(["channel:read", "sender:approve"]), ...queue, ...letIn });
  at("/ui/approvals?show=let-in");
  await userEvent.click(await screen.findByRole("button", { name: "Edit U08OLD" }));
  const dialog = await screen.findByRole("dialog", { name: "Edit U08OLD on sales" });
  expect(within(dialog).getByRole("combobox", { name: "Speaks as" })).toHaveTextContent("gone-1");
});

// Opened while the members are still read: whom they speak as can't be
// changed yet, and the dialog says so rather than offering an empty choice.
it("says in Edit that the members are still being read", async () => {
  stubScroll();
  brain({
    ...team(["channel:read", "sender:approve"]),
    ...queue,
    ...letIn,
    "GET /teams/{id}/members": () => new Promise<never>(() => {}),
  });
  at("/ui/approvals?show=let-in");
  await userEvent.click(await screen.findByRole("button", { name: "Edit U09XYZ" }));
  const dialog = await screen.findByRole("dialog", { name: "Edit U09XYZ on sales" });
  const choice = within(dialog).getByRole("combobox", { name: "Speaks as" });
  expect(choice).toBeDisabled();
  expect(choice).toHaveAccessibleDescription(
    "The team's members are still being read; whom they speak as can be changed once they are.",
  );
});
