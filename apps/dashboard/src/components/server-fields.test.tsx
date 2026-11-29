import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { ServerFields } from "@/components/server-fields";
import { EMPTY_SERVER, type ServerDraft } from "@/lib/server-draft";

const STORED = "teams/t1/mcp/files-env-TOKEN#value";
const stored = {
  ...EMPTY_SERVER,
  name: "files",
  transport: "command" as const,
  env: [
    {
      kind: "value" as const,
      name: "TOKEN",
      value: "",
      stored: STORED,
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

  function Form({ writesSecrets = true }: { writesSecrets?: boolean }) {
    const [d, setD] = useState<ServerDraft>(stored);
    return (
      <ServerFields
        draft={d}
        set={(p) => setD((x) => ({ ...x, ...p }))}
        teamId={writesSecrets ? "t1" : undefined}
        writesSecrets={writesSecrets}
      />
    );
  }

  it("shows a stored row renamed as the reference it is, and stored again renamed back", async () => {
    render(<Form />);
    const name = screen.getByRole("textbox", { name: "Variable 1 name" });
    await userEvent.type(name, "2");
    expect(screen.getByRole("textbox", { name: "Variable 1 reference" })).toHaveValue(STORED);
    await userEvent.type(name, "{Backspace}");
    expect(screen.getByLabelText("Variable 1 value")).toHaveAttribute(
      "placeholder",
      "Stored. Type to replace it.",
    );
  });

  it("shows a stored value as a reference once the server is renamed, and stored again renamed back", async () => {
    render(<Form />);
    const server = screen.getByLabelText(/^name$/i);
    await userEvent.type(server, "2");
    expect(screen.getByRole("textbox", { name: "Variable 1 reference" })).toHaveValue(STORED);
    await userEvent.type(server, "{Backspace}");
    expect(screen.getByLabelText("Variable 1 value")).toHaveAttribute(
      "placeholder",
      "Stored. Type to replace it.",
    );
  });

  it("keeps a draft's reference as it is when a variable is renamed", async () => {
    render(<Form writesSecrets={false} />);
    await userEvent.type(screen.getByRole("textbox", { name: "Variable 1 name" }), "2");
    expect(screen.getByRole("textbox", { name: "Variable 1 reference" })).toHaveValue(STORED);
  });
});
