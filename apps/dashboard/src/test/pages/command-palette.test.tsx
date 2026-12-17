import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";

import { brain, type Reply, type Seen, showAt, TEAM, team } from "@/test/brain";

const { Route: UiRoute } = await import("@/routes/ui");

const real = window.matchMedia;
let seen: Seen[] = [];
afterEach(() => {
  window.matchMedia = real;
  window.localStorage.clear();
});

function open(
  actions: string[] = [],
  started: Reply = { status: 404 },
  hub: { id: string; name: string } | null = { id: "a-2", name: "ops-lead" },
  agents: { id: string; name: string; description?: string }[] = [
    { id: "a-1", name: "log-reader", description: "Reads logs" },
    { id: "a-2", name: "ops-lead" },
  ],
) {
  window.matchMedia = ((query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
  seen = brain({
    ...team(actions),
    "POST /teams/{id}/sessions": started,
    "GET /teams/{id}/settings": { body: { hub } },
    "GET /whoami": { body: { subject: "ann" } },
    "GET /teams/{id}/channels": { body: { items: [] } },
    "GET /teams/{id}/agents": { body: { items: agents } },
    "GET /teams/{id}/skills": { body: { items: [{ name: "incident-postmortem" }] } },
    "GET /teams/{id}/sessions": {
      body: {
        items: [
          { id: "s-1", provider_ref: "eng-support:t-1001", kind: "thread" },
          {
            id: "s-2",
            provider_ref: "",
            kind: "direct",
            first_asked: "Why did the nightly export fail?",
          },
        ],
      },
    },
  });
  return showAt("/ui", [["/ui", UiRoute]]);
}

describe("the command palette", () => {
  it("opens on ⌘K and finds a screen or an agent by name, opening the agent's own page", async () => {
    const router = open();
    await screen.findByRole("navigation", { name: "Main" });

    await userEvent.keyboard("{Meta>}k{/Meta}");
    const palette = await screen.findByRole("dialog", { name: "Go to" });
    await userEvent.type(within(palette).getByRole("combobox"), "log");

    const options = await within(palette).findAllByRole("option");
    expect(options.map((o) => o.textContent)).toContain("log-readerAgent");
    expect(options[0]).toHaveAttribute("aria-selected", "true");

    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/agents/a-1"));
    expect(screen.queryByRole("dialog", { name: "Go to" })).toBeNull();
  });

  it("finds each page of the team's settings by its name", async () => {
    open();
    await screen.findByRole("navigation", { name: "Main" });

    await userEvent.keyboard("{Meta>}k{/Meta}");
    const palette = await screen.findByRole("dialog", { name: "Go to" });
    await userEvent.type(within(palette).getByRole("combobox"), "tools");

    const options = await within(palette).findAllByRole("option");
    expect(options.map((o) => o.textContent)).toContain("Team settings: ToolsScreen");
  });

  it("moves through what it found with the arrow keys, and opens a session's own page", async () => {
    const router = open();
    await screen.findByRole("navigation", { name: "Main" });

    await userEvent.click(screen.getByRole("button", { name: /Search/ }));
    const palette = await screen.findByRole("dialog", { name: "Go to" });
    await userEvent.type(within(palette).getByRole("combobox"), "s");
    await within(palette).findByRole("option", { name: /eng-support:t-1001/ });

    const target = within(palette).getByRole("option", { name: /eng-support:t-1001/ });
    while (target.getAttribute("aria-selected") !== "true") await userEvent.keyboard("{ArrowDown}");
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-1"));
  });

  // A session started by asking the team is found by its question.
  it("finds a direct session by what was first asked in it", async () => {
    const router = open();
    await screen.findByRole("navigation", { name: "Main" });

    await userEvent.keyboard("{Meta>}k{/Meta}");
    const palette = await screen.findByRole("dialog", { name: "Go to" });
    await userEvent.type(within(palette).getByRole("combobox"), "nightly");
    const option = await within(palette).findByRole("option", {
      name: /Why did the nightly export fail\?/,
    });

    while (option.getAttribute("aria-selected") !== "true") await userEvent.keyboard("{ArrowDown}");
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-2"));
  });

  it("closes on Escape without going anywhere", async () => {
    const router = open();
    await screen.findByRole("navigation", { name: "Main" });
    await userEvent.keyboard("{Control>}k{/Control}");
    await screen.findByRole("dialog", { name: "Go to" });
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Go to" })).toBeNull());
    expect(router.state.location.pathname).toBe("/ui");
  });
});

describe("asking the team from the palette", () => {
  const queued = { session_id: "s-9", message_id: "m-9", run_id: "r-9" };
  const posts = () =>
    seen.filter((s) => s.method === "POST" && s.path === `/teams/${TEAM}/sessions`);
  const text = (i: number) => (JSON.parse(String(posts()[i]?.body)) as { text: string }).text;

  async function typed(text: string) {
    await screen.findByRole("navigation", { name: "Main" });
    await userEvent.keyboard("{Meta>}k{/Meta}");
    const palette = await screen.findByRole("dialog", { name: "Go to" });
    await userEvent.type(within(palette).getByRole("combobox"), text);
    return palette;
  }

  it("asks what was typed when nothing has that name, and opens the conversation", async () => {
    const router = open(["run:write"], { status: 201, body: queued });
    const palette = await typed("why did the deploy fail");

    const option = await within(palette).findByRole("option", { name: /Ask ops-lead/ });
    expect(option).toHaveTextContent("why did the deploy fail");
    expect(option).toHaveAttribute("aria-selected", "true");
    expect(within(palette).queryByText("Nothing by that name.")).toBeNull();

    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-9"));
    expect(router.state.location.search).toEqual({});
    expect(text(0)).toBe("why did the deploy fail");
    // ⌘K asks the team's hub agent when none was chosen on Home.
    expect(JSON.parse(String(posts()[0]?.body)).agent_id).toBe("a-2");
    expect(screen.queryByRole("dialog", { name: "Go to" })).toBeNull();
  });

  // With no agent chosen and no hub agent, there is nobody to ask from here:
  // it says where to choose one, and asks nothing.
  it("says where to choose who answers when nobody would", async () => {
    open(["run:write"], { status: 201, body: queued }, null);
    const palette = await typed("why did the deploy fail");
    expect(await within(palette).findByText(/choose who answers/i)).toBeInTheDocument();
    expect(within(palette).queryByRole("option", { name: /^Ask/ })).toBeNull();
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    expect(posts()).toHaveLength(0);
  });

  // A team with no agent has nobody to ask: it says so, rather than where to choose.
  it("says a team with no agent has nobody to ask", async () => {
    open(["run:write"], { status: 201, body: queued }, null, []);
    const palette = await typed("why did the deploy fail");
    expect(await within(palette).findByText(/no agent to ask yet/i)).toBeInTheDocument();
    expect(within(palette).queryByRole("option", { name: /^Ask/ })).toBeNull();
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    expect(posts()).toHaveLength(0);
  });

  // The choice made last in Ask the team, not the hub agent, is who ⌘K asks.
  it("asks the agent chosen last on Home", async () => {
    window.localStorage.setItem(
      `openarity:answerer:${TEAM}`,
      JSON.stringify({ id: "a-1", name: "log-reader" }),
    );
    open(["run:write"], { status: 201, body: queued });
    const palette = await typed("why did the export fail");
    await within(palette).findByRole("option", { name: /Ask log-reader/ });
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(JSON.parse(String(posts()[0]?.body)).agent_id).toBe("a-1");
  });

  // Asking comes last, so Enter on a name still goes where it always went.
  it("opens a name that matched on Enter, and asks only on Ctrl+Enter", async () => {
    const router = open(["run:write"], { status: 201, body: queued });
    const palette = await typed("log");
    const options = await within(palette).findAllByRole("option");
    expect(options.at(-1)).toHaveTextContent("Ask ops-lead");

    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-9"));
    expect(text(0)).toBe("log");
  });

  it("goes to the name on plain Enter, asking nothing", async () => {
    const router = open(["run:write"], { status: 201, body: queued });
    await typed("log");
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/agents/a-1"));
    expect(posts()).toHaveLength(0);
  });

  it("offers no asking to someone who may not start runs", async () => {
    open([]);
    const palette = await typed("why did the deploy fail");
    expect(await within(palette).findByText("Nothing by that name.")).toBeInTheDocument();
    expect(within(palette).queryByRole("option", { name: /Ask ops-lead/ })).toBeNull();
  });

  it("stays open on a refusal and says why, with the question still typed", async () => {
    const router = open(["run:write"], {
      status: 201,
      body: {
        ...queued,
        run_id: undefined,
        unanswered: "no agent answers this conversation: start one with an agent",
      },
    });
    const palette = await typed("anyone there");
    await within(palette).findByRole("option", { name: /Ask ops-lead/ });
    await userEvent.keyboard("{Enter}");

    expect(await within(palette).findByRole("alert")).toHaveTextContent(
      "No agent answers this conversation.",
    );
    expect(within(palette).getByRole("combobox")).toHaveValue("anyone there");
    expect(router.state.location.pathname).toBe("/ui");
  });
});
