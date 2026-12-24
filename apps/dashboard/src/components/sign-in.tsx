import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";

import { beginLogin, pkceAvailable } from "@/api/oidc";
import { useAuthConfig } from "@/api/session";
import { setToken } from "@/api/token";
import { EntryFrame } from "@/components/entry-frame";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

/**
 * The login screen, which the brain describes rather than this app deciding.
 *
 * /auth/config is public and answers before anybody has a token, so the page
 * can ask "how do I sign in here" and get a different answer on a laptop and
 * in a cluster without a second build.
 */
export function SignIn({
  title,
  why,
  auto = false,
  afresh = false,
}: {
  /** What signing in is for here, where that is not the dashboard. */
  title?: string;
  why?: string;
  /** Goes to the provider by itself, once: for a page an app opened in a new tab, which never has a session. */
  auto?: boolean;
  /** Lets someone else in than whoever the provider knows here. */
  afresh?: boolean;
}) {
  const config = useAuthConfig();

  return (
    <SignInFrame title={title} why={why}>
      {config.isPending ? (
        <p className="text-sm text-muted-foreground">Asking the brain how to sign in…</p>
      ) : config.isError ? (
        <Unreachable message={config.error.message} />
      ) : config.data.oidc ? (
        <Oidc
          issuer={config.data.oidc.issuer}
          clientId={config.data.oidc.client_id}
          auto={auto}
          afresh={afresh}
        />
      ) : config.data.dev_token_accepted ? (
        <DevToken />
      ) : (
        <NoWayIn />
      )}
    </SignInFrame>
  );
}

/** Signing in, on its own page. Shared with the callback, so a failed sign-in looks like where it started. */
export function SignInFrame({
  title = "Sign in",
  why = "Your team's agents, what they are doing, and how they are set up.",
  children,
}: {
  title?: string;
  why?: string;
  children: ReactNode;
}) {
  return (
    <EntryFrame title={title} why={why}>
      {children}
    </EntryFrame>
  );
}

const AUTO_KEY = "openarity.signin.auto";

/**
 * Whether sign-in may start by itself at this address: once in a tab. A
 * session the brain refuses, or a person who comes back with Back, would
 * otherwise be sent to the provider again and again.
 */
function firstTimeHere(): boolean {
  const here = window.location.pathname + window.location.search;
  try {
    if (window.sessionStorage.getItem(AUTO_KEY) === here) return false;
    window.sessionStorage.setItem(AUTO_KEY, here);
    return true;
  } catch {
    return false; // nothing to remember it by, so it waits for a press
  }
}

function Unreachable({ message }: { message: string }) {
  return (
    <div role="alert" className="rounded-md border border-destructive/40 bg-surface px-4 py-3">
      <h2 className="text-sm font-semibold">The brain did not answer</h2>
      <p className="mt-1 text-sm text-muted-foreground">
        This page is served by the brain, so if it loaded but the API did not respond, the server is
        starting or something in front of it is not passing requests through.
      </p>
      <p className="mt-2 font-mono text-xs text-muted-foreground">{message}</p>
    </div>
  );
}

function DevToken() {
  const [value, setValue] = useState("");

  return (
    <form
      className="space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        const trimmed = value.trim();
        if (trimmed) setToken(trimmed);
      }}
    >
      <div className="space-y-1.5">
        <Label htmlFor="dev-token">Development token</Label>
        <Input
          id="dev-token"
          type="password"
          autoComplete="off"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          placeholder="Paste the development token"
        />
      </div>
      <Button type="submit" className="w-full" disabled={!value.trim()}>
        Sign in
      </Button>
      <p className="text-xs text-muted-foreground">
        This brain is running in development and accepts a shared token. It is refused outside
        development, where an identity provider takes its place.
      </p>
    </form>
  );
}

function Oidc({
  issuer,
  clientId,
  auto,
  afresh,
}: {
  issuer: string;
  clientId: string;
  auto: boolean;
  afresh: boolean;
}) {
  const [error, setError] = useState<string | null>(null);
  const [going, setGoing] = useState(false);
  const begun = useRef(false);

  const begin = useCallback(() => {
    setGoing(true);
    setError(null);
    // The path being left, so the provider returns to the screen that
    // was wanted rather than always to the overview.
    const back = window.location.pathname + window.location.search;
    beginLogin(issuer, clientId, back, afresh).catch((err: unknown) => {
      setGoing(false);
      setError(err instanceof Error ? err.message : String(err));
    });
  }, [issuer, clientId, afresh]);

  useEffect(() => {
    // StrictMode runs effects twice, and a second start would throw away the
    // verifier the first one's code needs.
    if (!auto || begun.current || !pkceAvailable()) return;
    begun.current = true;
    if (afresh || firstTimeHere()) begin();
  }, [auto, afresh, begin]);

  // Not a warning: without SubtleCrypto there is no S256 challenge, and a
  // "plain" one would make the verifier decorative. Said before the button is
  // pressed rather than after the redirect fails.
  if (!pkceAvailable()) {
    return (
      <div role="alert" className="rounded-md border border-border-strong bg-surface px-4 py-4">
        <h2 className="text-sm font-semibold">This page cannot sign you in</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          Signing in needs Web Crypto, which browsers only provide in a secure context. This page
          was loaded over plain HTTP from <span className="font-mono">{window.location.host}</span>,
          which is not one.
        </p>
        <p className="mt-2 text-xs text-muted-foreground">
          Reach it at <span className="font-mono">127.0.0.1</span>, which counts as secure, or serve
          it over HTTPS. <code className="font-mono">oa login</code> works either way.
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-3">
      <Button className="w-full" disabled={going} onClick={begin}>
        {going ? "Redirecting…" : "Sign in"}
      </Button>
      <p className="text-xs text-muted-foreground">
        Through this brain's identity provider,{" "}
        <span className="font-mono break-all">{issuer}</span>
      </p>
      {error ? (
        <p role="alert" className="font-mono text-xs break-all text-destructive">
          {error}
        </p>
      ) : null}
    </div>
  );
}

function NoWayIn() {
  return (
    <div role="alert" className="rounded-md border border-border-strong bg-surface px-4 py-4">
      <h2 className="text-sm font-semibold">This brain accepts no logins</h2>
      <p className="mt-1 text-sm text-muted-foreground">
        It has no identity provider connected and no development sign-in, so there is no way to sign
        in. Ask whoever runs it to connect an identity provider.
      </p>
    </div>
  );
}
