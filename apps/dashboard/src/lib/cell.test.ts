import { describe, expect, it } from "vitest";

import { cellSource, readCell } from "./cell";

describe("readCell", () => {
  it.each(["ok", "error", "timeout", "limit"])("reads a script that ended %s", (status) => {
    expect(readCell(JSON.stringify({ status, calls: 3 }))).toEqual({
      status,
      value: null,
      clipped: false,
      error: null,
      calls: 3,
      filesDropped: 0,
      logs: "",
    });
  });

  it("reads everything a script can say", () => {
    const out = readCell(
      JSON.stringify({
        status: "error",
        value: { n: 1 },
        clipped: true,
        error: { name: "TypeError", message: "x is undefined", frame: "at main (cell:3:5)" },
        calls: 2,
        files_dropped: 4,
        logs: "one\ntwo",
      }),
    );
    expect(out).toEqual({
      status: "error",
      value: '{\n  "n": 1\n}',
      clipped: true,
      error: { name: "TypeError", message: "x is undefined", frame: "at main (cell:3:5)" },
      calls: 2,
      filesDropped: 4,
      logs: "one\ntwo",
    });
  });

  it("keeps a value that was cut to a string", () => {
    expect(readCell('{"status":"ok","value":"abc…","clipped":true,"calls":0}')?.value).toBe(
      '"abc…"',
    );
  });

  it("keeps a value that is false or zero", () => {
    expect(readCell('{"status":"ok","value":0,"calls":0}')?.value).toBe("0");
    expect(readCell('{"status":"ok","value":false,"calls":0}')?.value).toBe("false");
  });

  it.each([
    ["a refusal before it ran", "there is no script to run; write one in source"],
    ["a result cut short", '{"status":"ok","calls":1,"lo'],
    ["JSON that is not an object", "[1,2]"],
    ["null", "null"],
    ["a status it does not know", '{"status":"paused","calls":1}'],
    ["no status", '{"calls":1}'],
  ])("is null for %s", (_, output) => {
    expect(readCell(output)).toBeNull();
  });

  it("reads fields of the wrong type as absent", () => {
    expect(
      readCell(
        '{"status":"ok","calls":"2","files_dropped":-1,"logs":7,"error":"boom","clipped":1}',
      ),
    ).toEqual({
      status: "ok",
      value: null,
      clipped: false,
      error: null,
      calls: 0,
      filesDropped: 0,
      logs: "",
    });
  });
});

describe("cellSource", () => {
  it("is the script in a run_code call's arguments", () => {
    expect(cellSource('{"source":"return 1"}')).toBe("return 1");
  });

  it.each([null, "not json", "[]", '{"source":3}', "{}"])("is empty for %j", (args) => {
    expect(cellSource(args)).toBe("");
  });
});
