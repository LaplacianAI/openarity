/** Reading JSON whose shape the dashboard does not control: a frame's or an event's data. */

/** Whether v is a JSON object: not null, not an array. */
export function isRecord(v: unknown): v is Record<string, unknown> {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}

/** v as a JSON object, or an empty one when it is not. */
export function record(v: unknown): Record<string, unknown> {
  return isRecord(v) ? v : {};
}
