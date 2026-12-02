/**
 * What a code-mode script returned: run_code's result, which the SDK writes
 * as JSON (`cellOut` in sdk/agent/code.go). Every field but the status is the
 * script's own, so the model shaped it, and the output may have been cut; the
 * reader trusts no part of the shape.
 */

export type CellStatus = "ok" | "error" | "timeout" | "limit";

export type CellError = { name: string; message: string; frame: string };

export type CellResult = {
  status: CellStatus;
  /** What the script returned, as JSON text; null when it returned nothing. */
  value: string | null;
  /** The value was cut to fit the result. */
  clipped: boolean;
  error: CellError | null;
  /** How many calls the script made. */
  calls: number;
  /** How many files the script wrote that were not kept. */
  filesDropped: number;
  logs: string;
};

const STATUSES: readonly string[] = ["ok", "error", "timeout", "limit"];

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function whole(v: unknown): number {
  return typeof v === "number" && Number.isInteger(v) && v >= 0 ? v : 0;
}

/**
 * run_code's output read as a script's result, or null when it is not one: a
 * script refused before it ran answers with an error and no result, and a
 * result cut short is not JSON. Never throws.
 */
export function readCell(output: string): CellResult | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(output);
  } catch {
    return null;
  }
  if (parsed === null || typeof parsed !== "object") return null;
  const o = parsed as Record<string, unknown>;
  const status = o.status;
  if (typeof status !== "string" || !STATUSES.includes(status)) return null;

  const e = o.error;
  const error =
    e !== null && typeof e === "object" && !Array.isArray(e)
      ? {
          name: str((e as Record<string, unknown>).name),
          message: str((e as Record<string, unknown>).message),
          frame: str((e as Record<string, unknown>).frame),
        }
      : null;
  return {
    status: status as CellStatus,
    value: o.value === undefined || o.value === null ? null : JSON.stringify(o.value, null, 2),
    clipped: o.clipped === true,
    error,
    calls: whole(o.calls),
    filesDropped: whole(o.files_dropped),
    logs: str(o.logs),
  };
}

/** The script a run_code call ran, from its arguments; empty when they hold none. */
export function cellSource(args: string | null): string {
  if (args === null) return "";
  try {
    const a: unknown = JSON.parse(args);
    return a !== null && typeof a === "object" && !Array.isArray(a)
      ? str((a as Record<string, unknown>).source)
      : "";
  } catch {
    return "";
  }
}
