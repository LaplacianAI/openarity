/**
 * A surface a run showed, as the dashboard draws it: the A2UI 1.0
 * createSurface the brain checked and stored, read into a tree of the nine
 * parts its catalogue holds.
 *
 * The brain refuses anything outside the catalogue before storing it, so
 * this reads leniently: a part it does not know is kept as its words, a
 * binding that finds nothing reads as nothing, and a tree that loops or runs
 * too deep stops rather than hangs. Pure.
 */
import { atMs, type Conversation, type Shown } from "@/lib/session-stream";

export type Option = { label: string; value: string };

export type Part =
  | { kind: "text"; text: string; caption: boolean }
  | { kind: "column" | "row" | "list"; children: Part[] }
  | { kind: "card"; child: Part | null }
  | { kind: "divider" }
  | { kind: "table"; columns: string[]; rows: string[][] }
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

/** Reads a stored createSurface message; null for anything that is not one. */
export function parseSurface(spec: unknown): Surface | null {
  const create = isObject(spec) ? spec.createSurface : undefined;
  if (!isObject(create) || !Array.isArray(create.components)) return null;
  const byId = new Map<string, Raw>();
  for (const c of create.components) {
    if (isObject(c) && typeof c.id === "string" && !byId.has(c.id)) byId.set(c.id, c);
  }
  const data = isObject(create.dataModel) ? create.dataModel : {};
  let asks: Asks | null = null;

  const read = (id: unknown, above: Set<string>): Part | null => {
    if (typeof id !== "string" || above.has(id) || above.size >= MAX_DEPTH) return null;
    const c = byId.get(id);
    if (!c) return null;
    const under = new Set(above).add(id);
    const kids = (ids: unknown) =>
      Array.isArray(ids) ? ids.map((k) => read(k, under)).filter((p): p is Part => p !== null) : [];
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
        return { kind: "card", child: read(c.child, under) };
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
      case "ChoicePicker": {
        const part: Asks = {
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
        asks ??= part;
        return part;
      }
      case "TextField": {
        const part: Asks = { kind: "field", label: str(c.label) };
        asks ??= part;
        return part;
      }
      default:
        return { kind: "unknown", words: wordsOf(c, data) };
    }
  };

  const root = read("root", new Set());
  return { root, asks };
}

/** Everything a part says, in order: for a reader, a label, or a part drawn as words. */
export function words(p: Part | null): string {
  if (!p) return "";
  switch (p.kind) {
    case "text":
      return p.text;
    case "column":
    case "row":
    case "list":
      return p.children.map(words).filter(Boolean).join("\n");
    case "card":
      return words(p.child);
    case "divider":
      return "";
    case "table":
      return [p.columns, ...p.rows].map((r) => r.join(" | ")).join("\n");
    case "choice":
      return [p.label, ...p.options.map((o) => o.label)].filter(Boolean).join("\n");
    case "field":
      return p.label;
    case "unknown":
      return p.words;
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

const NUMBER = /^[-+−(]?[$€£¥₹]?\s?\d[\d,.\s]*[%)]?[kKmMbB]?$/;

/** A string as a part takes it: a literal, or `{"@path": "/pointer"}` into the data model. */
function bound(v: unknown, data: Raw): string {
  if (typeof v === "string") return v;
  if (isObject(v) && typeof v["@path"] === "string") return cellText(pointer(data, v["@path"]));
  return "";
}

/** RFC 6901: "/a/b" is data.a.b, with ~1 for "/" and ~0 for "~". */
function pointer(data: unknown, path: string): unknown {
  if (!path.startsWith("/")) return undefined;
  let at: unknown = data;
  for (const raw of path.slice(1).split("/")) {
    const key = raw.replaceAll("~1", "/").replaceAll("~0", "~");
    if (Array.isArray(at)) at = at[Number(key)];
    else if (isObject(at)) at = Object.hasOwn(at, key) ? at[key] : undefined;
    else return undefined;
  }
  return at;
}

function cellText(v: unknown): string {
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return "";
}

/** A part this dashboard does not know, as the words its strings hold. */
function wordsOf(c: Raw, data: Raw): string {
  return Object.entries(c)
    .filter(([k]) => k !== "id" && k !== "component")
    .map(([, v]) => bound(v, data))
    .filter(Boolean)
    .join("\n");
}

function isObject(v: unknown): v is Raw {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/**
 * The field the composer answers now: the label of the newest surface shown,
 * when it asks with a field and nobody has written since. Null otherwise.
 */
export function openField(c: Conversation): string | null {
  let newest: Shown | null = null;
  for (const r of Object.values(c.runs)) {
    for (const s of r.shown) if (!newest || atMs(s.at) > atMs(newest.at)) newest = s;
  }
  if (!newest || writtenSince(c, newest.at)) return null;
  const asks = parseSurface(newest.spec)?.asks;
  return asks?.kind === "field" ? clip(asks.label) || "the question above" : null;
}

/** The most of a field's question the composer names: a label, not the question whole. */
const FIELD_LABEL = 120;

function clip(s: string): string {
  const t = s.replace(/\s+/g, " ").trim();
  return t.length > FIELD_LABEL ? `${t.slice(0, FIELD_LABEL - 1).trimEnd()}…` : t;
}

/** Whether anyone has written in the conversation after `at`. */
export function writtenSince(c: Conversation, at: string): boolean {
  const t = atMs(at);
  return Object.values(c.said).some((m) => atMs(m.at) > t);
}

/** The key a choice on a surface is sent under: one a surface, so a double tap is one message. */
export function choiceKey(ref: string): string {
  return `choice-${ref.replaceAll(":", "-")}`;
}
