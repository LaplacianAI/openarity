"use strict";
// Code mode's guest API, run before every script. The runtime defines
// __call(name, args); the tools a script may call are bound below.
class ToolError extends Error {
  constructor(tool, message) {
    super(tool + ": " + message);
    this.name = "ToolError";
    this.tool = tool;
  }
}
const __answer = (tool, r) => {
  if (!r.ok) throw new ToolError(tool, r.error);
  try {
    return JSON.parse(r.text);
  } catch (_) {
    return r.text;
  }
};
const __bind = (tool) => (args) => __answer(tool, __call(tool, args === undefined ? {} : args));
