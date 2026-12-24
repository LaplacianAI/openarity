/** How a person of the team is named, and their own name before it is sent. */
import type { Member } from "@/api/types";

type Named = Pick<Member, "name" | "email" | "subject">;

/** What a person goes by: their name, else what their account is known by. */
export function memberName(m: Named): string {
  return m.name || m.email || m.subject;
}

/**
 * Whose account it is, where rights are given or taken: the email first, as
 * a name is its owner's to choose.
 */
export function memberAccount(m: Named): string {
  return m.email || m.name || m.subject;
}

/** Both, for what must not mix up two people of one name. */
export function memberInFull(m: Named): string {
  return m.name && m.email ? `${m.name} (${m.email})` : memberName(m);
}

/** An email address, wherever in a name it is: names.HoldsEmail in the brain. */
const EMAIL = /[^ @]@[^ @]+\.[^ @]/;

/**
 * Why a name cannot be one's own, for the mistake a person makes; the brain
 * refuses the rest, and says why.
 */
export function ownNameProblem(name: string): string | null {
  return EMAIL.test(name)
    ? "That is an email address. Agents never call anyone by one, so write a name."
    : null;
}
