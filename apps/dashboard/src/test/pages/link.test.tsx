import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";

import * as oidc from "@/api/oidc";
import { getToken, setToken } from "@/api/token";
import { Route as ChannelRoute } from "@/routes/ui.channels.$channelId";
import { Route } from "@/routes/ui.link";
import { brain, choose, pageOf, type Reply, showAt, signedIn, TEAM } from "@/test/brain";
import { axeProblems } from "@/test/helpers";

const CHALLENGE = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM";
const STATE = "abcdefghijklmnop";
const OTHER = "11111111-6d2a-4d1e-9a1e-2b8f4e6d2a4d";
const ASK = `/ui/link?${new URLSearchParams({ name: "Dana’s MacBook Air", platform: "macos", port: "53211", challenge: CHALLENGE, state: STATE })}`;

const assign = vi.fn<(url: string) => void>();

beforeAll(async () => {
  await pageOf(Route);
  await pageOf(ChannelRoute);
});
beforeEach(() => {
  vi.stubGlobal("location", {
    ...window.location,
    assign,
    origin: "https://dash.example",
    pathname: "/ui/link",
    search: ASK.slice("/ui/link".length),
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  assign.mockReset();
  window.sessionStorage.clear();
  setToken(null);
});

const appOf = (team: string, name: string, over: object = {}) => ({
  id: `channel-of-${name}`,
  name: "Openarity app",
  team: { id: team, name },
  may_link: true,
  bots: [
    { id: "b1", agent: "Helper", word: null },
    { id: "b2", agent: "Coder", word: "Coder" },
  ],
  ...over,
});
const apps = (...items: object[]): Reply => ({ body: { items } });
const memberOf = (id: string, name: string) => ({ id, name, role: "member" });
const GARDEN = memberOf("33333333-6d2a-4d1e-9a1e-2b8f4e6d2a4d", "Garden Club");
const pass: Reply = {
  status: 201,
  body: { id: "d1", pass: "oap_secret", expires_at: "2026-12-24T12:00:00Z" },
};
const open = (at = ASK) =>
  showAt(at, [
    ["/ui/link", Route],
    ["/ui/channels/$channelId", ChannelRoute],
  ]);
const title = (name: string | RegExp) => screen.findByRole("heading", { level: 1, name });
/** Whether the next sign-in is to be asked for afresh, as beginLogin reads it. */
const asksAfresh = () => window.sessionStorage.getItem("openarity.pkce.afresh") !== null;

// Opened by hand, or with half an address, the page has nothing to link and
// asks the brain nothing.
it("says to start from the app when no app sent anyone here", async () => {
  const seen = brain(signedIn([]));
  open("/ui/link?name=Mac");
  expect(await title("Start from the app")).toBeInTheDocument();
  expect(screen.queryByRole("button")).not.toBeInTheDocument();
  expect(seen).toEqual([]);
});

it("links the computer on one press, and hands the app its pass on this computer alone", async () => {
  const seen = brain({
    ...signedIn([]),
    "GET /me/device-channels": apps(appOf(TEAM, "platform")),
    "POST /teams/{id}/channels/{channel}/devices": pass,
  });
  open();

  expect(await title("Link this Mac to platform?")).toBeInTheDocument();
  expect(screen.getByText("Dana’s MacBook Air")).toBeInTheDocument();
  expect(screen.getByText("You can talk to Helper and Coder from it.")).toBeInTheDocument();
  expect(seen.filter((s) => s.method !== "GET")).toEqual([]); // nothing before the press
  expect(await axeProblems(document.body)).toEqual([]);

  await userEvent.click(screen.getByRole("button", { name: "Link this Mac" }));
  expect(await title("Going back to the app")).toHaveFocus();
  const post = seen.find((s) => s.method === "POST");
  expect(post?.path).toBe(`/teams/${TEAM}/channels/channel-of-platform/devices`);
  expect(JSON.parse(String(post?.body))).toEqual({
    name: "Dana’s MacBook Air",
    platform: "macos",
    challenge: CHALLENGE,
  });
  expect(assign.mock.calls).toEqual([
    [`http://127.0.0.1:53211/linked?pass=oap_secret&state=${STATE}`],
  ]);
});

// The app was closed: the browser shows an error of its own, and Back leads
// here again. The app takes one answer, so there is nothing left to press.
it("says to press Connect again to someone who comes back", async () => {
  const seen = brain({
    ...signedIn([]),
    "GET /me/device-channels": apps(appOf(TEAM, "platform")),
    "POST /teams/{id}/channels/{channel}/devices": pass,
  });
  open();
  await userEvent.click(await screen.findByRole("button", { name: "Link this Mac" }));
  await title("Going back to the app");
  cleanup();
  open();
  expect(await title("Press Connect in the app again")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Link this Mac" })).not.toBeInTheDocument();
  expect(seen.filter((s) => s.method === "POST")).toHaveLength(1);

  // Another ask of the app's is another answer.
  cleanup();
  open(ASK.replace(STATE, "ponmlkjihgfedcba"));
  expect(await title("Link this Mac to platform?")).toBeInTheDocument();
});

it("asks which team where several have the app, and opens on one they may link to", async () => {
  const seen = brain({
    ...signedIn([], [memberOf(OTHER, "Acme"), memberOf(TEAM, "platform"), GARDEN]),
    "GET /me/device-channels": apps(
      appOf(OTHER, "Acme", { may_link: false }),
      appOf(TEAM, "platform"),
    ),
    "POST /teams/{id}/channels/{channel}/devices": pass,
  });
  open();

  expect(await title("Link this Mac to a team?")).toBeInTheDocument();
  const team = screen.getByRole("combobox", { name: "Team" });
  expect(team).toHaveTextContent("platform");
  expect(
    await screen.findByText("Your other team, Garden Club, hasn't turned the app on."),
  ).toBeInTheDocument();

  // Where their role may not, it says why, and there is nothing to press.
  await choose(team, "Acme");
  expect(screen.getByRole("note")).toHaveTextContent(/run:write: ask an admin/);
  expect(screen.getByRole("button", { name: "Link this Mac" })).toBeDisabled();

  await choose(team, "platform");
  await userEvent.click(screen.getByRole("button", { name: "Link this Mac" }));
  await title("Going back to the app");
  expect(seen.find((s) => s.method === "POST")?.path).toContain(`/teams/${TEAM}/`);
});

it("links nothing when they cancel, and says what to do later", async () => {
  const seen = brain({
    ...signedIn([]),
    "GET /me/device-channels": apps(appOf(TEAM, "platform")),
  });
  open();
  await userEvent.click(await screen.findByRole("button", { name: "Cancel" }));
  expect(await title("Nothing was linked")).toHaveFocus();
  expect(seen.some((s) => s.method === "POST")).toBe(false);
  expect(assign).not.toHaveBeenCalled();
});

// The brain is slow, and they think better of it after the press: whatever it
// answers then, the app is handed nothing.
it.each([
  ["cancel", "Nothing was linked"],
  ["leave as someone else", "Sign in to link this Mac"],
  ["pick another team", "Link this Mac to a team?"],
])("hands the app nothing when they %s while it links", async (what, then) => {
  let answer = (_: Reply) => {};
  const seen = brain({
    ...signedIn([]),
    "GET /auth/config": { body: { dev_token_accepted: true } },
    "GET /me/device-channels": apps(appOf(TEAM, "platform"), appOf(OTHER, "Acme")),
    "POST /teams/{id}/channels/{channel}/devices": () =>
      new Promise<Reply>((r) => {
        answer = r;
      }),
  });
  open();
  await userEvent.click(await screen.findByRole("button", { name: "Link this Mac" }));
  await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
  if (what === "cancel") await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  else if (what === "pick another team")
    await choose(screen.getByRole("combobox", { name: "Team" }), "Acme");
  else await userEvent.click(screen.getByRole("button", { name: "Not you?" }));
  await title(then);

  await act(async () => {
    answer(pass);
    await new Promise((r) => setTimeout(r, 50));
  });
  expect(assign).not.toHaveBeenCalled();
  expect(screen.getByRole("heading", { level: 1, name: then })).toBeInTheDocument();
});

// A Mac may be called "1.50", or "true", which the router would read as a
// number or a yes, and lose how it was written.
it.each(["1.50", "true", "null", "[1]"])(
  "links a Mac called %s by that very name",
  async (name) => {
    const seen = brain({
      ...signedIn([]),
      "GET /me/device-channels": apps(appOf(TEAM, "platform")),
      "POST /teams/{id}/channels/{channel}/devices": pass,
    });
    open(
      `/ui/link?${new URLSearchParams({ name, platform: "macos", port: "53211", challenge: CHALLENGE, state: "12345678901234567890" })}`,
    );
    await userEvent.click(await screen.findByRole("button", { name: "Link this Mac" }));
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    expect(JSON.parse(String(seen.find((s) => s.method === "POST")?.body)).name).toBe(name);
    expect(assign.mock.calls[0]?.[0]).toContain("state=12345678901234567890");
  },
);

it("says why the brain would not link it, and can be pressed again", async () => {
  let tries = 0;
  brain({
    ...signedIn([]),
    "GET /me/device-channels": apps(appOf(TEAM, "platform")),
    "POST /teams/{id}/channels/{channel}/devices": () => {
      tries += 1;
      return tries === 1 ? { status: 409, text: "you have 20 devices linked here" } : pass;
    },
  });
  open();
  const button = await screen.findByRole("button", { name: "Link this Mac" });
  await userEvent.click(button);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "It was not linked: you have 20 devices linked here",
  );
  expect(assign).not.toHaveBeenCalled();
  await userEvent.click(button);
  await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
});

it("asks again when the teams could not be read", async () => {
  let tries = 0;
  brain({
    ...signedIn([]),
    "GET /me/device-channels": () => {
      tries += 1;
      return tries === 1 ? { status: 500, text: "down" } : apps(appOf(TEAM, "platform"));
    },
  });
  open();
  const again = await screen.findByRole("button", { name: /try again|retry/i });
  expect(screen.queryByText(/the app is on/i)).not.toBeInTheDocument(); // which nobody knows yet
  await userEvent.click(again);
  expect(await title("Link this Mac to platform?")).toBeInTheDocument();
});

it("gives a member a link for their admin when no team has the app", async () => {
  const writeText = vi.fn<(t: string) => Promise<void>>().mockResolvedValueOnce(undefined);
  brain({ ...signedIn([]), "GET /me/device-channels": apps() });
  open();
  expect(await title("platform hasn't turned the app on yet")).toBeInTheDocument();
  const user = userEvent.setup();
  vi.spyOn(navigator.clipboard, "writeText").mockImplementation(writeText);
  const copy = await screen.findByRole("button", { name: "Copy a link for your admin" });
  // There before it says something: one that comes with its words is not read out.
  const status = screen.getByRole("status");
  expect(status).toBeEmptyDOMElement();
  await user.click(copy);
  expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
  expect(status).toHaveTextContent("Copied");
  expect(writeText).toHaveBeenCalledWith(`https://dash.example/ui/link?team=${TEAM}`);
  expect(screen.queryByRole("button", { name: "Turn it on" })).not.toBeInTheDocument();

  // Copied again, it is said again: words that stay the same are not read out.
  let copied = () => {};
  writeText.mockReturnValueOnce(new Promise((done) => (copied = done)));
  await user.click(screen.getByRole("button", { name: "Copied" }));
  expect(status).toBeEmptyDOMElement();
  copied();
  await waitFor(() => expect(status).toHaveTextContent("Copied"));

  // Refused, the link itself is shown to copy by hand.
  writeText.mockRejectedValueOnce(new Error("no"));
  await user.click(screen.getByRole("button", { name: "Copied" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    `https://dash.example/ui/link?team=${TEAM}`,
  );
});

const agents: Reply = { body: { items: [{ id: "a1", name: "helper" }] } };
const made: Reply = { status: 201, body: { id: "c9", name: "Openarity app", provider: "device" } };

async function pickHelper() {
  await userEvent.click(await screen.findByRole("button", { name: /^answered by/i }));
  await userEvent.click(await screen.findByRole("option", { name: "helper" }));
}

it("lets an admin turn it on there and then, and goes on to the link", async () => {
  let on = false;
  const seen = brain({
    ...signedIn(["channel:write"]),
    "GET /me/device-channels": () => (on ? apps(appOf(TEAM, "platform")) : apps()),
    "GET /teams/{id}/agents": agents,
    "POST /teams/{id}/channels": () => {
      on = true;
      return made;
    },
  });
  open();
  expect(await title("platform hasn't turned the app on yet")).toBeInTheDocument();
  await userEvent.click(await screen.findByRole("button", { name: "Turn it on" }));
  expect(screen.getByRole("alert")).toHaveTextContent("Choose the agent that answers it.");
  expect(seen.some((s) => s.method === "POST")).toBe(false);

  await pickHelper();
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  expect(await title("Link this Mac to platform?")).toBeInTheDocument();
  expect(JSON.parse(String(seen.find((s) => s.method === "POST")?.body))).toEqual({
    provider: "device",
    name: "Openarity app",
    agent_id: "a1",
  });
});

// It is on, and only reading which teams have it failed: a button that says
// "Turning it on…" for ever would have them press Connect again for nothing.
it("asks again when it was turned on and the teams could not be read after", async () => {
  let on = false;
  let down = false;
  const seen = brain({
    ...signedIn(["channel:write"]),
    "GET /me/device-channels": () =>
      down ? { status: 500, text: "down" } : on ? apps(appOf(TEAM, "platform")) : apps(),
    "GET /teams/{id}/agents": agents,
    "POST /teams/{id}/channels": () => {
      on = true;
      down = true;
      return made;
    },
  });
  open();
  await pickHelper();
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  const again = await screen.findByRole("button", { name: /try again|retry/i });
  expect(screen.getByText("The app is on for your team now.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /turning it on/i })).not.toBeInTheDocument();
  down = false;
  await userEvent.click(again);
  expect(await title("Link this Mac to platform?")).toBeInTheDocument();
  expect(seen.filter((s) => s.method === "POST")).toHaveLength(1);
});

it("turns it on for the team a member's link names, with no computer to link", async () => {
  let on = false;
  brain({
    ...signedIn(["channel:write"]),
    "GET /me/device-channels": () => (on ? apps(appOf(TEAM, "platform", { id: "c9" })) : apps()),
    "GET /teams/{id}/agents": agents,
    "POST /teams/{id}/channels": () => {
      on = true;
      return made;
    },
  });
  open(`/ui/link?team=${TEAM}`);
  expect(await title("Turn the app on for platform")).toBeInTheDocument();
  await pickHelper();
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  expect(await title("The app is on for platform")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Give it more agents to call" })).toHaveAttribute(
    "href",
    "/ui/channels/c9",
  );
});

// An admin of two teams, with the other one open: what the page leads to is
// about the team the link names.
it("opens the team it was turned on for before it leads to the team's channel", async () => {
  const two = [memberOf(OTHER, "Acme"), memberOf(TEAM, "platform")];
  brain({
    ...signedIn(["channel:write"], two),
    "GET /teams": { body: { items: two } },
    "GET /me/device-channels": apps(appOf(TEAM, "platform", { id: "c9" })),
    "GET /teams/{id}/channels": (s) => ({
      body: {
        items: s.path.includes(TEAM)
          ? [{ id: "c9", name: "Openarity app", provider: "device", bot_agents: [] }]
          : [],
      },
    }),
    "GET /teams/{id}/channels/{channel}/bots": { body: { items: [] } },
  });
  window.sessionStorage.setItem("openarity.team", OTHER);
  open(`/ui/link?team=${TEAM}`);
  await userEvent.click(await screen.findByRole("link", { name: "Give it more agents to call" }));
  expect(await title("Openarity app")).toBeInTheDocument();
  expect(screen.queryByText("This channel isn't in the team")).not.toBeInTheDocument();
});

it("says what adding agents takes to someone who may not", async () => {
  brain({
    ...signedIn([]),
    "GET /me/device-channels": apps(appOf(TEAM, "platform", { id: "c9" })),
  });
  open(`/ui/link?team=${TEAM}`);
  expect(await title("The app is on for platform")).toBeInTheDocument();
  expect(screen.getByRole("note")).toHaveTextContent(/needs channel:write: ask an admin/);
  expect(screen.queryByRole("link")).not.toBeInTheDocument();
});

// A super admin sees every team, and is a member of some, or of none. Only a
// member links a computer, so their own teams' channels are not where to look.
it("tells a super admin of a team they are not in, and turns its app on once", async () => {
  let on = false;
  const seen = brain({
    ...signedIn([], [memberOf(OTHER, "Acme")]),
    "GET /teams": {
      body: {
        items: [
          { id: OTHER, name: "Acme" },
          { id: TEAM, name: "platform" },
        ],
      },
    },
    "GET /teams/{id}/permissions": { body: { actions: [], super_admin: true } },
    "GET /me/device-channels": apps(),
    "GET /teams/{id}/agents": agents,
    "GET /teams/{id}/channels": () => ({
      body: { items: on ? [{ id: "c9", name: "Openarity app", provider: "device" }] : [] },
    }),
    "POST /teams/{id}/channels": () => {
      on = true;
      return made;
    },
  });
  open(`/ui/link?team=${TEAM}`);
  expect(await title("Turn the app on for platform")).toBeInTheDocument();
  await pickHelper();
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  expect(await title("The app is on for platform")).toHaveFocus();
  expect(screen.getByText(/You aren't one of them/)).toBeInTheDocument();
  expect(seen.filter((s) => s.method === "POST")).toHaveLength(1);

  // Opened again it is on already, and offers no form that the brain refuses.
  cleanup();
  open(`/ui/link?team=${TEAM}`);
  expect(await title("The app is on for platform")).toBeInTheDocument();
});

it("offers a super admin with a computer to link the teams they are in alone", async () => {
  const everyTeam = { body: { items: [{ id: TEAM, name: "platform" }, GARDEN] } };
  brain({
    ...signedIn(["channel:write"], [GARDEN]),
    "GET /teams": everyTeam,
    "GET /me/device-channels": apps(),
    "GET /teams/{id}/agents": agents,
  });
  open();
  expect(await title("Garden Club hasn't turned the app on yet")).toBeInTheDocument();
  expect(screen.queryByRole("combobox", { name: "Team" })).not.toBeInTheDocument();

  cleanup();
  brain({ ...signedIn([], []), "GET /teams": everyTeam, "GET /me/device-channels": apps() });
  open();
  expect(await title("You are in no team yet")).toBeInTheDocument();

  // Nor is a team they are not in one of theirs that has no app.
  cleanup();
  brain({
    ...signedIn([]),
    "GET /teams": everyTeam,
    "GET /me/device-channels": apps(appOf(TEAM, "platform")),
  });
  open();
  await title("Link this Mac to platform?");
  await screen.findByText("me"); // who they are is read, and with it their teams
  expect(screen.queryByText(/hasn't turned the app on/)).not.toBeInTheDocument();
});

// A page that says "turn it on", or "isn't one of yours", because a read failed
// sends an admin to do what is done already, or to nobody.
it.each(["GET /me/device-channels", "GET /whoami", "GET /teams"])(
  "asks again on an admin's page when %s failed",
  async (route) => {
    let down = true;
    const routes: Record<string, Reply> = {
      ...signedIn(["channel:write"]),
      "GET /me/device-channels": apps(appOf(TEAM, "platform", { id: "c9" })),
    };
    brain({
      ...routes,
      [route]: () => (down ? { status: 500, text: "down" } : (routes[route] as Reply)),
    });
    open(`/ui/link?team=${TEAM}`);
    const again = await screen.findByRole("button", { name: /try again|retry/i });
    expect(await title("Turn the app on")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Turn it on" })).not.toBeInTheDocument();
    down = false;
    await userEvent.click(again);
    expect(await title("The app is on for platform")).toBeInTheDocument();
  },
);

it("says so when the team a link names isn't theirs", async () => {
  brain({
    ...signedIn(["channel:write"]),
    "GET /me/device-channels": apps(),
    "GET /teams/{id}": { status: 404, text: "not found" },
  });
  open(`/ui/link?team=${OTHER}`);
  expect(await title("This team isn't one of yours")).toBeInTheDocument();
});

it("says so when they are in no team", async () => {
  let down = true;
  brain({
    ...signedIn([]),
    "GET /teams": { body: { items: [] } },
    "GET /whoami": () =>
      down ? { status: 500, text: "down" } : { body: { id: "u-me", subject: "me", teams: [] } },
    "GET /me/device-channels": apps(),
  });
  open();
  // Not that they are in none, while it is not known.
  const again = await screen.findByRole("button", { name: /try again|retry/i });
  expect(await title("Link this Mac")).toBeInTheDocument();
  down = false;
  await userEvent.click(again);
  expect(await title("You are in no team yet")).toBeInTheDocument();
});

// The app opens a new tab, which never has a session. The page signs the
// person in by itself, once: a session the brain refuses must not send them to
// the provider for ever.
it("signs them in by itself, once, and lets someone else in instead", async () => {
  const begin = vi.spyOn(oidc, "beginLogin").mockResolvedValue(undefined);
  brain({
    ...signedIn([]),
    "GET /auth/config": {
      body: { dev_token_accepted: false, oidc: { issuer: "https://id.example", client_id: "o" } },
    },
    "GET /me/device-channels": apps(appOf(TEAM, "platform")),
  });
  const here = `/ui/link${ASK.slice("/ui/link".length)}`;
  // As after a sign-in from here: it has started by itself once.
  window.sessionStorage.setItem("openarity.signin.auto", here);
  open();
  await title("Link this Mac to platform?");

  // Someone else's session: signed out here, and asked for afresh, or the
  // provider would let the same person in again.
  await userEvent.click(screen.getByRole("button", { name: "Not you?" }));
  expect(await title("Sign in to link this Mac")).toBeInTheDocument();
  expect(getToken()).toBeNull();
  await waitFor(() => expect(begin.mock.calls).toEqual([["https://id.example", "o", here]]));

  // Back from the provider, or reloaded, it waits for a press: going on by
  // itself would send them forward again. The press is still for someone else.
  cleanup();
  open();
  act(() => setToken(null));
  const press = await screen.findByRole("button", { name: "Sign in" });
  expect(begin).toHaveBeenCalledTimes(1);
  await userEvent.click(press);
  expect(begin).toHaveBeenCalledTimes(2);
  expect(asksAfresh()).toBe(true);
});

it("signs them out where the browser keeps nothing for the tab", async () => {
  brain({ ...signedIn([]), "GET /me/device-channels": apps(appOf(TEAM, "platform")) });
  open();
  await title("Link this Mac to platform?");
  vi.spyOn(window, "sessionStorage", "get").mockImplementation(() => {
    throw new DOMException("blocked", "SecurityError");
  });
  await userEvent.click(screen.getByRole("button", { name: "Not you?" }));
  expect(await title("Sign in to link this Mac")).toBeInTheDocument();
  expect(getToken()).toBeNull();
});

it("starts the sign-in once for an address, however often it comes back without a session", async () => {
  const begin = vi.spyOn(oidc, "beginLogin").mockResolvedValue(undefined);
  const routes = {
    "GET /auth/config": {
      body: { dev_token_accepted: false, oidc: { issuer: "https://id.example", client_id: "o" } },
    },
  };
  for (const _ of ["the first time", "back again"]) {
    brain(routes);
    open();
    act(() => setToken(null));
    const main = (await screen.findAllByRole("main")).at(-1) as HTMLElement;
    expect(await within(main).findByRole("button", { name: /sign in|redirecting/i })).toBeVisible();
  }
  expect(begin).toHaveBeenCalledTimes(1);
  expect(asksAfresh()).toBe(false);
});
