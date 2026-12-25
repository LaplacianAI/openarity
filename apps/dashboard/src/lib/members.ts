/** How a person of the team is named, and their own name before it is sent. */
import type { Member } from "@/api/types";

type Named = Pick<Member, "name" | "email" | "subject" | "channel_user">;

/** What a person goes by: their name, else what their account is known by. */
export function memberName(m: Named): string {
  return m.name || m.email || m.subject;
}

/**
 * Whose account it is, where rights are given or taken: the email first, as
 * a name is its owner's to choose. With no email, their sign-in id stands
 * beside the name; someone a channel let in never signs in, and has the name an
 * admin gave them.
 */
export function memberAccount(m: Named): string {
  if (m.email) return m.email;
  if (!m.name) return m.subject;
  return m.channel_user ? m.name : `${m.name} (${m.subject})`;
}

/** Both, for what must not mix up two people of one name. */
export function memberInFull(m: Named): string {
  return m.name && m.email ? `${m.name} (${m.email})` : memberAccount(m);
}

/**
 * Whether a channel let in someone else by the same name. Neither has an email
 * or a sign-in id to tell them apart by, so the start of their id is shown.
 */
export function sharesName(m: Member, all: Member[]): boolean {
  const name = memberName(m);
  return Boolean(
    m.channel_user &&
      all.some((o) => o.user_id !== m.user_id && o.channel_user && memberName(o) === name),
  );
}

/** Who wrote a message, where nothing is given or taken: an id only when there is no more. */
export function memberAuthor(m: Named): string {
  return m.email || memberName(m);
}

/** An email address, wherever in a name it is: names.HoldsEmail in the brain. */
const EMAIL = /[^ @]@[^ @]+\.[^ @]/;

/** Anything of a name that shows: not a space, nor what draws nothing, a blank Braille cell among it. */
const SHOWS = /[^\s\p{Default_Ignorable_Code_Point}\p{Cf}\u2800]/u;

/** The longest name, in characters: names.PersonMax in the brain. */
export const NAME_MAX = 64;

/**
 * Why a name cannot be one's own, for the mistake a person makes; the brain
 * refuses the rest, and says why.
 */
export function ownNameProblem(name: string): string | null {
  if (EMAIL.test(name)) {
    return "That is an email address. Agents never call anyone by one, so write a name.";
  }
  return name !== "" && !SHOWS.test(name) ? "Nothing of that shows, so write a name." : null;
}
