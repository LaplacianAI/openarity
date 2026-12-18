/**
 * A surface a run showed, as the dashboard draws it: the A2UI 1.0
 * createSurface the brain checked and stored, read into a tree of the ten
 * parts its catalogue holds.
 *
 * The brain refuses anything outside the catalogue before storing it, so
 * this reads leniently: a part it does not know is kept as its words, a
 * binding that finds nothing reads as nothing, and a tree that loops or runs
 * too deep stops rather than hangs. Pure.
 */
import type { Values } from "@/lib/chart";
import { type Conversation, compareTimes, type Shown } from "@/lib/session-stream";

export type Option = { label: string; value: string };

export type Part =
  | { kind: "text"; text: string; caption: boolean }
  | { kind: "column" | "row" | "list"; children: Part[] }
  | { kind: "card"; child: Part | null }
  | { kind: "divider" }
  | { kind: "table"; columns: string[]; rows: string[][] }
  | {
      kind: "chart";
      /** Bars across, for names, or a line, over time. */
      mark: "bar" | "line";
      title: string;
      unit: string;
      categories: string[];
      series: { name: string; values: Values }[];
    }
  | { kind: "choice"; label: string; options: Option[]; multi: boolean }
  | { kind: "field"; label: string }
  | { kind: "unknown"; words: string };

/** What a surface asks the person: its one choice or field, which their next message answers. */
export type Asks = Extract<Part, { kind: "choice" } | { kind: "field" }>;

export type Surface = {
  root: Part | null;
  asks: Asks | null;
};

/** Deeper than this a tree is not drawn further: the brain allows six. */
const MAX_DEPTH = 8;

type Raw = Record<string, unknown>;

/**
 * Surfaces already read, by the stored message: the stream redraws a
 * conversation every frame, and a message once stored never changes.
 */
const read = new WeakMap<object, Surface | null>();

/** Reads a stored createSurface message; null for anything that is not one. */
export function parseSurface(spec: unknown): Surface | null {
  if (typeof spec !== "object" || spec === null) return null;
  const known = read.get(spec);
  if (known !== undefined) return known;
  const surface = parse(spec);
  read.set(spec, surface);
  return surface;
}

function parse(spec: object): Surface | null {
  const create = isObject(spec) ? spec.createSurface : undefined;
  if (!isObject(create) || !Array.isArray(create.components)) return null;
  const byId = new Map<string, Raw>();
  for (const c of create.components) {
    if (isObject(c) && typeof c.id === "string" && !byId.has(c.id)) byId.set(c.id, c);
  }
  const data = isObject(create.dataModel) ? create.dataModel : {};

  const part = (id: unknown, above: Set<string>): Part | null => {
    if (typeof id !== "string" || above.has(id) || above.size >= MAX_DEPTH) return null;
    const c = byId.get(id);
    if (!c) return null;
    const under = new Set(above).add(id);
    const kids = (ids: unknown) =>
      Array.isArray(ids) ? ids.map((k) => part(k, under)).filter((p): p is Part => p !== null) : [];
    const str = (v: unknown) => bound(v, data);
    switch (c.component) {
      case "Text":
        return { kind: "text", text: str(c.text), caption: c.variant === "caption" };
      case "Column":
        return { kind: "column", children: kids(c.children) };
      case "Row":
        return { kind: "row", children: kids(c.children) };
      case "List":
        return { kind: "list", children: kids(c.children) };
      case "Card":
        return { kind: "card", child: part(c.child, under) };
      case "Divider":
        return { kind: "divider" };
      case "Table":
        return {
          kind: "table",
          columns: Array.isArray(c.columns) ? c.columns.map(cellText) : [],
          rows: Array.isArray(c.rows)
            ? c.rows.map((r) => (Array.isArray(r) ? r.map(cellText) : []))
            : [],
        };
      case "Chart":
        return {
          kind: "chart",
          mark: c.kind === "line" ? "line" : "bar",
          title: str(c.title),
          unit: typeof c.unit === "string" ? c.unit : "",
          categories: list(c.categories, data).map(cellText),
          series: Array.isArray(c.series)
            ? c.series.filter(isObject).map((s) => ({
                name: typeof s.name === "string" ? s.name : "",
                values: list(s.values, data).map((v) => (typeof v === "number" ? v : null)),
              }))
            : [],
        };
      case "ChoicePicker":
        return {
          kind: "choice",
          label: str(c.label),
          options: Array.isArray(c.options)
            ? c.options.filter(isObject).map((o) => ({
                label: str(o.label),
                value: typeof o.value === "string" ? o.value : "",
              }))
            : [],
          multi: c.variant === "multipleSelection",
        };
      case "TextField":
        return { kind: "field", label: str(c.label) };
      default:
        return { kind: "unknown", words: wordsOf(c, data) };
    }
  };

  const root = part("root", new Set());
  return { root, asks: firstAsk(root) };
}

/**
 * The first choice or field in the tree, in the order it is drawn: what the
 * person's next message answers. The brain allows one a surface.
 */
function firstAsk(p: Part | null): Asks | null {
  if (!p) return null;
  switch (p.kind) {
    case "choice":
    case "field":
      return p;
    case "column":
    case "row":
    case "list":
      for (const c of p.children) {
        const a = firstAsk(c);
        if (a) return a;
      }
      return null;
    case "card":
      return firstAsk(p.child);
    default:
      return null;
  }
}

/** The labels of the options whose values were chosen, in the order chosen. */
export function labelsOf(choice: Extract<Part, { kind: "choice" }>, values: string[]): string[] {
  return values.map((v) => choice.options.find((o) => o.value === v)?.label ?? v);
}

/** Whether a column holds numbers alone, to set them flush right. */
export function numeric(rows: string[][], col: number): boolean {
  let any = false;
  for (const r of rows) {
    const v = (r[col] ?? "").trim();
    if (v === "") continue;
    if (!NUMBER.test(v)) return false;
    any = true;
  }
  return any;
}

/**
 * One number: a currency, digits grouped by commas in threes, a fraction,
 * then a percent or a k/M/B, signed, or in brackets as accounts write a
 * negative. Not two numbers with a space between, which is a phone number or
 * a range, not "1.2.3", a version, and not a number grouped as some
 * languages do, "1.234,5" or "1 234", which is set as words are.
 */
const AMOUNT = String.raw`[$€£¥₹]?\s?(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d+)?%?[kKmMbB]?`;
const NUMBER = new RegExp(String.raw`^(?:\(${AMOUNT}\)|[-+−]?${AMOUNT})$`);

/** A string as a part takes it: a literal, or `{"@path": "/pointer"}` into the data model. */
function bound(v: unknown, data: Raw): string {
  if (typeof v === "string") return v;
  if (isObject(v) && typeof v["@path"] === "string") return cellText(pointer(data, v["@path"]));
  return "";
}

/** A list as a Chart takes it: written out, or `{"@path": "/pointer"}` to one in the data model. */
function list(v: unknown, data: Raw): unknown[] {
  const found = isObject(v) && typeof v["@path"] === "string" ? pointer(data, v["@path"]) : v;
  return Array.isArray(found) ? found : [];
}

/** RFC 6901: "/a/b" is data.a.b, with ~1 for "/" and ~0 for "~". */
function pointer(data: unknown, path: string): unknown {
  if (!path.startsWith("/")) return undefined;
  let at: unknown = data;
  for (const raw of path.slice(1).split("/")) {
    const key = raw.replaceAll("~1", "/").replaceAll("~0", "~");
    if (Array.isArray(at)) at = INDEX.test(key) ? at[Number(key)] : undefined;
    else if (isObject(at)) at = Object.hasOwn(at, key) ? at[key] : undefined;
    else return undefined;
  }
  return at;
}

/** An array index as RFC 6901 writes it: no sign, no space, no leading zero. */
const INDEX = /^(?:0|[1-9]\d*)$/;

function cellText(v: unknown): string {
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return "";
}

/**
 * A part this dashboard does not know, as the words and numbers it holds: a
 * line a field, a list's items after one another, so a newer part's numbers
 * are not lost on a page left open across an upgrade.
 */
function wordsOf(c: Raw, data: Raw): string {
  const budget = { left: WORDS_VISITS };
  return Object.entries(c)
    .filter(([k]) => k !== "id" && k !== "component")
    .map(([, v]) => said(v, data, 0, budget))
    .filter(Boolean)
    .join("\n");
}

/** Deeper than this a part's fields are not read further. */
const WORDS_DEPTH = 4;
/**
 * The most values one part's words read, all its fields together: a data
 * model can name one list from many places, so depth alone does not bound
 * the walk. Past it the rest is left out; the part says to reload anyway.
 */
const WORDS_VISITS = 500;

function said(v: unknown, data: Raw, depth: number, budget: { left: number }): string {
  if (depth > WORDS_DEPTH || budget.left <= 0) return "";
  budget.left -= 1;
  if (isObject(v) && typeof v["@path"] === "string") {
    const found = pointer(data, v["@path"]);
    return Array.isArray(found) ? said(found, data, depth + 1, budget) : cellText(found);
  }
  const parts = Array.isArray(v) ? v : isObject(v) ? Object.values(v) : null;
  if (!parts) return cellText(v);
  return parts
    .map((x) => said(x, data, depth + 1, budget))
    .filter(Boolean)
    .join(Array.isArray(v) ? ", " : " ");
}

function isObject(v: unknown): v is Raw {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** A field the composer answers: its question, which surface asked it, and when. */
export type OpenField = { label: string; id: string; runId: string; at: string };

/**
 * The field the composer answers now: the newest surface shown, when it asks
 * with a field and nobody has written since. Null otherwise.
 */
export function openField(c: Conversation): OpenField | null {
  let newest: Shown | null = null;
  for (const r of Object.values(c.runs)) {
    for (const s of r.shown) if (!newest || compareTimes(s.at, newest.at) > 0) newest = s;
  }
  if (!newest || writtenSince(c, newest.at)) return null;
  const asks = parseSurface(newest.spec)?.asks;
  if (asks?.kind !== "field") return null;
  return {
    label: clip(asks.label) || "the question above",
    id: `${newest.runId}:${newest.toolCallId}`,
    runId: newest.runId,
    at: newest.at,
  };
}

/** The most of a field's question the composer names: a label, not the question whole. */
const FIELD_LABEL = 120;

/** Made when first needed: a browser without Intl.Segmenter still loads the page. */
let graphemes: Intl.Segmenter | null | undefined;

function characters(s: string): string[] {
  if (graphemes === undefined) {
    graphemes =
      typeof Intl.Segmenter === "function"
        ? new Intl.Segmenter(undefined, { granularity: "grapheme" })
        : null;
  }
  // Without it, code points: an emoji whole, though a flag may be cut.
  return graphemes ? Array.from(graphemes.segment(s), (g) => g.segment) : [...s];
}

/**
 * Counted in characters as a person sees them, graphemes, so an emoji, a
 * flag or a family joined by ZWJ is never cut in half.
 */
function clip(s: string): string {
  const t = characters(s.replace(/\s+/g, " ").trim());
  if (t.length <= FIELD_LABEL) return t.join("");
  return `${t
    .slice(0, FIELD_LABEL - 1)
    .join("")
    .trimEnd()}…`;
}

/** Whether anyone has written in the conversation after `at`. */
export function writtenSince(c: Conversation, at: string): boolean {
  return Object.values(c.said).some((m) => compareTimes(m.at, at) > 0);
}

/** The key a choice on a surface is sent under: one a surface, so a double tap is one message. */
export function choiceKey(ref: string): string {
  return `choice-${ref.replaceAll(":", "-")}`;
}

/** Who the reader is to a conversation, for what they read where they cannot answer. */
export type Reader = {
  /** Whose the conversation is and what the reader may do has loaded. */
  known: boolean;
  /** Where it is held: on no channel, the dashboard, another channel, or a channel not found. */
  held: "nowhere" | "dashboard" | "channel" | "unknown";
  /** The channel's platform or name, for "in Telegram". */
  place: string;
  /** The conversation is the reader's own. */
  mine: boolean;
  /** No run is at work or waiting on it. */
  ended: boolean;
  /** Whose conversation it is, by email or subject, when known. */
  owner: string | null;
};

/**
 * What someone who cannot answer a surface reads in place of its controls:
 * who answers it and where, or why nobody can. Nothing until it is known.
 */
export function elsewhereText(r: Reader, permission: string): string {
  if (!r.known || r.held === "unknown") return "";
  if (r.held === "nowhere") return "This conversation has no chat to answer in.";
  if (r.held === "channel") {
    return r.ended
      ? `Not answered yet. It can be answered only in ${r.place}.`
      : `Waiting for an answer in ${r.place}. It can be answered only there.`;
  }
  if (r.mine) return `Answering takes ${permission}.`;
  const owner = r.owner ?? "the person this conversation is with";
  return r.ended
    ? `Not answered yet. Only ${owner} can answer, in their conversation.`
    : `Waiting for ${owner}. It can be answered only in their conversation.`;
}

/**
 * Why the reader can look at a tool's own screen (an MCP App) but not use it,
 * for its footer and for the app's refused calls; "" when they can use it, or
 * before it is known. An app acts only for the conversation's person, in their
 * own dashboard conversation.
 */
export function appReaderText(r: Omit<Reader, "ended">, permission: string): string {
  if (!r.known) return "";
  if (r.held === "unknown") {
    return "Where this conversation is held could not be read, so what it asks to do from here is refused.";
  }
  if (r.held === "nowhere") {
    return "This conversation has no chat to act in, so what it asks to do from here is refused.";
  }
  if (r.held === "channel") {
    return `This conversation is held in ${r.place}, so what it asks to do from here is refused.`;
  }
  if (r.mine) return `Using it takes ${permission}: what it asks to do from here is refused.`;
  const owner = r.owner ?? "the person this conversation is with";
  return `You can look. Only ${owner} can use it: what it asks to do from here is refused.`;
}
