import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { brain, choose, pageOf, type Seen, STAMP, showAt, TEAM, team } from "@/test/brain";
import { axeProblems } from "@/test/helpers";

const { Route } = await import("@/routes/ui.people");
await pageOf(Route);

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
  setToken(null);
});

const C1 = "11111111-1111-4111-8111-111111111111";
const C2 = "22222222-2222-4222-8222-222222222222";
const C3 = "33333333-3333-4333-8333-333333333333";

const slack = { id: C1, team_id: TEAM, provider: "slack", name: "Acme Slack" };
const whatsapp = { id: C2, team_id: TEAM, provider: "whatsapp", name: "Support line" };
const dashboard = { id: C3, team_id: TEAM, provider: "dashboard", name: "Dashboard" };
const app = { id: "c-app", team_id: TEAM, provider: "device", name: "Openarity app" };

const priya = {
  user_id: "u1",
  name: "Priya",
  email: "priya@acme.example",
  role: "admin",
  channel_user: false,
  last_spoke_at: STAMP,
  accounts: [
    { channel_id: C1, channel_name: "Acme Slack", provider: "slack", sender_ref: "U0PRIYA" },
    {
      channel_id: C2,
      channel_name: "Support line",
      provider: "whatsapp",
      sender_ref: "919800000001",
    },
  ],
};
const ravi = {
  user_id: "u2",
  name: "Ravi",
  email: null,
  role: "guest",
  channel_user: true,
  last_spoke_at: null,
  accounts: [
    {
      channel_id: C2,
      channel_name: "Support line",
      provider: "whatsapp",
      sender_ref: "919800000002",
    },
  ],
};
const dana = {
  user_id: "u3",
  name: "dana@acme.example",
  email: "dana@acme.example",
  role: "member",
  channel_user: false,
  last_spoke_at: null,
  accounts: [],
};

const waiting = {
  sender_ref: "U04QK7Z",
  sender_name: "Marco",
  seen_count: 2,
  first_seen: STAMP,
  last_seen: STAMP,
  channel_id: C1,
  channel_name: "Acme Slack",
  channel_provider: "slack",
};

/** The routes the page reads; people answers by the query it was asked with. */
function routes(people: (seen: Seen) => object = () => ({ items: [priya, ravi, dana] })) {
  return {
    "GET /teams/{id}/senders/pending": { body: { items: [waiting] } },
    "GET /teams/{id}/channels": { body: { items: [slack, whatsapp, dashboard, app] } },
    "GET /teams/{id}/people": (seen: Seen) => ({ body: people(seen) }),
  };
}

const at = (search = "") => showAt(`/ui/people${search}`, [["/ui/people", Route]]);

/** The query each read of the people was sent with, in order. */
function asked(seen: Seen[]): URLSearchParams[] {
  return seen
    .filter((s) => s.method === "GET" && s.path.startsWith(`/teams/${TEAM}/people`))
    .map((s) => new URL(s.path, "http://brain.test").searchParams);
}

describe("the People page", () => {
  it("lists everyone with their role, accounts and when they last spoke", async () => {
    brain({ ...team(["channel:read", "sender:approve"]), ...routes() });
    at();
    const table = await screen.findByRole("table", { name: "The team's people" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);

    const [p, r, d] = rows as [HTMLElement, HTMLElement, HTMLElement];
    expect(within(p).getByText("Priya")).toBeInTheDocument();
    expect(within(p).getByText("priya@acme.example")).toBeInTheDocument();
    expect(within(p).getByText("admin")).toBeInTheDocument();
    // Each account opens the channel it is on.
    expect(within(p).getByRole("link", { name: /Acme Slack/ })).toHaveAttribute(
      "href",
      `/ui/channels/${C1}`,
    );
    expect(within(p).getByText("919800000001")).toBeInTheDocument();
    expect(within(p).getByRole("time")).toHaveAttribute("datetime", STAMP);

    expect(within(r).getByText("Let in from a channel")).toBeInTheDocument();
    expect(within(r).getByText("Never spoke")).toBeInTheDocument();
    // Known by email alone: the email is the name, not said twice.
    expect(within(d).getAllByText("dana@acme.example")).toHaveLength(1);
    expect(within(d).getByText("Dashboard only")).toBeInTheDocument();
  });

  it("puts who waits first, each with where they wrote and Let in for an approver", async () => {
    brain({ ...team(["channel:read", "sender:approve"]), ...routes() });
    at();
    const queue = await screen.findByRole("table", { name: "Waiting on the team's channels" });
    expect(within(queue).getByText("Marco")).toBeInTheDocument();
    expect(within(queue).getByRole("link", { name: "Acme Slack" })).toHaveAttribute(
      "href",
      `/ui/channels/${C1}`,
    );
    expect(within(queue).getByRole("link", { name: "Let in" })).toHaveAttribute(
      "href",
      "/ui/approvals",
    );
  });

  it("offers no Let in to someone who may read the queue but not approve", async () => {
    brain({ ...team(["channel:read"]), ...routes() });
    at();
    const queue = await screen.findByRole("table", { name: "Waiting on the team's channels" });
    expect(within(queue).queryByRole("link", { name: "Let in" })).toBeNull();
  });

  it("is not read, and says what it takes, without channel:read", async () => {
    const seen = brain({ ...team([]), ...routes() });
    at();
    expect(await screen.findByText(/channel:read/)).toBeInTheDocument();
    expect(seen.some((s) => s.path.includes("/people") || s.path.includes("/senders"))).toBe(false);
  });

  it("narrows to how someone came in, in the address and the request", async () => {
    const seen = brain({ ...team(["channel:read"]), ...routes() });
    const router = at();
    await screen.findByRole("table", { name: "The team's people" });

    await userEvent.click(screen.getByRole("button", { name: "From a channel" }));
    await waitFor(() => expect(router.state.location.search).toEqual({ kind: "channel" }));
    await waitFor(() => expect(asked(seen).at(-1)?.get("kind")).toBe("channel"));
    expect(screen.getByRole("button", { name: "From a channel" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );

    await userEvent.click(screen.getByRole("button", { name: "Everyone" }));
    await waitFor(() => expect(router.state.location.search).toEqual({}));
  });

  it("narrows to a channel the team has, leaving out the dashboard's", async () => {
    const seen = brain({ ...team(["channel:read"]), ...routes() });
    const router = at();
    await screen.findByRole("table", { name: "The team's people" });

    const trigger = screen.getByRole("combobox", { name: "Channel" });
    trigger.focus();
    await userEvent.keyboard("{ArrowDown}");
    const options = (await screen.findAllByRole("option")).map((o) => o.textContent);
    expect(options).toEqual(["Any channel", "Acme Slack", "Support line"]);
    await userEvent.keyboard("{Escape}");

    await choose(trigger, "Support line");
    await waitFor(() => expect(router.state.location.search).toEqual({ channel: C2 }));
    await waitFor(() => expect(asked(seen).at(-1)?.get("channel")).toBe(C2));
  });

  // The brain is asked once typing rests, not once a letter.
  it("searches by name or email once typing rests", async () => {
    const seen = brain({ ...team(["channel:read"]), ...routes() });
    const router = at();
    await screen.findByRole("table", { name: "The team's people" });

    await userEvent.type(screen.getByRole("searchbox", { name: /search people/i }), "  pri");
    await waitFor(() => expect(router.state.location.search).toEqual({ q: "pri" }));
    await waitFor(() => expect(asked(seen).at(-1)?.get("q")).toBe("pri"));
    expect(asked(seen).filter((q) => q.has("q"))).toHaveLength(1);
  });

  it("opens with the filters a link carries, and the box shows its search", async () => {
    const seen = brain({ ...team(["channel:read"]), ...routes() });
    at(`?q=ravi&kind=channel&channel=${C2}`);
    await screen.findByRole("table", { name: "The team's people" });
    const q = asked(seen)[0];
    expect([q?.get("q"), q?.get("kind"), q?.get("channel")]).toEqual(["ravi", "channel", C2]);
    expect(screen.getByRole("searchbox", { name: /search people/i })).toHaveValue("ravi");
  });

  it("says nobody matches a filter, and shows everyone again", async () => {
    brain({
      ...team(["channel:read"]),
      ...routes((s) => (s.path.includes("q=") ? { items: [] } : { items: [priya, ravi, dana] })),
    });
    const router = at("?q=zzz");
    expect(await screen.findByText("Nobody matches")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Show everyone" }));
    await waitFor(() => expect(router.state.location.search).toEqual({}));
    expect(await screen.findByRole("table", { name: "The team's people" })).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: /search people/i })).toHaveValue("");
  });

  it("reads the next page from the cursor", async () => {
    const seen = brain({
      ...team(["channel:read"]),
      ...routes((s) =>
        s.path.includes("cursor=")
          ? { items: [dana] }
          : { items: [priya, ravi], next_cursor: "n2" },
      ),
    });
    at();
    await screen.findByRole("table", { name: "The team's people" });
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("Dashboard only")).toBeInTheDocument();
    expect(asked(seen).at(-1)?.get("cursor")).toBe("n2");
  });

  it("says why the people could not be read, and reads them again on request", async () => {
    let fail = true;
    brain({
      ...team(["channel:read"]),
      ...routes(),
      "GET /teams/{id}/people": () =>
        fail ? { status: 500, text: "the store is down" } : { body: { items: [priya] } },
    });
    at();
    const why = (await screen.findByText(/Couldn't load the team's people/)).closest(
      "[role=status]",
    ) as HTMLElement;
    expect(why).toHaveTextContent("the store is down");
    fail = false;
    await userEvent.click(within(why).getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("table", { name: "The team's people" })).toBeInTheDocument();
  });

  it("follows the address back, the box with it", async () => {
    brain({ ...team(["channel:read"]), ...routes() });
    const router = at("?q=ravi");
    await screen.findByRole("table", { name: "The team's people" });
    await router.navigate({ to: "/ui/people", search: { q: "pri" } });
    await waitFor(() =>
      expect(screen.getByRole("searchbox", { name: /search people/i })).toHaveValue("pri"),
    );
    router.history.back();
    await waitFor(() =>
      expect(screen.getByRole("searchbox", { name: /search people/i })).toHaveValue("ravi"),
    );
  });

  it("keeps a pasted search within what the brain takes, never cutting a character", async () => {
    brain({ ...team(["channel:read"]), ...routes() });
    at();
    await screen.findByRole("table", { name: "The team's people" });
    const box = screen.getByRole("searchbox", { name: /search people/i });
    box.focus();
    // 67 three-byte characters are 201 bytes: the brain takes 200, so 66 stay.
    await userEvent.paste("界".repeat(67));
    expect(box).toHaveValue("界".repeat(66));
  });

  it("cuts a linked search to what the brain takes, rather than failing", async () => {
    const seen = brain({ ...team(["channel:read"]), ...routes() });
    at(`?q=${encodeURIComponent("界".repeat(67))}`);
    await screen.findByRole("table", { name: "The team's people" });
    expect(asked(seen)[0]?.get("q")).toBe("界".repeat(66));
  });

  it("says when each last spoke there, once narrowed to a channel", async () => {
    brain({ ...team(["channel:read"]), ...routes() });
    at(`?channel=${C2}`);
    const table = await screen.findByRole("table", { name: "The team's people" });
    expect(
      within(table).getByRole("columnheader", { name: "Last spoke here" }),
    ).toBeInTheDocument();
    // On a phone each cell carries its column's name: the same words.
    expect(table.querySelectorAll("[data-label='Last spoke here']").length).toBeGreaterThan(0);
  });

  it("dims the last filter's rows and holds Load more until the new ones arrive", async () => {
    let answer: (r: { body: object }) => void = () => {};
    brain({
      ...team(["channel:read"]),
      ...routes(),
      "GET /teams/{id}/people": (s: Seen) =>
        s.path.includes("kind=")
          ? new Promise((r) => {
              answer = r;
            })
          : { body: { items: [priya, ravi], next_cursor: "n2" } },
    });
    at();
    await screen.findByRole("table", { name: "The team's people" });
    await userEvent.click(screen.getByRole("button", { name: "From a channel" }));

    const held = await waitFor(() => {
      const busy = document.querySelector("[aria-busy=true]");
      expect(busy).not.toBeNull();
      return busy as HTMLElement;
    });
    // The rows dim; Load more is outside them, so it is not dimmed twice.
    const rows = held.querySelector("[data-slot=people-rows]") as HTMLElement;
    expect(rows).toHaveClass("opacity-60");
    expect(rows).not.toContainElement(within(held).getByRole("button", { name: "Load more" }));
    expect(within(held).getByRole("button", { name: "Load more" })).toBeDisabled();

    answer({ body: { items: [ravi] } });
    await waitFor(() => expect(document.querySelector("[aria-busy=true]")).toBeNull());
  });

  it("has nothing axe finds wrong", async () => {
    brain({ ...team(["channel:read", "sender:approve"]), ...routes() });
    at();
    await screen.findByRole("table", { name: "The team's people" });
    await screen.findByRole("table", { name: "Waiting on the team's channels" });
    expect(await axeProblems()).toEqual([]);
  });
});
