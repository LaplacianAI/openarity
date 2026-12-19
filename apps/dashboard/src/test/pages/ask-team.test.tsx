import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { NO_BUILDER_MODEL } from "@/lib/ask";
import { brain, pageOf, type Reply, type Seen, showAt, TEAM, team } from "@/test/brain";

const { Route: HomeRoute } = await import("@/routes/ui.index");
await pageOf(HomeRoute);

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  window.localStorage.clear();
  setToken(null);
});

/** A conversation started and its agent taking it. */
const started = { session_id: "s-new", message_id: "m-new", run_id: "r-new" };

const LEAD = { id: "a-lead", name: "lead" };
const TRIAGE = { id: "a-triage", name: "triage" };

/**
 * Home, with the team's hub agent (lead, unless given) as who answers until
 * another is chosen, and its agents to choose from.
 */
function home(
  actions: string[],
  answer: Reply = { status: 201, body: started },
  {
    hub = LEAD,
    agents = [LEAD, TRIAGE],
  }: { hub?: typeof LEAD | null; agents?: (typeof LEAD)[] } = {},
) {
  const seen = brain({
    ...team(actions),
    "GET /teams/{id}/settings": { body: { hub } },
    "GET /teams/{id}/agents": { body: { items: agents } },
    "GET /teams/{id}/summary": {
      body: {
        runs_24h: { queued: 0, running: 0, succeeded: 0, failed: 0, cancelled: 0 },
        sessions: 0,
        waiting_senders: null,
        servers_failing: 0,
      },
    },
    "GET /teams/{id}/runs": { body: { items: [] } },
    "POST /teams/{id}/sessions": answer,
  });
  const router = showAt("/ui/", [["/ui/", HomeRoute]]);
  return { seen, router };
}

const posts = (seen: Seen[]) =>
  seen.filter((s) => s.method === "POST" && s.path === `/teams/${TEAM}/sessions`);
const askOf = (s: Seen | undefined) =>
  JSON.parse(String(s?.body)) as { text: string; key: string; agent_id?: string };

describe("asking the team from Home", () => {
  it("starts a conversation on the dashboard, and lands on it to watch and reply", async () => {
    const { seen, router } = home(["run:write"]);
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "  What failed in last night's deploy?  ");
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-new"));
    expect(router.state.location.search).toEqual({});
    expect(posts(seen)).toHaveLength(1);
    const body = askOf(posts(seen)[0]);
    expect(body.text).toBe("What failed in last night's deploy?");
    expect(body.key).toMatch(/^[A-Za-z0-9_-]{1,64}$/);
    // Answered by the team's hub agent, as no other was chosen.
    expect(body.agent_id).toBe(LEAD.id);
  });

  // Every conversation is started with the agent that answers it: chosen
  // here, and remembered for the next ask in this team.
  it("asks the agent chosen, and remembers it", async () => {
    const { seen } = home(["run:write"]);
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.click(await screen.findByRole("button", { name: /answered by/i }));
    await userEvent.click(await screen.findByRole("option", { name: "triage" }));
    expect(screen.getByRole("button", { name: /answered by/i })).toHaveTextContent("triage");
    await userEvent.type(box, "Who owns the deploy?");
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));

    await waitFor(() => expect(posts(seen)).toHaveLength(1));
    expect(askOf(posts(seen)[0]).agent_id).toBe(TRIAGE.id);
    expect(window.localStorage.getItem(`openarity:answerer:${TEAM}`)).toContain(TRIAGE.id);
  });

  // With no hub agent and nothing chosen yet, nothing is asked until someone
  // is chosen to answer.
  it("holds Ask until an agent is chosen, with no hub agent to answer", async () => {
    const { seen } = home(["run:write"], undefined, { hub: null });
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "Anyone there?");
    expect(await screen.findByRole("button", { name: /answered by/i })).toHaveTextContent(
      "Choose an agent",
    );
    expect(screen.getByRole("button", { name: "Ask" })).toBeDisabled();
    // Disabled with the reason beside it, not silently.
    expect(screen.getByText("Choose who answers it, then ask.")).toBeInTheDocument();
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    expect(posts(seen)).toHaveLength(0);
  });

  // A retry of the same words to the same agent is one message; to another
  // agent it is a new start, which the brain must not answer with the first.
  it("keys a retry by who answers it as well as what was asked", async () => {
    const { seen } = home(["run:write"], { status: 503, text: "unavailable" });
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "Who owns the deploy?");
    const ask = screen.getByRole("button", { name: "Ask" });
    await userEvent.click(ask);
    await screen.findByRole("alert");
    await userEvent.click(ask);
    await waitFor(() => expect(posts(seen)).toHaveLength(2));

    await userEvent.click(screen.getByRole("button", { name: /answered by/i }));
    await userEvent.click(await screen.findByRole("option", { name: "triage" }));
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));
    await waitFor(() => expect(posts(seen)).toHaveLength(3));

    const [first, again, other] = posts(seen).map(askOf);
    expect(again?.key).toBe(first?.key);
    expect(other?.agent_id).toBe(TRIAGE.id);
    expect(other?.key).not.toBe(first?.key);
  });

  // A team with no agent can be asked nothing: it says so, and where to make one.
  it("points a team with no agent at making one", async () => {
    const { seen } = home(["run:write"], undefined, { hub: null, agents: [] });
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "Anyone there?");
    expect(await screen.findByText(/this team has none/i)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /create an agent/i })).toHaveAttribute(
      "href",
      "/ui/agents/new",
    );
    expect(screen.getByRole("button", { name: "Ask" })).toBeDisabled();
    expect(posts(seen)).toHaveLength(0);
  });

  // An agent deleted since it was chosen is refused by the brain; it is let
  // go, so the next ask chooses again.
  it("lets go of an agent the team no longer has", async () => {
    window.localStorage.setItem(`openarity:answerer:${TEAM}`, JSON.stringify(TRIAGE));
    home(
      ["run:write"],
      { status: 400, text: "agent_id is not an agent of this team" },
      { hub: null },
    );
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "Still there?");
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/no longer in this team/i);
    expect(screen.getByRole("button", { name: /answered by/i })).toHaveTextContent(
      "Choose an agent",
    );
    // Kept cleared: the next visit chooses again too.
    expect(
      JSON.parse(String(window.localStorage.getItem(`openarity:answerer:${TEAM}`))),
    ).toBeNull();
  });

  // A choice kept needs no default: the team's settings are not read for it.
  it("reads no settings when a choice is kept", async () => {
    window.localStorage.setItem(`openarity:answerer:${TEAM}`, JSON.stringify(TRIAGE));
    const { seen } = home(["run:write"]);
    await screen.findByRole("textbox", { name: "Ask the team" });
    await waitFor(() =>
      expect(screen.getByRole("button", { name: /answered by/i })).toHaveTextContent("triage"),
    );
    expect(seen.some((s) => s.method === "GET" && s.path === `/teams/${TEAM}/settings`)).toBe(
      false,
    );
  });

  // The team's agents could not be read: said so, with the way to ask again,
  // and nothing is asked until they are.
  it("says when the team's agents could not be read, and offers to try again", async () => {
    brain({
      ...team(["run:write"]),
      "GET /teams/{id}/settings": { body: { hub: LEAD } },
      "GET /teams/{id}/agents": { status: 500, text: "the database is down" },
      "GET /teams/{id}/summary": {
        body: {
          runs_24h: { queued: 0, running: 0, succeeded: 0, failed: 0, cancelled: 0 },
          sessions: 0,
          waiting_senders: null,
          servers_failing: 0,
        },
      },
      "GET /teams/{id}/runs": { body: { items: [] } },
    });
    showAt("/ui/", [["/ui/", HomeRoute]]);

    expect(await screen.findByText(/Couldn't load the team's agents/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  // The name kept is the one it had when chosen; a rename since shows.
  it("shows the agent chosen by the name it has now", async () => {
    window.localStorage.setItem(
      `openarity:answerer:${TEAM}`,
      JSON.stringify({ id: TRIAGE.id, name: "triage-old" }),
    );
    brain({
      ...team(["run:write"]),
      "GET /teams/{id}/settings": { body: { hub: LEAD } },
      "GET /teams/{id}/agents": { body: { items: [LEAD, TRIAGE] } },
      "GET /teams/{id}/agents/{agentID}": { body: { ...TRIAGE, name: "triage-desk" } },
      "GET /teams/{id}/summary": {
        body: {
          runs_24h: { queued: 0, running: 0, succeeded: 0, failed: 0, cancelled: 0 },
          sessions: 0,
          waiting_senders: null,
          servers_failing: 0,
        },
      },
      "GET /teams/{id}/runs": { body: { items: [] } },
    });
    showAt("/ui/", [["/ui/", HomeRoute]]);

    await waitFor(() =>
      expect(screen.getByRole("button", { name: /answered by/i })).toHaveTextContent("triage-desk"),
    );
  });

  it("sends on Ctrl+Enter, and Enter alone is a new line", async () => {
    const { seen, router } = home(["run:write"]);
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "first line{Enter}second");
    expect(posts(seen)).toHaveLength(0);
    expect(box).toHaveValue("first line\nsecond");

    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-new"));
    expect(askOf(posts(seen)[0]).text).toBe("first line\nsecond");
  });

  it("asks with files, or with files alone, and lands on the conversation", async () => {
    const { seen, router } = home(["run:write"]);
    await screen.findByRole("textbox", { name: "Ask the team" });
    const form = screen.getByRole("form", { name: "Ask the team" });
    const ask = screen.getByRole("button", { name: "Ask" });
    expect(ask).toBeDisabled();
    await userEvent.upload(
      form.querySelector("input[type=file]") as HTMLInputElement,
      new File(["%PDF"], "deploy.log", { type: "text/plain" }),
    );
    expect(within(form).getByRole("button", { name: "Remove deploy.log" })).toBeInTheDocument();
    await userEvent.click(ask);

    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/sessions/s-new"));
    const body = posts(seen)[0]?.body;
    expect(body).toBeInstanceOf(FormData);
    expect((body as FormData).get("text")).toBe("");
    expect(((body as FormData).getAll("files") as File[]).map((f) => f.name)).toEqual([
      "deploy.log",
    ]);
  });

  it("holds Ask while a refused file is attached", async () => {
    home(["run:write"]);
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    const form = screen.getByRole("form", { name: "Ask the team" });
    await userEvent.type(box, "what is in this?");
    await userEvent.upload(
      form.querySelector("input[type=file]") as HTMLInputElement,
      new File(["x"], "clip.mp4", { type: "video/mp4" }),
    );
    expect(within(form).getByRole("alert")).toHaveTextContent("clip.mp4 can't be sent.");
    expect(screen.getByRole("button", { name: "Ask" })).toBeDisabled();
  });

  it("offers no send for a blank question", async () => {
    const { seen } = home(["run:write"]);
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "   ");
    expect(screen.getByRole("button", { name: "Ask" })).toBeDisabled();
    await userEvent.keyboard("{Control>}{Enter}{/Control}");
    expect(posts(seen)).toHaveLength(0);
  });

  // The box is the only thing on Home that writes; a reader who can't start
  // a run is not offered one the brain would refuse.
  it("is not offered to someone who may not start runs", async () => {
    home([]);
    await screen.findByText("Nothing needs you right now.");
    expect(screen.queryByRole("form", { name: "Ask the team" })).toBeNull();
  });

  // The brain stores the message and starts nothing; a conversation that
  // would stay silent is not opened.
  it("says why nothing will answer, points at settings when the fix is there, and keeps the question", async () => {
    const { router, seen } = home(["run:write"], {
      status: 201,
      body: {
        ...started,
        run_id: undefined,
        unanswered: "the team has no model set, so its builder cannot run",
      },
    });
    const box = await screen.findByRole("textbox", { name: "Ask the team" });
    await userEvent.type(box, "Anyone there?");
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(NO_BUILDER_MODEL);
    expect(alert).not.toHaveTextContent("orchestrator");
    expect(within(alert).getByRole("link", { name: /Open team settings/ })).toHaveAttribute(
      "href",
      "/ui/settings/general",
    );
    expect(box).toHaveValue("Anyone there?");
    expect(router.state.location.pathname).toBe("/ui/");

    // Editing the question clears what was said about the last try.
    await userEvent.type(box, "!");
    expect(screen.queryByRole("alert")).toBeNull();

    // Asked again once a model is set, it is a new message, not the stored one.
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));
    await waitFor(() => expect(posts(seen)).toHaveLength(2));
    expect(askOf(posts(seen)[1]).key).not.toBe(askOf(posts(seen)[0]).key);
  });
});
