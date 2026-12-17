import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import type { MCPServer } from "@/api/types";
import { discoveryOf, serverRequest } from "@/lib/server-draft";
import { brain, type Seen, STAMP, showAt, TEAM, team } from "@/test/brain";

const toasts = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast: toasts, Toaster: () => null }));

const { Route, serversFinding } = await import("@/routes/ui.servers.index");
/** The screen under a router, since it reads what a sign-in came back with from its address. */
function showServers(at = "/ui/servers/") {
  return showAt(at, [["/ui/servers/", Route]]);
}

afterEach(() => {
  toasts.success.mockClear();
  toasts.error.mockClear();
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const github = {
  id: "m1",
  team_id: TEAM,
  name: "github",
  url: "https://mcp.example.com",
  auth_secret_ref: `teams/${TEAM}/mcp/github#token`,
  env: {},
  auth_kind: "static" as const,
  bare: false,
  discovered_at: STAMP,
  last_discovery_at: STAMP,
  last_discovery_error: null,
  created_at: STAMP,
  updated_at: STAMP,
};

const summary = {
  runs_24h: { queued: 0, running: 0, succeeded: 0, failed: 0, cancelled: 0 },
  sessions: 0,
  waiting_senders: 0,
  servers_failing: 0,
  agents: 0,
};

const servers = {
  "GET /teams/{id}/mcp-servers": { body: { items: [github] } },
  "GET /teams/{id}/summary": { body: summary },
};

const base = {
  name: "github",
  client: "auto" as const,
  transport: "url" as const,
  url: "",
  authRef: "",
  command: "",
  env: [],
  vars: "",
  egress: "",
  bare: false,
  token: "",
  auth: "token" as const,
  clientId: "",
  clientSecret: "",
  clientSecretRef: "",
  scopes: "",
};

const ref = (name: string, r: string) => ({ kind: "reference" as const, name, ref: r });
const val = (name: string, v: string) => ({ kind: "value" as const, name, value: v, stored: null });

/** The row a server's name sits in. */
function rowOf(name: string): HTMLElement {
  return screen.getByRole("button", { name }).closest("tr") as HTMLElement;
}

/** Opens a server's sheet from its row. */
async function opened(name: string): Promise<HTMLElement> {
  await userEvent.click(await screen.findByRole("button", { name }));
  return screen.findByRole("dialog", { name: new RegExp(name) });
}

describe("the register form", () => {
  it("sends a url server's URL and reference, and nothing else", () => {
    expect(
      serverRequest({ ...base, url: " https://a.b ", authRef: "teams/t/mcp/g#k", command: "npx" }),
    ).toEqual({
      name: "github",
      url: "https://a.b",
      auth_secret_ref: "teams/t/mcp/g#k",
    });
  });

  // A line per argument: splitting on spaces would break any argument that
  // holds one, such as a path.
  it("refuses a whole command line on its first line, and names the fix", () => {
    const said = serverRequest({
      ...base,
      transport: "command",
      command: "npx -y mcp-mail-server",
    });
    expect(said).toMatch(/on its own line/);
  });

  it("sends a command one argument per line, and its environment", () => {
    expect(
      serverRequest({
        ...base,
        transport: "command",
        command: "npx\n-y\n\n/srv/My Files\n",
        env: [ref("TOKEN", "teams/t/mcp/f#k"), val("", ""), ref(" OTHER ", " r#k ")],
        bare: true,
      }),
    ).toEqual({
      name: "github",
      bare: true,
      command: ["npx", "-y", "/srv/My Files"],
      env: { TOKEN: "teams/t/mcp/f#k", OTHER: "r#k" },
    });
  });

  it.each([
    ["no name", { ...base, name: "  ", url: "https://a.b" }, /name/],
    ["no URL", { ...base }, /URL/],
    ["no command", { ...base, transport: "command" as const }, /command/],
    [
      "a reference row with no reference",
      { ...base, transport: "command" as const, command: "npx", env: [ref("TOKEN", "")] },
      /Give TOKEN a reference/,
    ],
    [
      "a value row with nothing typed or stored",
      { ...base, transport: "command" as const, command: "npx", env: [val("TOKEN", "")] },
      /Type TOKEN's value/,
    ],
    [
      "a variable with no name",
      { ...base, transport: "command" as const, command: "npx", env: [ref(" ", "r#k")] },
      /Name each variable/,
    ],
    [
      "a variable the brain cannot set",
      { ...base, transport: "command" as const, command: "npx", env: [val("MY-VAR", "x")] },
      /not a variable's name/,
    ],
    [
      "a variable named twice",
      {
        ...base,
        transport: "command" as const,
        command: "npx",
        env: [ref("TOKEN", "r#k"), val("TOKEN", "x")],
      },
      /twice/,
    ],
  ])("refuses %s before anything is sent", (_, draft, said) => {
    const got = serverRequest(draft);
    expect(typeof got).toBe("string");
    expect(got).toMatch(said);
  });
});

// A failure stays until a discovery works; a server never asked is neither.
describe("where a server's discovery stands", () => {
  it.each([
    [{}, "answered"],
    [{ last_discovery_error: "timed out" }, "failed"],
    [{ last_discovery_error: "timed out", discovered_at: null }, "failed"],
    [{ discovered_at: null, last_discovery_at: null }, "not discovered"],
    // A command server runs in the team's sandbox, so it is asked like any other.
    [{ url: undefined, command: ["npx", "srv"] }, "answered"],
    [{ url: undefined, command: ["npx", "srv"], last_discovery_error: "not ready" }, "failed"],
  ])("%o is %s", (patch, said) => {
    expect(discoveryOf({ ...github, ...patch } as MCPServer)).toBe(said);
  });
});

describe("the servers list", () => {
  it("says how each server last answered, and when it was asked", async () => {
    brain({
      ...team([]),
      ...servers,
      "GET /teams/{id}/mcp-servers": {
        body: {
          items: [
            github,
            {
              ...github,
              id: "m2",
              name: "linear",
              last_discovery_error: "the server did not answer in time",
            },
            {
              ...github,
              id: "m3",
              name: "files",
              discovered_at: null,
              last_discovery_at: null,
            },
          ],
        },
      },
    });
    showServers();

    await screen.findByRole("button", { name: "github" });
    expect(within(rowOf("github")).getByText("answered")).toBeInTheDocument();
    expect(within(rowOf("linear")).getByText("failed")).toBeInTheDocument();
    expect(within(rowOf("files")).getByText("not discovered")).toBeInTheDocument();
    expect(within(rowOf("files")).getByText("Never")).toBeInTheDocument();
  });

  it("says under its title how many failed their last discovery", async () => {
    brain({
      ...team([]),
      ...servers,
      "GET /teams/{id}/summary": { body: { ...summary, servers_failing: 2 } },
    });
    showServers();
    expect(await screen.findByText("2 servers failed their last discovery.")).toBeInTheDocument();
  });

  it("says why the servers could not be listed", async () => {
    brain({
      ...team([]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { status: 500, text: "the store is down" },
    });
    showServers();
    expect(await screen.findByRole("alert")).toHaveTextContent("the store is down");
  });
});

describe("what may be done", () => {
  it("offers no write action without tool:write, and says what it takes", async () => {
    brain({ ...team(["skill:write", "agent:write"]), ...servers });
    showServers();

    await screen.findByRole("button", { name: "github" });
    expect(await screen.findByText("tool:write")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /register server/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /^discover$/i })).toBeNull();

    const sheet = await opened("github");
    for (const name of [/^discover$/i, /^edit$/i, /^delete$/i]) {
      expect(within(sheet).queryByRole("button", { name })).toBeNull();
    }
  });

  it("offers register and discover on the list, and edit and delete on the server", async () => {
    brain({ ...team(["tool:write"]), ...servers });
    showServers();

    expect(await screen.findByRole("button", { name: /register server/i })).toBeInTheDocument();
    expect(
      within(rowOf("github")).getByRole("button", { name: /^discover$/i }),
    ).toBeInTheDocument();
    const sheet = await opened("github");
    for (const name of [/^discover$/i, /^edit$/i, /^delete$/i]) {
      expect(within(sheet).getByRole("button", { name })).toBeInTheDocument();
    }
  });

  // A command server runs in the team's sandbox, so it is asked as a URL is.
  it("discovers a command server from its row", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": {
        body: {
          items: [{ ...github, id: "m2", name: "files", url: undefined, command: ["npx", "srv"] }],
        },
      },
      "POST /teams/{id}/mcp-servers/{sid}/discover": { body: { items: [] } },
    });
    showServers();

    await screen.findByRole("button", { name: "files" });
    await userEvent.click(within(rowOf("files")).getByRole("button", { name: /^discover$/i }));
    await waitFor(() =>
      expect(seen.find((s) => s.method === "POST")?.path).toBe(
        `/teams/${TEAM}/mcp-servers/m2/discover`,
      ),
    );
    expect(screen.queryByText(/HTTP bridge/)).toBeNull();
  });

  it("says under its title which servers nobody has asked, when none failed", async () => {
    const never = { ...github, discovered_at: null, last_discovery_at: null };
    brain({
      ...team([]),
      ...servers,
      "GET /teams/{id}/mcp-servers": {
        body: {
          items: [
            github,
            { ...never, id: "m2", name: "statuspage" },
            { ...never, id: "m3", name: "files", url: undefined, command: ["npx", "srv"] },
          ],
        },
      },
    });
    showServers();
    // The command server is counted: it can be asked now.
    expect(
      await screen.findByText("2 servers have never been asked for their tools."),
    ).toBeVisible();
  });

  it("puts a failed discovery before servers nobody has asked", () => {
    const never = { ...github, discovered_at: null, last_discovery_at: null } as MCPServer;
    expect(serversFinding(1, [never])).toBe("1 server failed its last discovery.");
    expect(serversFinding(0, [never, never])).toBe(
      "2 servers have never been asked for their tools.",
    );
    expect(serversFinding(0, [github as MCPServer])).toBeNull();
  });
});

describe("discovering a server from its row", () => {
  function lists(seen: Seen[]) {
    return seen.filter((s) => s.method === "GET" && s.path.endsWith("/mcp-servers")).length;
  }

  it("asks that server, then reads the list again", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers/{sid}/discover": {
        body: { items: [{ name: "search_code", description: "", input_schema: {} }] },
      },
    });
    showServers();

    await screen.findByRole("button", { name: "github" });
    const before = lists(seen);
    await userEvent.click(within(rowOf("github")).getByRole("button", { name: /^discover$/i }));

    await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(true));
    expect(seen.find((s) => s.method === "POST")?.path).toBe(
      `/teams/${TEAM}/mcp-servers/m1/discover`,
    );
    await waitFor(() => expect(lists(seen)).toBeGreaterThan(before));
  });

  // The brain records a failed discovery on the server, so the row must be
  // read again to say it failed.
  it("reads the list again when the server does not answer", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers/{sid}/discover": {
        status: 502,
        text: "the server did not answer in time",
      },
    });
    showServers();

    await screen.findByRole("button", { name: "github" });
    const before = lists(seen);
    await userEvent.click(within(rowOf("github")).getByRole("button", { name: /^discover$/i }));
    await waitFor(() => expect(lists(seen)).toBeGreaterThan(before));
  });
});

describe("a server's sheet", () => {
  // A tool's name and description are the server's words, and so is its
  // refusal. They are shown as text, so markup in them is inert.
  it("shows the server's tools, references and last error as text", async () => {
    brain({
      ...team([]),
      ...servers,
      "GET /teams/{id}/mcp-servers": {
        body: { items: [{ ...github, last_discovery_error: "<b>refused</b>" }] },
      },
      "GET /teams/{id}/mcp-servers/{serverID}/tools": {
        body: {
          items: [
            {
              name: "search_code",
              description: '<img src=x onerror="alert(1)">',
              input_schema: {},
            },
          ],
        },
      },
    });
    showServers();

    const sheet = await opened("github");
    expect(await within(sheet).findByText("search_code")).toBeInTheDocument();
    expect(within(sheet).getByText('<img src=x onerror="alert(1)">')).toBeInTheDocument();
    expect(within(sheet).getByText("<b>refused</b>")).toBeInTheDocument();
    expect(sheet.querySelector("img, b")).toBeNull();
    expect(within(sheet).getByText(`teams/${TEAM}/mcp/github#token`)).toBeInTheDocument();
  });

  it("opens from the keyboard", async () => {
    brain({ ...team([]), ...servers });
    showServers();

    await screen.findByRole("button", { name: "github" });
    rowOf("github").focus();
    await userEvent.keyboard("{Enter}");
    expect(await screen.findByRole("dialog", { name: /github/ })).toBeInTheDocument();
  });

  it("deletes the server once it is confirmed, and shows the brain's refusal", async () => {
    let held = true;
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "DELETE /teams/{id}/mcp-servers/{serverID}": () =>
        held ? { status: 409, text: "the MCP server is granted to an agent" } : { status: 204 },
    });
    showServers();

    const sheet = await opened("github");
    await userEvent.click(within(sheet).getByRole("button", { name: /^delete$/i }));
    expect(seen.some((s) => s.method === "DELETE")).toBe(false);

    const confirm = await screen.findByRole("dialog", { name: "Delete github?" });
    await userEvent.click(within(confirm).getByRole("button", { name: /^delete$/i }));
    expect(await within(confirm).findByRole("alert")).toHaveTextContent("granted to an agent");

    held = false;
    await userEvent.click(within(confirm).getByRole("button", { name: /^delete$/i }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(seen.filter((s) => s.method === "DELETE").map((s) => s.path)).toEqual([
      `/teams/${TEAM}/mcp-servers/m1`,
      `/teams/${TEAM}/mcp-servers/m1`,
    ]);
  });
});

describe("registering a server", () => {
  it("sends what the form describes, and shows the brain's refusal", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers": {
        status: 400,
        text: "a url server's address may not carry a password",
      },
    });
    showServers();

    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "linear");
    await userEvent.type(screen.getByRole("textbox", { name: /^url$/i }), "https://mcp.linear.app");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent("may not carry a password");
    const post = seen.find((s) => s.method === "POST");
    expect(JSON.parse(String(post?.body))).toEqual({
      name: "linear",
      url: "https://mcp.linear.app",
    });
  });

  it("keeps a typed token in the secret store, names it, and asks the server for its tools", async () => {
    const linear = { ...github, id: "m9", name: "linear", url: "https://mcp.linear.app" };
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "PUT /teams/{id}/mcp-secrets/{name}": { status: 204 },
      "POST /teams/{id}/mcp-servers": { status: 201, body: linear },
      "POST /teams/{id}/mcp-servers/{sid}/discover": { body: { items: [] } },
    });
    showServers();

    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "linear");
    await userEvent.type(screen.getByRole("textbox", { name: /^url$/i }), "https://mcp.linear.app");
    await userEvent.type(screen.getByLabelText(/^token$/i), "lin-secret-value");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    await waitFor(() => expect(seen.some((s) => s.path.endsWith("/discover"))).toBe(true));
    const writes = seen.filter((s) => s.method !== "GET");
    // The server first, so the brain refuses a bad one before any secret is written.
    expect(writes.map((s) => `${s.method} ${s.path}`)).toEqual([
      `POST /teams/${TEAM}/mcp-servers`,
      `PUT /teams/${TEAM}/mcp-secrets/linear`,
      `POST /teams/${TEAM}/mcp-servers/m9/discover`,
    ]);
    expect(JSON.parse(String(writes[1]?.body))).toEqual({ values: { token: "lin-secret-value" } });
    const server = String(writes[0]?.body);
    expect(JSON.parse(server)).toEqual({
      name: "linear",
      url: "https://mcp.linear.app",
      auth_secret_ref: `teams/${TEAM}/mcp/linear#token`,
    });
    expect(server).not.toContain("lin-secret-value");
  });

  async function registerMail() {
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "mail");
    await userEvent.click(screen.getByRole("radio", { name: /a command/i }));
    await userEvent.type(screen.getByRole("textbox", { name: /^command$/i }), "npx");
    await userEvent.click(screen.getByRole("button", { name: /add a variable/i }));
    await userEvent.type(screen.getByRole("textbox", { name: "Variable 1 name" }), "IMAP_PASS");
    await userEvent.type(screen.getByLabelText("Variable 1 value"), " hunter2");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));
  }

  it("keeps a typed environment value in the secret store, and names it", async () => {
    const mail = { ...github, id: "m8", name: "mail", url: undefined, command: ["npx"] };
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "PUT /teams/{id}/mcp-secrets/{name}": { status: 204 },
      "POST /teams/{id}/mcp-servers": { status: 201, body: mail },
    });
    showServers();
    await registerMail();

    await waitFor(() => expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(true));
    const writes = seen.filter((s) => s.method !== "GET");
    expect(writes.map((s) => `${s.method} ${s.path}`)).toEqual([
      `POST /teams/${TEAM}/mcp-servers`,
      `PUT /teams/${TEAM}/mcp-secrets/mail-env-IMAP_PASS`,
    ]);
    // A credential goes as it was typed, its space too.
    expect(JSON.parse(String(writes[1]?.body))).toEqual({ values: { value: " hunter2" } });
    const server = String(writes[0]?.body);
    expect(JSON.parse(server)).toEqual({
      name: "mail",
      command: ["npx"],
      env: { IMAP_PASS: `teams/${TEAM}/mcp/mail-env-IMAP_PASS#value` },
    });
    expect(server).not.toContain("hunter2");
  });

  it("writes no token whose secret another server's could share, and says why", async () => {
    const seen = brain({ ...team(["tool:write"]), ...servers });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    // x-env-Y is server x's variable Y: writing it would replace x's value.
    await userEvent.type(screen.getByLabelText(/^name$/i), "x-env-Y");
    await userEvent.type(screen.getByRole("textbox", { name: /^url$/i }), "https://mcp.linear.app");
    await userEvent.type(screen.getByLabelText(/^token$/i), "t");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent("cannot keep a token or value here");
    expect(seen.some((s) => s.method !== "GET")).toBe(false);
  });

  it("writes no value whose secret another server's could share, and says why", async () => {
    const seen = brain({ ...team(["tool:write"]), ...servers });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "mail-env-x");
    await userEvent.click(screen.getByRole("radio", { name: /a command/i }));
    await userEvent.type(screen.getByRole("textbox", { name: /^command$/i }), "npx");
    await userEvent.click(screen.getByRole("button", { name: /add a variable/i }));
    await userEvent.type(screen.getByRole("textbox", { name: "Variable 1 name" }), "IMAP_PASS");
    await userEvent.type(screen.getByLabelText("Variable 1 value"), "hunter2");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent("cannot keep a token or value here");
    expect(seen.some((s) => s.method !== "GET")).toBe(false);
  });

  it("writes no secret when the brain refuses the server", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers": { status: 409, text: "a server named mail already exists" },
    });
    showServers();
    await registerMail();

    expect(await screen.findByRole("alert")).toHaveTextContent("already exists");
    expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(false);
  });

  it("stays open on a server saved while its value was not, and writes it again on Save", async () => {
    const mail = {
      ...github,
      id: "m8",
      name: "mail",
      url: undefined,
      auth_secret_ref: undefined,
      command: ["npx"],
      env: { IMAP_PASS: `teams/${TEAM}/mcp/mail-env-IMAP_PASS#value` },
    };
    let down = true;
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers": { status: 201, body: mail },
      "PUT /teams/{id}/mcp-servers/{sid}": { body: mail },
      "PUT /teams/{id}/mcp-secrets/{name}": () =>
        down ? { status: 503, text: "the secret store is unavailable." } : { status: 204 },
    });
    showServers();
    await registerMail();

    const dialog = await screen.findByRole("dialog", { name: /edit server/i });
    expect(within(dialog).getByRole("alert")).toHaveTextContent(
      "Saved mail, but IMAP_PASS's value was not kept: the secret store is unavailable. Press Save to try again.",
    );
    // What was typed is still there to write again.
    expect(within(dialog).getByLabelText("Variable 1 value")).toHaveValue(" hunter2");
    expect(toasts.success).not.toHaveBeenCalled();

    down = false;
    seen.length = 0;
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    await waitFor(() => expect(toasts.success).toHaveBeenCalledWith("Registered mail"));
    // The server saved stays the one saved: replaced, not registered twice.
    const writes = seen.filter((s) => s.method !== "GET");
    expect(writes.map((s) => `${s.method} ${s.path}`)).toEqual([
      `PUT /teams/${TEAM}/mcp-servers/m8`,
      `PUT /teams/${TEAM}/mcp-secrets/mail-env-IMAP_PASS`,
    ]);
    expect(JSON.parse(String(writes[1]?.body))).toEqual({ values: { value: " hunter2" } });
    expect(screen.queryByRole("dialog", { name: /edit server/i })).toBeNull();
  });

  it("names every value not kept, and each reason once", async () => {
    const mail = { ...github, id: "m8", name: "mail", url: undefined, command: ["npx"] };
    brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers": { status: 201, body: mail },
      "PUT /teams/{id}/mcp-secrets/{name}": (s) =>
        s.path.endsWith("-A")
          ? { status: 403, text: "this takes tool:write" }
          : { status: 503, text: "the secret store is unavailable" },
    });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "mail");
    await userEvent.click(screen.getByRole("radio", { name: /a command/i }));
    await userEvent.type(screen.getByRole("textbox", { name: /^command$/i }), "npx");
    for (const [i, v] of ["A", "B", "C"].entries()) {
      await userEvent.click(screen.getByRole("button", { name: /add a variable/i }));
      await userEvent.type(screen.getByRole("textbox", { name: `Variable ${i + 1} name` }), v);
      await userEvent.type(screen.getByLabelText(`Variable ${i + 1} value`), "x");
    }
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    const dialog = await screen.findByRole("dialog", { name: /edit server/i });
    expect(within(dialog).getByRole("alert")).toHaveTextContent(
      "A's value, B's value, and C's value were not kept: this takes tool:write; the secret store is unavailable.",
    );
  });

  it("shows the server it saved once a form that kept a value back is closed, and says what it lacks", async () => {
    const mail = { ...github, id: "m8", name: "mail", url: undefined, command: ["npx"] };
    brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [github, mail] } },
      "POST /teams/{id}/mcp-servers": { status: 201, body: mail },
      "PUT /teams/{id}/mcp-secrets/{name}": {
        status: 503,
        text: "the secret store is unavailable",
      },
    });
    showServers();
    await registerMail();
    const dialog = await screen.findByRole("dialog", { name: /edit server/i });
    await userEvent.click(within(dialog).getByRole("button", { name: /^cancel$/i }));
    expect(await screen.findByRole("dialog", { name: /mail/ })).toBeVisible();
    // Closed, what was typed is gone: the server names a secret that holds nothing yet.
    expect(toasts.error).toHaveBeenCalledWith(
      "mail is saved without IMAP_PASS's value: edit it and type it again.",
    );
    expect(toasts.success).not.toHaveBeenCalled();
  });

  it("says nothing more when a form with nothing kept back is closed", async () => {
    brain({ ...team(["tool:write"]), ...servers });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.click(screen.getByRole("button", { name: /^cancel$/i }));
    expect(toasts.error).not.toHaveBeenCalled();
  });

  it("refuses a variable the brain cannot set before anything is written", async () => {
    const seen = brain({ ...team(["tool:write"]), ...servers });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "mail");
    await userEvent.click(screen.getByRole("radio", { name: /a command/i }));
    await userEvent.type(screen.getByRole("textbox", { name: /^command$/i }), "npx");
    await userEvent.click(screen.getByRole("button", { name: /add a variable/i }));
    await userEvent.type(screen.getByRole("textbox", { name: "Variable 1 name" }), "1VAR");
    await userEvent.type(screen.getByLabelText("Variable 1 value"), "x");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent("1VAR is not a variable's name");
    expect(seen.some((s) => s.method !== "GET")).toBe(false);
  });

  it("keeps nothing typed once a registration is cancelled", async () => {
    brain({ ...team(["tool:write"]), ...servers });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "linear");
    await userEvent.type(screen.getByLabelText(/^token$/i), "lin-secret-value");
    await userEvent.click(screen.getByRole("button", { name: /^cancel$/i }));
    await userEvent.click(screen.getByRole("button", { name: /register server/i }));
    expect(screen.getByLabelText(/^name$/i)).toHaveValue("");
    expect(screen.getByLabelText(/^token$/i)).toHaveValue("");
  });

  it("asks no tools of a server whose token the secret store did not take, and says so", async () => {
    const linear = { ...github, id: "m9", name: "linear", url: "https://mcp.linear.app" };
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers": { status: 201, body: linear },
      "PUT /teams/{id}/mcp-secrets/{name}": {
        status: 503,
        text: "the secret store is unavailable",
      },
    });
    showServers();

    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "linear");
    await userEvent.type(screen.getByRole("textbox", { name: /^url$/i }), "https://mcp.linear.app");
    await userEvent.type(screen.getByLabelText(/^token$/i), "x");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Saved linear, but the token was not kept",
    );
    expect(seen.some((s) => s.path.endsWith("/discover"))).toBe(false);
  });

  it("writes no token for a server the brain refuses by its name", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "POST /teams/{id}/mcp-servers": {
        status: 400,
        text: "name must be 1-64 letters, digits, hyphens or underscores",
      },
    });
    showServers();

    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "linear.prod");
    await userEvent.type(screen.getByRole("textbox", { name: /^url$/i }), "https://mcp.linear.app");
    await userEvent.type(screen.getByLabelText(/^token$/i), "x");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/letters, digits/);
    expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(false);
  });

  it("refuses an incomplete form without a request", async () => {
    const seen = brain({ ...team(["tool:write"]), ...servers });
    showServers();

    await userEvent.click(await screen.findByRole("button", { name: /register server/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "linear");
    await userEvent.click(screen.getByRole("button", { name: /^register$/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/needs its URL/);
    await waitFor(() => expect(seen.some((s) => s.method === "POST")).toBe(false));
  });
});

describe("editing a server", () => {
  // What a PUT carries: the server as it stands, without what the brain owns.
  const {
    id,
    team_id,
    discovered_at,
    last_discovery_at,
    last_discovery_error,
    created_at,
    updated_at,
    // static is the default, and a static server's edit leaves it unsaid.
    auth_kind,
    ...definition
  } = github;

  const files = {
    ...github,
    id: "m2",
    name: "files",
    url: undefined,
    auth_secret_ref: undefined,
    command: ["npx", "-y", "/srv/My Files"],
    env: { TOKEN: `teams/${TEAM}/mcp/files#token` },
    bare: true,
  };

  async function editing(name: string) {
    const sheet = await opened(name);
    await userEvent.click(within(sheet).getByRole("button", { name: /^edit$/i }));
    return screen.findByRole("dialog", { name: /edit server/i });
  }

  it("opens a url server's form filled with what it has", async () => {
    brain({ ...team(["tool:write"]), ...servers });
    showServers();

    const dialog = await editing("github");
    expect(within(dialog).getByLabelText(/^name$/i)).toHaveValue("github");
    expect(within(dialog).getByRole("radio", { name: /url/i })).toBeChecked();
    expect(within(dialog).getByRole("textbox", { name: /^url$/i })).toHaveValue(
      "https://mcp.example.com",
    );
    expect(within(dialog).getByLabelText(/bearer token reference/i)).toHaveValue(
      `teams/${TEAM}/mcp/github#token`,
    );
    expect(within(dialog).getByRole("switch", { name: /bare/i })).not.toBeChecked();
    expect(within(dialog).getByRole("button", { name: /^save$/i })).toBeInTheDocument();
  });

  it("says a token is set without showing it, and keeps it unless a new one is typed", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "PUT /teams/{id}/mcp-servers/{sid}": { body: github },
    });
    showServers();

    const dialog = await editing("github");
    const token = within(dialog).getByLabelText(/^token$/i);
    expect(token).toHaveValue("");
    expect(within(dialog).getByText(/A token is set/)).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(false);
    const put = seen.find((s) => s.method === "PUT");
    expect(JSON.parse(String(put?.body)).auth_secret_ref).toBe(`teams/${TEAM}/mcp/github#token`);
  });

  it("opens a command server's form filled with its command and references", async () => {
    brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [files] } },
    });
    showServers();

    const dialog = await editing("files");
    expect(within(dialog).getByRole("radio", { name: /command/i })).toBeChecked();
    expect(within(dialog).getByRole("textbox", { name: /^command$/i })).toHaveValue(
      "npx\n-y\n/srv/My Files",
    );
    expect(within(dialog).getByRole("textbox", { name: "Variable 1 name" })).toHaveValue("TOKEN");
    expect(within(dialog).getByRole("textbox", { name: "Variable 1 reference" })).toHaveValue(
      `teams/${TEAM}/mcp/files#token`,
    );
    expect(within(dialog).getByRole("switch", { name: /bare/i })).toBeChecked();
  });

  it("saves an untouched server as exactly what it was", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "PUT /teams/{id}/mcp-servers/{serverID}": { body: github },
    });
    showServers();

    const dialog = await editing("github");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    const put = seen.find((s) => s.method === "PUT");
    expect(put?.path).toBe(`/teams/${TEAM}/mcp-servers/m1`);
    expect(JSON.parse(String(put?.body))).toEqual(definition);
  });

  it("saves an untouched command server as exactly what it was", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [files] } },
      "PUT /teams/{id}/mcp-servers/{serverID}": { body: files },
    });
    showServers();

    const dialog = await editing("files");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    expect(JSON.parse(String(seen.find((s) => s.method === "PUT")?.body))).toEqual({
      name: "files",
      command: ["npx", "-y", "/srv/My Files"],
      env: { TOKEN: `teams/${TEAM}/mcp/files#token` },
      bare: true,
    });
  });

  it("writes a stored environment value only when a new one is typed", async () => {
    const stored = `teams/${TEAM}/mcp/files-env-TOKEN#value`;
    const kept = { ...files, env: { TOKEN: stored } };
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [kept] } },
      "PUT /teams/{id}/mcp-secrets/{name}": { status: 204 },
      "PUT /teams/{id}/mcp-servers/{serverID}": { body: kept },
    });
    showServers();

    let dialog = await editing("files");
    expect(within(dialog).getByLabelText("Variable 1 value")).toHaveValue("");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    await waitFor(() => expect(seen.some((s) => s.path.includes("/mcp-servers/"))).toBe(true));
    // Untouched, it is named as it was and nothing is written to the store.
    expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(false);
    expect(JSON.parse(String(seen.find((s) => s.method === "PUT")?.body)).env).toEqual({
      TOKEN: stored,
    });

    seen.length = 0;
    dialog = await editing("files");
    await userEvent.type(within(dialog).getByLabelText("Variable 1 value"), "new-one");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    await waitFor(() => expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(true));
    const writes = seen.filter((s) => s.method !== "GET");
    expect(writes.map((s) => `${s.method} ${s.path}`)).toEqual([
      `PUT /teams/${TEAM}/mcp-servers/m2`,
      `PUT /teams/${TEAM}/mcp-secrets/files-env-TOKEN`,
    ]);
    expect(JSON.parse(String(writes[0]?.body)).env).toEqual({ TOKEN: stored });
  });

  it("stays open on an edit whose new value was not kept, and writes it again on Save", async () => {
    const stored = `teams/${TEAM}/mcp/files-env-TOKEN#value`;
    const kept = { ...files, env: { TOKEN: stored } };
    let down = true;
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [kept] } },
      "PUT /teams/{id}/mcp-secrets/{name}": () =>
        down ? { status: 503, text: "the secret store is unavailable" } : { status: 204 },
      "PUT /teams/{id}/mcp-servers/{serverID}": { body: kept },
    });
    showServers();

    const dialog = await editing("files");
    await userEvent.type(within(dialog).getByLabelText("Variable 1 value"), "new-one");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "TOKEN's value was not kept",
    );
    expect(within(dialog).getByLabelText("Variable 1 value")).toHaveValue("new-one");

    down = false;
    seen.length = 0;
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    await waitFor(() => expect(toasts.success).toHaveBeenCalledWith("Saved files"));
    expect(seen.filter((s) => s.method !== "GET").map((s) => `${s.method} ${s.path}`)).toEqual([
      `PUT /teams/${TEAM}/mcp-servers/m2`,
      `PUT /teams/${TEAM}/mcp-secrets/files-env-TOKEN`,
    ]);
  });

  it("shows a stored value as stored again once the server is renamed back", async () => {
    const kept = { ...files, env: { TOKEN: `teams/${TEAM}/mcp/files-env-TOKEN#value` } };
    brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [kept] } },
    });
    showServers();

    const dialog = await editing("files");
    const name = within(dialog).getByLabelText(/^name$/i);
    await userEvent.type(name, "2");
    expect(within(dialog).queryByLabelText("Variable 1 value")).toBeNull();
    await userEvent.type(name, "{Backspace}");
    expect(within(dialog).getByLabelText("Variable 1 value")).toHaveAttribute(
      "placeholder",
      "Stored. Type to replace it.",
    );
  });

  it("names a renamed server's stored value by its reference, and writes a new one as its own", async () => {
    const stored = `teams/${TEAM}/mcp/files-env-TOKEN#value`;
    const kept = { ...files, env: { TOKEN: stored } };
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "GET /teams/{id}/mcp-servers": { body: { items: [kept] } },
      "PUT /teams/{id}/mcp-secrets/{name}": { status: 204 },
      "PUT /teams/{id}/mcp-servers/{serverID}": { body: { ...kept, name: "docs" } },
    });
    showServers();

    let dialog = await editing("files");
    const name = within(dialog).getByLabelText(/^name$/i);
    await userEvent.clear(name);
    await userEvent.type(name, "docs");
    // Not docs' own: shown as what it is, and a later server named files cannot pass for its owner here.
    expect(within(dialog).getByRole("textbox", { name: "Variable 1 reference" })).toHaveValue(
      stored,
    );
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(false);
    expect(JSON.parse(String(seen.find((s) => s.method === "PUT")?.body)).env).toEqual({
      TOKEN: stored,
    });

    seen.length = 0;
    dialog = await editing("files");
    await userEvent.clear(within(dialog).getByLabelText(/^name$/i));
    await userEvent.type(within(dialog).getByLabelText(/^name$/i), "docs");
    await userEvent.click(within(dialog).getByRole("button", { name: /type a value instead/i }));
    await userEvent.type(within(dialog).getByLabelText("Variable 1 value"), "v");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));
    await waitFor(() => expect(seen.some((s) => s.path.includes("/mcp-secrets/"))).toBe(true));
    expect(seen.filter((s) => s.method !== "GET").map((s) => `${s.method} ${s.path}`)).toEqual([
      `PUT /teams/${TEAM}/mcp-servers/m2`,
      `PUT /teams/${TEAM}/mcp-secrets/docs-env-TOKEN`,
    ]);
  });

  it("sends a new URL with the rest unchanged, then reads the list again", async () => {
    const seen = brain({
      ...team(["tool:write"]),
      ...servers,
      "PUT /teams/{id}/mcp-servers/{serverID}": {
        body: { ...github, url: "https://mcp2.example.com" },
      },
    });
    showServers();

    const dialog = await editing("github");
    const url = within(dialog).getByRole("textbox", { name: /^url$/i });
    await userEvent.clear(url);
    await userEvent.type(url, "https://mcp2.example.com");
    const listsBefore = seen.filter(
      (s) => s.method === "GET" && s.path.endsWith("/mcp-servers"),
    ).length;
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));

    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: /edit server/i })).not.toBeInTheDocument(),
    );
    expect(JSON.parse(String(seen.find((s) => s.method === "PUT")?.body))).toEqual({
      ...definition,
      url: "https://mcp2.example.com",
    });
    await waitFor(() =>
      expect(
        seen.filter((s) => s.method === "GET" && s.path.endsWith("/mcp-servers")).length,
      ).toBeGreaterThan(listsBefore),
    );
  });

  it("shows the brain's refusal in the form", async () => {
    brain({
      ...team(["tool:write"]),
      ...servers,
      "PUT /teams/{id}/mcp-servers/{serverID}": {
        status: 400,
        text: "a url server's address may not carry a password",
      },
    });
    showServers();

    const dialog = await editing("github");
    await userEvent.click(within(dialog).getByRole("button", { name: /^save$/i }));

    expect(await within(dialog).findByRole("alert")).toHaveTextContent("may not carry a password");
  });
});

describe("trusting a server's hints", () => {
  async function detail(actions: string[], trusted = false) {
    // The server as the brain keeps it: a PUT changes what the next list says.
    let now = trusted;
    const seen = brain({
      ...team(actions),
      "GET /teams/{id}/mcp-servers": () => ({
        body: { items: [{ ...github, trust_hints: now }] },
      }),
      "GET /teams/{id}/mcp-servers/{sid}/tools": { body: { items: [] } },
      "GET /teams/{id}/summary": { body: summary },
      "PUT /teams/{id}/mcp-servers/{sid}/trust-hints": () => {
        now = !trusted;
        return { body: { ...github, trust_hints: now } };
      },
    });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: "github" }));
    return seen;
  }

  it("warns what it lets through, and sends the choice to its own route", async () => {
    const seen = await detail(["team:settings", "tool:write"]);
    const toggle = await screen.findByRole("switch", { name: "Trust this server's tool hints" });
    expect(toggle).not.toBeChecked();
    expect(screen.getByText(/past approvals on its word alone/)).toBeInTheDocument();
    await userEvent.click(toggle);
    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    const put = seen.find((s) => s.method === "PUT");
    expect(put?.path).toMatch(/\/mcp-servers\/m1\/trust-hints$/);
    expect(JSON.parse(String(put?.body))).toEqual({ trust: true });
    await waitFor(() => expect(toggle).toBeChecked());
  });

  it("shows a trusted server as trusted, and cannot be changed without team:settings", async () => {
    await detail(["tool:write"], true);
    const toggle = await screen.findByRole("switch", { name: "Trust this server's tool hints" });
    expect(toggle).toBeChecked();
    expect(toggle).toBeDisabled();
    expect(
      within(screen.getByRole("region", { name: "Approvals" })).getByText("team:settings"),
    ).toBeInTheDocument();
  });
});

describe("a server's apps", () => {
  async function detail(
    actions: string[],
    on = false,
    appsOrigin?: string,
    put: () =>
      | { status?: number; text?: string }
      | undefined
      | Promise<{ status?: number; text?: string } | undefined> = () => undefined,
  ) {
    let now = on;
    const seen = brain({
      ...team(actions),
      "GET /auth/config": {
        body: {
          environment: "development",
          dev_token_accepted: true,
          ...(appsOrigin ? { apps_origin: appsOrigin } : {}),
        },
      },
      "GET /teams/{id}/mcp-servers": () => ({ body: { items: [{ ...github, apps: now }] } }),
      "GET /teams/{id}/mcp-servers/{sid}/tools": { body: { items: [] } },
      "GET /teams/{id}/summary": { body: summary },
      "PUT /teams/{id}/mcp-servers/{sid}/apps": async () => {
        const refused = await put();
        if (refused) return refused;
        now = !on;
        return { body: { ...github, apps: now } };
      },
    });
    showServers();
    await userEvent.click(await screen.findByRole("button", { name: "github" }));
    return seen;
  }

  it("says what turning them on lets in, and sends the choice to its own route", async () => {
    const seen = await detail(["team:settings", "tool:write"], false, "https://apps.example.test");
    const toggle = await screen.findByRole("switch", { name: "Show its tools' own screens" });
    expect(toggle).not.toBeChecked();
    expect(screen.getByText(/made by the server's author/)).toBeInTheDocument();
    await userEvent.click(toggle);
    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    const put = seen.find((s) => s.method === "PUT");
    expect(put?.path).toMatch(/\/mcp-servers\/m1\/apps$/);
    expect(JSON.parse(String(put?.body))).toEqual({ apps: true });
    await waitFor(() => expect(toggle).toBeChecked());
    expect(screen.queryByText(/no address to show apps from/)).toBeNull();
  });

  it("cannot be changed without team:settings", async () => {
    const seen = await detail(["tool:write"], true);
    const toggle = await screen.findByRole("switch", { name: "Show its tools' own screens" });
    expect(toggle).toBeChecked();
    expect(toggle).toBeDisabled();
    expect(
      within(screen.getByRole("region", { name: "Apps" })).getByText("team:settings"),
    ).toBeInTheDocument();
    expect(seen.some((s) => s.method === "PUT")).toBe(false);
  });

  it("goes back to what the server says when the change is refused, and says why", async () => {
    const seen = await detail(["team:settings"], false, "https://apps.example.test", () => ({
      status: 500,
      text: "the store is down",
    }));
    const toggle = await screen.findByRole("switch", { name: "Show its tools' own screens" });
    await userEvent.click(toggle);
    await waitFor(() => expect(toasts.error).toHaveBeenCalledWith("the store is down"));
    expect(toggle).not.toBeChecked();
    expect(seen.filter((s) => s.method === "PUT")).toHaveLength(1);
  });

  it("holds what was asked until the server is fetched again, then follows the server", async () => {
    let saved: () => void = () => {};
    await detail(
      ["team:settings"],
      false,
      "https://apps.example.test",
      () => new Promise((r) => (saved = () => r(undefined))),
    );
    const toggle = await screen.findByRole("switch", { name: "Show its tools' own screens" });
    await userEvent.click(toggle);
    // While it is saved, the switch shows what was asked, not what the server last said.
    await waitFor(() => expect(toggle).toBeChecked());
    expect(toggle).toBeDisabled();
    saved();
    await waitFor(() => expect(toggle).toBeEnabled());
    await new Promise((r) => setTimeout(r, 50));
    expect(toggle).toBeChecked();
    expect(toggle).toBeEnabled();
  });

  it("says when this openarity has nowhere to show them from", async () => {
    await detail(["team:settings"], true);
    expect(await screen.findByText(/no address to show apps from yet/)).toBeInTheDocument();
  });
});
