import { describe, expect, it } from "vitest";

import type { MCPServer } from "@/api/types";
import {
  draftOf,
  EMPTY_SERVER,
  editRequest,
  egressOf,
  envValues,
  missesRegistry,
  ownedEnvRow,
  renamedEnvRow,
  saveOf,
  serverRequest,
  toggledEnvRow,
} from "@/lib/server-draft";

const mail = {
  ...EMPTY_SERVER,
  name: "mail",
  transport: "command" as const,
  command: "npx\n-y\nmcp-mail-server",
};

const stored: MCPServer = {
  id: "s1",
  team_id: "t1",
  name: "mail",
  command: ["npx", "-y", "mcp-mail-server"],
  env: { IMAP_PASS: "teams/t1/mcp/mail#pass" },
  vars: { IMAP_HOST: "imap.gmail.com" },
  egress: [{ host: "imap.gmail.com", port: 993 }],
  auth_kind: "static",
  bare: false,
  trust_hints: false,
  created_at: "2026-11-18T09:00:00Z",
  updated_at: "2026-11-18T09:00:00Z",
};

describe("a command server's settings and network", () => {
  it("sends them, one per line", () => {
    expect(
      serverRequest({
        ...mail,
        vars: "IMAP_HOST=imap.gmail.com\n\n IMAP_PORT = 993 ",
        egress: "imap.gmail.com:993\nregistry.npmjs.org:443",
      }),
    ).toMatchObject({
      vars: { IMAP_HOST: "imap.gmail.com", IMAP_PORT: "993" },
      egress: [
        { host: "imap.gmail.com", port: 993 },
        { host: "registry.npmjs.org", port: 443 },
      ],
    });
  });

  it("sends neither when both are empty", () => {
    const body = serverRequest(mail);
    expect(body).not.toHaveProperty("vars");
    expect(body).not.toHaveProperty("egress");
  });

  it.each([
    ["a setting with no =", { vars: "IMAP_HOST" }, /NAME=value/],
    [
      "a name in both lists",
      {
        env: [{ kind: "reference" as const, name: "A", ref: "teams/t/mcp/x#k" }],
        vars: "A=1",
      },
      /both/,
    ],
    ["a place with no port", { egress: "imap.gmail.com" }, /host:port/],
    ["a port past 65535", { egress: "imap.gmail.com:70000" }, /host:port/],
    ["a named port", { egress: "imap.gmail.com:imaps" }, /host:port/],
  ])("refuses %s", (_, patch, want) => {
    expect(serverRequest({ ...mail, ...patch })).toMatch(want);
  });

  it("reads an IPv6 literal in brackets, and writes it back the same way", () => {
    expect(egressOf("[2001:db8::1]:443")).toEqual({ host: "2001:db8::1", port: 443 });
    const d = draftOf({ ...stored, egress: [{ host: "2001:db8::1", port: 443 }] });
    expect(d.egress).toBe("[2001:db8::1]:443");
  });

  it("round-trips through the form unchanged", () => {
    const d = draftOf(stored);
    expect(editRequest(stored, d)).toMatchObject({ vars: stored.vars, egress: stored.egress });
  });

  // The form shows both, so emptying one is a choice, not an omission.
  it("clears what the form empties on an edit", () => {
    const body = editRequest(stored, { ...draftOf(stored), vars: "", egress: "" });
    expect(body).not.toHaveProperty("vars");
    expect(body).not.toHaveProperty("egress");
  });
});

describe("the npm registry hint", () => {
  it("shows for npx without the registry", () => {
    expect(missesRegistry(mail)).toBe(true);
  });

  it("goes once the registry is listed, in any case", () => {
    expect(missesRegistry({ ...mail, egress: "Registry.npmjs.org:443" })).toBe(false);
  });

  it("does not show for a command that is not npx", () => {
    expect(missesRegistry({ ...mail, command: "uvx\nmcp-server-time" })).toBe(false);
  });
});

/** A server named so, in team t1. */
const at = (server: string) => ({ teamId: "t1", server });

describe("a command server's environment", () => {
  const typed = {
    ...mail,
    env: [
      { kind: "value" as const, name: "IMAP_PASS", value: " hunter2 ", stored: null },
      { kind: "reference" as const, name: "API_KEY", ref: "teams/t1/mcp/keys#api" },
    ],
  };
  const STORED = "teams/t1/mcp/mail-env-IMAP_PASS#value";

  it("leaves a typed value out of the request, and keeps it as typed for the save", () => {
    expect(serverRequest(typed)).toMatchObject({ env: { API_KEY: "teams/t1/mcp/keys#api" } });
    expect(JSON.stringify(serverRequest(typed))).not.toContain("hunter2");
    expect(envValues(typed)).toEqual([{ name: "IMAP_PASS", value: " hunter2 " }]);
    // A url server writes none, whatever a hidden row still holds.
    expect(envValues({ ...typed, transport: "url" })).toEqual([]);
  });

  it("reads a value the form stored back as one, kept until a new one is typed", () => {
    const d = draftOf({
      ...stored,
      env: {
        IMAP_PASS: STORED,
        API_KEY: "teams/t1/mcp/keys#api",
        // Another variable's secret is a reference, not this one's value.
        OTHER: STORED,
      },
    });
    expect(d.env.map((r) => [r.name, r.kind])).toEqual([
      ["IMAP_PASS", "value"],
      ["API_KEY", "reference"],
      ["OTHER", "reference"],
    ]);
    expect(envValues(d)).toEqual([]);
    expect(serverRequest(d)).toMatchObject({
      env: { IMAP_PASS: STORED, API_KEY: "teams/t1/mcp/keys#api" },
    });
  });

  it("refuses a variable's name the brain does not take", () => {
    for (const name of ["MY-VAR", "1VAR", "A B", "A.B"]) {
      for (const row of [
        { kind: "value" as const, name, value: "x", stored: null },
        { kind: "reference" as const, name, ref: "teams/t1/mcp/k#v" },
      ]) {
        expect(serverRequest({ ...mail, env: [row] }), `${row.kind} ${name}`).toBe(
          `${name} is not a variable's name: letters, digits and _ only, not starting with a digit.`,
        );
      }
    }
    expect(
      serverRequest({ ...mail, env: [{ kind: "value", name: "_A1", value: "x", stored: null }] }),
    ).not.toBeTypeOf("string");
  });

  it("shows a stored value as a reference once its row is renamed, and stored again renamed back", () => {
    const row = { kind: "value" as const, name: "IMAP_PASS", value: "", stored: STORED };
    const renamed = renamedEnvRow(row, "IMAP_PASSWORD", at("mail"));
    expect(renamed).toEqual({ kind: "reference", name: "IMAP_PASSWORD", ref: STORED });
    expect(renamedEnvRow(renamed, "IMAP_PASS", at("mail"))).toEqual(row);
    // A value typed is written as the new name's own, and the old secret is not named.
    expect(renamedEnvRow({ ...row, value: "x" }, "B", at("mail"))).toEqual({
      kind: "value",
      name: "B",
      value: "x",
      stored: null,
    });
  });

  it("keeps a stored value across a switch, and takes no other secret for one", () => {
    const row = { kind: "value" as const, name: "IMAP_PASS", value: "", stored: STORED };
    const asRef = toggledEnvRow(row, at("mail"));
    expect(asRef).toEqual({ kind: "reference", name: "IMAP_PASS", ref: STORED });
    expect(toggledEnvRow(asRef, at("mail"))).toEqual(row);
    // Another server's secret, or some other one, is no stored value of this one.
    for (const [ref, server] of [
      [STORED, "other"],
      ["teams/t1/mcp/x#y", "mail"],
    ] as const) {
      expect(
        toggledEnvRow({ kind: "reference", name: "IMAP_PASS", ref }, at(server)),
        `${ref} in ${server}`,
      ).toEqual({ kind: "value", name: "IMAP_PASS", value: "", stored: null });
    }
  });

  it("reads a value stored for a server of another name as the reference it is", () => {
    // Renamed from old to mail: mail's form writing IMAP_PASS would not write old's.
    const old = "teams/t1/mcp/old-env-IMAP_PASS#value";
    expect(draftOf({ ...stored, env: { IMAP_PASS: old } }).env).toEqual([
      { kind: "reference", name: "IMAP_PASS", ref: old },
    ]);
    const row = { kind: "value" as const, name: "IMAP_PASS", value: "", stored: STORED };
    expect(ownedEnvRow(row, at("mail2"))).toEqual({
      kind: "reference",
      name: "IMAP_PASS",
      ref: STORED,
    });
    expect(ownedEnvRow(row, at("mail"))).toEqual(row);
  });

  it("takes no secret of another team for a stored value, even one named like this server's", () => {
    const elsewhere = "teams/t2/mcp/mail-env-IMAP_PASS#value";
    expect(draftOf({ ...stored, env: { IMAP_PASS: elsewhere } }).env).toEqual([
      { kind: "reference", name: "IMAP_PASS", ref: elsewhere },
    ]);
    const ref = { kind: "reference" as const, name: "IMAP_PASS", ref: elsewhere };
    expect(toggledEnvRow(ref, at("mail"))).toMatchObject({ kind: "value", stored: null });
    // A draft has no team: nothing in it is a server's own stored value.
    expect(ownedEnvRow(ref, { teamId: undefined, server: "mail" })).toEqual(ref);
    expect(
      ownedEnvRow({ ...ref, ref: STORED }, { teamId: undefined, server: "mail" }),
    ).toMatchObject({ kind: "reference" });
  });
});

describe("what saving a server writes", () => {
  const command = {
    ...mail,
    env: [{ kind: "value" as const, name: "IMAP_PASS", value: "hunter2", stored: null }],
  };

  it("names each secret in the server, and writes each after it", () => {
    const req = serverRequest(command);
    if (typeof req === "string") throw new Error(req);
    const plan = saveOf("t1", req, command);
    expect(plan).toEqual({
      body: { ...req, env: { IMAP_PASS: "teams/t1/mcp/mail-env-IMAP_PASS#value" } },
      writes: [
        { secret: "mail-env-IMAP_PASS", key: "value", value: "hunter2", what: "IMAP_PASS's value" },
      ],
    });
    // What it was given is left as it was.
    expect(req.env).toEqual({});
  });

  it("writes a token the same way", () => {
    const url = { ...EMPTY_SERVER, name: "linear", url: "https://l.example", token: " t " };
    expect(saveOf("t1", { name: "linear", url: "https://l.example" }, url)).toEqual({
      body: {
        name: "linear",
        url: "https://l.example",
        auth_secret_ref: "teams/t1/mcp/linear#token",
      },
      writes: [{ secret: "linear", key: "token", value: "t", what: "the token" }],
    });
  });

  it("refuses a value it could not keep apart from another server's secrets", () => {
    // x-env-Y is x's variable Y; mail-env-oauth is mail's variable oauth; a-oauth is a's client secret.
    const url = { ...EMPTY_SERVER, url: "https://l.example" };
    const cases = [
      ["mail-env-x", { ...command, name: "mail-env-x" }],
      ["x-env-Y", { ...url, name: "x-env-Y", token: "t" }],
      ["a-oauth", { ...url, name: "a-oauth", token: "t" }],
      [
        "mail-env",
        {
          ...url,
          name: "mail-env",
          auth: "oauth",
          client: "own",
          clientId: "c",
          clientSecret: "s",
        },
      ],
    ] as const;
    for (const [name, d] of cases) {
      const req = { name, command: ["npx"], env: {} };
      expect(saveOf("t1", req, d), name).toMatch(/cannot keep a token or value here/);
      // Naming only references, such a server writes nothing and is not refused.
      expect(saveOf("t1", req, { ...command, name, env: [] }), name).toEqual({
        body: req,
        writes: [],
      });
    }
    // Only those: -env and -oauth inside a name are another word.
    expect(
      saveOf("t1", { name: "x-envoy" }, { ...url, name: "x-envoy", token: "t" }),
    ).not.toBeTypeOf("string");
  });

  it("keeps a value whose secret's name is 128 characters, and refuses 129", () => {
    const server = "s".repeat(64);
    const fits = (n: number) =>
      saveOf(
        "t1",
        { name: server, command: ["npx"], env: {} },
        {
          ...command,
          name: server,
          env: [{ kind: "value", name: "V".repeat(n), value: "x", stored: null }],
        },
      );
    expect(fits(59)).not.toBeTypeOf("string");
    expect(fits(60)).toMatch(/a variable's name is 59 characters at most/);
  });
});
