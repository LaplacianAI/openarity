import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import type { TeamSettings } from "@/api/types";
import { draftOf, isDirty } from "@/lib/team-settings/draft";
import { settingsRequest } from "@/lib/team-settings/request";
import { brain, choose, team } from "@/test/brain";
import { showSettings } from "@/test/settings";

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const WAKE = "https://api.instabox.sh/v1/machines/m_abc/wake";

const BASE: TeamSettings = {
  model: null,
  search: { provider: "none", url: null, key_set: false },
  sandbox: { provider: "none", url: null, key_set: false },
  improvement: false,
  judge_model: null,
  improvement_sample_share: 10,
  improvement_daily_passes: 20,
  improvement_pass_tokens: 400_000,
  improvement_pass_minutes: 20,
  improvement_daily_runs: 5,
  improvement_since: null,
  compaction_messages: 100,
  compaction_tokens_min: 50_000,
  compaction_tokens_max: 60_000,
  hub: null,
  updated_at: "2026-12-04T09:00:00Z",
};

const SANDBOXD: TeamSettings = {
  ...BASE,
  sandbox: {
    provider: "sandboxd",
    url: "http://100.64.0.1:9090",
    key_set: true,
    keep_hours: 24,
    idle_minutes: null,
    workspace_size: null,
    wake: null,
  },
};

const WOKEN: TeamSettings = {
  ...SANDBOXD,
  sandbox: { ...SANDBOXD.sandbox, wake: { url: WAKE, key_set: true } },
};

const sent = (s: TeamSettings) =>
  settingsRequest(draftOf(s), s) as { sandbox: Record<string, unknown> };

describe("the wake the form sends", () => {
  it("leaves the wake out while it is unchanged, so the brain keeps it and its key", () => {
    expect(sent(WOKEN).sandbox).not.toHaveProperty("wake");
    expect(sent(SANDBOXD).sandbox).not.toHaveProperty("wake");
  });

  it("sends a new URL with its key, exactly as typed", () => {
    const d = { ...draftOf(SANDBOXD), wakeURL: ` ${WAKE} `, wakeKey: " ibk " };
    expect(settingsRequest(d, SANDBOXD)).toMatchObject({
      sandbox: { wake: { url: WAKE, api_key: " ibk " } },
    });
  });

  it("asks for the key when a URL is new, or moved", () => {
    expect(settingsRequest({ ...draftOf(SANDBOXD), wakeURL: WAKE }, SANDBOXD)).toMatch(/API key/);
    expect(settingsRequest({ ...draftOf(WOKEN), wakeURL: `${WAKE}?x` }, WOKEN)).toMatch(
      /old wake URL/,
    );
  });

  it("refuses a URL that is not https", () => {
    const d = { ...draftOf(SANDBOXD), wakeURL: "http://api.instabox.sh/w", wakeKey: "k" };
    expect(settingsRequest(d, SANDBOXD)).toMatch(/https/);
  });

  it("clears a stored wake with null, and says nothing when there was none", () => {
    const cleared = settingsRequest({ ...draftOf(WOKEN), wakeURL: "" }, WOKEN) as {
      sandbox: object;
    };
    expect(cleared.sandbox).toHaveProperty("wake", null);

    const nothing = settingsRequest({ ...draftOf(SANDBOXD), wakeURL: "" }, SANDBOXD) as {
      sandbox: object;
    };
    expect(nothing.sandbox).not.toHaveProperty("wake");
  });

  it("sends none for a provider that wakes its own rooms", () => {
    const d = {
      ...draftOf(WOKEN),
      sandbox: "daytona" as const,
      sandboxURL: "",
      sandboxKey: "k",
      wakeKey: "typed",
    };
    expect((settingsRequest(d, WOKEN) as { sandbox: object }).sandbox).not.toHaveProperty("wake");
  });

  it("counts a typed URL or key as a change to the sandbox, and a put-back as none", () => {
    expect(isDirty("sandbox", { ...draftOf(SANDBOXD), wakeURL: WAKE }, SANDBOXD)).toBe(true);
    expect(isDirty("sandbox", { ...draftOf(WOKEN), wakeKey: "k" }, WOKEN)).toBe(true);
    expect(isDirty("sandbox", draftOf(WOKEN), WOKEN)).toBe(false);
  });
});

async function open(stored: TeamSettings, perms = ["team:settings"]) {
  const seen = brain({
    ...team(perms),
    "GET /teams/{id}/settings": { body: stored },
    "PUT /teams/{id}/settings": { body: { ...stored, updated_at: "2026-12-04T10:00:00Z" } },
  });
  showSettings("/ui/settings/tools");
  return { seen, sandbox: within(await screen.findByRole("region", { name: "Sandbox" })) };
}

const put = (seen: { method: string; body: BodyInit | null | undefined }[]) => {
  const p = seen.find((s) => s.method === "PUT");
  return p ? JSON.parse(String(p.body)) : undefined;
};

describe("the wake on the page", () => {
  it("is shut for a sandbox with none, says Off, and opens to its fields", async () => {
    const { sandbox } = await open(SANDBOXD);
    const toggle = sandbox.getByRole("button", { name: /wake a paused machine/i });

    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(toggle).toHaveTextContent("Off");
    expect(sandbox.queryByLabelText("Wake URL")).toBeNull();

    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(sandbox.getByLabelText("Wake URL")).toHaveValue("");
  });

  it("starts open, and says its key is set, for a wake already saved", async () => {
    const { sandbox } = await open(WOKEN);
    expect(sandbox.getByLabelText("Wake URL")).toHaveValue(WAKE);
    expect(sandbox.getByRole("button", { name: /wake a paused machine/i })).toHaveTextContent(
      "On · key set",
    );
    // The token's hint says the same; the wake key's is the second.
    expect(sandbox.getAllByText("A key is set. Leave this empty to keep it.")).toHaveLength(2);
  });

  it("is offered for sandboxd alone", async () => {
    const { sandbox } = await open(SANDBOXD);
    expect(sandbox.getByRole("button", { name: /wake a paused machine/i })).toBeInTheDocument();
    await choose(sandbox.getByLabelText("Sandbox provider"), /^Daytona/);
    expect(sandbox.queryByRole("button", { name: /wake a paused machine/i })).toBeNull();
  });

  it("saves a typed URL and key, and never shows the key back", async () => {
    const { seen, sandbox } = await open(SANDBOXD);
    await userEvent.click(sandbox.getByRole("button", { name: /wake a paused machine/i }));
    await userEvent.type(sandbox.getByLabelText("Wake URL"), WAKE);
    await userEvent.type(sandbox.getByLabelText("Wake key"), "ibk_secret");
    await userEvent.click(sandbox.getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(put(seen)).toBeDefined());
    expect(put(seen).sandbox.wake).toEqual({ url: WAKE, api_key: "ibk_secret" });
  });

  it("removes a saved wake with Save, and says so first", async () => {
    const { seen, sandbox } = await open(WOKEN);
    await userEvent.click(sandbox.getByRole("button", { name: /^remove wake$/i }));

    expect(sandbox.getByRole("status")).toHaveTextContent("Saving stops the brain waking");
    expect(sandbox.getByRole("button", { name: /wake a paused machine/i })).toHaveTextContent(
      "Off",
    );
    await userEvent.click(sandbox.getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(put(seen)).toBeDefined());
    expect(put(seen).sandbox.wake).toBeNull();
  });

  it("shows a reader what is set, and offers them no way to change it", async () => {
    const { sandbox } = await open(WOKEN, []);
    expect(sandbox.getByLabelText("Wake URL")).toBeDisabled();
    expect(sandbox.getByLabelText("Wake key")).toBeDisabled();
    expect(sandbox.queryByRole("button", { name: /^remove wake$/i })).toBeDisabled();
  });
});
