/**
 * Hand-overs as a reader follows them: what an agent's reply named in
 * `hand_to`, from its `handed` event, and what became of each, from the
 * conversation's chains. The event is written as the work is handed over, so
 * it says only that it was, or that the name was a mention and why; which run
 * took it up, and whether it was refused after, is the chains' to say.
 */
import type { Handover, SessionChain } from "@/api/types";
import { isRecord } from "@/lib/json";

/** The most and the fewest hand-overs a team lets one chain take, as the brain checks. */
export const HANDOVERS = { min: 1, max: 20 } as const;

/** One name in a reply's hand_to, as its event tells it. */
export type HandedName = {
  to: string;
  /** Null for a name only mentioned. */
  handoverId: string | null;
  /** Why it was only mentioned, or what may keep an answer from coming; empty for one handed over. */
  reason: string;
  /** Called on as a person, or as a bot that is no agent of the team's. */
  person: boolean;
  /** Whether the platform tells them of it. */
  notified: boolean;
};

/** A reply that named agents: the reply by its call, and each name. */
export type HandedPost = {
  /** Null from a brain that did not name the reply. */
  toolCallId: string | null;
  names: HandedName[];
};

const text = (v: unknown): string => (typeof v === "string" ? v : "");

/** A `handed` event's data, or null when it names nobody. */
export function handedPost(data: unknown): HandedPost | null {
  if (!isRecord(data) || !Array.isArray(data.handed)) return null;
  const names = data.handed.flatMap((h): HandedName[] => {
    if (!isRecord(h) || text(h.to) === "") return [];
    const id = h.state === "pending" ? text(h.handover_id) : "";
    return [
      {
        to: text(h.to),
        handoverId: id || null,
        reason: id ? "" : text(h.reason),
        person: !id && h.person === true,
        notified: !id && h.state === "notified",
      },
    ];
  });
  return names.length > 0 ? { toolCallId: text(data.tool_call_id) || null, names } : null;
}

/** Whether a post handed anything over, rather than only mention. */
export function handsOver(p: HandedPost): boolean {
  return p.names.some((n) => n.handoverId !== null);
}

/** What a mark under a post says of one name. */
export type Mark =
  /** Handed over, and its state not read (yet, or it is past the chains read). */
  | { kind: "handed"; to: string }
  | { kind: "starting"; to: string }
  /** Its run is at `status`; null for a run since deleted. */
  | { kind: "started"; to: string; runId: string | null; status: string | null }
  /** Given to a run its agent had at work or parked, at `status` now. */
  | { kind: "joined"; to: string; runId: string | null; status: string | null }
  | { kind: "refused"; to: string; reason: string }
  | { kind: "mentioned"; to: string; reason: string }
  /** A person or another bot who was named, and not told of it for certain. */
  | { kind: "untold"; to: string; reason: string }
  /** A person or another bot told of it; `reason` is what may keep an answer from coming. */
  | { kind: "notified"; to: string; reason: string };

/** The hand-overs of these chains, by id. */
export function handoversById(chains: readonly SessionChain[]): Map<string, Handover> {
  return new Map(chains.flatMap((c) => c.handovers.map((h) => [h.id, h] as const)));
}

export function markOf(n: HandedName, known: ReadonlyMap<string, Handover>): Mark {
  if (n.handoverId === null) {
    const kind = n.notified ? "notified" : n.person ? "untold" : "mentioned";
    return { kind, to: n.to, reason: n.reason };
  }
  const h = known.get(n.handoverId);
  switch (h?.state) {
    case "pending":
      return { kind: "starting", to: n.to };
    case "started":
      return { kind: "started", to: n.to, runId: h.run_id, status: h.run_status };
    case "steered":
    case "woken":
      return { kind: "joined", to: n.to, runId: h.run_id, status: h.run_status };
    case "refused":
      return { kind: "refused", to: n.to, reason: h.reason ?? "" };
    default:
      return { kind: "handed", to: n.to };
  }
}

/** Where a run came from: the hand-over that started it, and its chain's limit. */
export type CameFrom = { handover: Handover; of: number };

/** The hand-over that started each run, by the run's id. */
export function cameFrom(chains: readonly SessionChain[]): Map<string, CameFrom> {
  const by = new Map<string, CameFrom>();
  for (const c of chains) {
    for (const h of c.handovers) {
      if (h.state === "started" && h.run_id) by.set(h.run_id, { handover: h, of: c.max_handovers });
    }
  }
  return by;
}

/** How many hand-overs a chain has made: a refused one gives its place back. */
export function madeIn(c: SessionChain): number {
  return c.handovers.filter((h) => h.state !== "refused").length;
}

/** The stopped chains that are over, by the last run of each, after whose turn the stop is told. */
export function stoppedAfter(chains: readonly SessionChain[]): Map<string, SessionChain> {
  return new Map(
    chains.flatMap((c) =>
      c.stopped_at !== null && !c.at_work && c.run_id ? [[c.run_id, c] as const] : [],
    ),
  );
}

/** The most agents a chain's line names before it leaves out the middle. */
const PATH_SHOWN = 5;

/** A chain's agents for one line: a long path keeps its first and its newest, null for those left out. */
export function shortPath(path: readonly string[]): readonly (string | null)[] {
  if (path.length <= PATH_SHOWN) return path;
  return [path[0] ?? "", null, ...path.slice(-(PATH_SHOWN - 2))];
}
