import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { forgetKeptAnswerers, keepAnswerer, useKeptAnswerer } from "./answerer";

const KEY = (team: string) => `openarity:answerer:${team}`;
const triage = { id: "a1", name: "triage" };

beforeEach(() => {
  window.localStorage.clear();
  forgetKeptAnswerers();
});
afterEach(() => {
  window.localStorage.clear();
  forgetKeptAnswerers();
});

function kept(team: string | null) {
  return renderHook(({ t }) => useKeptAnswerer(t), { initialProps: { t: team } });
}

/** Another tab's write: storage changed there, and this tab is told. */
function otherTab(key: string | null, value: string | null) {
  act(() => {
    if (key !== null) {
      if (value === null) window.localStorage.removeItem(key);
      else window.localStorage.setItem(key, value);
    } else {
      window.localStorage.clear();
    }
    window.dispatchEvent(new StorageEvent("storage", { key, newValue: value }));
  });
}

// Three states: nothing kept, cleared, an agent. Cleared is not nothing:
// it is never given the hub agent back unasked.
describe("the choice kept", () => {
  it("is nothing for a team that never chose", () => {
    expect(kept("t1").result.current).toBeUndefined();
  });

  it("is the agent chosen, kept in the browser", () => {
    const { result } = kept("t1");
    act(() => keepAnswerer("t1", triage));
    expect(result.current).toEqual(triage);
    expect(JSON.parse(window.localStorage.getItem(KEY("t1")) ?? "")).toEqual(triage);
  });

  it("is cleared, not nothing, once the choice is let go", () => {
    const { result } = kept("t1");
    act(() => keepAnswerer("t1", triage));
    act(() => keepAnswerer("t1", null));
    expect(result.current).toBeNull();
    expect(window.localStorage.getItem(KEY("t1"))).toBe("null");
  });

  it("is read from the browser on a new page, in each of the three states", () => {
    window.localStorage.setItem(KEY("t1"), JSON.stringify(triage));
    window.localStorage.setItem(KEY("t2"), "null");
    expect(kept("t1").result.current).toEqual(triage);
    expect(kept("t2").result.current).toBeNull();
    expect(kept("t3").result.current).toBeUndefined();
  });

  // Anything else in storage, written by hand or by an older page, is
  // nothing kept: the hub agent is offered again rather than a broken pick.
  it("is nothing for what is not an agent", () => {
    for (const raw of ["{", '"triage"', '{"id":"a1"}', '{"id":1,"name":"triage"}', "[]"]) {
      window.localStorage.setItem(KEY("t1"), raw);
      forgetKeptAnswerers();
      expect(kept("t1").result.current).toBeUndefined();
    }
  });

  it("is kept per team", () => {
    const one = kept("t1");
    const two = kept("t2");
    act(() => keepAnswerer("t1", triage));
    expect(one.result.current).toEqual(triage);
    expect(two.result.current).toBeUndefined();
  });

  it("follows the team: a switch reads the other team's", () => {
    act(() => keepAnswerer("t1", triage));
    const { result, rerender } = kept("t1");
    expect(result.current).toEqual(triage);
    rerender({ t: "t2" });
    expect(result.current).toBeUndefined();
  });

  it("is nothing for no team, whatever another team keeps", () => {
    act(() => keepAnswerer("t1", triage));
    expect(kept(null).result.current).toBeUndefined();
  });
});

describe("another tab", () => {
  it("is followed: its choice for this team is read again", () => {
    const { result } = kept("t1");
    act(() => keepAnswerer("t1", triage));
    otherTab(KEY("t1"), JSON.stringify({ id: "a2", name: "billing" }));
    expect(result.current).toEqual({ id: "a2", name: "billing" });
    otherTab(KEY("t1"), "null");
    expect(result.current).toBeNull();
  });

  it("changes nothing here with another team's choice, or another key", () => {
    const { result } = kept("t1");
    act(() => keepAnswerer("t1", triage));
    // Written behind this tab's back with no event, then an unrelated event:
    // the cached choice stands.
    window.localStorage.setItem(KEY("t1"), "null");
    otherTab(KEY("t2"), JSON.stringify({ id: "a2", name: "billing" }));
    otherTab("theme", "dark");
    expect(result.current).toEqual(triage);
  });

  it("clearing all of storage is read as nothing kept", () => {
    const { result } = kept("t1");
    act(() => keepAnswerer("t1", triage));
    otherTab(null, null);
    expect(result.current).toBeUndefined();
  });
});
