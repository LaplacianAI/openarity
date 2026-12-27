import { describe, expect, it } from "vitest";

import {
  memberAccount,
  memberAuthor,
  memberInFull,
  memberName,
  ownNameProblem,
  sharesName,
} from "./members";

const priya = { name: "Priya Nair", email: "priya@acme.test", subject: "7f3a" };

describe("how a member is named", () => {
  it.each([
    [priya, "Priya Nair", "priya@acme.test", "Priya Nair (priya@acme.test)"],
    [{ ...priya, name: undefined }, "priya@acme.test", "priya@acme.test", "priya@acme.test"],
    [{ ...priya, email: undefined }, "Priya Nair", "Priya Nair (7f3a)", "Priya Nair (7f3a)"],
    [{ ...priya, email: undefined, channel_user: true }, "Priya Nair", "Priya Nair", "Priya Nair"],
    [{ subject: "7f3a" }, "7f3a", "7f3a", "7f3a"],
  ])("%o is %s, their account %s, in full %s", (m, name, account, full) => {
    expect(memberName(m)).toBe(name);
    expect(memberAccount(m)).toBe(account);
    expect(memberInFull(m)).toBe(full);
    // A message's author is never a name beside an id.
    expect(memberAuthor(m)).toBe("email" in m && m.email ? m.email : name);
  });
});

describe("one's own name", () => {
  it.each(["priya@acme.test", "Priya <priya@acme.test>"])("%s holds an email", (name) => {
    expect(ownNameProblem(name)).toMatch(/^That is an email address/);
  });
  it.each(["\u200b", "\u200b \u2060", "\u2800"])("%o shows nothing", (name) => {
    expect(ownNameProblem(name)).toMatch(/^Nothing of that shows/);
  });
  it.each(["Priya", "@priya", "Priya @ Acme.io", ""])("%s holds none", (name) => {
    expect(ownNameProblem(name)).toBeNull();
  });
});

describe("two let in under one name", () => {
  const sam = (id: string, more: object = {}) => ({
    user_id: id,
    name: "Sam",
    subject: `s:${id}`,
    role: "member",
    channel_user: true,
    ...more,
  });
  it("are told apart, and nobody else is", () => {
    const [a, b, signsIn] = [sam("1"), sam("2"), sam("3", { channel_user: false })];
    expect(sharesName(a, [a, b, signsIn])).toBe(true);
    // One who signs in has an email or a sign-in id under the name.
    expect(sharesName(signsIn, [a, b, signsIn])).toBe(false);
    expect(sharesName(a, [a, signsIn, sam("4", { name: "Ana" })])).toBe(false);
  });
});
