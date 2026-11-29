import type { Egress, MCPServer, MCPServerRequest } from "@/api/types";

/**
 * One variable of a command server's environment: a value typed here, which
 * the form writes to the secret store, or a reference to a secret already
 * there.
 */
export type EnvRow =
  | {
      kind: "value";
      name: string;
      /** What was typed: never read back, so never filled in. */
      value: string;
      /** The secret a value typed before is kept in, named until a new one is typed. */
      stored: string | null;
    }
  | { kind: "reference"; name: string; ref: string };

/** A new row: a value where the form writes secrets, else a reference. */
export function newEnvRow(writesSecrets: boolean): EnvRow {
  return writesSecrets
    ? { kind: "value", name: "", value: "", stored: null }
    : { kind: "reference", name: "", ref: "" };
}

/**
 * The server a row is in: its team and its name. With no team, as in a
 * draft that writes no secret, no secret is a row's own.
 */
export type Owner = { teamId: string | undefined; server: string };

/**
 * A row as the server it is in names it. A stored value is the one the form
 * keeps for this server and this variable; any other secret, after the server
 * or the variable is renamed, is shown as the reference it is, so nothing
 * passes for this server's own secret that another server's form could write
 * over. A reference to this one's own reads as stored again, so renaming back
 * restores it.
 */
export function ownedEnvRow(row: EnvRow, owner: Owner): EnvRow {
  if (row.kind === "reference") {
    const ref = row.ref.trim();
    return isOwnEnvRef(ref, owner, row.name.trim())
      ? { kind: "value", name: row.name, value: "", stored: ref }
      : row;
  }
  if (!row.stored || isOwnEnvRef(row.stored, owner, row.name.trim())) return row;
  // A value typed is written as this one's own; the other secret is not named.
  return row.value
    ? { ...row, stored: null }
    : { kind: "reference", name: row.name, ref: row.stored };
}

/** A row renamed, in the server it is in. */
export function renamedEnvRow(row: EnvRow, name: string, owner: Owner): EnvRow {
  return ownedEnvRow({ ...row, name }, owner);
}

/** A row switched between a value and a reference, keeping the secret it names. */
export function toggledEnvRow(row: EnvRow, owner: Owner): EnvRow {
  if (row.kind === "value") return { kind: "reference", name: row.name, ref: row.stored ?? "" };
  const owned = ownedEnvRow(row, owner);
  return owned.kind === "value"
    ? owned
    : { kind: "value", name: row.name, value: "", stored: null };
}

export type ServerDraft = {
  name: string;
  transport: "url" | "command";
  url: string;
  authRef: string;
  command: string;
  env: EnvRow[];
  /** NAME=value, one per line: plain settings, shown as they are. */
  vars: string;
  /** host:port, one per line: where its sandbox room may connect. */
  egress: string;
  bare: boolean;
  /** A bearer token to write to the secret store; never read back, so never filled in. */
  token: string;
  /** A url server's way in: a static token or none, or a sign-in. */
  auth: "token" | "oauth";
  /** A sign-in's client: one openarity registers itself, or one registered by hand. */
  client: "auto" | "own";
  clientId: string;
  /** A confidential client's secret to write to the secret store; never read back. */
  clientSecret: string;
  /** A client secret already in the store, kept unless a new one is typed. */
  clientSecretRef: string;
  /** Space- or comma-separated, as a provider's documentation lists them. */
  scopes: string;
};

export const EMPTY_SERVER: ServerDraft = {
  name: "",
  transport: "url",
  url: "",
  authRef: "",
  command: "",
  env: [],
  vars: "",
  egress: "",
  bare: false,
  token: "",
  auth: "token",
  client: "auto",
  clientId: "",
  clientSecret: "",
  clientSecretRef: "",
  scopes: "",
};

/** The scopes as typed, one per word: spaces, commas and new lines all separate. */
export function scopesOf(typed: string): string[] {
  return typed.split(/[\s,]+/).filter(Boolean);
}

/**
 * The form as the API takes it. A command is one argument per line, because
 * splitting a line on spaces breaks every argument that has one. A value
 * typed into the environment is not in it: saveOf names its secret, and the
 * form writes the secret once the server is saved. What the brain refuses, it
 * explains.
 */
export function serverRequest(d: ServerDraft): MCPServerRequest | string {
  const name = d.name.trim();
  if (!name) return "A server needs a name.";
  const body: MCPServerRequest = { name };
  if (d.bare) body.bare = true;

  if (d.transport === "url") {
    if (!d.url.trim()) return "A url server needs its URL.";
    body.url = d.url.trim();
    if (d.auth === "oauth") {
      body.auth_kind = "oauth";
      // Registered automatically, the server names no client: the brain
      // registers one at the first Connect.
      if (d.client === "own") {
        if (!d.clientId.trim())
          return "Add the client ID you registered, or let openarity register one.";
        body.oauth_client_id = d.clientId.trim();
        if (d.clientSecretRef.trim()) body.oauth_client_secret_ref = d.clientSecretRef.trim();
      }
      const scopes = scopesOf(d.scopes);
      if (scopes.length > 0) body.oauth_scopes = scopes;
      return body;
    }
    if (d.authRef.trim()) body.auth_secret_ref = d.authRef.trim();
    return body;
  }

  const argv = d.command
    .split("\n")
    .map((a) => a.trim())
    .filter(Boolean);
  if (argv.length === 0) return "A command server needs its command, one argument per line.";
  // Run without a shell, a first line with a space names a program that
  // cannot exist; later arguments may hold spaces.
  const program = argv[0] ?? "";
  if (/\s/.test(program)) {
    return `Put each argument of "${program}" on its own line: the first line is only the program, such as npx.`;
  }
  body.command = argv;

  const env: Record<string, string> = {};
  const named = new Set<string>();
  for (const row of d.env) {
    const k = row.name.trim();
    const typed = row.kind === "value" ? row.value.trim() || row.stored : row.ref.trim();
    if (!k && !typed) continue;
    if (!k) return "Name each variable in the environment.";
    if (!ENV_NAME.test(k)) {
      return `${k} is not a variable's name: letters, digits and _ only, not starting with a digit.`;
    }
    if (named.has(k)) return `${k} is in the environment twice.`;
    named.add(k);
    if (row.kind === "reference") {
      if (!typed) return `Give ${k} a reference to a secret, or type its value.`;
      env[k] = typed;
    } else if (!row.value.trim()) {
      if (!row.stored) return `Type ${k}'s value.`;
      env[k] = row.stored;
    }
  }
  body.env = env;

  const vars: Record<string, string> = {};
  for (const line of lines(d.vars)) {
    const at = line.indexOf("=");
    if (at <= 0) return `"${line}" is not NAME=value.`;
    const k = line.slice(0, at).trim();
    if (named.has(k)) return `${k} is in both the environment and the settings; keep it in one.`;
    vars[k] = line.slice(at + 1).trim();
  }
  if (Object.keys(vars).length > 0) body.vars = vars;

  const egress: Egress[] = [];
  for (const line of lines(d.egress)) {
    const place = egressOf(line);
    if (!place) return `"${line}" is not host:port.`;
    egress.push(place);
  }
  if (egress.length > 0) body.egress = egress;
  return body;
}

function lines(typed: string): string[] {
  return typed
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
}

/** host:port, a port from 1 to 65535. Which hosts are allowed is the brain's to say. */
export function egressOf(line: string): Egress | null {
  const at = line.lastIndexOf(":");
  if (at <= 0) return null;
  let host = line.slice(0, at).trim();
  if (host.startsWith("[") && host.endsWith("]")) host = host.slice(1, -1);
  const raw = line.slice(at + 1).trim();
  if (!host || !/^\d{1,5}$/.test(raw)) return null;
  const port = Number(raw);
  return port >= 1 && port <= 65535 ? { host, port } : null;
}

/** The registry npx installs from; a room that cannot reach it never starts. */
export const NPM_REGISTRY = "registry.npmjs.org:443";

/** Whether a command run through npx has no way to its registry. */
export function missesRegistry(d: ServerDraft): boolean {
  const first = lines(d.command)[0];
  if (first !== "npx" && first !== "npm") return false;
  return !lines(d.egress).some((l) => {
    const e = egressOf(l);
    return e?.host.toLowerCase() === "registry.npmjs.org" && e.port === 443;
  });
}

/** A server as the form shows it. */
export function draftOf(s: MCPServer): ServerDraft {
  return {
    name: s.name,
    transport: s.command ? "command" : "url",
    url: s.url ?? "",
    authRef: s.auth_secret_ref ?? "",
    command: (s.command ?? []).join("\n"),
    env: Object.entries(s.env ?? {}).map(([k, v]) =>
      ownedEnvRow({ kind: "reference", name: k, ref: v }, { teamId: s.team_id, server: s.name }),
    ),
    vars: Object.entries(s.vars ?? {})
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
    egress: (s.egress ?? [])
      .map((e) => `${e.host.includes(":") ? `[${e.host}]` : e.host}:${e.port}`)
      .join("\n"),
    bare: s.bare,
    token: "",
    auth: s.auth_kind === "oauth" ? "oauth" : "token",
    client: s.oauth_client_id ? "own" : "auto",
    clientId: s.oauth_client_id ?? "",
    clientSecret: "",
    clientSecretRef: s.oauth_client_secret_ref ?? "",
    scopes: (s.oauth_scopes ?? []).join(" "),
  };
}

/** Where a token typed into a server's form is written, and what the server then names. */
export const TOKEN_KEY = "token";

/** A secret's name: letters, digits, _ and -, as the brain takes one. */
const SECRET_MAX = 128;
export const SECRET_NAME = new RegExp(`^[A-Za-z0-9_-]{1,${SECRET_MAX}}$`);

/** A reference to one key of one of a team's MCP secrets. */
function mcpRef(teamId: string, secret: string, key: string): string {
  return `teams/${teamId}/mcp/${secret}#${key}`;
}

export function tokenRef(teamId: string, serverName: string): string {
  return mcpRef(teamId, serverName, TOKEN_KEY);
}

/**
 * Where a value typed into a command server's environment is written: a
 * secret of its own for each variable, since a write replaces every key a
 * secret holds and the others cannot be read back to send with it.
 */
export const ENV_KEY = "value";
const ENV_INFIX = "-env-";

/** A variable's name, as the brain takes one. */
export const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function envSecretName(serverName: string, variable: string): string {
  return `${serverName}${ENV_INFIX}${variable}`;
}

export function envRef(teamId: string, serverName: string, variable: string): string {
  return mcpRef(teamId, envSecretName(serverName, variable), ENV_KEY);
}

/**
 * Whether a reference is to the secret this server's form keeps this
 * variable's value in: in this team, so one shaped like it in another is a
 * reference, not this server's stored value.
 */
function isOwnEnvRef(ref: string, owner: Owner, variable: string): boolean {
  return owner.teamId !== undefined && ref === envRef(owner.teamId, owner.server, variable);
}

/**
 * Whether the secrets a server's form writes, <name>, <name>-oauth and
 * <name>-env-<variable>, are named so no other server's could be. A name that
 * holds -env- is another server's variable (x-env-Y is x's Y), one ending -env
 * makes its client secret one (mail-env-oauth is mail's oauth), and one ending
 * -oauth makes its token another server's client secret.
 */
function namesOwnSecrets(serverName: string): boolean {
  return (
    !serverName.includes(ENV_INFIX) &&
    !serverName.endsWith(ENV_INFIX.slice(0, -1)) &&
    !serverName.endsWith(OAUTH_SUFFIX)
  );
}

/** The values typed into a command server's environment, as typed: a credential is not trimmed. */
export function envValues(d: ServerDraft): { name: string; value: string }[] {
  if (d.transport !== "command") return [];
  return d.env.flatMap((r) =>
    r.kind === "value" && r.name.trim() && r.value.trim()
      ? [{ name: r.name.trim(), value: r.value }]
      : [],
  );
}

/** A secret the form writes once the server is saved: where, its one key, and what it is called. */
export type SecretWrite = { secret: string; key: string; value: string; what: string };

/**
 * What saving a server writes: the server, naming every secret it reads,
 * then each secret typed into its form. The server goes first, so the brain
 * refuses a bad one (a name taken, a variable it cannot set) before any
 * secret is written, and never after another server's has been written over.
 */
export function saveOf(
  teamId: string,
  request: MCPServerRequest,
  d: ServerDraft,
): { body: MCPServerRequest; writes: SecretWrite[] } | string {
  const body: MCPServerRequest = { ...request };
  const writes: SecretWrite[] = [];
  const name = body.name;
  // A token or client secret is one word in a header, so a pasted newline is
  // not part of it; an environment value may be anything, and goes as typed.
  const token = d.transport === "url" && d.auth === "token" ? d.token.trim() : "";
  if (token) {
    writes.push({ secret: name, key: TOKEN_KEY, value: token, what: "the token" });
    body.auth_secret_ref = tokenRef(teamId, name);
  }
  const clientSecret =
    d.transport === "url" && d.auth === "oauth" && d.client === "own" ? d.clientSecret.trim() : "";
  if (clientSecret) {
    writes.push({
      secret: clientSecretName(name),
      key: CLIENT_SECRET_KEY,
      value: clientSecret,
      what: "the client secret",
    });
    body.oauth_client_secret_ref = clientSecretRef(teamId, name);
  }
  const env = envValues(d);
  if (env.length > 0) {
    body.env = { ...body.env };
    for (const v of env) {
      const secret = envSecretName(name, v.name);
      if (!SECRET_NAME.test(secret)) {
        const most = SECRET_MAX - name.length - ENV_INFIX.length;
        return `${v.name} is too long to keep its value here: in a server named ${name}, a variable's name is ${most} characters at most.`;
      }
      writes.push({ secret, key: ENV_KEY, value: v.value, what: `${v.name}'s value` });
      body.env[v.name] = envRef(teamId, name, v.name);
    }
  }
  if (writes.length > 0 && !namesOwnSecrets(name)) {
    return `A server named ${name} cannot keep a token or value here, since another server's secret could have the same name: rename it so it does not hold "-env-" or end in "-env" or "-oauth", or name a secret you keep yourself.`;
  }
  return { body, writes };
}

/** Where a client secret typed into a server's form is written: a secret of its own, beside a token's. */
export const CLIENT_SECRET_KEY = "client_secret";

const OAUTH_SUFFIX = "-oauth";

export function clientSecretName(serverName: string): string {
  return `${serverName}${OAUTH_SUFFIX}`;
}

export function clientSecretRef(teamId: string, serverName: string): string {
  return mcpRef(teamId, clientSecretName(serverName), CLIENT_SECRET_KEY);
}

/**
 * The whole definition a PUT replaces the server with: the server as it
 * stands, with the form laid over it. The form owns the name, bare and its
 * transport's fields; a field it does not show (env on a url server, a token
 * on a command one) is kept, unless the transport itself changed, when the
 * old transport's fields go with it.
 */
export function editRequest(current: MCPServer, d: ServerDraft): MCPServerRequest | string {
  const form = serverRequest(d);
  if (typeof form === "string") return form;

  const body: MCPServerRequest = { name: form.name, bare: Boolean(form.bare) };
  const sameTransport = (current.command ? "command" : "url") === d.transport;
  if (sameTransport) {
    if (current.url !== undefined) body.url = current.url;
    if (current.auth_secret_ref !== undefined) body.auth_secret_ref = current.auth_secret_ref;
    if (current.command !== undefined) body.command = current.command;
    body.env = current.env;
  }

  if (d.transport === "url") {
    delete body.command;
    body.url = form.url;
    if (form.auth_secret_ref) body.auth_secret_ref = form.auth_secret_ref;
    else delete body.auth_secret_ref;
    // How it is reached is the form's: a server that signs in carries its
    // client, and one that does not carries none.
    if (form.auth_kind === "oauth") {
      delete body.auth_secret_ref;
      body.auth_kind = "oauth";
      if (form.oauth_client_id) body.oauth_client_id = form.oauth_client_id;
      if (form.oauth_client_secret_ref) body.oauth_client_secret_ref = form.oauth_client_secret_ref;
      if (form.oauth_scopes) body.oauth_scopes = form.oauth_scopes;
    }
  } else {
    delete body.url;
    body.command = form.command;
    body.env = form.env;
    // The form shows both, so what it leaves empty is cleared.
    if (form.vars) body.vars = form.vars;
    if (form.egress) body.egress = form.egress;
  }
  return body;
}

/** Where a server's discovery stands: what the row's status says. */
export type Discovery = "answered" | "failed" | "not discovered";

/**
 * A server whose last discovery failed says so until one works; one that has
 * answered once and not failed since is answered; one never asked is neither.
 */
/** Where a server's sign-in stands; null for one that does not sign in. */
export type SignIn = "connected" | "needs sign-in" | "not connected";

export function signInOf(s: MCPServer): SignIn | null {
  if (s.auth_kind !== "oauth") return null;
  if (!s.connection) return "not connected";
  return s.connection.status === "needs_sign_in" ? "needs sign-in" : "connected";
}

export function discoveryOf(s: MCPServer): Discovery {
  if (s.last_discovery_error) return "failed";
  if (s.discovered_at) return "answered";
  return "not discovered";
}
