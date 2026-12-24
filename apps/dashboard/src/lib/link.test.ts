import { expect, it } from "vitest";

import { appAddress, deviceWord, linkAsk, whoAnswers } from "./link";

const sent = {
  name: "Dana’s MacBook Air",
  platform: "macos",
  port: 53211,
  challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
  state: "n0-Real_state-of_the_app",
};

/** What the app sent, with some of it otherwise; undefined leaves it out. */
function address(over: Record<string, string | undefined> = {}): URLSearchParams {
  const all = { ...sent, port: String(sent.port), ...over };
  return new URLSearchParams(
    Object.entries(all).filter((e): e is [string, string] => e[1] !== undefined),
  );
}

it("reads what the app sent", () => {
  expect(linkAsk(address())).toEqual(sent);
  expect(linkAsk(address({ extra: "1", name: "  Dana’s MacBook Air " }))).toEqual(sent);
});

// The page must link nothing for half an address, or for one nobody's app
// made: whatever is wrong with it, there is nothing to press.
it("takes all of it or nothing", () => {
  const wrong: Record<string, (string | undefined)[]> = {
    name: [undefined, "", "   ", "a\tb", "x".repeat(201)],
    platform: [undefined, "", "mac", "toString", "5"],
    port: [
      ...[undefined, "", "0", "80", "1023", "65536", "53211.5", "53211x", "0x1", "-5"],
      "http://evil.example",
    ],
    challenge: [undefined, "", "short", `${sent.challenge}x`, `${sent.challenge.slice(1)}/`],
    state: [undefined, "", "short", "x".repeat(129), `${"x".repeat(20)}&pass=1`],
  };
  for (const [key, values] of Object.entries(wrong)) {
    for (const v of values) {
      expect(linkAsk(address({ [key]: v })), `${key} ${v}`).toBeNull();
    }
  }
});

// The whole of what keeps a pass on the person's own computer: a port goes
// in, and nothing that goes in can name another host.
it("goes back to this computer and nowhere else", () => {
  const url = new URL(appAddress(53211, "oap_a&b=c", "st#te"));
  expect(url.origin).toBe("http://127.0.0.1:53211");
  expect(url.pathname).toBe("/linked");
  expect(Object.fromEntries(url.searchParams)).toEqual({ pass: "oap_a&b=c", state: "st#te" });
  for (const port of [80, 0, 53211.5, Number.NaN, 70_000, "1@evil.example" as unknown as number]) {
    expect(() => appAddress(port, "p", "s")).toThrow(/no port/);
  }
});

it("names who answers, and counts the rest", () => {
  const of = (...agents: string[]) =>
    whoAnswers({ bots: agents.map((agent) => ({ id: agent, agent, word: null })) });
  expect(of("Helper")).toBe("Helper");
  expect(of("Helper", "Coder")).toBe("Helper and Coder");
  expect(of("Helper", "Coder", "Research", "Ops")).toBe("Helper, Coder, Research, and Ops");
  expect(of("Helper", "Coder", "Research", "Ops", "Bills")).toBe(
    "Helper, Coder, Research, and 2 more",
  );
});

it("says what kind of computer it is", () => {
  expect(deviceWord("macos")).toBe("Mac");
  expect(deviceWord("windows")).toBe("PC");
});
