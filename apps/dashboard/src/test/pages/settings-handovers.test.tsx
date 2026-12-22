import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import type { TeamSettings } from "@/api/types";
import { brain, type Seen, team } from "@/test/brain";
import { showSettings } from "@/test/settings";

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const STORED: TeamSettings = {
  model: { name: "gpt-5", max_tokens: 4096 },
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
  handovers: true,
  max_handovers: 5,
  hub: null,
  updated_at: "2026-10-21T09:00:00Z",
};

function put(seen: Seen[]) {
  const p = seen.find((s) => s.method === "PUT");
  return p ? JSON.parse(String(p.body)) : undefined;
}

async function open(stored: TeamSettings = STORED, perms = ["team:settings"]) {
  const seen = brain({
    ...team(perms),
    "GET /teams/{id}/settings": { body: stored },
    "PUT /teams/{id}/settings": (s: Seen) => ({
      body: {
        ...stored,
        ...JSON.parse(String(s.body)),
        search: stored.search,
        sandbox: stored.sandbox,
      },
    }),
  });
  showSettings("/ui/settings/general");
  const region = async (name: string) => within(await screen.findByRole("region", { name }));
  return { seen, section: await region("Hand-overs"), region };
}

const most = (s: ReturnType<typeof within>) => s.getByLabelText("Hand-overs per chain");
const save = (s: ReturnType<typeof within>) =>
  userEvent.click(s.getByRole("button", { name: "Save" }));

it("saves a new limit, one at a time or typed, and only what changed", async () => {
  const { seen, section } = await open();
  expect(most(section)).toHaveValue("5");
  await userEvent.click(section.getByRole("button", { name: "One more" }));
  expect(most(section)).toHaveValue("6");
  await userEvent.click(section.getByRole("button", { name: "One fewer" }));
  expect(section.queryByRole("button", { name: "Save" })).toBeNull();
  await userEvent.clear(most(section));
  await userEvent.type(most(section), "8");
  await save(section);
  await section.findByText("Saved");
  expect(put(seen).max_handovers).toBe(8);
  expect(put(seen)).not.toHaveProperty("handovers");
});

it("turns hand-overs off, and sends no limit with it", async () => {
  const { seen, section } = await open();
  await userEvent.clear(most(section));
  await userEvent.type(most(section), "99");
  await userEvent.click(section.getByRole("switch", { name: "Agents may hand work over" }));
  expect(section.queryByLabelText("Hand-overs per chain")).toBeNull();
  await save(section);
  await waitFor(() => expect(put(seen)?.handovers).toBe(false));
  expect(put(seen)).not.toHaveProperty("max_handovers");
});

it.each(["0", "21", "", "two"])("refuses a limit of %j and sends nothing", async (typed) => {
  const { seen, section } = await open();
  await userEvent.clear(most(section));
  if (typed) await userEvent.type(most(section), typed);
  await save(section);
  expect(section.getByRole("alert")).toHaveTextContent("a whole number from 1 to 20");
  expect(put(seen)).toBeUndefined();
});

it("steps no further than the bounds", async () => {
  const { section } = await open({ ...STORED, max_handovers: 20 });
  expect(section.getByRole("button", { name: "One more" })).toBeDisabled();
  await userEvent.clear(most(section));
  await userEvent.type(most(section), "1");
  expect(section.getByRole("button", { name: "One fewer" })).toBeDisabled();
});

it("is left out of another section's Save", async () => {
  const { seen, section, region } = await open();
  await userEvent.click(section.getByRole("button", { name: "One more" }));
  const compaction = await region("Compaction");
  const messages = compaction.getByLabelText(/messages before a run compacts/i);
  await userEvent.clear(messages);
  await userEvent.type(messages, "200");
  await save(compaction);
  await waitFor(() => expect(put(seen)?.compaction_messages).toBe(200));
  expect(put(seen)).not.toHaveProperty("max_handovers");
  expect(most(section)).toHaveValue("6");
});

it("reads as five and on for a brain that sends neither, and is read-only without the permission", async () => {
  const { handovers: _h, max_handovers: _m, ...before } = STORED;
  const { section } = await open(before, []);
  expect(section.getByRole("switch")).toBeChecked();
  expect(section.getByRole("switch")).toBeDisabled();
  expect(most(section)).toHaveValue("5");
  expect(most(section)).toBeDisabled();
  expect(section.queryByRole("button", { name: "Save" })).toBeNull();
});

it("has nothing to save once turned back off, whatever limit was typed", async () => {
  const { section } = await open({ ...STORED, handovers: false });
  const on = section.getByRole("switch", { name: "Agents may hand work over" });
  await userEvent.click(on);
  await userEvent.click(section.getByRole("button", { name: "One more" }));
  await userEvent.click(on);
  expect(section.queryByRole("button", { name: "Save" })).toBeNull();
});
