import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import type { BuiltinSkill, ListedSkill, SkillSource, TeamSettings } from "@/api/types";
import { builtinNeeds, builtinOffer, folderUpload, heldBy, sourceWords } from "@/lib/skills";
import { brain, pageOf, type Seen, STAMP, show, showAt, TEAM, team } from "@/test/brain";

const { Route } = await import("@/routes/ui.skills.index");
const Skills = await pageOf(Route);

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const pdf: ListedSkill = {
  id: "s1",
  team_id: TEAM,
  name: "pdf",
  description: "Read PDFs",
  source: "github",
  created_at: STAMP,
  updated_at: STAMP,
  agent_count: 0,
};

const skills = {
  "GET /teams/{id}/skills": { body: { items: [pdf] } },
  // Its path would otherwise be read as a skill's id.
  "GET /teams/{id}/skills/builtin": { body: { skills: [] } },
};

const whole = { ...pdf, body: "# pdf", files: [], metadata: {} };

/** The row a skill's name sits in. */
function rowOf(name: string): HTMLElement {
  return screen.getByRole("button", { name }).closest("tr") as HTMLElement;
}

/** Opens a skill's sheet from its row. */
async function opened(name: string): Promise<HTMLElement> {
  await userEvent.click(await screen.findByRole("button", { name }));
  return screen.findByRole("dialog", { name });
}

function posts(seen: Seen[]) {
  return seen.filter((s) => s.method === "POST");
}

describe("a skill in words", () => {
  it.each<[SkillSource, string]>([
    // A source a newer brain knows and this dashboard does not.
    ["mirror" as SkillSource, "Other source"],
    ["github", "GitHub"],
    ["url", "Zip from a link"],
    ["upload", "Uploaded"],
    ["builtin", "Built in"],
  ])("a %s source reads %s", (source, said) => {
    expect(sourceWords(source)).toBe(said);
  });

  it.each([
    [0, "No agent"],
    [1, "1 agent"],
    [3, "3 agents"],
  ])("held by %i reads %s", (n, said) => {
    expect(heldBy({ ...pdf, agent_count: n })).toBe(said);
  });
});

describe("the skills list", () => {
  it("lists each skill with where it came from and who holds it", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/skills": {
        body: {
          items: [pdf, { ...pdf, id: "s2", name: "csv", source: "upload", agent_count: 2 }],
        },
      },
    });
    show(Skills);

    await screen.findByRole("button", { name: "pdf" });
    expect(within(rowOf("pdf")).getByText("Read PDFs")).toBeInTheDocument();
    expect(within(rowOf("pdf")).getByText("GitHub")).toBeInTheDocument();
    expect(within(rowOf("pdf")).getByText("No agent")).toBeInTheDocument();
    expect(within(rowOf("csv")).getByText("Uploaded")).toBeInTheDocument();
    expect(within(rowOf("csv")).getByText("2 agents")).toBeInTheDocument();
  });

  // Only the whole list can say how many no agent holds: a page is not a total.
  it("says how many skills no agent holds, once the whole list is in", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/skills": {
        body: { items: [pdf, { ...pdf, id: "s2", name: "csv", agent_count: 1 }] },
      },
    });
    show(Skills);
    expect(await screen.findByText("1 skill no agent holds.")).toBeInTheDocument();
  });

  it("says nothing of a count while more are to load", async () => {
    brain({ ...team([]), "GET /teams/{id}/skills": { body: { items: [pdf], next_cursor: "c" } } });
    show(Skills);
    await screen.findByRole("button", { name: "pdf" });
    expect(screen.queryByText(/no agent holds/)).toBeNull();
  });

  it("says why the skills could not be listed", async () => {
    brain({ ...team([]), "GET /teams/{id}/skills": { status: 500, text: "the store is down" } });
    show(Skills);
    expect(await screen.findByRole("alert")).toHaveTextContent("the store is down");
  });
});

describe("what may be done", () => {
  // The brain refuses a write without skill:write, so the screen does not
  // offer one, and says which permission it would take.
  it("offers no write action without skill:write, and says what it would need", async () => {
    brain({
      ...team(["agent:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
    });
    show(Skills);

    await screen.findByRole("button", { name: "pdf" });
    expect(await screen.findByText("skill:write")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /add skill/i })).toBeNull();
    const sheet = await opened("pdf");
    for (const name of [/^sync$/i, /^delete$/i, /upload new version/i]) {
      expect(within(sheet).queryByRole("button", { name })).toBeNull();
    }
  });

  it("offers adding a skill, and syncing, a new version and deleting one", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
    });
    show(Skills);

    expect(await screen.findByRole("button", { name: /add skill/i })).toBeInTheDocument();
    const sheet = await opened("pdf");
    for (const name of [/^sync$/i, /^delete$/i, /upload new version/i]) {
      expect(within(sheet).getByRole("button", { name })).toBeInTheDocument();
    }
    expect(screen.queryByText(/a team admin can grant/i)).toBeNull();
  });

  it("treats a super admin as holding skill:write in any team", async () => {
    brain({ ...team([], true), ...skills });
    show(Skills);
    expect(await screen.findByRole("button", { name: /add skill/i })).toBeInTheDocument();
  });

  // An older brain has no permissions route. Every action is offered and the
  // brain's own refusal names the problem; a working install must not look
  // read-only because a convenience call failed.
  it("offers the actions when permissions cannot be read", async () => {
    brain({ "GET /teams": team([])["GET /teams"] as never, ...skills });
    show(Skills);
    expect(await screen.findByRole("button", { name: /add skill/i })).toBeInTheDocument();
  });

  it("only an imported skill can be synced", async () => {
    const mine = { ...pdf, id: "s2", name: "mine", source: "upload" };
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": { body: { items: [mine] } },
      "GET /teams/{id}/skills/{skillID}": { body: { ...whole, ...mine } },
    });
    show(Skills);

    const sheet = await opened("mine");
    expect(within(sheet).queryByRole("button", { name: /^sync$/i })).toBeNull();
  });
});

describe("a skill's sheet", () => {
  it("shows its files and its SKILL.md as text, not markup", async () => {
    brain({
      ...team([]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": {
        body: {
          ...whole,
          source_ref: "github:acme/skills/pdf@main",
          body: '<img src=x onerror="alert(1)">',
          files: [{ path: "scripts/read.py", size: 2048, sha256: "ab", media_type: "text/plain" }],
        },
      },
    });
    show(Skills);

    const sheet = await opened("pdf");
    expect(await within(sheet).findByText("scripts/read.py")).toBeInTheDocument();
    expect(within(sheet).getByText("2 KB")).toBeInTheDocument();
    expect(within(sheet).getByText("github:acme/skills/pdf@main")).toBeInTheDocument();
    expect(within(sheet).getByText('<img src=x onerror="alert(1)">')).toBeInTheDocument();
    expect(sheet.querySelector("img")).toBeNull();
  });

  // The brain refuses to delete a skill an agent holds; the sheet says so
  // where Delete would be.
  it("offers no delete for a skill an agent holds, and says why", async () => {
    const held = { ...pdf, agent_count: 2 };
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": { body: { items: [held] } },
      "GET /teams/{id}/skills/{skillID}": { body: { ...whole, ...held } },
    });
    show(Skills);

    const sheet = await opened("pdf");
    expect(within(sheet).queryByRole("button", { name: /^delete$/i })).toBeNull();
    expect(within(sheet).getByText(/take it from them before deleting it/)).toBeInTheDocument();
  });

  it("deletes a skill nobody holds once it is confirmed", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
      "DELETE /teams/{id}/skills/{skillID}": { status: 204 },
    });
    show(Skills);

    const sheet = await opened("pdf");
    await userEvent.click(within(sheet).getByRole("button", { name: /^delete$/i }));
    expect(seen.some((s) => s.method === "DELETE")).toBe(false);
    const confirm = await screen.findByRole("dialog", { name: "Delete pdf?" });
    await userEvent.click(within(confirm).getByRole("button", { name: /^delete$/i }));

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(seen.find((s) => s.method === "DELETE")?.path).toBe(`/teams/${TEAM}/skills/s1`);
  });

  it("syncs an imported skill from its source", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
      "POST /teams/{id}/skills/{skillID}/sync": { body: whole },
    });
    show(Skills);

    const sheet = await opened("pdf");
    await userEvent.click(within(sheet).getByRole("button", { name: /^sync$/i }));
    await waitFor(() =>
      expect(posts(seen).map((s) => s.path)).toEqual([`/teams/${TEAM}/skills/s1/sync`]),
    );
  });
});

// --- adding a skill ---

function file(path: string): File {
  const f = new File(["x"], path.split("/").pop() as string);
  Object.defineProperty(f, "webkitRelativePath", { value: path });
  return f;
}

describe("adding a skill", () => {
  /** Opens the sheet on the tab for the team's own skills. */
  async function adding() {
    await userEvent.click(await screen.findByRole("button", { name: /add skill/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a skill" });
    await userEvent.click(within(sheet).getByRole("tab", { name: "Your own" }));
    return sheet;
  }

  it("imports from the source typed in, then opens what came in", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      "POST /teams/{id}/skills/import": { status: 201, body: whole },
      "GET /teams/{id}/skills/{skillID}": { body: whole },
    });
    show(Skills);

    const sheet = await adding();
    await userEvent.type(
      within(sheet).getByLabelText(/import from/i),
      "github:acme/skills/pdf@main",
    );
    await userEvent.click(within(sheet).getByRole("button", { name: /^import$/i }));

    await waitFor(() => expect(posts(seen)).toHaveLength(1));
    const post = posts(seen)[0];
    expect(post?.path).toBe(`/teams/${TEAM}/skills/import`);
    expect(JSON.parse(String(post?.body))).toEqual({ source: "github:acme/skills/pdf@main" });
    expect(await screen.findByRole("dialog", { name: "pdf" })).toBeInTheDocument();
  });

  it("shows the brain's refusal in the sheet, and stays", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      "POST /teams/{id}/skills/import": {
        status: 400,
        text: "the source could not be reached: GitHub answered 503",
      },
    });
    show(Skills);

    const sheet = await adding();
    await userEvent.type(within(sheet).getByLabelText(/import from/i), "github:acme/x@main");
    await userEvent.click(within(sheet).getByRole("button", { name: /^import$/i }));

    expect(await within(sheet).findByRole("alert")).toHaveTextContent("GitHub answered 503");
    expect(screen.getByRole("dialog", { name: "Add a skill" })).toBeInTheDocument();
  });

  it("sends each file of a folder by its path, and leaves .git out", () => {
    const upload = folderUpload([
      file("pdf/SKILL.md"),
      file("pdf/scripts/read.py"),
      file("pdf/.git/HEAD"),
      file("pdf/.git/objects/ab/cd"),
    ]);

    expect("files" in upload && upload.files.map((f) => f.path)).toEqual([
      "pdf/SKILL.md",
      "pdf/scripts/read.py",
    ]);
  });

  it("uploads a picked folder as one part per file", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      "POST /teams/{id}/skills": { status: 201, body: whole },
      "GET /teams/{id}/skills/{skillID}": { body: whole },
    });
    show(Skills);

    const sheet = await adding();
    const picker = within(sheet).getByLabelText(/skill folder/i) as HTMLInputElement;
    await userEvent.upload(picker, [file("pdf/SKILL.md"), file("pdf/scripts/read.py")]);

    await waitFor(() => expect(posts(seen)).toHaveLength(1));
    const body = posts(seen)[0]?.body;
    expect(body).toBeInstanceOf(FormData);
    const parts = (body as FormData).getAll("files") as File[];
    expect(parts.map((p) => p.name)).toEqual(["pdf/SKILL.md", "pdf/scripts/read.py"]);
  });
});

// --- a new version of a skill ---

// A replace keeps the skill's id and its grants; the brain names the skill
// from the new SKILL.md and refuses, with a sentence, a version that does not fit.
describe("a new version", () => {
  const replaced = { ...whole, description: "Read and split PDFs" };

  async function openReplace() {
    const sheet = await opened("pdf");
    await userEvent.click(within(sheet).getByRole("button", { name: /upload new version/i }));
    expect(await screen.findByText(/agents granted this skill keep it/i)).toBeInTheDocument();
  }

  it("is sent as a folder to that skill, one part per file", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
      "PUT /teams/{id}/skills/{skillID}": { body: replaced },
    });
    show(Skills);

    await openReplace();
    const picker = (await screen.findByLabelText(/new version folder/i)) as HTMLInputElement;
    await userEvent.upload(picker, [file("pdf/SKILL.md"), file("pdf/scripts/read.py")]);

    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    const put = seen.find((s) => s.method === "PUT");
    expect(put?.path).toBe(`/teams/${TEAM}/skills/s1`);
    const body = put?.body;
    expect(body).toBeInstanceOf(FormData);
    const parts = (body as FormData).getAll("files") as File[];
    expect(parts.map((p) => p.name)).toEqual(["pdf/SKILL.md", "pdf/scripts/read.py"]);
  });

  it("is sent as a zip as the body", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
      "PUT /teams/{id}/skills/{skillID}": { body: replaced },
    });
    show(Skills);

    await openReplace();
    const zip = new File(["PK"], "pdf.zip", { type: "application/zip" });
    await userEvent.upload(
      (await screen.findByLabelText(/new version zip/i)) as HTMLInputElement,
      zip,
    );

    await waitFor(() => expect(seen.some((s) => s.method === "PUT")).toBe(true));
    expect(seen.find((s) => s.method === "PUT")?.body).toBe(zip);
  });

  it("shows the brain's refusal in the dialog", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/{skillID}": { body: whole },
      "PUT /teams/{id}/skills/{skillID}": {
        status: 409,
        text: "a skill named csv already exists in this team",
      },
    });
    show(Skills);

    await openReplace();
    await userEvent.upload(
      (await screen.findByLabelText(/new version zip/i)) as HTMLInputElement,
      new File(["PK"], "csv.zip", { type: "application/zip" }),
    );

    const dialog = await screen.findByRole("dialog", { name: /upload a new version/i });
    await waitFor(() =>
      expect(dialog).toHaveTextContent("a skill named csv already exists in this team"),
    );
  });

  it("is listed once it is in", async () => {
    let version = pdf;
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": () => ({ body: { items: [version] } }),
      "GET /teams/{id}/skills/{skillID}": { body: whole },
      "PUT /teams/{id}/skills/{skillID}": () => {
        version = { ...pdf, description: "Read and split PDFs" };
        return { body: replaced };
      },
    });
    show(Skills);

    await openReplace();
    await userEvent.upload(
      (await screen.findByLabelText(/new version zip/i)) as HTMLInputElement,
      new File(["PK"], "pdf.zip", { type: "application/zip" }),
    );

    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: /upload a new version/i })).toBeNull(),
    );
    expect((await screen.findAllByText("Read and split PDFs")).length).toBeGreaterThan(0);
  });
});

// --- built-in skills ---

const docx: BuiltinSkill = {
  name: "docx",
  source: "builtin:docx",
  description: "Create, read and edit Word documents.",
  compatibility: "Needs the Standard room image and a workspace.",
  license: "Complete terms in LICENSE.txt",
  sha: "aa",
};
const xlsx: BuiltinSkill = { ...docx, name: "xlsx", source: "builtin:xlsx", sha: "bb" };

const catalog = { "GET /teams/{id}/skills/builtin": { body: { skills: [docx, xlsx] } } };

function settingsWith(sandbox: TeamSettings["sandbox"]): TeamSettings {
  return {
    model: { name: "gpt-5", max_tokens: 4096 },
    search: { provider: "none", url: null, key_set: false },
    sandbox,
    improvement: false,
    judge_model: null,
    improvement_sample_share: 10,
    improvement_daily_passes: 20,
    improvement_pass_tokens: 400_000,
    improvement_pass_minutes: 20,
    improvement_daily_runs: 5,
    improvement_since: null,
    compaction_messages: 100,
    compaction_tokens_min: 50_000,
    compaction_tokens_max: 60_000,
    hub: null,
    updated_at: STAMP,
  };
}

const standard = settingsWith({
  provider: "e2b",
  url: null,
  key_set: true,
  room_image: "standard",
});
const lite = settingsWith({ provider: "e2b", url: null, key_set: true, room_image: "lite" });

function listed(over: Partial<ListedSkill>): ListedSkill {
  return { ...pdf, ...over };
}

describe("what a built-in skill offers", () => {
  it("is added when the team has no skill of its name", () => {
    expect(builtinOffer(docx, [pdf])).toBe("add");
  });

  it("is in already when the team added it", () => {
    expect(builtinOffer(docx, [listed({ name: "docx", source: "builtin" })])).toBe("added");
  });

  it("is blocked by the team's own skill of that name", () => {
    expect(builtinOffer(docx, [listed({ name: "docx", source: "upload" })])).toBe("taken");
  });
});

describe("what the team's rooms need for one", () => {
  it("says nothing before the settings are read", () => {
    expect(builtinNeeds(undefined)).toBeNull();
  });

  it("asks for a sandbox when there is none", () => {
    expect(builtinNeeds(settingsWith({ provider: "none", url: null, key_set: false }))).toBe(
      "sandbox",
    );
  });

  it("asks for Standard when the rooms run Lite", () => {
    expect(builtinNeeds(lite)).toBe("standard");
  });

  it("asks for Standard from a brain that predates the choice, which runs Lite", () => {
    expect(builtinNeeds(settingsWith({ provider: "daytona", url: null, key_set: true }))).toBe(
      "standard",
    );
  });

  it("asks nothing of rooms on Standard", () => {
    expect(builtinNeeds(standard)).toBeNull();
  });

  it("asks for Standard when a template is left from E2B on another provider", () => {
    expect(
      builtinNeeds(
        settingsWith({
          provider: "daytona",
          url: null,
          key_set: true,
          template: "acme-office",
          room_image: "lite",
        }),
      ),
    ).toBe("standard");
  });

  it("asks nothing of a team whose own image may well hold the tools", () => {
    expect(
      builtinNeeds(
        settingsWith({
          provider: "sandboxd",
          url: null,
          key_set: true,
          room_image: "own",
          own_image: "ghcr.io/acme/rooms:1",
        }),
      ),
    ).toBeNull();
  });

  it("asks nothing of a team whose own template is its rooms' image", () => {
    expect(
      builtinNeeds(
        settingsWith({
          provider: "e2b",
          url: null,
          key_set: true,
          template: "acme-office",
          room_image: "lite",
        }),
      ),
    ).toBeNull();
  });
});

/**
 * The team's skills and the import route of a brain that adds what it is
 * asked to: each import is in the list read after it.
 */
function importsAdd(): Record<string, (seen: Seen) => { status?: number; body: unknown }> {
  const added: ListedSkill[] = [];
  return {
    "GET /teams/{id}/skills": () => ({ body: { items: [pdf, ...added] } }),
    "POST /teams/{id}/skills/import": (req) => {
      const name = String(JSON.parse(String(req.body)).source).replace("builtin:", "");
      const skill = listed({ id: `b-${name}`, name, source: "builtin" });
      added.push(skill);
      return { status: 201, body: { ...whole, ...skill } };
    },
  };
}

describe("the built-in tab", () => {
  async function builtins() {
    await userEvent.click(await screen.findByRole("button", { name: /add skill/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a skill" });
    expect(within(sheet).getByRole("tab", { name: "Built in" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    return within(sheet).findByRole("list", { name: "Built-in skills" });
  }

  it("lists what the brain ships, with what each needs and where it is from", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    const list = await builtins();
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => within(li).getAllByRole("paragraph")[0]?.textContent)).toEqual([
      "docx",
      "xlsx",
    ]);
    // Every one needs the same, so it is said once, beside where they come from.
    expect(
      screen.getByText(/from Anthropic's skills \(Apache 2\.0\)\. Needs the Standard room image/),
    ).toBeInTheDocument();
    expect(within(list).queryByText(docx.compatibility)).toBeNull();
  });

  it("says what each needs on its own row when they differ", async () => {
    const lean = { ...xlsx, compatibility: "Needs a workspace." };
    brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/skills/builtin": { body: { skills: [docx, lean] } },
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    const [docxRow, leanRow] = within(await builtins()).getAllByRole("listitem") as HTMLElement[];
    expect(within(docxRow as HTMLElement).getByText(docx.compatibility)).toBeInTheDocument();
    expect(within(leanRow as HTMLElement).getByText("Needs a workspace.")).toBeInTheDocument();
  });

  it("adds one by its source, says it is in, and stays open for the next", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
      ...importsAdd(),
    });
    show(Skills);

    const list = await builtins();
    const row = within(list).getAllByRole("listitem")[0] as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: /^Add / }));

    await waitFor(() => expect(posts(seen)).toHaveLength(1));
    expect(posts(seen)[0]?.path).toBe(`/teams/${TEAM}/skills/import`);
    expect(JSON.parse(String(posts(seen)[0]?.body))).toEqual({ source: "builtin:docx" });
    expect(await within(row).findByText("Added")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /^Add / })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Add a skill" })).toBeInTheDocument();
  });

  it("offers nothing for one the team has, and says when its own skill has the name", async () => {
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": {
        body: {
          items: [
            listed({ id: "s2", name: "docx", source: "builtin" }),
            listed({ id: "s3", name: "xlsx", source: "upload" }),
          ],
        },
      },
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    const list = await builtins();
    const [docxRow, xlsxRow] = within(list).getAllByRole("listitem") as HTMLElement[];
    expect(within(docxRow as HTMLElement).getByText("Added")).toBeInTheDocument();
    expect(
      within(xlsxRow as HTMLElement).getByText(/has a skill of its own named xlsx/),
    ).toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: /^Add / })).toBeNull();
  });

  it("shows the brain's refusal on the row", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
      "POST /teams/{id}/skills/import": {
        status: 409,
        text: "a skill with that name already exists",
      },
    });
    show(Skills);

    const row = within(await builtins()).getAllByRole("listitem")[1] as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: /^Add / }));
    expect(await within(row).findByRole("alert")).toHaveTextContent("already exists");
  });

  it("says when the rooms run Lite, and where to choose Standard", async () => {
    brain({
      ...team(["skill:write", "team:settings"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: lite },
    });
    showAt("/ui/skills/", [["/ui/skills/", Route]]);

    await builtins();
    expect(await screen.findByText(/This team's rooms run Lite/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /choose standard in team settings/i })).toHaveAttribute(
      "href",
      "/ui/settings/tools",
    );
  });

  it("names who can choose Standard to one who cannot, rather than link to it", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: lite },
    });
    showAt("/ui/skills/", [["/ui/skills/", Route]]);

    await builtins();
    expect(await screen.findByText(/A team admin can choose Standard/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /choose standard/i })).toBeNull();
  });

  it("says when there is no sandbox yet", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": {
        body: settingsWith({ provider: "none", url: null, key_set: false }),
      },
    });
    showAt("/ui/skills/", [["/ui/skills/", Route]]);

    await builtins();
    expect(await screen.findByText(/This team has no sandbox yet/)).toBeInTheDocument();
  });

  it("reads the team's skills again after a refusal, so the row says whose name it is", async () => {
    let added = false;
    brain({
      ...team(["skill:write"]),
      // Another tab took the name between the sheet opening and the press.
      "GET /teams/{id}/skills": () => ({
        body: {
          items: added ? [pdf, listed({ id: "s9", name: "xlsx", source: "upload" })] : [pdf],
        },
      }),
      "GET /teams/{id}/skills/builtin": { body: { skills: [docx, xlsx] } },
      "GET /teams/{id}/settings": { body: standard },
      "POST /teams/{id}/skills/import": () => {
        added = true;
        return { status: 409, text: "a skill with that name already exists" };
      },
    });
    show(Skills);

    const list = await builtins();
    await userEvent.click(within(list).getByRole("button", { name: "Add xlsx" }));
    const row = within(list).getAllByRole("listitem")[1] as HTMLElement;
    expect(await within(row).findByText(/has a skill of its own named xlsx/)).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Add xlsx" })).toBeNull();
    // The row now says why, so the brain's sentence is not said twice.
    expect(within(row).queryByRole("alert")).toBeNull();
  });

  it("knows a name taken past the first page of the team's skills", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": (req) =>
        req.path.includes("cursor=")
          ? { body: { items: [listed({ id: "s7", name: "docx", source: "builtin" })] } }
          : { body: { items: [pdf], next_cursor: "page2" } },
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    const list = await builtins();
    const docxRow = within(list).getAllByRole("listitem")[0] as HTMLElement;
    expect(await within(docxRow).findByText("Added")).toBeInTheDocument();
    expect(seen.some((r) => r.path.includes("limit=100"))).toBe(true);
  });

  it("stops reading a list of the team's skills that never ends, and says so", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": () => ({ body: { items: [pdf], next_cursor: "again" } }),
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    await userEvent.click(await screen.findByRole("button", { name: /add skill/i }));
    expect(await screen.findByText(/run past 50 pages/)).toBeInTheDocument();
    // The tab's reads, at the largest page: 50 and no more.
    expect(seen.filter((r) => r.path.includes("limit=100")).length).toBe(50);
  });

  it("adds several in turn, each by its own button", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
      ...importsAdd(),
    });
    show(Skills);

    const list = await builtins();
    await userEvent.click(within(list).getByRole("button", { name: "Add docx" }));
    await userEvent.click(within(list).getByRole("button", { name: "Add xlsx" }));
    await waitFor(() => expect(posts(seen)).toHaveLength(2));
    expect(posts(seen).map((p) => JSON.parse(String(p.body)).source)).toEqual([
      "builtin:docx",
      "builtin:xlsx",
    ]);
    expect(within(list).getAllByText("Added")).toHaveLength(2);
  });

  it("says so when the brain ships none", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    await userEvent.click(await screen.findByRole("button", { name: /add skill/i }));
    expect(await screen.findByText("This brain ships no skills of its own.")).toBeInTheDocument();
  });

  it("keeps an added row added when the team's skills cannot be read again, and offers to try", async () => {
    let failing = false;
    let has = false;
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": () =>
        failing
          ? { status: 500, body: {} }
          : {
              body: {
                items: has
                  ? [pdf, listed({ id: "b-docx", name: "docx", source: "builtin" })]
                  : [pdf],
              },
            },
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
      // The add lands, and the read after it fails.
      "POST /teams/{id}/skills/import": () => {
        has = true;
        failing = true;
        return { status: 201, body: whole };
      },
    });
    show(Skills);

    const list = await builtins();
    const row = within(list).getAllByRole("listitem")[0] as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: "Add docx" }));
    const alert = (await screen.findByText(/could not be read again/)).closest(
      "[role=alert]",
    ) as HTMLElement;
    // The list as last read lacks docx, but the press is known to have added it.
    expect(within(row).getByText("Added")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Add docx" })).toBeNull();

    failing = false;
    await userEvent.click(within(alert).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByText(/could not be read again/)).toBeNull());
    expect(within(row).getByText("Added")).toBeInTheDocument();
  });

  it("offers one again once the list read after adding it does not have it", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
      // Added, then deleted elsewhere before the list was read again.
      "POST /teams/{id}/skills/import": { status: 201, body: whole },
    });
    show(Skills);

    const list = await builtins();
    const row = within(list).getAllByRole("listitem")[0] as HTMLElement;
    await userEvent.click(within(row).getByRole("button", { name: "Add docx" }));
    await waitFor(() => expect(posts(seen)).toHaveLength(1));
    // The button is busy until the add settles, the list read again included.
    await waitFor(() =>
      expect(within(row).getByRole("button", { name: "Add docx" })).toBeEnabled(),
    );
    expect(within(row).queryByText("Added")).toBeNull();
  });

  it("tries both lists again when neither could be read at first", async () => {
    let skillReads = 0;
    let catalogReads = 0;
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": () => {
        skillReads += 1;
        // The page's own list reads first; the tab's first read fails.
        return skillReads === 2 ? { status: 500, body: {} } : { body: { items: [pdf] } };
      },
      "GET /teams/{id}/skills/builtin": () => {
        catalogReads += 1;
        return catalogReads === 1 ? { status: 500, body: {} } : { body: { skills: [docx, xlsx] } };
      },
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    await userEvent.click(await screen.findByRole("button", { name: /add skill/i }));
    const failed = (await screen.findByText("Couldn't load the built-in skills.")).closest(
      "[role=alert]",
    ) as HTMLElement;
    await userEvent.click(within(failed).getByRole("button", { name: /try again/i }));
    const list = await screen.findByRole("list", { name: "Built-in skills" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
  });

  it("says nothing of the rooms when they run Standard", async () => {
    brain({
      ...team(["skill:write"]),
      ...skills,
      ...catalog,
      "GET /teams/{id}/settings": { body: standard },
    });
    show(Skills);

    const list = await builtins();
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(2));
    expect(screen.queryByText(/run Lite|no sandbox yet/)).toBeNull();
  });
});

describe("a built-in skill with an update", () => {
  const waiting = listed({ name: "docx", source: "builtin", update_available: true });
  const waitingWhole = {
    ...waiting,
    body: "# docx",
    files: [],
    metadata: {},
    source_ref: "builtin:docx",
    source_sha: "aa",
  };

  it("says so in the list", async () => {
    brain({ ...team([]), "GET /teams/{id}/skills": { body: { items: [waiting, pdf] } } });
    show(Skills);

    expect(await within(await waitForRow("docx")).findByText("Update ready")).toBeInTheDocument();
    expect(within(rowOf("pdf")).queryByText("Update ready")).toBeNull();
  });

  it("is updated from its sheet, by a sync", async () => {
    const seen = brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": { body: { items: [waiting] } },
      "GET /teams/{id}/skills/{skillID}": { body: waitingWhole },
      "POST /teams/{id}/skills/{skillID}/sync": {
        body: { ...waitingWhole, update_available: false },
      },
    });
    show(Skills);

    const sheet = await opened("docx");
    expect(within(sheet).getByText(/ships a different version/)).toBeInTheDocument();
    expect(within(sheet).queryByText(/builtin:docx/)).toBeNull();
    await userEvent.click(within(sheet).getByRole("button", { name: "Update" }));

    await waitFor(() => expect(posts(seen)).toHaveLength(1));
    expect(posts(seen)[0]?.path).toBe(`/teams/${TEAM}/skills/s1/sync`);
  });

  it("is only synced, as any import is, when it has no update", async () => {
    brain({
      ...team(["skill:write"]),
      "GET /teams/{id}/skills": { body: { items: [listed({ name: "docx", source: "builtin" })] } },
      "GET /teams/{id}/skills/{skillID}": { body: { ...waitingWhole, update_available: false } },
    });
    show(Skills);

    const sheet = await opened("docx");
    expect(within(sheet).getByRole("button", { name: "Sync" })).toBeInTheDocument();
    expect(within(sheet).queryByText(/ships a different version/)).toBeNull();
  });
});

async function waitForRow(name: string): Promise<HTMLElement> {
  await screen.findByRole("button", { name });
  return rowOf(name);
}
