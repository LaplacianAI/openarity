import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { ServerFields } from "@/components/server-fields";
import { EMPTY_SERVER, type ServerDraft } from "@/lib/server-draft";

const stored = {
  ...EMPTY_SERVER,
  transport: "command" as const,
  env: [
    {
      kind: "value" as const,
      name: "TOKEN",
      value: "",
      stored: "teams/t1/mcp/files-env-TOKEN#value",
    },
  ],
};

describe("a command server's environment", () => {
  it("shows a stored value as stored, where values can be typed", () => {
    render(<ServerFields draft={stored} set={() => {}} writesSecrets />);
    expect(screen.getByLabelText("Variable 1 value")).toHaveAttribute(
      "placeholder",
      "Stored. Type to replace it.",
    );
  });

  it("names a stored value by its reference where none can be typed", () => {
    render(<ServerFields draft={stored} set={() => {}} />);
    expect(screen.getByRole("textbox", { name: "Variable 1 reference" })).toHaveValue(
      "teams/t1/mcp/files-env-TOKEN#value",
    );
    expect(screen.queryByLabelText("Variable 1 value")).toBeNull();
  });

  it("names each row's switch by its row, and gives focus to Add once a row is removed", async () => {
    function Form() {
      const [d, setD] = useState<ServerDraft>({
        ...stored,
        env: [...stored.env, { kind: "reference", name: "OTHER", ref: "teams/t1/mcp/x#y" }],
      });
      return <ServerFields draft={d} set={(p) => setD((x) => ({ ...x, ...p }))} writesSecrets />;
    }
    render(<Form />);
    expect(
      screen.getByRole("button", { name: "Use a reference instead for variable 1" }),
    ).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Type a value instead for variable 2" }),
    ).toBeVisible();

    await userEvent.click(screen.getByRole("button", { name: "Remove variable 1" }));
    expect(screen.getByRole("textbox", { name: "Variable 1 name" })).toHaveValue("OTHER");
    expect(screen.getByRole("button", { name: "Add a variable" })).toHaveFocus();
  });

  it("asks for a value again once a stored row is renamed", async () => {
    function Form() {
      const [d, setD] = useState<ServerDraft>(stored);
      return <ServerFields draft={d} set={(p) => setD((x) => ({ ...x, ...p }))} writesSecrets />;
    }
    render(<Form />);
    await userEvent.type(screen.getByRole("textbox", { name: "Variable 1 name" }), "2");
    expect(screen.getByLabelText("Variable 1 value")).toHaveAttribute("placeholder", "Its value");
  });
});
