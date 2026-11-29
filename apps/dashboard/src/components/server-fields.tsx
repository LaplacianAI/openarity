import { Plus, X } from "lucide-react";
import { useRef } from "react";

import { CopyId } from "@/components/facts";
import { Field, TextArea } from "@/components/registry-bits";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SwitchField } from "@/components/ui/switch";
import { Mono } from "@/components/ui-bits";
import {
  type EnvRow,
  missesRegistry,
  NPM_REGISTRY,
  newEnvRow,
  type Owner,
  ownedEnvRow,
  renamedEnvRow,
  type ServerDraft,
  toggledEnvRow,
} from "@/lib/server-draft";

/**
 * An MCP server's fields, as the Servers screen registers and edits one and
 * Blueprint drafts one. What they become is the caller's: a request now, or an
 * item in a draft.
 */
export function ServerFields({
  draft,
  set,
  teamId,
  writesSecrets = false,
  tokenSet = false,
  clientSecretSet = false,
}: {
  draft: ServerDraft;
  set: (patch: Partial<ServerDraft>) => void;
  /** The team the server is in, whose secrets a stored value is kept in; none in a draft. */
  teamId?: string;
  /** Offer a token, and environment values, to write to the secret store, as the Servers screen does. */
  writesSecrets?: boolean;
  /** The server already names a token. */
  tokenSet?: boolean;
  /** The server already names a client secret. */
  clientSecretSet?: boolean;
}) {
  return (
    <>
      <Field
        label="Name"
        htmlFor="server-name"
        hint="Each tool reaches the model as <name>__<tool>."
      >
        <Input
          id="server-name"
          value={draft.name}
          autoComplete="off"
          onChange={(e) => {
            const name = e.target.value;
            // Renamed, a stored value is another server's secret: shown as the reference it is.
            const owner = { teamId, server: name.trim() };
            set({ name, env: draft.env.map((r) => ownedEnvRow(r, owner)) });
          }}
        />
      </Field>
      <fieldset className="space-y-1.5">
        <legend className="text-sm font-medium">Reached at</legend>
        <div className="flex gap-5 text-sm">
          {(["url", "command"] as const).map((t) => (
            <label key={t} className="flex cursor-pointer items-center gap-2">
              <input
                type="radio"
                name="transport"
                checked={draft.transport === t}
                onChange={() => set({ transport: t })}
                className="size-4 accent-primary"
              />
              {t === "url" ? "A URL" : "A command"}
            </label>
          ))}
        </div>
      </fieldset>
      {draft.transport === "url" ? (
        <>
          <Field label="URL" htmlFor="server-url">
            <Input
              id="server-url"
              value={draft.url}
              placeholder="https://mcp.example.com/v1"
              spellCheck={false}
              onChange={(e) => set({ url: e.target.value })}
            />
          </Field>
          {writesSecrets ? (
            <fieldset className="space-y-1.5">
              <legend className="text-sm font-medium">Signed in with</legend>
              <div className="flex flex-wrap gap-x-5 gap-y-1 text-sm">
                {(["token", "oauth"] as const).map((a) => (
                  <label key={a} className="flex cursor-pointer items-center gap-2">
                    <input
                      type="radio"
                      name="auth"
                      checked={draft.auth === a}
                      onChange={() => set({ auth: a })}
                      className="size-4 accent-primary"
                    />
                    {a === "token" ? "A token, or nothing" : "OAuth, on the dashboard"}
                  </label>
                ))}
              </div>
            </fieldset>
          ) : null}
          {writesSecrets && draft.auth === "oauth" ? (
            <SignInFields draft={draft} set={set} secretSet={clientSecretSet} />
          ) : null}
          {writesSecrets && draft.auth === "token" ? (
            <Field
              label="Token"
              htmlFor="server-token"
              hint={
                tokenSet
                  ? "A token is set. Type a new one to replace it; it is never shown again."
                  : "Optional. Sent as Authorization: Bearer <token>, kept in the secret store, never shown again."
              }
            >
              <Input
                id="server-token"
                type="password"
                value={draft.token}
                autoComplete="off"
                spellCheck={false}
                placeholder={tokenSet ? "••••••••" : ""}
                onChange={(e) => set({ token: e.target.value })}
              />
            </Field>
          ) : null}
          {writesSecrets && draft.auth === "token" ? (
            <details className="text-sm">
              <summary className="cursor-pointer text-muted-foreground">
                Use a secret you manage in the secret store yourself
              </summary>
              <div className="pt-2">
                <AuthRef draft={draft} set={set} />
              </div>
            </details>
          ) : writesSecrets ? null : (
            <AuthRef draft={draft} set={set} />
          )}
        </>
      ) : (
        <>
          <Field label="Command" htmlFor="server-command" hint="One argument per line.">
            <TextArea
              id="server-command"
              value={draft.command}
              spellCheck={false}
              onChange={(e) => set({ command: e.target.value })}
            />
          </Field>
          <EnvFields
            rows={draft.env}
            set={(env) => set({ env })}
            owner={{ teamId, server: draft.name.trim() }}
            writesSecrets={writesSecrets}
          />
          <Field
            label="Settings"
            htmlFor="server-vars"
            hint="NAME=value, one per line: plain values such as a host or a port, shown as they are. Secrets go in the environment."
          >
            <TextArea
              id="server-vars"
              value={draft.vars}
              spellCheck={false}
              onChange={(e) => set({ vars: e.target.value })}
            />
          </Field>
          <Field
            label="Network"
            htmlFor="server-egress"
            hint="host:port, one per line: where its sandbox may connect. It reaches nothing else."
          >
            <TextArea
              id="server-egress"
              value={draft.egress}
              spellCheck={false}
              onChange={(e) => set({ egress: e.target.value })}
            />
          </Field>
          {missesRegistry(draft) ? (
            <p className="text-sm text-muted-foreground">
              npx installs the server when its sandbox starts, so it needs{" "}
              <Mono>{NPM_REGISTRY}</Mono>.{" "}
              <button
                type="button"
                className="underline underline-offset-2"
                onClick={() =>
                  set({
                    egress: draft.egress.trim()
                      ? `${draft.egress.trimEnd()}\n${NPM_REGISTRY}`
                      : NPM_REGISTRY,
                  })
                }
              >
                Add it
              </button>
            </p>
          ) : null}
        </>
      )}
      <SwitchField
        label="Bare"
        description="Its tools reach the model without the server's name in front."
        checked={draft.bare}
        onCheckedChange={(bare) => set({ bare })}
      />
    </>
  );
}

/**
 * A command server's environment, a row per variable. Where the form writes
 * secrets, each is a value typed here and kept in the secret store, or names
 * a secret already there; in a draft, which writes none, each names one.
 */
function EnvFields({
  rows,
  set,
  owner,
  writesSecrets,
}: {
  rows: EnvRow[];
  set: (rows: EnvRow[]) => void;
  /** The server the rows are in, whose own secrets a stored value is kept in. */
  owner: Owner;
  writesSecrets: boolean;
}) {
  const add = useRef<HTMLButtonElement>(null);
  const change = (i: number, row: EnvRow) => set(rows.map((r, j) => (j === i ? row : r)));
  return (
    <fieldset className="space-y-1.5" aria-describedby="server-env-hint">
      <legend className="text-sm font-medium">Environment</legend>
      {rows.map((row, i) => {
        // Named by place, not by what is typed, so a label holds still while the name is typed.
        const what = `Variable ${i + 1}`;
        const asValue = writesSecrets && row.kind === "value";
        const switchSays = asValue ? "Use a reference instead" : "Type a value instead";
        return (
          <div
            // biome-ignore lint/suspicious/noArrayIndexKey: a row has no id of its own; every input is controlled by the draft, so a removed row's neighbours keep their own values
            key={i}
            className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto] items-center gap-x-2 gap-y-1"
          >
            <Input
              aria-label={`${what} name`}
              value={row.name}
              placeholder="NAME"
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              onChange={(e) => change(i, renamedEnvRow(row, e.target.value, owner))}
            />
            {row.kind === "value" && asValue ? (
              <Input
                aria-label={`${what} value`}
                type="password"
                value={row.value}
                autoComplete="new-password"
                spellCheck={false}
                placeholder={row.stored ? "Stored. Type to replace it." : "Its value"}
                onChange={(e) => change(i, { ...row, value: e.target.value })}
              />
            ) : (
              <Input
                aria-label={`${what} reference`}
                value={row.kind === "reference" ? row.ref : (row.stored ?? "")}
                autoComplete="off"
                spellCheck={false}
                placeholder="teams/<team>/mcp/<name>#<key>"
                className="font-mono"
                onChange={(e) =>
                  change(i, { kind: "reference", name: row.name, ref: e.target.value })
                }
              />
            )}
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="shrink-0"
              aria-label={`Remove ${what.toLowerCase()}`}
              onClick={() => {
                set(rows.filter((_, j) => j !== i));
                add.current?.focus();
              }}
            >
              <X aria-hidden />
            </Button>
            {writesSecrets ? (
              <button
                type="button"
                // Its words first, then which row: each switch is told apart, and still found by what it says.
                aria-label={`${switchSays} for ${what.toLowerCase()}`}
                className="col-start-2 justify-self-start text-xs text-muted-foreground underline underline-offset-2 hover:text-foreground"
                onClick={() => change(i, toggledEnvRow(row, owner))}
              >
                {switchSays}
              </button>
            ) : null}
          </div>
        );
      })}
      <Button
        ref={add}
        type="button"
        variant="ghost"
        size="sm"
        onClick={() => set([...rows, newEnvRow(writesSecrets)])}
      >
        <Plus aria-hidden />
        Add a variable
      </Button>
      <p id="server-env-hint" className="text-xs text-muted-foreground">
        {writesSecrets
          ? "Secrets the command reads. A value typed here is kept in the secret store and never shown again; a reference names a secret already there. Removing a variable leaves its secret in the store."
          : "Secrets the command reads, each a reference to the secret store: a draft writes no secret."}
      </p>
    </fieldset>
  );
}

function AuthRef({
  draft,
  set,
}: {
  draft: ServerDraft;
  set: (patch: Partial<ServerDraft>) => void;
}) {
  return (
    <Field
      label="Bearer token reference"
      htmlFor="server-auth"
      hint="Optional. teams/<team_id>/mcp/<name>#<key>, a secret already in the store."
    >
      <Input
        id="server-auth"
        value={draft.authRef}
        spellCheck={false}
        onChange={(e) => set({ authRef: e.target.value })}
      />
    </Field>
  );
}

/**
 * A server that signs in: the client it signs in as, and the scopes to ask
 * for. Most servers register openarity on their own at the first Connect, so
 * that is the default; a client registered by hand is for a provider that
 * registers nobody, and only then is its redirect URI worth showing.
 */
function SignInFields({
  draft,
  set,
  secretSet,
}: {
  draft: ServerDraft;
  set: (patch: Partial<ServerDraft>) => void;
  secretSet: boolean;
}) {
  const callback = `${window.location.origin}/oauth/mcp/callback`;
  const options = [
    {
      value: "auto",
      label: "Register automatically",
      hint: "openarity registers itself with the server's sign-in when you connect. Nothing to copy.",
    },
    {
      value: "own",
      label: "Use a client you registered",
      hint: "For a provider that needs a client registered by hand.",
    },
  ] as const;
  return (
    <>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">Client</legend>
        {options.map((o) => (
          <label key={o.value} className="flex cursor-pointer items-start gap-2 text-sm">
            <input
              type="radio"
              name="client"
              checked={draft.client === o.value}
              onChange={() => set({ client: o.value })}
              aria-describedby={`server-client-${o.value}-hint`}
              className="mt-0.5 size-4 shrink-0 accent-primary"
            />
            <span className="min-w-0">
              {o.label}
              <span
                id={`server-client-${o.value}-hint`}
                className="block text-xs text-muted-foreground"
              >
                {o.hint}
              </span>
            </span>
          </label>
        ))}
      </fieldset>
      {draft.client === "own" ? (
        <OwnClientFields draft={draft} set={set} secretSet={secretSet} callback={callback} />
      ) : null}
      <Field
        label="Scopes"
        htmlFor="server-scopes"
        hint="Optional, separated by spaces. Empty asks for what the server offers, which a server offering many refuses."
      >
        <TextArea
          id="server-scopes"
          value={draft.scopes}
          spellCheck={false}
          onChange={(e) => set({ scopes: e.target.value })}
        />
      </Field>
    </>
  );
}

/** A client registered by hand: its id, its secret if it is a confidential one, and where it sends people back. */
function OwnClientFields({
  draft,
  set,
  secretSet,
  callback,
}: {
  draft: ServerDraft;
  set: (patch: Partial<ServerDraft>) => void;
  secretSet: boolean;
  callback: string;
}) {
  return (
    <>
      <div className="space-y-1">
        <p className="text-xs text-muted-foreground">Register the client with this redirect URI:</p>
        <CopyId value={callback} label="redirect URI" />
      </div>
      <Field label="Client ID" htmlFor="server-client-id">
        <Input
          id="server-client-id"
          value={draft.clientId}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => set({ clientId: e.target.value })}
        />
      </Field>
      <Field
        label="Client secret"
        htmlFor="server-client-secret"
        hint={
          secretSet
            ? "A secret is set. Type a new one to replace it; it is never shown again."
            : "For a confidential client. Kept in the secret store, never shown again."
        }
      >
        <Input
          id="server-client-secret"
          type="password"
          value={draft.clientSecret}
          autoComplete="off"
          spellCheck={false}
          placeholder={secretSet ? "••••••••" : ""}
          onChange={(e) => set({ clientSecret: e.target.value })}
        />
      </Field>
    </>
  );
}
