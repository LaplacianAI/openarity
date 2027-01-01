import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, ChevronDown, Info } from "lucide-react";
import { Popover } from "radix-ui";
import { Fragment, type ReactNode, useId, useState } from "react";

import {
  getAgent,
  getMCPServer,
  getSkill,
  getTeamSettings,
  listAgents,
  listLoops,
  listMCPServers,
  listMCPTools,
  listSkills,
} from "@/api";
import type { Delegation, MCPServerGrant, ToolNote } from "@/api/types";
import { Choice } from "@/components/choices";
import { type Picked, Picker, type SearchResult } from "@/components/picker";
import { Field, TextArea } from "@/components/registry-bits";
import { Input } from "@/components/ui/input";
import { SwitchField } from "@/components/ui/switch";
import type { Draft } from "@/lib/agent-draft";
import { type Drafted, draftId, isDraftId, withDrafted } from "@/lib/compose";

/** Names for the ids an agent's grants carry, from the team's own first pages. */
function useNames(teamId: string) {
  const servers = useQuery({
    queryKey: ["servers", teamId, "names"],
    queryFn: () => listMCPServers(teamId),
  });
  const skills = useQuery({
    queryKey: ["skills", teamId, "names"],
    queryFn: () => listSkills(teamId),
  });
  const agents = useQuery({
    queryKey: ["agents", teamId, "names"],
    queryFn: () => listAgents(teamId),
  });
  const loops = useQuery({
    queryKey: ["loops", teamId],
    queryFn: () => listLoops(teamId),
  });
  return {
    servers: servers.data?.items ?? [],
    skills: skills.data?.items ?? [],
    agents: agents.data?.items ?? [],
    loops: (loops.data?.items ?? []).map((l) => l.name),
    // Settled either way: until then an id missing from a list is only not
    // read yet, and asking for it by itself would be a read wasted.
    settled: {
      servers: !servers.isPending,
      skills: !skills.isPending,
      agents: !agents.isPending,
    },
  };
}

/** How many matches a picker shows at once; the rest are a search away. */
const PICK_PAGE = 20;

function searchResult(page: { items: Picked[]; next_cursor?: string | null }): SearchResult {
  return {
    items: page.items.map((i) => ({ id: i.id, name: i.name })),
    more: Boolean(page.next_cursor),
  };
}

/**
 * Names for the ids an agent holds: from what is already known, and the rest
 * read one by one once the team's first page has settled without them. A
 * team's first page is known; a grant past it, in a team of thousands, is not.
 */
function useNamed(
  ids: string[],
  known: Map<string, string>,
  settled: boolean,
  key: readonly unknown[],
  read: (id: string) => Promise<{ name: string }>,
): Picked[] {
  const missing = ids.filter((id) => !known.has(id));
  const read_ = useQueries({
    queries: missing.map((id) => ({
      queryKey: [...key, id, "name"],
      queryFn: () => read(id),
      enabled: settled,
      staleTime: Number.POSITIVE_INFINITY,
    })),
  });
  const fetched = new Map(missing.map((id, i) => [id, read_[i]?.data?.name]));
  return ids.map((id) => ({ id, name: known.get(id) ?? fetched.get(id) ?? id }));
}

/**
 * The grant waits for a sandbox: it can be set now, and the agent has a
 * workspace once the team chooses where sandboxes run.
 */
function NoSandbox() {
  return (
    <p className="flex items-start gap-2 text-xs text-muted-foreground">
      <Info aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0">
        This team has no sandbox yet, so the workspace waits until one is chosen.{" "}
        <Link
          to="/ui/settings/tools"
          className="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-4"
        >
          Choose a sandbox in team settings
          <ArrowRight aria-hidden className="size-3" />
        </Link>
      </span>
    </p>
  );
}

/**
 * One part of the agent: its name and what it covers on the left from 1024px,
 * the fields on the right. Parts are divided by a rule, not boxed.
 */
function Section({
  title,
  about,
  children,
}: {
  title: string;
  about: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className="grid gap-x-8 gap-y-3 border-t border-rule py-6 first:border-t-0 first:pt-0 lg:grid-cols-[13rem_minmax(0,1fr)]"
    >
      <div className="space-y-1">
        <h2 id={id} className="text-base font-medium">
          {title}
        </h2>
        <p className="text-xs text-muted-foreground">{about}</p>
      </div>
      <div className="min-w-0 max-w-2xl space-y-4">{children}</div>
    </section>
  );
}

/**
 * Every part of an agent a person may set, in the order they decide them.
 * The draft is the caller's: the form only changes it, so the same form
 * defines a new agent and edits one.
 */
export function AgentForm({
  teamId,
  draft,
  set,
  self,
  drafted,
  toolNotes = [],
}: {
  teamId: string;
  draft: Draft;
  set: (patch: Partial<Draft>) => void;
  /** The agent being edited, which is never offered as its own delegate. */
  self?: string;
  /**
   * What a Blueprint draft will create, offered beside the team's own so an
   * agent can be granted a server or skill that does not exist yet.
   */
  drafted?: Drafted;
  /**
   * What approved improvements noted on this agent's tools, shown under the
   * servers and never edited: they are not part of the draft, so a save does
   * not send them.
   */
  toolNotes?: ToolNote[];
}) {
  const names = useNames(teamId);
  const settings = useQuery({
    queryKey: ["settings", teamId],
    queryFn: () => getTeamSettings(teamId),
  });
  // Suggested, not imposed: the team's own model first, then those its agents
  // run on. A name the gateway knows that nobody uses yet can still be typed.
  const teamModel = settings.data?.model?.name ?? null;
  // Known only once the settings are read: until then, say nothing rather
  // than warn a team that has a sandbox.
  const noSandbox =
    settings.data !== undefined && (settings.data.sandbox?.provider ?? "none") === "none";
  const models = [
    ...new Set([teamModel, ...names.agents.map((a) => a.model?.name)].filter(Boolean)),
  ] as string[];
  const modelsId = useId();
  // Names learned from a pick, so a chip says what it is before any read.
  const [learned, setLearned] = useState<Map<string, string>>(new Map());
  const learn = (picked: Picked[]) =>
    setLearned((m) => new Map([...m, ...picked.map((p): [string, string] => [p.id, p.name])]));
  const fromDraft = (kind: keyof Drafted) =>
    (drafted?.[kind] ?? []).map((n): [string, string] => [draftId(kind, n), n]);
  const known = (list: { id: string; name: string }[], kind: keyof Drafted) =>
    new Map([...list.map((i): [string, string] => [i.id, i.name]), ...fromDraft(kind), ...learned]);

  const servers = useNamed(
    draft.servers.map((g) => g.id),
    known(names.servers, "servers"),
    names.settled.servers,
    ["mcp-servers", teamId],
    (id) => getMCPServer(teamId, id),
  );
  const skills = useNamed(
    draft.skills,
    known(names.skills, "skills"),
    names.settled.skills,
    ["skills", teamId],
    (id) => getSkill(teamId, id),
  );
  const delegates = useNamed(
    draft.delegates,
    known(names.agents, "agents"),
    names.settled.agents,
    ["agents", teamId],
    (id) => getAgent(teamId, id),
  );
  // A pattern the brain no longer lists is still the agent's: shown, not changed.
  const patterns =
    draft.pattern === "" || names.loops.includes(draft.pattern)
      ? names.loops
      : [draft.pattern, ...names.loops];

  return (
    <div>
      <Section
        title="Identity"
        about="What it is called, how other agents find it, and what it is told."
      >
        <Field label="Name" htmlFor="agent-name">
          <Input
            id="agent-name"
            value={draft.name}
            autoComplete="off"
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field
          label="Description"
          htmlFor="agent-description"
          hint="Other agents find this one by its description. Say what it does and when to use it."
        >
          <Input
            id="agent-description"
            value={draft.description}
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        <Field label="Instructions" htmlFor="agent-instructions">
          <TextArea
            id="agent-instructions"
            value={draft.instructions}
            className="min-h-48"
            onChange={(e) => set({ instructions: e.target.value })}
          />
        </Field>
      </Section>

      <Section
        title="Model and loop"
        about="The model it runs on, and how it works through a task."
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label="Model"
            htmlFor="agent-model"
            hint={
              teamModel
                ? `The team's model is ${teamModel}. The models its agents use are suggested.`
                : "As the model gateway names it. The models the team's agents use are suggested."
            }
          >
            <Input
              id="agent-model"
              list={modelsId}
              value={draft.model}
              placeholder={teamModel ?? undefined}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => set({ model: e.target.value })}
            />
            <datalist id={modelsId}>
              {models.map((m) => (
                <option key={m} value={m} />
              ))}
            </datalist>
          </Field>
          <Field label="Pattern" htmlFor="agent-pattern" hint="How it works through a task.">
            <Choice
              id="agent-pattern"
              value={draft.pattern}
              options={patterns.map((p) => ({ value: p, label: p }))}
              onChange={(pattern) => set({ pattern })}
            />
          </Field>
        </div>
      </Section>

      <Section
        title="Tools and skills"
        about="The MCP servers and skills it may use. A server is granted every tool unless limited to some."
      >
        <div>
          <p className="mb-1.5 text-sm font-medium">MCP servers</p>
          <Picker
            label="MCP servers"
            noun="server"
            value={servers}
            onChange={(next) => {
              learn(next);
              set({
                servers: next.map((p) => draft.servers.find((g) => g.id === p.id) ?? { id: p.id }),
              });
            }}
            search={withDrafted(drafted, "servers", (q) =>
              listMCPServers(teamId, null, { q, limit: PICK_PAGE }).then(searchResult),
            )}
            searchKey={["mcp-servers", teamId, drafted?.servers ?? []]}
            extra={(p) =>
              // Not created yet, so it has no tools to limit: granted whole.
              isDraftId(p.id) ? null : (
                <ToolLimit
                  teamId={teamId}
                  server={p}
                  grant={draft.servers.find((g) => g.id === p.id) ?? { id: p.id }}
                  onChange={(g) =>
                    set({ servers: draft.servers.map((old) => (old.id === g.id ? g : old)) })
                  }
                />
              )
            }
          />
          <ToolNotes notes={toolNotes} servers={servers} />
        </div>
        <div>
          <p className="mb-1.5 text-sm font-medium">Skills</p>
          <Picker
            label="Skills"
            noun="skill"
            value={skills}
            onChange={(next) => {
              learn(next);
              set({ skills: next.map((p) => p.id) });
            }}
            search={withDrafted(drafted, "skills", (q) =>
              listSkills(teamId, null, { q, limit: PICK_PAGE }).then(searchResult),
            )}
            searchKey={["skills", teamId, drafted?.skills ?? []]}
          />
        </div>
      </Section>

      <Section
        title="Delegation"
        about="Whether it hands parts of a task to other agents, and to which."
      >
        <Delegates
          teamId={teamId}
          draft={draft}
          set={set}
          chosen={delegates}
          learn={learn}
          self={self}
          drafted={drafted}
        />
      </Section>

      <Section
        title="The web"
        about="Searching the web and reading pages, and driving a browser, each granted on its own."
      >
        <SwitchField
          label="Can search the web and read pages"
          description="It is given the web search and page reading tools. The hub has them either way."
          checked={draft.web}
          onCheckedChange={(web) => set({ web })}
        />
        <SwitchField
          label="Can drive a browser"
          description="It can open pages, read them, click and type, in the browser chosen in Settings. Pages run their scripts, so grant it only where it is needed. The hub has it either way."
          checked={draft.browser}
          onCheckedChange={(browser) => set({ browser })}
        />
      </Section>

      <Section
        title="Workspace"
        about="Running commands and working with files, in the sandbox chosen in Settings."
      >
        <SwitchField
          label="Can work in a workspace"
          description="It can run commands and read, write and search files in the conversation's own sandbox, shared with the other agents working on it. The sandbox reaches the public internet and nothing private; its commands ask for approval wherever changes do. A hub granted it can work there as well as hand work on."
          checked={draft.workspace}
          onCheckedChange={(workspace) => set({ workspace })}
        />
        {noSandbox ? <NoSandbox /> : null}
      </Section>

      <Section
        title="Schedules"
        about="Whether it may set up runs at a time or on a change from a chat, for the person to confirm."
      >
        <SwitchField
          label="Can propose schedules and watchers"
          description="In a chat it can propose a schedule or a watcher that runs as the person it is talking to, and ask to change, run or delete one of theirs. Nothing starts or changes until that person replies yes with the code it gives them. It offers this only to people who may make schedules, so never to a guest. The hub can either way, unless the team's settings say agents may not."
          checked={draft.schedule}
          onCheckedChange={(schedule) => set({ schedule })}
        />
      </Section>

      <Section
        title="Code mode"
        about="An experiment: the agent reaches its tools from a script it writes, rather than one call at a time."
      >
        <SwitchField
          label="Writes scripts that call its tools"
          description="Its runs offer run_code: the agent writes a short JavaScript script that calls its tools in loops and filters their results, and only what the script returns comes back to it. Replying, asking, sending files, delegating and its skills stay as they are. Each call a script makes is the agent's own, through the same grants and approvals. Experimental: the worker needs enough memory for the code sandbox."
          checked={draft.code}
          onCheckedChange={(code) => set({ code })}
        />
      </Section>

      <Section
        title="Limits"
        about="How long one answer may be, and how many steps and tokens one run may take."
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Max tokens" htmlFor="agent-tokens" hint="The longest answer, per step.">
            <Input
              id="agent-tokens"
              inputMode="numeric"
              value={draft.maxTokens}
              onChange={(e) => set({ maxTokens: e.target.value })}
            />
          </Field>
          <Field label="Max steps" htmlFor="agent-steps" hint="Steps before it must answer.">
            <Input
              id="agent-steps"
              inputMode="numeric"
              value={draft.maxSteps}
              onChange={(e) => set({ maxSteps: e.target.value })}
            />
          </Field>
        </div>
        <Field
          label="Token budget"
          htmlFor="agent-budget"
          hint="What one run may spend, input and output together. Empty for the default, 1,000,000."
        >
          <Input
            id="agent-budget"
            inputMode="numeric"
            value={draft.tokenBudget}
            placeholder="1000000"
            onChange={(e) => set({ tokenBudget: e.target.value })}
          />
        </Field>
      </Section>
    </div>
  );
}

const DELEGATION: [Delegation, string, string][] = [
  ["none", "Works alone", "It is not given the delegate tool."],
  ["team", "Any agent in the team", "It finds the right one through the graph."],
  ["listed", "Only these agents", "It may hand work only to the agents chosen below."],
];

/**
 * Whom the agent may hand work to. A list stays in the draft while another
 * choice is shown, so changing one's mind does not lose it, but only listed
 * sends it.
 */
function Delegates({
  teamId,
  draft,
  set,
  chosen,
  learn,
  self,
  drafted,
}: {
  teamId: string;
  draft: Draft;
  set: (patch: Partial<Draft>) => void;
  chosen: Picked[];
  learn: (picked: Picked[]) => void;
  self?: string;
  drafted?: Drafted;
}) {
  const name = useId();
  return (
    <>
      <fieldset className="space-y-2">
        <legend className="sr-only">Hands work to</legend>
        {DELEGATION.map(([value, word, said]) => (
          <label key={value} className="flex cursor-pointer items-start gap-2.5">
            <input
              type="radio"
              name={name}
              value={value}
              checked={draft.delegation === value}
              onChange={() => set({ delegation: value })}
              className="mt-0.5 size-4 accent-primary"
            />
            <span>
              <span className="block text-sm">{word}</span>
              <span className="block text-xs text-muted-foreground">{said}</span>
            </span>
          </label>
        ))}
      </fieldset>
      {draft.delegation === "listed" ? (
        <div className="pl-6.5">
          <p className="mb-1.5 text-sm font-medium">Agents it may hand work to</p>
          <Picker
            label="Agents it may hand work to"
            noun="agent"
            value={chosen}
            onChange={(next) => {
              learn(next);
              set({ delegates: next.map((p) => p.id) });
            }}
            search={withDrafted(drafted, "agents", (q) =>
              listAgents(teamId, null, { q, limit: PICK_PAGE }).then(searchResult),
            )}
            searchKey={["agents", teamId, drafted?.agents ?? []]}
            exclude={self ? [self] : []}
          />
        </div>
      ) : null}
    </>
  );
}

/**
 * The notes approved improvements left on an agent's tools, under their
 * server and read only: they are told to the agent with each tool, and
 * changed by proposing a change, not by typing here.
 */
function ToolNotes({ notes, servers }: { notes: ToolNote[]; servers: Picked[] }) {
  if (notes.length === 0) return null;
  const serverIds = [...new Set(notes.map((n) => n.server))];
  return (
    <section className="mt-2 space-y-2" aria-label="Tool notes">
      <p className="text-xs text-muted-foreground">
        Tool notes come from approved improvements and are told to the agent with each tool.
      </p>
      {serverIds.map((id) => (
        <div key={id} className="space-y-0.5">
          <p className="text-xs font-medium">{servers.find((s) => s.id === id)?.name ?? id}</p>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
            {notes
              .filter((n) => n.server === id)
              .map((n) => (
                <Fragment key={n.tool}>
                  <dt className="font-mono text-muted-foreground">{n.tool}</dt>
                  <dd className="break-words whitespace-pre-wrap">{n.note}</dd>
                </Fragment>
              ))}
          </dl>
        </div>
      ))}
    </section>
  );
}

/**
 * A granted server's tools: every one, or only those ticked. Unticking the
 * last goes back to every tool, since a grant of no tools grants nothing.
 */
function ToolLimit({
  teamId,
  server,
  grant,
  onChange,
}: {
  teamId: string;
  server: Picked;
  grant: MCPServerGrant;
  onChange: (g: MCPServerGrant) => void;
}) {
  const [open, setOpen] = useState(false);
  const tools = useQuery({
    queryKey: ["mcp-servers", teamId, server.id, "tools"],
    queryFn: () => listMCPTools(teamId, server.id),
    enabled: open,
  });
  const only = grant.allow;
  const pick = (name: string) => {
    const next = only?.includes(name) ? only.filter((t) => t !== name) : [...(only ?? []), name];
    onChange(next.length === 0 ? { id: grant.id } : { id: grant.id, allow: next });
  };

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <button
          type="button"
          aria-label={`Tools of ${server.name}`}
          className="inline-flex items-center gap-0.5 rounded px-1 text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring disabled:pointer-events-none"
        >
          <span className="max-w-40 truncate">
            {only ? `only ${only.join(", ")}` : "every tool"}
          </span>
          <ChevronDown aria-hidden className="size-3" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="start"
          sideOffset={4}
          aria-label={`Tools of ${server.name}`}
          className="relative z-50 max-h-72 w-64 overflow-y-auto origin-(--radix-popover-content-transform-origin) rounded-lg bg-popover p-2 text-xs text-popover-foreground shadow-lg ring-1 ring-sheet-edge duration-(--dur-pop) ease-out data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-96"
        >
          <label className="flex items-center gap-1.5 py-0.5 font-medium">
            <input
              type="checkbox"
              checked={!only}
              onChange={() => onChange({ id: grant.id })}
              className="accent-primary"
            />
            Every tool
          </label>
          {tools.isPending ? (
            <p className="py-1 text-muted-foreground">Loading tools…</p>
          ) : tools.isError ? (
            <p className="py-1 text-destructive">{tools.error.message}</p>
          ) : tools.data.items.length === 0 ? (
            <p className="py-1 text-muted-foreground">
              No tools discovered yet. Every tool it offers is granted.
            </p>
          ) : (
            tools.data.items.map((t) => (
              <label key={t.name} className="flex items-center gap-1.5 py-0.5">
                <input
                  type="checkbox"
                  checked={Boolean(only?.includes(t.name))}
                  onChange={() => pick(t.name)}
                  className="accent-primary"
                />
                <span className="truncate font-mono">{t.name}</span>
              </label>
            ))
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
