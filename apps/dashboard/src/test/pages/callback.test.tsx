import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import * as oidc from "@/api/oidc";
import { getToken, setToken } from "@/api/token";
import { brain, showAt } from "@/test/brain";

const { Route, whatToTry } = await import("@/routes/ui.callback");
const { Route: SessionsRoute } = await import("@/routes/ui.sessions.index");
await (Route.options.component as { preload?: () => Promise<void> }).preload?.();

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  window.history.replaceState(null, "", "/");
  setToken(null);
});

const q = (s: string) => new URLSearchParams(s);

describe("what a failed sign-in says to try", () => {
  it("tells someone the provider turned away who to ask", () => {
    const said = whatToTry(q("error=access_denied"), "the provider refused the login");
    expect(said.title).toMatch(/refused the sign-in/);
    expect(said.advice).toMatch(/whoever runs the identity provider/);
  });

  it("asks for another try when the provider failed some other way", () => {
    expect(whatToTry(q("error=server_error"), "x").advice).toMatch(/^Start again/);
  });

  it.each([
    "this login was not started in this tab, so it cannot be completed here",
    "the provider returned a state this tab did not send",
  ])("sends someone back to start here when %s", (message) => {
    expect(whatToTry(q("code=c&state=s"), message).title).toBe(
      "This sign-in was started somewhere else",
    );
  });

  it("says the answer could not be used when the exchange failed", () => {
    expect(whatToTry(q("code=c&state=s"), "invalid_grant").title).toBe("Sign-in did not complete");
  });
});

it("shows what to try, the provider's words, and a way to start again", async () => {
  brain({
    "GET /auth/config": {
      body: {
        environment: "staging",
        dev_token_accepted: false,
        oidc: { issuer: "http://idp.test", client_id: "openarity" },
      },
    },
  });
  window.history.replaceState(
    null,
    "",
    "/ui/callback?error=access_denied&error_description=User+is+not+assigned+to+this+app",
  );
  window.sessionStorage.setItem("openarity.pkce.return", "/ui/sessions?channel=c1");
  const router = showAt("/ui/callback", [
    ["/ui/callback", Route],
    ["/ui/sessions", SessionsRoute],
  ]);
  setToken("left-over");

  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("The identity provider refused the sign-in");
  expect(alert).toHaveTextContent("User is not assigned to this app");
  await userEvent.click(screen.getByRole("button", { name: "Start again" }));
  expect(getToken()).toBeNull();
  // Where it began, with all it asked: a computer to link, say.
  await waitFor(() => expect(router.state.location.href).toBe("/ui/sessions?channel=c1"));
});

// The exchange fails, which has forgotten by then where the sign-in began.
it("starts again from the same page when the provider's answer was no use", async () => {
  brain({
    "GET /auth/config": {
      body: {
        environment: "staging",
        dev_token_accepted: false,
        oidc: { issuer: "http://idp.test", client_id: "openarity" },
      },
    },
  });
  window.history.replaceState(null, "", "/ui/callback?code=c&state=forged");
  for (const [key, kept] of [
    ["verifier", "v"],
    ["state", "s"],
    ["return", "/ui/sessions?channel=c1"],
  ]) {
    window.sessionStorage.setItem(`openarity.pkce.${key}`, kept as string);
  }
  const router = showAt("/ui/callback", [
    ["/ui/callback", Route],
    ["/ui/sessions", SessionsRoute],
  ]);
  await userEvent.click(await screen.findByRole("button", { name: "Start again" }));
  await waitFor(() => expect(router.state.location.href).toBe("/ui/sessions?channel=c1"));
});

it("returns to where the sign-in started, its query included", async () => {
  vi.spyOn(oidc, "completeLogin").mockResolvedValue({
    session: { access: "fresh" } as never,
    returnTo: "/ui/sessions?channel=c1",
  });
  brain({
    "GET /auth/config": {
      body: {
        environment: "staging",
        dev_token_accepted: false,
        oidc: { issuer: "http://idp.test", client_id: "openarity" },
      },
    },
  });
  window.history.replaceState(null, "", "/ui/callback?code=c&state=s");
  const router = showAt("/ui/callback", [
    ["/ui/callback", Route],
    ["/ui/sessions", SessionsRoute],
  ]);

  await waitFor(() => expect(router.state.location.href).toBe("/ui/sessions?channel=c1"));
});
