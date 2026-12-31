import { QueryClient } from "@tanstack/react-query";
import { createRoute } from "@tanstack/react-router";
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { setToken } from "@/api/token";
import type { Schedule, ScheduleSettings } from "@/api/types";
import { TriggerStrip } from "@/components/trigger-strip";
import { brain, ME, pageOf, type Seen, STAMP, showAt, signedIn, TEAM } from "@/test/brain";
import { stubScroll } from "@/test/helpers";

const toasts = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast: toasts, Toaster: () => null }));

const { Route: ListRoute } = await import("@/routes/ui.schedules.index");
const { Route: NewsRoute } = await import("@/routes/ui.schedules.news");
const { Route: NewRoute } = await import("@/routes/ui.schedules.new");
const { Route: DetailRoute } = await import("@/routes/ui.schedules.$scheduleId");
const { Route: SettingsRoute } = await import("@/routes/ui.settings.schedules");
await Promise.all([
  pageOf(ListRoute),
  pageOf(NewRoute),
  pageOf(DetailRoute),
  pageOf(SettingsRoute),
]);

afterEach(() => {
  vi.unstubAllGlobals();
  toasts.success.mockClear();
  toasts.error.mockClear();
  window.sessionStorage.clear();
  setToken(null);
});

const ALL = ["schedule:read", "schedule:write"];
const MANAGER = [...ALL, "schedule:manage", "run:write"];

function schedule(over: Partial<Schedule> = {}): Schedule {
  return {
    id: "s1",
    name: "standup",
    objective: "Summarise yesterday.",
    when: { kind: "cron", cron: "0 9 * * 1-5" },
    timezone: "UTC",
    agent_id: "a-scout",
    agent_name: "scout",
    target: { kind: "own" },
    session_id: "sess-1",
    status: "active",
    next_fire_at: "2026-12-01T09:00:00Z",
    upcoming: ["2026-12-01T09:00:00Z", "2026-12-02T09:00:00Z", "2026-12-03T09:00:00Z"],
    created_by: ME,
    created_at: STAMP,
    updated_at: STAMP,
    ...over,
  };
}

const EMPTY_NEWS = { body: { items: [], count: 0, more: false } };

function at(path: string, client?: QueryClient) {
  return showAt(
    path,
    [
      ["/ui/schedules/", ListRoute],
      ["/ui/schedules/news", NewsRoute],
      ["/ui/schedules/new", NewRoute],
      ["/ui/schedules/$scheduleId", DetailRoute],
      ["/ui/settings/schedules", SettingsRoute],
    ],
    false,
    client,
  );
}

function bodyOf(seen: Seen[], method: string, path: string): unknown {
  const s = seen.find((x) => x.method === method && x.path.split("?")[0] === path);
  return s ? JSON.parse(String(s.body)) : undefined;
}

describe("the schedules list", () => {
  it("lists the reader's own, each in words, and offers New", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/scheduled/news": EMPTY_NEWS,
      "GET /teams/{id}/schedules": {
        body: {
          items: [
            schedule(),
            schedule({ id: "s2", name: "digest", status: "proposed", next_fire_at: undefined }),
            schedule({ id: "s3", name: "left", status: "paused", agent_id: undefined }),
          ],
        },
      },
    });
    at("/ui/schedules");

    const list = await screen.findByRole("region", { name: "Your schedules" });
    expect(await within(list).findAllByText("weekdays at 09:00")).toHaveLength(3);
    expect(within(list).getByRole("link", { name: /needs an agent/ })).toHaveTextContent(/^left/);
    expect(within(list).getByText("once confirmed")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "New schedule" })).toHaveAttribute(
      "href",
      "/ui/schedules/new",
    );
    // The tab's list is its panel.
    expect(screen.getByRole("tabpanel", { name: "Schedules" })).toContainElement(list);
    // Its own, not everyone's.
    expect(
      seen.find((s) => s.path.startsWith("/teams/") && s.path.includes("/schedules?"))?.path,
    ).not.toContain("all=true");
  });

  it("says what it takes to read, and what it takes to make one", async () => {
    brain({ ...signedIn([]), "GET /teams/{id}/scheduled/news": EMPTY_NEWS });
    at("/ui/schedules");
    expect(await screen.findByText(/schedule:read/)).toBeInTheDocument();

    brain({
      ...signedIn(["schedule:read"]),
      "GET /teams/{id}/scheduled/news": EMPTY_NEWS,
      "GET /teams/{id}/schedules": { body: { items: [] } },
    });
    at("/ui/schedules");
    const make = await screen.findByRole("button", { name: /New schedule · needs schedule:write/ });
    expect(make).toBeDisabled();
  });

  it("offers everyone's only to a reader who manages them", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/scheduled/news": EMPTY_NEWS,
      "GET /teams/{id}/schedules": { body: { items: [] } },
    });
    at("/ui/schedules?view=all");
    await screen.findByRole("region", { name: "Your schedules" });
    expect(screen.queryByRole("tab", { name: "Everyone's" })).not.toBeInTheDocument();
  });
});

describe("the news", () => {
  it("names each thing that happened, and marks one seen as it is opened", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/scheduled/news": {
        body: {
          items: [
            {
              schedule_id: "s1",
              name: "standup",
              session_id: "sess-1",
              fired_at: STAMP,
              outcome: "skipped_busy",
            },
            {
              watcher_id: "w1",
              name: "prices",
              session_id: "sess-2",
              fired_at: STAMP,
              outcome: "error",
            },
          ],
          count: 2,
          more: false,
        },
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    const router = at("/ui/schedules/news");
    const news = await screen.findByRole("list", { name: "News" });
    expect(within(news).getByText(/Skipped: its conversation was busy/)).toBeInTheDocument();
    expect(within(news).getByText(/Could not read it/)).toBeInTheDocument();

    const open = within(news).getAllByRole("link", { name: "Open" })[1] as HTMLElement;
    expect(open).toHaveAttribute("href", "/ui/sessions/sess-2");
    await userEvent.click(open);
    await waitFor(() =>
      expect(bodyOf(seen, "POST", `/teams/${TEAM}/scheduled/news/seen`)).toEqual({
        watcher_id: "w1",
      }),
    );
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/sess-2"));
  });

  it("opens the conversation even when marking it seen fails, and says so", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/scheduled/news": {
        body: {
          items: [
            {
              schedule_id: "s1",
              name: "standup",
              session_id: "sess-1",
              fired_at: STAMP,
              outcome: "failed",
            },
          ],
          count: 1,
          more: false,
        },
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 500, body: { error: "the brain is down" } },
    });
    const router = at("/ui/schedules/news");
    await userEvent.click(await screen.findByRole("link", { name: "Open" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/sess-1"));
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith(expect.stringMatching(/Could not mark it seen/)),
    );
  });
});

const SCOUT = { id: "a-scout", name: "scout" };
const LEDGER = { id: "a-ledger", name: "ledger" };

const choose = async (name: string) => {
  await userEvent.click(await screen.findByRole("button", { name: /^Agent / }));
  await userEvent.click(await screen.findByRole("option", { name }));
};

describe("making a schedule", () => {
  function maker(more: Parameters<typeof brain>[0] = {}) {
    return brain({
      ...signedIn(ALL),
      "GET /teams/{id}/schedule-settings": {
        body: {
          agents_may_schedule: true,
          timezone: "Asia/Kolkata",
          schedule_min_interval_minutes: 60,
          schedules_per_member: 5,
          schedules_per_team: 20,
          fires_per_hour: 20,
        },
      },
      "POST /teams/{id}/schedules/preview": {
        body: {
          timezone: "Asia/Kolkata",
          upcoming: ["2026-12-01T03:30:00Z", "2026-12-02T03:30:00Z"],
        },
      },
      "GET /teams/{id}/agents": { body: { items: [SCOUT, LEDGER] } },
      ...more,
    });
  }

  // The schedule's one agent is searched as "agent", not the plural every
  // other picker of agents reads as.
  it("names its agent search for one agent, none chosen for the reader", async () => {
    maker();
    at("/ui/schedules/new");
    await userEvent.click(await screen.findByRole("button", { name: /^Agent Choose an agent$/ }));
    expect(await screen.findByRole("combobox", { name: "Search agent" })).toBeInTheDocument();
    expect(screen.getByRole("listbox", { name: "Agent" })).toBeInTheDocument();
  });

  it("shows the next times as the rule is read, in the team's zone", async () => {
    const seen = maker();
    at("/ui/schedules/new");
    expect(await screen.findByLabelText("Time zone")).toHaveValue("Asia/Kolkata");
    await screen.findByText(/Next/);
    const asked = bodyOf(seen, "POST", `/teams/${TEAM}/schedules/preview`);
    expect(asked).toEqual({
      when: { kind: "cron", cron: "0 9 * * 1-5" },
      timezone: "Asia/Kolkata",
    });
  });

  it("asks nothing of a rule that is not one yet, and says what is missing", async () => {
    const seen = maker();
    at("/ui/schedules/new");
    await screen.findByText(/Next/);
    vi.useFakeTimers({ shouldAdvanceTime: true });
    onTestFinished(() => void vi.useRealTimers());
    const before = seen.filter((x) => x.path.endsWith("/preview")).length;
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await user.clear(screen.getByLabelText("Cron rule"));
    expect(await screen.findByText("Write a cron rule, or pick one.")).toBeInTheDocument();
    // Past the pause a rule waits before it is asked about.
    await act(() => vi.advanceTimersByTimeAsync(1_000));
    expect(seen.filter((x) => x.path.endsWith("/preview"))).toHaveLength(before);
  });

  it("says the brain's reason for a rule it cannot read, and does not stop Create", async () => {
    maker({
      "POST /teams/{id}/schedules/preview": {
        status: 400,
        body: { error: "a cron rule has five fields" },
      },
    });
    at("/ui/schedules/new");
    expect(await screen.findByText(/five fields/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Make schedule" })).toBeEnabled();
  });

  it("sends what the form says, and lands on the new schedule", async () => {
    const seen = maker({
      "POST /teams/{id}/schedules": { status: 201, body: schedule({ id: "s9" }) },
      "GET /teams/{id}/schedules/{sid}": { body: schedule({ id: "s9" }) },
      "GET /teams/{id}/schedules/{sid}/fires": { body: { items: [] } },
    });
    const router = at("/ui/schedules/new");
    await userEvent.type(await screen.findByLabelText("Name"), "standup");
    await userEvent.type(screen.getByLabelText("What each run does"), "Summarise yesterday.");
    await choose("scout");
    await userEvent.click(screen.getByRole("button", { name: "Make schedule" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/schedules/s9"));
    expect(bodyOf(seen, "POST", `/teams/${TEAM}/schedules`)).toEqual({
      name: "standup",
      objective: "Summarise yesterday.",
      when: { kind: "cron", cron: "0 9 * * 1-5" },
      timezone: "Asia/Kolkata",
      agent_id: "a-scout",
    });
  });

  // The field can be out of sight on a long form: the bar says it too, and
  // the focus goes to the field. Choosing one answers both.
  it("needs an agent: says so on the field and beside the button, and puts the focus there", async () => {
    const seen = maker();
    at("/ui/schedules/new");
    await userEvent.type(await screen.findByLabelText("Name"), "standup");
    await userEvent.type(screen.getByLabelText("What each run does"), "Summarise yesterday.");
    const place = screen.getByRole("button", { name: /^Where it answers/ });
    expect(place).toBeDisabled();
    expect(place).toHaveAccessibleDescription(/^Choose the agent first/);

    await userEvent.click(screen.getByRole("button", { name: "Make schedule" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Choose the agent that runs it.");
    const field = screen.getByRole("button", { name: /^Agent / });
    expect(field).toHaveFocus();
    expect(field).toHaveAccessibleDescription("Choose the agent that runs it.");
    expect(seen.some((x) => x.method === "POST" && x.path.endsWith("/schedules"))).toBe(false);

    await choose("scout");
    expect(screen.queryByText("Choose the agent that runs it.")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Agent scout$/ })).toHaveAccessibleDescription(
      "It runs as you, with this agent's tools, and answers as its bot.",
    );
    expect(screen.getByRole("button", { name: /^Where it answers/ })).toBeEnabled();
  });

  it("starts with the team's agent chosen only when it has no other", async () => {
    maker({ "GET /teams/{id}/agents": { body: { items: [SCOUT] } } });
    at("/ui/schedules/new");
    expect(await screen.findByRole("button", { name: /^Agent scout$/ })).toBeInTheDocument();
  });

  it("says a team with no agents needs one first, with the way to make it", async () => {
    maker({ "GET /teams/{id}/agents": { body: { items: [] } } });
    at("/ui/schedules/new");
    expect(await screen.findByText(/A schedule needs an agent to run it\./)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Create an agent/ })).toHaveAttribute(
      "href",
      "/ui/agents/new",
    );
    expect(screen.queryByRole("button", { name: /^Agent / })).not.toBeInTheDocument();
  });

  it("refuses an empty form beside the button, and sends nothing", async () => {
    const seen = maker();
    at("/ui/schedules/new");
    await userEvent.click(await screen.findByRole("button", { name: "Make schedule" }));
    expect(await screen.findByText("Name it.")).toBeInTheDocument();
    expect(seen.some((s) => s.method === "POST" && s.path.endsWith("/schedules"))).toBe(false);
  });

  it("says when the team's zone could not be read, and starts in the reader's", async () => {
    maker({ "GET /teams/{id}/schedule-settings": { status: 500, body: { error: "down" } } });
    at("/ui/schedules/new");
    expect(await screen.findByText(/time zone could not be read/)).toBeInTheDocument();
    expect(screen.getByLabelText("Time zone")).toHaveValue(
      Intl.DateTimeFormat().resolvedOptions().timeZone,
    );
  });

  it("lists where it may answer, with why a place cannot be picked", async () => {
    stubScroll();
    const seen = maker({
      "GET /teams/{id}/schedule-targets": {
        body: {
          items: [
            {
              kind: "channel",
              label: "#releases",
              detail: "Public · 14 members",
              channel: { id: "c1", name: "acme", provider: "slack" },
              available: true,
              target: { kind: "channel", channel_id: "c1", ref: "C01" },
            },
            {
              kind: "channel",
              label: "#ops",
              detail: "Public",
              channel: { id: "c1", name: "acme", provider: "slack" },
              available: false,
              reason: "not_in_channel",
              target: { kind: "channel", channel_id: "c1", ref: "C02" },
            },
          ],
          problems: [{ channel_id: "c2", provider: "slack", message: "missing scope groups:read" }],
        },
      },
      "POST /teams/{id}/schedules": { status: 201, body: schedule({ id: "s9" }) },
    });
    at("/ui/schedules/new");
    await choose("scout");
    await userEvent.click(await screen.findByRole("button", { name: /Where it answers/ }));
    const list = await screen.findByRole("listbox", { name: "Places" });
    const ops = await within(list).findByRole("option", { name: /#ops/ });
    expect(ops).toHaveAttribute("aria-disabled", "true");
    expect(within(ops).getByText(/scout's bot is not in it/)).toBeInTheDocument();
    expect(screen.getByText(/missing scope groups:read/)).toBeInTheDocument();

    await userEvent.click(ops);
    expect(list).toBeInTheDocument();
    await userEvent.click(within(list).getByRole("option", { name: /#releases/ }));
    expect(screen.getByRole("button", { name: /Where it answers #releases/ })).toBeInTheDocument();

    await userEvent.type(screen.getByLabelText("Name"), "x");
    await userEvent.type(screen.getByLabelText("What each run does"), "y");
    await userEvent.click(screen.getByRole("button", { name: "Make schedule" }));
    await waitFor(() =>
      expect(bodyOf(seen, "POST", `/teams/${TEAM}/schedules`)).toMatchObject({
        target: { kind: "channel", channel_id: "c1", ref: "C01" },
      }),
    );
  });

  describe("for the agent that is to answer", () => {
    const place = (label: string, ref: string, reason?: string) => ({
      kind: "channel",
      label,
      detail: "Public",
      channel: { id: "c1", name: "Acme Slack", provider: "slack" },
      available: !reason,
      ...(reason ? { reason } : {}),
      target: { kind: "channel", channel_id: "c1", ref },
    });

    /** scout can answer in #releases; ledger's list is what the test gives. */
    function twoAgents(ledger: { items: unknown[]; next_cursor?: string; problems?: unknown[] }) {
      stubScroll();
      return maker({
        "GET /teams/{id}/schedule-targets": (s) => ({
          body: {
            problems: [],
            ...(s.path.includes("agent_id=a-ledger")
              ? ledger
              : {
                  items: [
                    place("#releases", "C01"),
                    place("#ops", "C02", "not_in_channel"),
                    place("#desk", "C03", "agent_no_bot"),
                    place("#night", "C04", "agent_not_in_chat"),
                    place("Someone's", "C05", "agent_not_in_direct"),
                  ],
                }),
          },
        }),
        "POST /teams/{id}/schedules": { status: 201, body: schedule({ id: "s9" }) },
      });
    }

    const answers = (name: RegExp) => screen.findByRole("button", { name });

    async function scoutInReleases() {
      at("/ui/schedules/new");
      await choose("scout");
      await userEvent.click(await answers(/^Where it answers/));
      const list = await screen.findByRole("listbox", { name: "Places" });
      await within(list).findByRole("option", { name: /#releases/ });
      return list;
    }

    it("lists where that one can, and says what its bot lacks elsewhere", async () => {
      const seen = twoAgents({ items: [] });
      const list = await scoutInReleases();
      expect(
        within(list).getByText("scout's bot is not in it: invite it first"),
      ).toBeInTheDocument();
      expect(
        within(list).getByText("scout has no bot on Acme Slack: give it one there first"),
      ).toBeInTheDocument();
      expect(
        within(list).getByText(
          "scout's bot is not known to be in it: invite it and mention it there once",
        ),
      ).toBeInTheDocument();
      expect(
        within(list).getByText(
          "These direct messages are with another bot: message scout's bot and choose those instead",
        ),
      ).toBeInTheDocument();
      expect(screen.getByText(/scout's bot posts the answer/)).toBeInTheDocument();
      const asked = seen.filter((s) => s.path.includes("/schedule-targets"));
      expect(asked.length).toBeGreaterThan(0);
      expect(asked.every((s) => s.path.includes("agent_id=a-scout"))).toBe(true);
    });

    it("goes back to its own conversation when another agent cannot answer there", async () => {
      const seen = twoAgents({ items: [place("#releases", "C01", "agent_no_bot")] });
      const list = await scoutInReleases();
      await userEvent.click(within(list).getByRole("option", { name: /#releases/ }));
      // The region is there, empty, before it says anything: one that appears
      // with its words may not be read out.
      const said = screen
        .getAllByRole("status")
        .find((s) => s.nextSibling?.textContent?.startsWith("Its own"));
      expect(said).toBeEmptyDOMElement();
      await choose("ledger");
      await waitFor(() =>
        expect(said).toHaveTextContent(
          /^It no longer answers in #releases\. ledger has no bot on Acme Slack: give it one there first\. It answers in its own/,
        ),
      );
      expect(await answers(/^Where it answers Its own conversation$/)).toBeInTheDocument();

      await userEvent.type(screen.getByLabelText("Name"), "x");
      await userEvent.type(screen.getByLabelText("What each run does"), "y");
      await userEvent.click(screen.getByRole("button", { name: "Make schedule" }));
      await waitFor(() =>
        expect(bodyOf(seen, "POST", `/teams/${TEAM}/schedules`)).toMatchObject({
          agent_id: "a-ledger",
        }),
      );
      expect(bodyOf(seen, "POST", `/teams/${TEAM}/schedules`)).not.toHaveProperty("target");
    });

    it("says it cannot where the place is not one of the other agent's at all", async () => {
      twoAgents({ items: [] });
      const list = await scoutInReleases();
      await userEvent.click(within(list).getByRole("option", { name: /#releases/ }));
      await choose("ledger");
      expect(await screen.findByText(/^ledger cannot answer in #releases\./)).toBeInTheDocument();
      // The line is of ledger: it goes once another is chosen.
      await choose("scout");
      expect(screen.queryByText(/^ledger cannot answer/)).not.toBeInTheDocument();
    });

    it.each([
      ["can answer there", { items: [place("#releases", "C01")] }],
      ["may, further down a list not all read", { items: [], next_cursor: "more" }],
      [
        "may, on a channel that could not be listed just now",
        { items: [], problems: [{ channel_id: "c1", provider: "slack", message: "try again" }] },
      ],
    ])("keeps the place when the other agent %s", async (_, ledger) => {
      const seen = twoAgents(ledger);
      const list = await scoutInReleases();
      await userEvent.click(within(list).getByRole("option", { name: /#releases/ }));
      await choose("ledger");
      await waitFor(() =>
        expect(seen.some((s) => s.path.includes("agent_id=a-ledger"))).toBe(true),
      );
      expect(await screen.findByText(/ledger's bot posts the answer/)).toBeInTheDocument();
      expect(await answers(/^Where it answers #releases$/)).toBeInTheDocument();
    });
  });
});

describe("a schedule's page", () => {
  function page(s: Schedule, actions = ALL, more: Parameters<typeof brain>[0] = {}) {
    return brain({
      ...signedIn(actions),
      "GET /teams/{id}/schedules/{sid}/fires": {
        body: {
          items: [
            {
              scheduled_for: "2026-11-28T09:00:00Z",
              fired_at: "2026-11-28T09:07:00Z",
              outcome: "answered",
              run_id: "r1",
            },
            {
              scheduled_for: "2026-11-27T09:00:00Z",
              fired_at: "2026-11-27T09:00:00Z",
              outcome: "skipped_busy",
            },
          ],
        },
      },
      "GET /teams/{id}/schedules/{sid}": { body: s },
      ...more,
    });
  }

  it("opens on what is next, and lists each fire with what it did", async () => {
    page(schedule());
    at("/ui/schedules/s1");
    expect(await screen.findByText(/^Next fires Tue 1 Dec/)).toBeInTheDocument();
    expect(await screen.findByText(/Answered, 7 min after it was due/)).toBeInTheDocument();
    expect(screen.getByText("Skipped: its conversation was busy")).toBeInTheDocument();
    await screen.findByRole("button", { name: "Run now" });
    for (const name of ["Run now", "Pause", "Edit", "Delete"]) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument();
    }
    expect(screen.queryByRole("button", { name: "Confirm" })).not.toBeInTheDocument();
  });

  it("leaves one on a device to that device, and says so of a time that passed", async () => {
    const fire = { scheduled_for: "2026-11-28T09:00:00Z", fired_at: "2026-11-29T09:00:00Z" };
    page(
      schedule({ target: { kind: "device", label: "Dana's laptop", device_id: "d1" } as never }),
      ALL,
      {
        "GET /teams/{id}/schedules/{sid}/fires": {
          body: {
            items: [
              { ...fire, outcome: "missed" },
              { ...fire, scheduled_for: "2026-11-27T09:00:00Z", outcome: "skipped_person" },
            ],
          },
        },
      },
    );
    at("/ui/schedules/s1");
    expect(await screen.findByText("Missed: its device was asleep or off")).toBeInTheDocument();
    expect(screen.getByText("Skipped: not wanted that time")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run now" })).not.toBeInTheDocument();
  });

  it("says the chat was busy in the list as on its page", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/scheduled/news": EMPTY_NEWS,
      "GET /teams/{id}/schedules": {
        body: {
          items: [
            schedule({ target: { kind: "chat", label: "ops" }, last_outcome: "skipped_busy" }),
          ],
        },
      },
    });
    at("/ui/schedules");
    expect(await screen.findByText("ops · last skipped: the chat stayed busy")).toBeInTheDocument();
  });

  it("answers in a chat: opens the chat, and says the chat was what was busy", async () => {
    page(schedule({ target: { kind: "chat", label: "platform-ops" } }));
    at("/ui/schedules/s1");
    expect(await screen.findByRole("link", { name: "Open the chat" })).toHaveAttribute(
      "href",
      "/ui/sessions/sess-1",
    );
    expect(await screen.findByText("Skipped: the chat stayed busy")).toBeInTheDocument();
    expect(screen.queryByText("Earlier runs")).not.toBeInTheDocument();
  });

  // A channel's top level may have no conversation to share: it is not called a chat.
  it("keeps to its conversation for a channel, and links the runs that stayed behind", async () => {
    page(
      schedule({
        target: { kind: "channel", label: "#ops" },
        earlier_session_id: "sess-own",
      }),
    );
    at("/ui/schedules/s1");
    expect(await screen.findByRole("link", { name: "Open its conversation" })).toHaveAttribute(
      "href",
      "/ui/sessions/sess-1",
    );
    expect(screen.getByRole("link", { name: "Open them" })).toHaveAttribute(
      "href",
      "/ui/sessions/sess-own",
    );
    expect(await screen.findByText("Skipped: its conversation was busy")).toBeInTheDocument();
  });

  // On some platforms a channel's top level is a chat, and a chat that closed is
  // one no longer: the conversation its runs are in says which.
  it.each([
    ["a channel with a chat of its own", "channel", {}, "Open the chat"],
    ["a channel without", "channel", { schedule_id: "s1" }, "Open its conversation"],
    ["a chat that was closed", "chat", { schedule_id: "s1" }, "Open its conversation"],
  ] as const)("reads where its runs are: %s", async (_, kind, own, says) => {
    page(schedule({ target: { kind, label: "ops" } }), ALL, {
      "GET /teams/{id}/sessions/{sid}": { body: { id: "sess-1", kind: "group", ...own } },
    });
    at("/ui/schedules/s1");
    expect(await screen.findByRole("link", { name: says })).toBeInTheDocument();
    expect(
      await screen.findByText(
        says === "Open the chat"
          ? "Skipped: the chat stayed busy"
          : "Skipped: its conversation was busy",
      ),
    ).toBeInTheDocument();
  });

  // Said from the time itself, not one already rounded, so oa says the same.
  it("says a run was late from two whole minutes", async () => {
    const fired = (at: string) => ({
      scheduled_for: "2026-11-27T09:00:00Z",
      fired_at: at,
      outcome: "answered",
      run_id: at,
    });
    page(schedule(), ALL, {
      "GET /teams/{id}/schedules/{sid}/fires": {
        body: { items: [fired("2026-11-27T09:02:00Z"), fired("2026-11-27T09:01:59Z")] },
      },
    });
    at("/ui/schedules/s1");
    expect(await screen.findByText("Answered, 2 min after it was due")).toBeInTheDocument();
    expect(screen.getByText("Answered")).toBeInTheDocument();
  });

  it("says how late only of a fire that ran", async () => {
    page(schedule(), ALL, {
      "GET /teams/{id}/schedules/{sid}/fires": {
        body: {
          items: [
            {
              scheduled_for: "2026-11-27T09:00:00Z",
              fired_at: "2026-11-27T09:09:00Z",
              outcome: "skipped_busy",
            },
          ],
        },
      },
    });
    at("/ui/schedules/s1");
    expect(await screen.findByText("Skipped: its conversation was busy")).toBeInTheDocument();
    expect(screen.queryByText(/after it was due/)).not.toBeInTheDocument();
  });

  describe("what needs you", () => {
    const FIRED = "2026-11-27T09:00:00Z";
    const item = (over: Record<string, unknown>) => ({
      name: "standup",
      schedule_id: "s1",
      session_id: "sess-1",
      outcome: "failed",
      fired_at: FIRED,
      ...over,
    });
    const news = (
      items: unknown[],
      more = false,
      fires: Parameters<typeof brain>[0][string] = {
        body: { items: [{ scheduled_for: FIRED, fired_at: FIRED, outcome: "failed" }] },
      },
    ) => {
      const SEEN = "POST /teams/{id}/scheduled/news/seen";
      const seen = page(schedule(), ALL, {
        "GET /teams/{id}/schedules/{sid}/fires": fires,
        // Not at once, as over a network: a read under way is seen as one.
        "GET /teams/{id}/scheduled/news": async () => {
          await new Promise((r) => setTimeout(r, 5));
          return { body: { items, count: items.length, more } };
        },
        [SEEN]: { status: 204 },
      });
      return {
        read: () => seen.some((s) => s.path.endsWith("/scheduled/news")),
        marks: () => seen.filter((s) => s.path.endsWith("/news/seen")).map((s) => String(s.body)),
      };
    };

    it("is seen once its page is open, this one's alone and once", async () => {
      const { marks } = news([item({}), item({ schedule_id: "s2" })]);
      at("/ui/schedules/s1");
      await waitFor(() => expect(marks()).toEqual([JSON.stringify({ schedule_id: "s1" })]));
      // The brain still lists it: read again, and not marked again.
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(marks()).toHaveLength(1);
    });

    // Seen is marked for all of one's news at once, and an answer is read elsewhere.
    it.each([
      ["an answer is among them", [item({}), item({ outcome: "answered" })], false],
      ["the news goes on past what was read", [item({})], true],
      ["none of it is this one's", [item({ schedule_id: "s2" })], false],
      ["the page does not list it", [item({ fired_at: "2026-11-01T09:00:00Z" })], false],
    ])("is left when %s", async (_, items, more) => {
      const { read, marks } = news(items, more);
      at("/ui/schedules/s1");
      await screen.findByText(/^Next fires/);
      await waitFor(() => expect(read()).toBe(true));
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(marks()).toEqual([]);
    });

    it("is left when its fires could not be read", async () => {
      const { marks } = news([item({})], false, { status: 500, body: { error: "no" } });
      at("/ui/schedules/s1");
      await screen.findByText(/its fires/);
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(marks()).toEqual([]);
    });

    // The badge read the news a moment ago; an answer has come since.
    it("is decided on news read since the page opened", async () => {
      const { read, marks } = news([item({}), item({ outcome: "answered" })]);
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      client.setQueryData(["scheduled-news", TEAM], { items: [item({})], count: 1, more: false });
      at("/ui/schedules/s1", client);
      await screen.findByText("Failed");
      await waitFor(() => expect(read()).toBe(true));
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(marks()).toEqual([]);
    });
  });

  it("offers Confirm on a proposal, and nothing that runs it", async () => {
    const seen = page(schedule({ status: "proposed", next_fire_at: undefined }), ALL, {
      "POST /teams/{id}/schedules/{sid}/confirm": { body: schedule() },
    });
    at("/ui/schedules/s1");
    expect(
      await screen.findByText("Waiting for your yes: an agent proposed it."),
    ).toBeInTheDocument();
    const yes = await screen.findByRole("button", { name: "Confirm" });
    expect(screen.queryByRole("button", { name: "Run now" })).not.toBeInTheDocument();
    await userEvent.click(yes);
    await waitFor(() =>
      expect(seen.some((s) => s.method === "POST" && s.path.endsWith("/confirm"))).toBe(true),
    );
  });

  it("says why a paused one paused, and offers Take over only to a manager when its maker is gone", async () => {
    page(
      schedule({
        status: "paused",
        paused_reason: "maker_gone",
        created_by: "someone-else",
        maker_cannot_resume: true,
        can_take_over: true,
        next_fire_at: undefined,
      }),
      MANAGER,
    );
    at("/ui/schedules/s1");
    expect(
      await screen.findByText("Paused: its maker left the team. An admin can take it over."),
    ).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Take over" })).toBeInTheDocument();
    // Resume is refused whoever asks, so it is not offered, nor said to be.
    expect(screen.queryByRole("button", { name: "Resume" })).not.toBeInTheDocument();
    expect(
      screen.getByText(/Made by someone else: you may take it over or delete it\./),
    ).toBeInTheDocument();

    cleanup();
    page(
      schedule({
        status: "paused",
        paused_reason: "maker_gone",
        created_by: "someone-else",
        maker_cannot_resume: true,
        can_take_over: true,
        next_fire_at: undefined,
      }),
    );
    at("/ui/schedules/s1");
    expect(await screen.findByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Take over" })).not.toBeInTheDocument();

    // Nor of one's own, which taking over would be refused as resuming is.
    cleanup();
    page(
      schedule({
        status: "paused",
        paused_reason: "maker_cannot_run",
        maker_cannot_resume: true,
        can_take_over: true,
      }),
      MANAGER,
    );
    at("/ui/schedules/s1");
    expect(await screen.findByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Take over" })).not.toBeInTheDocument();
  });

  it("pauses with a PATCH of the status alone", async () => {
    const seen = page(schedule(), ALL, {
      "PATCH /teams/{id}/schedules/{sid}": {
        body: schedule({ status: "paused", paused_reason: "by_person" }),
      },
    });
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Pause" }));
    await waitFor(() =>
      expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/schedules/s1`)).toEqual({ status: "paused" }),
    );
    expect(await screen.findByRole("button", { name: "Resume" })).toBeInTheDocument();
    expect(toasts.success).toHaveBeenCalledWith("Paused standup");
  });

  // Resume could only be refused, so the one thing to do is choose an agent,
  // which the form opens on, and saving it starts it again.
  it("offers one left with no agent the way to choose one, which starts it again", async () => {
    const left = schedule({
      status: "paused",
      paused_reason: "no_agent",
      next_fire_at: undefined,
      upcoming: [],
      agent_id: undefined,
      agent_name: undefined,
    });
    const PATCH = "PATCH /teams/{id}/schedules/{sid}";
    let refuse = true;
    const seen = page(left, ALL, {
      "GET /teams/{id}/agents": { body: { items: [SCOUT, LEDGER] } },
      "POST /teams/{id}/schedules/preview": { body: { timezone: "UTC", upcoming: [] } },
      [PATCH]: () =>
        refuse
          ? { status: 400, body: { error: "ledger has no bot on Acme Slack" } }
          : { body: schedule({ agent_id: "a-ledger", agent_name: "ledger" }) },
    });
    at("/ui/schedules/s1");
    expect(
      await screen.findByText("Paused: it has no agent to run it. Choose one to start it again."),
    ).toBeInTheDocument();
    expect(screen.getByText("No agent")).toBeInTheDocument();
    const start = await screen.findByRole("button", { name: "Choose an agent" });
    for (const name of ["Resume", "Edit", "Run now"])
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();

    await userEvent.click(start);
    await waitFor(() => expect(screen.getByRole("button", { name: /^Agent / })).toHaveFocus());
    const save = screen.getByRole("button", { name: "Save and resume" });
    await userEvent.click(save);
    expect(screen.getByRole("alert")).toHaveTextContent("Choose the agent that runs it.");
    expect(seen.some((x) => x.method === "PATCH")).toBe(false);

    // Refused, it says so in the form, which stays; then it is saved.
    await choose("ledger");
    await userEvent.click(save);
    expect(await screen.findByRole("alert")).toHaveTextContent("ledger has no bot on Acme Slack");
    refuse = false;
    await userEvent.click(save);
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Save and resume" })).not.toBeInTheDocument(),
    );
    expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/schedules/s1`)).toEqual({
      agent_id: "a-ledger",
      status: "active",
    });
    expect(toasts.success).toHaveBeenCalledWith("Resumed standup");
    expect(toasts.error).not.toHaveBeenCalled();
    expect(await screen.findByText("ledger")).toBeInTheDocument();
  });

  it("gives one a person paused its agent, and leaves it paused", async () => {
    const left = { status: "paused", paused_reason: "by_person", next_fire_at: undefined } as const;
    const seen = page(schedule({ ...left, agent_id: undefined, agent_name: undefined }), ALL, {
      "GET /teams/{id}/agents": { body: { items: [SCOUT, LEDGER] } },
      "POST /teams/{id}/schedules/preview": { body: { timezone: "UTC", upcoming: [] } },
      "PATCH /teams/{id}/schedules/{sid}": { body: schedule(left) },
    });
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Choose an agent" }));
    expect(screen.queryByText("Saving it starts it again.")).not.toBeInTheDocument();
    await choose("scout");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("button", { name: "Resume" })).toBeInTheDocument();
    expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/schedules/s1`)).toEqual({ agent_id: "a-scout" });
  });

  // Only its maker may give it an agent, so once they left nobody could.
  it("lets a manager take over one with no agent only when the brain says it can be", async () => {
    const none = schedule({
      created_by: "user-raj",
      status: "paused",
      paused_reason: "no_agent",
      agent_id: undefined,
      maker_cannot_resume: true,
      can_take_over: true,
    });
    const TAKE = "POST /teams/{id}/schedules/{sid}/take-over";
    page(none, MANAGER, {
      [TAKE]: {
        body: { ...none, created_by: ME, maker_cannot_resume: undefined, can_take_over: undefined },
      },
    });
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Take over" }));
    expect(await screen.findByRole("button", { name: "Choose an agent" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Take over" })).not.toBeInTheDocument();
    expect(toasts.success).toHaveBeenCalledWith(
      "standup is yours; it stays paused until you choose its agent",
    );
  });

  it("shows a manager that another's has no agent, and nothing that would be refused", async () => {
    page(
      schedule({
        created_by: "someone-else",
        status: "paused",
        paused_reason: "no_agent",
        agent_id: undefined,
      }),
      MANAGER,
    );
    at("/ui/schedules/s1");
    expect(
      await screen.findByText("Paused: it has no agent to run it. Its maker can choose one."),
    ).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Delete" })).toBeInTheDocument();
    for (const name of ["Resume", "Choose an agent", "Take over"])
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });

  it("asks before deleting, and says the conversation is kept", async () => {
    const seen = page(schedule(), ALL, { "DELETE /teams/{id}/schedules/{sid}": { status: 204 } });
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/conversation and its runs are kept/)).toBeInTheDocument();
    expect(seen.some((s) => s.method === "DELETE")).toBe(false);
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(seen.some((s) => s.method === "DELETE")).toBe(true));
  });

  it("sends only what an edit changed", async () => {
    const seen = page(schedule(), ALL, {
      "PATCH /teams/{id}/schedules/{sid}": { body: schedule({ name: "daily" }) },
      "POST /teams/{id}/schedules/preview": { body: { timezone: "UTC", upcoming: [] } },
    });
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const name = screen.getByLabelText("Name");
    await userEvent.clear(name);
    await userEvent.type(name, "daily");
    expect(screen.queryByRole("button", { name: /Where it answers/ })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/schedules/s1`)).toEqual({ name: "daily" }),
    );
  });

  it("asks for a day when an edit makes a rule a once, and sends nothing without one", async () => {
    const seen = page(schedule(), ALL, {
      "POST /teams/{id}/schedules/preview": { body: { timezone: "UTC", upcoming: [] } },
    });
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    await userEvent.click(screen.getByRole("radio", { name: "Once" }));
    expect(screen.queryByText(/keep the time it has/)).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findAllByText("Say the day and the time it runs.")).not.toHaveLength(0);
    expect(seen.some((x) => x.method === "PATCH")).toBe(false);
  });

  it("offers another's only what its maker's runs allow: pause and delete, never run or change", async () => {
    page(schedule({ created_by: "someone-else" }), MANAGER);
    at("/ui/schedules/s1");
    expect(await screen.findByText(/Made by someone else/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run now" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();

    cleanup();
    page(
      schedule({ created_by: "someone-else", status: "proposed", next_fire_at: undefined }),
      MANAGER,
    );
    at("/ui/schedules/s1");
    expect(
      await screen.findByText("Waiting for its maker's yes: an agent proposed it."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Confirm" })).not.toBeInTheDocument();

    cleanup();
    page(
      schedule({
        created_by: "someone-else",
        waiting_change: { says: "to run it hourly", since: STAMP },
      }),
      MANAGER,
    );
    at("/ui/schedules/s1");
    expect(await screen.findByText(/until its maker confirms/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Confirm" })).not.toBeInTheDocument();
  });

  it("fills a once's day and time, and sends a time changed alone", async () => {
    const seen = page(
      schedule({ when: { kind: "at", at: "2026-12-01T09:00:00Z" }, timezone: "UTC" }),
      ALL,
      {
        "PATCH /teams/{id}/schedules/{sid}": { body: schedule() },
        "POST /teams/{id}/schedules/preview": { body: { timezone: "UTC", upcoming: [] } },
      },
    );
    at("/ui/schedules/s1");
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    expect(screen.getByLabelText("Day")).toHaveValue("2026-12-01");
    const time = screen.getByLabelText("Time");
    expect(time).toHaveValue("09:00");
    await userEvent.clear(time);
    await userEvent.type(time, "10:15");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/schedules/s1`)).toEqual({
        when: { kind: "at", at: "2026-12-01T10:15:00.000Z" },
      }),
    );
  });

  it("says why its maker's actions are missing when who the reader is cannot be read", async () => {
    page(schedule(), ALL, { "GET /whoami": { status: 500, body: { error: "down" } } });
    at("/ui/schedules/s1");
    expect(await screen.findByText(/Who you are could not be read/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run now" })).not.toBeInTheDocument();
  });

  it("offers Take over to a manager without schedule:write, and nothing else", async () => {
    page(
      schedule({
        created_by: "someone-else",
        status: "paused",
        paused_reason: "maker_gone",
        maker_cannot_resume: true,
        can_take_over: true,
        next_fire_at: undefined,
      }),
      ["schedule:read", "schedule:manage", "run:write"],
    );
    at("/ui/schedules/s1");
    expect(await screen.findByRole("button", { name: "Take over" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resume" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });

  // It would run as them, so the brain refuses one who may not run it or post there.
  it.each([
    ["own", ["channel:write"], "Taking it over needs run:write, as it would run as you."],
    ["channel", ["run:write"], "Taking it over needs channel:write, as it would run as you."],
    ["chat", [], "Taking it over needs run:write and channel:write, as it would run as you."],
    ["own", ["run:write"], null],
    ["channel", ["run:write", "channel:write"], null],
  ] as const)(
    "says what a manager lacks to take over one answering in %s with %j",
    async (kind, has, needs) => {
      page(
        schedule({
          created_by: "someone-else",
          status: "paused",
          paused_reason: "maker_gone",
          target: { kind, label: "Acme" },
          maker_cannot_resume: true,
          can_take_over: true,
        }),
        [
          ...ALL.filter((p) => p !== "run:write" && p !== "channel:write"),
          "schedule:manage",
          ...has,
        ],
      );
      at("/ui/schedules/s1");
      if (needs) expect(await screen.findByText(new RegExp(needs))).toBeInTheDocument();
      else expect(await screen.findByRole("button", { name: "Take over" })).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Take over" }) === null).toBe(needs !== null);
      expect(screen.queryByText(/Taking it over needs/) !== null).toBe(needs !== null);
    },
  );

  it("offers nothing to change without schedule:write, and says so", async () => {
    page(schedule(), ["schedule:read"]);
    at("/ui/schedules/s1");
    expect(await screen.findByText(/Changing a schedule needs schedule:write/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
  });
});

describe("the team's schedule settings", () => {
  /** Types a team limit, once the form is there. */
  async function typePerTeam(value: string) {
    const perTeam = await screen.findByLabelText("Per team");
    await userEvent.clear(perTeam);
    await userEvent.type(perTeam, value);
  }

  const stored: ScheduleSettings = {
    agents_may_schedule: true,
    timezone: "Asia/Kolkata",
    schedule_min_interval_minutes: 60,
    schedules_per_member: 5,
    schedules_per_team: 20,
    fires_per_hour: 20,
  };

  it("saves the whole, with what changed", async () => {
    const seen = brain({
      ...signedIn(["team:settings"]),
      "GET /teams/{id}/settings": { body: { model: { name: "m" } } },
      "GET /teams/{id}/schedule-settings": { body: stored },
      "PUT /teams/{id}/schedule-settings": { body: { ...stored, schedules_per_team: 30 } },
    });
    at("/ui/settings/schedules");
    await typePerTeam("30");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodyOf(seen, "PUT", `/teams/${TEAM}/schedule-settings`)).toEqual({
        ...stored,
        schedules_per_team: 30,
      }),
    );
  });

  it("keeps what is typed through a refetch that brings someone else's change", async () => {
    let reads = 0;
    brain({
      ...signedIn(["team:settings"]),
      "GET /teams/{id}/settings": { body: { model: { name: "m" } } },
      "GET /teams/{id}/schedule-settings": () => {
        reads += 1;
        return { body: reads === 1 ? stored : { ...stored, fires_per_hour: 99 } };
      },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    at("/ui/settings/schedules", client);
    await typePerTeam("30");
    await act(() => client.invalidateQueries({ queryKey: ["schedule-settings", TEAM] }));
    await waitFor(() => expect(reads).toBe(2));
    expect(screen.getByLabelText("Per team")).toHaveValue("30");
  });

  it("takes someone else's change when nothing is typed", async () => {
    let reads = 0;
    brain({
      ...signedIn(["team:settings"]),
      "GET /teams/{id}/settings": { body: { model: { name: "m" } } },
      "GET /teams/{id}/schedule-settings": () => {
        reads += 1;
        return { body: reads === 1 ? stored : { ...stored, fires_per_hour: 99 } };
      },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    at("/ui/settings/schedules", client);
    expect(await screen.findByLabelText("Runs an hour")).toHaveValue("20");
    await act(() => client.invalidateQueries({ queryKey: ["schedule-settings", TEAM] }));
    await waitFor(() => expect(screen.getByLabelText("Runs an hour")).toHaveValue("99"));
  });

  it("keeps what is typed while a save is on its way", async () => {
    let release = () => {};
    brain({
      ...signedIn(["team:settings"]),
      "GET /teams/{id}/settings": { body: { model: { name: "m" } } },
      "GET /teams/{id}/schedule-settings": { body: stored },
      "PUT /teams/{id}/schedule-settings": () =>
        new Promise((r) => {
          release = () => r({ body: { ...stored, schedules_per_team: 30 } });
        }),
    });
    at("/ui/settings/schedules");
    await typePerTeam("30");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    const hour = screen.getByLabelText("Runs an hour");
    await userEvent.clear(hour);
    await userEvent.type(hour, "25");
    await act(async () => release());
    await waitFor(() => expect(screen.getByLabelText("Per team")).toHaveValue("30"));
    expect(screen.getByLabelText("Runs an hour")).toHaveValue("25");
    // What was typed during the save is not saved yet, and the page says so.
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
  });

  it("refuses a team limit below one person's, and saves nothing", async () => {
    const seen = brain({
      ...signedIn(["team:settings"]),
      "GET /teams/{id}/settings": { body: { model: { name: "m" } } },
      "GET /teams/{id}/schedule-settings": { body: stored },
    });
    at("/ui/settings/schedules");
    await typePerTeam("4");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/fewer than the 5 one person may/)).toBeInTheDocument();
    expect(seen.some((s) => s.method === "PUT")).toBe(false);
  });
});

describe("the line over a schedule's own conversation", () => {
  function strip(sessionExtra: Record<string, string>, client?: QueryClient) {
    const Probe = () => (
      <TriggerStrip
        teamId={TEAM}
        session={
          {
            id: "sess-1",
            channel_id: null,
            provider_ref: "",
            kind: "direct",
            status: "open",
            started_at: STAMP,
            last_message_at: STAMP,
            ...sessionExtra,
          } as never
        }
      />
    );
    const probe = createRoute({
      getParentRoute: () => ListRoute as never,
      path: "/x",
      component: Probe,
    });
    return showAt(
      "/x",
      [
        ["/x", probe as never],
        ["/ui/schedules/$scheduleId", DetailRoute],
      ],
      false,
      client,
    );
  }

  it("names it, says when it fires next, and marks what it did as seen", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/schedules/{sid}": { body: schedule() },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    strip({ schedule_id: "s1" });
    expect(await screen.findByRole("link", { name: "standup" })).toHaveAttribute(
      "href",
      "/ui/schedules/s1",
    );
    expect(screen.getByText(/next Tue 1 Dec/)).toBeInTheDocument();
    // On a phone the two actions fold into one menu.
    await userEvent.click(await screen.findByRole("button", { name: "What to do with standup" }));
    expect(await screen.findByRole("menuitem", { name: "Pause" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Run now" })).toBeInTheDocument();
    await waitFor(() =>
      expect(bodyOf(seen, "POST", `/teams/${TEAM}/scheduled/news/seen`)).toEqual({
        schedule_id: "s1",
      }),
    );
  });

  it("offers Pause on another's, but not Run now, which is its maker's", async () => {
    brain({
      ...signedIn(MANAGER),
      "GET /teams/{id}/schedules/{sid}": { body: schedule({ created_by: "someone-else" }) },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    strip({ schedule_id: "s1" });
    await userEvent.click(await screen.findByRole("button", { name: "What to do with standup" }));
    expect(await screen.findByRole("menuitem", { name: "Pause" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Run now" })).not.toBeInTheDocument();
  });

  it("offers Pause of one on a device, and not Run now, which only that device does", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/schedules/{sid}": {
        body: schedule({
          target: { kind: "device", label: "Dana's laptop", device_id: "d1" } as never,
        }),
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    strip({ schedule_id: "s1" });
    await userEvent.click(await screen.findByRole("button", { name: "What to do with standup" }));
    expect(await screen.findByRole("menuitem", { name: "Pause" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Run now" })).not.toBeInTheDocument();
  });

  it("offers one with no agent nothing that starts it, and says why", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/schedules/{sid}": {
        body: schedule({ status: "paused", next_fire_at: undefined, agent_id: undefined }),
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    strip({ schedule_id: "s1" });
    expect(await screen.findByText(/paused · needs an agent/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("offers no Resume of one its maker cannot start again, which is refused", async () => {
    const paused = schedule({ status: "paused", next_fire_at: undefined });
    for (const stuck of [undefined, true]) {
      brain({
        ...signedIn(ALL),
        "GET /teams/{id}/schedules/{sid}": { body: { ...paused, maker_cannot_resume: stuck } },
        "POST /teams/{id}/scheduled/news/seen": { status: 204 },
      });
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      strip({ schedule_id: "s1" }, client);
      expect(await screen.findByText(/paused/)).toBeInTheDocument();
      // What the reader may do has arrived: nothing more changes what is offered.
      await waitFor(() => {
        expect(client.getQueryState(["permissions", TEAM])?.status).toBe("success");
        expect(client.isFetching()).toBe(0);
      });
      expect(screen.queryAllByRole("button")).toHaveLength(stuck ? 0 : 1);
      cleanup();
    }
  });

  it("says a watcher's state in words when it has no next look", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": {
        body: {
          id: "w1",
          name: "deploys",
          objective: "o",
          source: "webhook",
          hook_url: "https://brain.example/hooks/watchers/w1",
          cooldown_seconds: 3600,
          agent_id: "a-scout",
          agent_name: "scout",
          target: { kind: "own" },
          session_id: "sess-1",
          status: "waiting_secret",
          created_by: ME,
          created_at: STAMP,
          updated_at: STAMP,
        },
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    strip({ watcher_id: "w1" });
    expect(await screen.findByText(/needs its secret/)).toBeInTheDocument();
    expect(screen.queryByText(/waiting_secret/)).not.toBeInTheDocument();
  });

  it("asks nothing of one the reader may not read schedules to open", async () => {
    const seen = brain({
      ...signedIn([]),
      "GET /teams/{id}/schedules/{sid}": { body: schedule() },
    });
    strip({ schedule_id: "s1" });
    expect(await screen.findByText(/From a schedule you cannot open/)).toBeInTheDocument();
    expect(seen.some((x) => x.path.includes("/schedules/"))).toBe(false);
  });

  it("says only where it came from when the reader cannot open it", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/schedules/{sid}": { status: 404, body: { error: "not found" } },
    });
    strip({ schedule_id: "s1" });
    expect(await screen.findByText(/From a schedule you cannot open/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
