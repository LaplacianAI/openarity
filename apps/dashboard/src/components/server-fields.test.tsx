import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { ServerFields } from "@/components/server-fields";
import { EMPTY_SERVER } from "@/lib/server-draft";

const stored = {
  ...EMPTY_SERVER,
  transport: "command" as const,
  env: [
    { name: "TOKEN", mode: "value" as const, value: "", ref: "teams/t1/mcp/files-env-TOKEN#value" },
  ],
};

describe("a command server's environment", () => {
  it("shows a stored value as stored, where values can be typed", () => {
    render(<ServerFields draft={stored} set={() => {}} withToken />);
    expect(screen.getByLabelText("TOKEN's value")).toHaveAttribute(
      "placeholder",
      "Stored. Type to replace it.",
    );
  });

  it("names a stored value by its reference where none can be typed", () => {
    render(<ServerFields draft={stored} set={() => {}} />);
    expect(screen.getByRole("textbox", { name: "TOKEN's reference" })).toHaveValue(
      "teams/t1/mcp/files-env-TOKEN#value",
    );
    expect(screen.queryByLabelText("TOKEN's value")).toBeNull();
  });
});
