/**
 * The states gallery: every shared component in every state, rendered from
 * fixtures, so states are reviewed without a brain having to fail on cue.
 * Dev builds only — the route renders it behind import.meta.env.DEV, which a
 * production build folds away together with this module.
 */
import { type ReactNode, useId, useState } from "react";

import type { Improvement, Run, RunEvent, SessionEnvelope, SessionEvent } from "@/api/types";
import {
  AppCalls,
  AppFailed,
  AppFigure,
  AppOpening,
  AppPaced,
  AppWords,
  AT_HOME_TEXT,
  appOffText,
  notOpenedText,
} from "@/components/app-chrome";
import { AppConsent, AppRefused, AppSay, OpenLink } from "@/components/app-questions";
import { ChannelChip } from "@/components/channels/channel-chip";
import { ChannelStateWord, PlatformIcon } from "@/components/channels/platform";
import { RenameChannel } from "@/components/channels/rename-channel";
import { CodeBlock, JsonView } from "@/components/code";
import { Composer } from "@/components/composer";
import { ConversationView } from "@/components/conversation-view";
import { DebouncedSearch } from "@/components/debounced-search";
import { EntryWords } from "@/components/entry-frame";
import { CopyId, KeyValue, KeyValues, Time } from "@/components/facts";
import { AttachedChip } from "@/components/file-chip";
import { FilterChip } from "@/components/filter-chip";
import { MemoryProposal } from "@/components/improvement-card";
import { Markdown } from "@/components/markdown";
import { Field, ReadOnlyNote, Tag, TextArea } from "@/components/registry-bits";
import { RunView } from "@/components/run-detail";
import { RunSwitcher } from "@/components/run-switcher";
import { RunTable } from "@/components/run-table";
import { AskStrip } from "@/components/schedule-page";
import { SecretReveal } from "@/components/secret-reveal";
import { StartedByView } from "@/components/started-by";
import { ErrorState, ForbiddenState } from "@/components/states";
import { Count, LiveBadge, StatusPill } from "@/components/status";
import { type Answering, SurfaceView } from "@/components/surface-view";
import { TriggerAnswers } from "@/components/trigger-answers";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Checkbox, SwitchField } from "@/components/ui/switch";
import {
  RowActions,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Avatar, EmptyState, LoadMore, Mono, PageHeader, StatusDot } from "@/components/ui-bits";
import { HandoversDemo } from "@/gallery/handovers";
import { empty, fold } from "@/lib/session-stream";
import { appReaderText, parseSurface } from "@/lib/surface";
import { MAX_QUERY_BYTES } from "@/lib/text";
import { useTheme } from "@/lib/theme";

const VARIANTS = ["default", "outline", "ghost", "destructive"] as const;
const SIZES = ["sm", "default"] as const;

const RUN_STATES = ["queued", "running", "succeeded", "failed", "cancelled"];

const MINUTES_AGO = new Date(Date.now() - 4 * 60_000).toISOString();

const JSON_SAMPLE = JSON.stringify({
  agent: "ops-lead",
  input: "Nightly export job has failed three nights running.",
  grants: { tools: ["web_search", "web_fetch", "graph"], skills: ["incident-postmortem"] },
  budget: { tokens: 1_000_000, steps: 5 },
  delegates: ["log-reader", "runbook-writer"],
});

const LONG =
  "A description long enough to wrap twice at a phone's width, because the states that break a layout are the long ones: a team named by a committee, an agent whose instructions were pasted whole, an error the brain explained at length.";

const MARKDOWN = `## A run's answer

The hub delegated to **triage**, which found three failing checks:

1. \`lint\` — an unused import in \`api/teams.go\`
2. \`test\` — a timeout under load
3. \`vuln\` — a toolchain advisory

\`\`\`sh
make check db=openarity_test
\`\`\`

> Restoring the team brings everything back as it was.`;

/**
 * A run still going: one call that answered (folded to its line), one that
 * failed (open on its error), and a second step waiting on a call.
 */
function runningRun(): { run: Run; events: RunEvent[] } {
  const started = new Date(Date.now() - 41_000).toISOString();
  const run: Run = {
    id: "gallery-run",
    session_id: "gallery-session",
    agent: "ops-lead",
    status: "running",
    input:
      "Exports to the EU bucket have timed out three nights running. Find out why and say what to change.",
    output: null,
    error: null,
    input_tokens: 2_310,
    output_tokens: 412,
    created_at: started,
    started_at: started,
    finished_at: null,
    parent_run_id: null,
    depth: 0,
    hub: true,
  };
  let seq = 0;
  const e = (kind: string, data: unknown): RunEvent => ({ seq: ++seq, kind, data });
  const events = [
    e("started", {
      agent: "ops-lead",
      model: "gemini-3.8-flash",
      pattern: "react",
      tools: ["web_search", "web_fetch", "graph"],
      skills: ["incident-postmortem"],
    }),
    e("step", { step: 1 }),
    e("usage", {
      model: "gemini-3.8-flash",
      input_tokens: 1_480,
      output_tokens: 190,
      cached_input_tokens: 0,
      spent: 1_670,
    }),
    e("tool_call", {
      id: "c1",
      name: "web_search",
      arguments: JSON.stringify({ query: "s3 PutObject RequestTimeout cross-region" }),
    }),
    e("tool_result", {
      id: "c1",
      name: "web_search",
      output:
        "Three results: the SDK's default socket timeout, cross-region transfer acceleration, and multipart upload sizing.",
      duration_ms: 812,
    }),
    e("tool_call", {
      id: "c2",
      name: "web_fetch",
      arguments: JSON.stringify({ url: "https://status.example.invalid/exports" }),
    }),
    e("tool_result", {
      id: "c2",
      name: "web_fetch",
      error: "the host refused the connection",
      duration_ms: 46,
    }),
    e("step", { step: 2 }),
    e("usage", {
      model: "gemini-3.8-flash",
      input_tokens: 830,
      output_tokens: 222,
      cached_input_tokens: 0,
      spent: 1_052,
    }),
    e("tool_call", {
      id: "c3",
      name: "graph",
      arguments: JSON.stringify({ query: "who owns the export job" }),
    }),
  ];
  return { run, events };
}

/**
 * A root that handed work to the background: the call answered at once, a
 * request its delegate put to the person through it, the root parked for its
 * delegates, then the report read and the answer.
 */
function workInTheBackgroundRun(): { run: Run; events: RunEvent[] } {
  const started = new Date(Date.now() - 95_000).toISOString();
  const child = "gallery-billing-run";
  const run: Run = {
    ...runningRun().run,
    id: "gallery-root",
    agent: "support-lead",
    status: "running",
    input: "Refund the duplicate charge on order 4411 and tell the customer.",
    created_at: started,
    started_at: started,
  };
  let seq = 0;
  const e = (kind: string, data: unknown): RunEvent => ({ seq: ++seq, kind, data });
  const usage = (input: number, output: number) =>
    e("usage", {
      model: "gemini-3.8-flash",
      input_tokens: input,
      output_tokens: output,
      cached_input_tokens: 0,
      spent: input + output,
    });
  const events = [
    e("started", {
      agent: "support-lead",
      model: "gemini-3.8-flash",
      pattern: "react",
      tools: ["delegate", "mail__send"],
      skills: [],
    }),
    e("step", { step: 1 }),
    usage(1_210, 160),
    e("tool_call", {
      id: "c1",
      name: "delegate",
      arguments: JSON.stringify({
        agent: "billing",
        objective: "Refund the duplicate charge on order 4411 and say the refund id.",
        background: true,
      }),
    }),
    e("delegated", { call_id: "c1", agent: "billing", run_id: child, depth: 1, background: true }),
    e("tool_result", {
      id: "c1",
      name: "delegate",
      output: `billing is working on it in the background as run ${child}.`,
      duration_ms: 38,
    }),
    e("approval_prompted", {
      approval_id: "gallery-approval",
      run: child,
      agent: "billing",
      tool: "stripe__refund",
      code: "K7QM",
    }),
    e("waiting", {
      reason: "delegates",
      said: "Billing is refunding it now; I'll write to the customer once it's done.",
    }),
    e("reported", { run_id: child, agent: "billing", call_id: "c1" }),
    e("step", { step: 2 }),
    usage(1_640, 210),
  ];
  return { run, events };
}

/**
 * A run that worked the app in front of its person: two steps, a look at what
 * came of them, and one more, each group of steps read as one note.
 */
function computerRun(): { run: Run; events: RunEvent[] } {
  const { run } = runningRun();
  let seq = 0;
  const e = (kind: string, data: unknown): RunEvent => ({ seq: ++seq, kind, data });
  const at = (rest: Record<string, unknown>) => e("device", { device_id: "gallery-mac", ...rest });
  const events = [
    e("started", {
      agent: "front-desk",
      model: "gemini-3.8-flash",
      pattern: "react",
      tools: ["look"],
      skills: [],
    }),
    e("step", { step: 1 }),
    at({ do: "press 4" }),
    at({
      do: 'type "Message" "Friday at ten works for me. I will bring the signed copy of the lease and both sets of keys."',
    }),
    at({ do: 'press "Send"' }),
    e("tool_call", { id: "c1", name: "look", arguments: "{}" }),
    at({ look: "gallery-look", call: "c1" }),
    e("tool_result", {
      id: "c1",
      name: "look",
      output:
        "Done on their computer:\n- Pressed “Dana Kim”\n- They said yes. Pressed “Send”\nThe window as it is now follows.",
      duration_ms: 6_200,
    }),
    e("step", { step: 2 }),
    at({ do: 'press "Close"' }),
    e("finished", { status: "succeeded" }),
  ];
  return {
    run: {
      ...run,
      id: "gallery-computer-run",
      agent: "front-desk",
      hub: false,
      status: "succeeded",
      input: "Tell Dana Friday works.",
      output: "Dana has your reply.",
      finished_at: new Date().toISOString(),
    },
    events,
  };
}

/**
 * A session's runs while its root waits on delegates: one works in the
 * background, one waits on a person, so each says what it waits for.
 */
function backgroundRuns(): Run[] {
  const { run } = workInTheBackgroundRun();
  return [
    {
      ...run,
      id: "gallery-ledger-run",
      agent: "accounts-receivable-reconciliation",
      hub: false,
      status: "running",
      parent_run_id: run.id,
      depth: 1,
      background: true,
    },
    {
      ...run,
      id: "gallery-billing-run",
      agent: "billing",
      hub: false,
      status: "waiting",
      waiting_for: "approval",
      parent_run_id: run.id,
      depth: 1,
      background: false,
    },
    {
      ...run,
      status: "waiting",
      waiting_for: "delegates",
      trigger: { kind: "schedule", id: "gallery-schedule", name: "Morning receivables digest" },
    },
  ];
}

function BackgroundRunsDemo() {
  const [rows] = useState(backgroundRuns);
  const root = rows.find((r) => r.waiting_for === "delegates");
  return (
    <div className="flex max-w-3xl flex-col gap-4">
      <RunSwitcher
        sessionId="gallery-session"
        rows={rows}
        chosen={root}
        hasMore={false}
        loadingMore={false}
        onLoadMore={async () => rows}
      />
      <RunTable runs={rows} label="Runs" />
    </div>
  );
}

function BackgroundRunDemo() {
  const [{ run, events }] = useState(workInTheBackgroundRun);
  return (
    <div className="max-w-3xl">
      <RunView
        teamId="gallery-team"
        run={run}
        canCancel
        onChanged={() => {}}
        events={events}
        failed={null}
      />
    </div>
  );
}

function ComputerRunDemo() {
  const [{ run, events }] = useState(computerRun);
  return (
    <div className="max-w-3xl">
      <RunView
        teamId="gallery-team"
        run={run}
        canCancel
        onChanged={() => {}}
        events={events}
        failed={null}
      />
    </div>
  );
}

function RunDemo() {
  const [{ run, events }] = useState(runningRun);
  return (
    <div className="max-w-3xl">
      <RunView
        teamId="gallery-team"
        run={run}
        canCancel
        onChanged={() => {}}
        events={events}
        failed={null}
      />
    </div>
  );
}

const SCRIPT = `const open = await tools.crm__search({ status: "open", owner: "me" });
const stale = open.filter((t) => Date.now() - Date.parse(t.updated) > 7 * 864e5);
console.log(\`\${stale.length} of \${open.length} are a week old\`);
for (const t of stale.slice(0, 3)) {
  await tools.mail__send({ to: t.owner, subject: \`Still open: \${t.title}\` });
}
return stale.map((t) => t.id);`;

/**
 * A run whose every step is a code-mode script, one per way a script ends,
 * or, with `worst`, one script with everything a model can make long: fifty
 * calls, a 20,000-character log line, a 2,000-character word in an argument
 * and in the value, and a 32 KiB script.
 */
function scriptRun(worst: boolean): { run: Run; events: RunEvent[] } {
  const { run } = runningRun();
  let seq = 0;
  const e = (kind: string, data: unknown): RunEvent => ({ seq: ++seq, kind, data });
  const args = (source: string) => JSON.stringify({ source });
  const cell = (id: string, out: Record<string, unknown>, ms: number) =>
    e("tool_result", { id, name: "run_code", output: JSON.stringify(out), duration_ms: ms });
  const nested = (cellId: string, n: number, tool: string, a: unknown, output: string) => [
    e("tool_call", {
      id: `${cellId}#${n}`,
      name: tool,
      arguments: JSON.stringify(a),
      parent: cellId,
    }),
    e("tool_result", {
      id: `${cellId}#${n}`,
      name: tool,
      output,
      duration_ms: 40 + n * 7,
      parent: cellId,
    }),
  ];

  if (worst) {
    const word = "x".repeat(2_000);
    const line = `const row${"_".repeat(10)} = await tools.crm__search({ q: "${"y".repeat(40)}" });\n`;
    const big = line.repeat(Math.ceil(32_768 / line.length)).slice(0, 32_768);
    return {
      run,
      events: [
        e("step", { step: 1 }),
        e("tool_call", { id: "w1", name: "run_code", arguments: args(big) }),
        ...Array.from({ length: 50 }, (_, i) =>
          nested("w1", i + 1, "crm__search", { q: i === 0 ? word : `ticket ${i}` }, `[${i}]`),
        ).flat(),
        cell(
          "w1",
          { status: "ok", value: { note: word }, calls: 50, logs: "z".repeat(20_000) },
          61_400,
        ),
      ],
    };
  }
  return {
    run,
    events: [
      e("step", { step: 1 }),
      e("tool_call", { id: "s1", name: "run_code", arguments: args(SCRIPT) }),
      ...nested("s1", 1, "crm__search", { status: "open", owner: "me" }, "[12 tickets]"),
      cell(
        "s1",
        { status: "ok", value: ["T-102", "T-118"], calls: 1, logs: "2 of 12 are a week old\n" },
        1_840,
      ),
      e("step", { step: 2 }),
      e("tool_call", { id: "s2", name: "run_code", arguments: args(SCRIPT) }),
      ...nested("s2", 1, "crm__search", { status: "open", owner: "me" }, "null"),
      cell(
        "s2",
        {
          status: "error",
          calls: 1,
          error: {
            name: "TypeError",
            message: "Cannot read properties of null (reading 'filter')",
            frame: "cell:2:20",
          },
        },
        310,
      ),
      e("step", { step: 3 }),
      e("tool_call", { id: "s3", name: "run_code", arguments: args("while (true) {}") }),
      cell("s3", { status: "timeout", calls: 0 }, 30_000),
      e("step", { step: 4 }),
      e("tool_call", { id: "s4", name: "run_code", arguments: args(SCRIPT) }),
      ...nested("s4", 1, "crm__search", { status: "open" }, "[4,000 tickets]"),
      cell("s4", { status: "limit", calls: 1, files_dropped: 2 }, 4_120),
      e("step", { step: 5 }),
      e("tool_call", { id: "s5", name: "run_code", arguments: args(SCRIPT) }),
      ...nested("s5", 1, "crm__search", { status: "open", owner: "me" }, "[12 tickets]"),
      e("tool_call", {
        id: "s5#2",
        name: "mail__send",
        arguments: '{"to":"sam","subject":"Still open: T-102"}',
        parent: "s5",
      }),
      e("tool_result", {
        id: "s5#2",
        name: "mail__send",
        error: "Not made yet: this call needs a person's approval, and they have been asked.",
        parent: "s5",
      }),
      e("approval_requested", {
        approval_id: "ap1",
        call_id: "s5#2",
        tool: "mail__send",
        class: "write",
        code: "4F2K",
        run: run.id,
      }),
      cell("s5", { status: "ok", calls: 2, logs: "2 of 12 are a week old\n" }, 2_010),
      e("step", { step: 6 }),
      e("tool_call", { id: "s6", name: "run_code", arguments: args(SCRIPT) }),
      ...nested("s6", 1, "crm__search", { status: "open", owner: "me" }, "[12 tickets]"),
    ],
  };
}

function ScriptDemo() {
  const [worst, setWorst] = useState(false);
  const { run, events } = scriptRun(worst);
  return (
    <div className="max-w-3xl space-y-3">
      <SwitchField
        label="Worst case"
        description="Fifty calls, a 20,000-character log line, a 2,000-character word in an argument and the value, and a 32 KiB script."
        checked={worst}
        onCheckedChange={setWorst}
      />
      <RunView
        key={worst ? "worst" : "states"}
        teamId="gallery-team"
        run={run}
        canCancel={false}
        onChanged={() => {}}
        events={events}
        failed={null}
      />
    </div>
  );
}

/** A conversation as its stream would build it, in every state a turn can be in. */
function conversationOf(...events: SessionEvent[]) {
  return events.map((e, i) => ({ ...e, seq: i + 1 }) as SessionEnvelope).reduce(fold, empty);
}

const AT = (s: number) => new Date(Date.UTC(2026, 10, 13, 10, 0, s)).toISOString();
const ME = "user-me";

const finishedTalk = conversationOf(
  {
    kind: "message",
    data: {
      at: AT(0),
      id: "m1",
      user_id: ME,
      parts: [
        { type: "text", text: "Why did last night's deploy fail?" },
        {
          type: "file",
          file: {
            id: "f1",
            filename: "deploy-2026-11-12.log",
            media_type: "text/plain",
            size: 48_210,
          },
        },
        {
          type: "file",
          file: {
            id: "f2",
            filename: "grafana-error-rate-during-the-rollout-window.png",
            media_type: "image/png",
            size: 312_004,
          },
        },
      ],
      state: "pending",
    },
  },
  { kind: "run_started", data: { at: AT(1), run_id: "r1", agent: "ops-lead" } },
  { kind: "message_consumed", data: { at: AT(1), run_id: "r1", message_ids: ["m1"] } },
  { kind: "step_started", data: { at: AT(2), run_id: "r1", step: 1 } },
  {
    kind: "reasoning_message_chunk",
    data: {
      at: AT(2),
      run_id: "r1",
      message_id: "r1:1:reasoning",
      delta: "The deploy log will say which stage failed; read it before guessing.",
    },
  },
  {
    kind: "tool_call_chunk",
    data: {
      at: AT(3),
      run_id: "r1",
      tool_call_id: "c1",
      name: "read_logs",
      arguments: '{"service":"deploy","since":"24h"}',
    },
  },
  {
    kind: "tool_call_result",
    data: {
      at: AT(4),
      run_id: "r1",
      tool_call_id: "c1",
      name: "read_logs",
      content: "migration 0042 timed out",
      duration_ms: 412,
    },
  },
  {
    kind: "run_started",
    data: { at: AT(5), run_id: "r2", agent: "db-reviewer", parent_run_id: "r1" },
  },
  {
    kind: "run_finished",
    data: {
      at: AT(9),
      run_id: "r2",
      status: "succeeded",
      output: "The migration locks the invoices table.",
    },
  },
  { kind: "step_started", data: { at: AT(10), run_id: "r1", step: 2 } },
  {
    kind: "run_finished",
    data: {
      at: AT(18),
      run_id: "r1",
      status: "succeeded",
      output:
        "The deploy failed because **migration 0042 timed out** after 30 seconds: it takes a lock on `invoices` that the nightly export already held.\n\nRun the migration outside the export's window, or split the backfill into batches.",
    },
  },
  {
    kind: "message",
    data: {
      at: AT(30),
      id: "m2",
      user_id: "user-ann",
      parts: [{ type: "text", text: "Can we move the export to 03:00?" }],
    },
  },
  { kind: "run_started", data: { at: AT(31), run_id: "r3", agent: "ops-lead" } },
  {
    kind: "run_finished",
    data: {
      at: AT(33),
      run_id: "r3",
      status: "failed",
      error: "the run exceeded its token budget of 20000",
    },
  },
);

const liveTalk = conversationOf(
  {
    kind: "message",
    data: {
      at: AT(0),
      id: "m1",
      user_id: ME,
      parts: [{ type: "text", text: "Is staging healthy?" }],
      state: "pending",
    },
  },
  { kind: "run_started", data: { at: AT(1), run_id: "r1", agent: "ops-lead" } },
  { kind: "message_consumed", data: { at: AT(1), run_id: "r1", message_ids: ["m1"] } },
  { kind: "step_started", data: { at: AT(2), run_id: "r1", step: 1 } },
  {
    kind: "reasoning_message_chunk",
    data: {
      at: AT(2),
      run_id: "r1",
      message_id: "r1:1:reasoning",
      delta: "Check the health endpoint, then the last deploy.",
    },
  },
  {
    kind: "tool_call_chunk",
    data: {
      at: AT(3),
      run_id: "r1",
      tool_call_id: "c1",
      name: "http_get",
      arguments: '{"url":"https://staging.example/health"}',
    },
  },
  {
    kind: "message",
    data: {
      at: AT(4),
      id: "m2",
      user_id: ME,
      parts: [{ type: "text", text: "Also check the queue depth." }],
      state: "pending",
    },
  },
  { kind: "step_started", data: { at: AT(5), run_id: "r1", step: 2 } },
  {
    kind: "text_message_chunk",
    data: {
      at: AT(6),
      run_id: "r1",
      message_id: "r1:2:text",
      delta: "Staging answers its health check in 80 ms, and the last deploy",
    },
  },
);

/** A file of a claimed size, for chips that never send it. */
function demoFile(name: string, type: string, size: number): File {
  const f = new File(["x"], name, { type });
  Object.defineProperty(f, "size", { value: size });
  return f;
}
const picture = new File(
  [
    Uint8Array.from(
      atob(
        "iVBORw0KGgoAAAANSUhEUgAAACAAAAAYCAIAAAAUMWhjAAAHNElEQVR4nAXBa8eDUAAA4H2flxkzZsyYMWPGjBkzJh1HOUrK0f1+FYlEIpFIJNL/fZ9nsQzlv1BehfI6lDehvA3lXSjvQ/kQysdQPoXyOZQvoXwN5Vso30P5EcrPUH6F8juUP6H8DeVfKBOhDEIZhjIdyiiU2VDmQlkIZRzKi2Wg/gXqKlDXgboJ1G2g7gJ1H6iHQD0G6ilQz4F6CdRroN4C9R6oj0B9BuorUN+B+gnUb6D+ApUIVBCoMFDpQEWBygYqF6hCoOJAXSw9488zVp6x9oyNZ2w9Y+cZe884eMbRM06ecfaMi2dcPePmGXfPeHjG0zNenvH2jI9nfD3j5xmEZwDPgJ5BewbyDNYzOM8QPAN7xmLpWH+OtXKstWNtHGvrWDvH2jvWwbGOjnVyrLNjXRzr6lg3x7o71sOxno71cqy3Y30c6+tYP8ciHAs4FnQs2rGQY7GOxTmW4FjYsRZL2/2z3ZXtrm13Y7tb293Z7t52D7Z7tN2T7Z5t92K7V9u92e7ddh+2+7Tdl+2+bfdju1/b/dkuYbvAdqHt0raLbJe1Xc52BdvFtrtYmv6f6a9Mf236G9Pfmv7O9PemfzD9o+mfTP9s+hfTv5r+zfTvpv8w/afpv0z/bfof0/+a/s/0CdMHpg9NnzZ9ZPqs6XOmL5g+Nv3FUo/+9GilR2s92ujRVo92erTXo4MeHfXopEdnPbro0VWPbnp016OHHj316KVHbz366NFXj356ROgR0COoR7QeIT1i9YjTI0GPsB4tllr8p8UrLV5r8UaLt1q80+K9Fh+0+KjFJy0+a/FFi69afNPiuxY/tPipxS8tfmvxR4u/WvzTYkKLgRZDLaa1GGkxq8WcFgtajLV4sVSSPyVZKclaSTZKslWSnZLsleSgJEclOSnJWUkuSnJVkpuS3JXkoSRPJXkpyVtJPkryVZKfkhBKApQEKgmtJEhJWCXhlERQEqwki6WU/knpSkrXUrqR0q2U7qR0L6UHKT1K6UlKz1J6kdKrlN6k9C6lDyl9SulLSt9S+pHSr5T+pJSQUiClUEppKUVSykopJ6WClGIpXSzF7E/MVmK2FrONmG3FbCdmezE7iNlRzE5idhazi5hdxewmZncxe4jZU8xeYvYWs4+YfcXsJ2aEmAExg2JGixkSM1bMODETxAyL2WKJ8z+cr3C+xvkG51uc73C+x/kB50ecn3B+xvkF51ec33B+x/kD50+cv3D+xvkH51+c/3BO4BzgHOKcxjnCOYtzDucCzjHOF0uh+BOKlVCshWIjFFuh2AnFXigOQnEUipNQnIXiIhRXobgJxV0oHkLxFIqXULyF4iMUX6H4CQUhFEAooFDQQoGEghUKTigEocBCsVjy5R9frvhyzZcbvtzy5Y4v93x54MsjX5748syXF7688uWNL+98+eDLJ1+++PLNlx++/PLljy8JvgR8CfmS5kvElyxfcnwp8CXmy8WSq/64asVVa67acNWWq3ZcteeqA1cduerEVWeuunDVlatuXHXnqgdXPbnqxVVvrvpw1ZerflxFcBXgKshVNFchrmK5iuMqgaswVy2WbP3H1iu2XrP1hq23bL1j6z1bH9j6yNYntj6z9YWtr2x9Y+s7Wz/Y+snWL7Z+s/WHrb9s/WNrgq0BW0O2ptkasTXL1hxbC2yN2XqxZJo/plkxzZppNkyzZZod0+yZ5sA0R6Y5Mc2ZaS5Mc2WaG9PcmebBNE+meTHNm2k+TPNlmh/TEEwDmAYyDc00iGlYpuGYRmAazDSLJWr/ULtC7Rq1G9RuUbtD7R61B9QeUXtC7Rm1F9ReUXtD7R21D9Q+UftC7Ru1H9R+UftDLYFagFqIWhq1CLUsajnUCqjFqF0s6e6P7lZ0t6a7Dd1t6W5Hd3u6O9Ddke5OdHemuwvdXenuRnd3unvQ3ZPuXnT3prsP3X3p7kd3BN0BuoN0R9MdojuW7ji6E+gO091iSfV/VL+i+jXVb6h+S/U7qt9T/YHqj1R/ovoz1V+o/kr1N6q/U/2D6p9U/6L6N9V/qP5L9T+qJ6geUD2keprqEdWzVM9RvUD1mOoXSzj8wWEFhzUcNnDYwmEHhz0cDnA4wuEEhzMcLnC4wuEGhzscHnB4wuEFhzccPnD4wuEHBwIOAA4QDjQcEBxYOHBwEOCA4bBYgvEPjCswrsG4AeMWjDsw7sF4AOMRjCcwnsF4AeMVjDcw3sH4AOMTjC8wvsH4AeMXjD8wEmAEYIRgpMGIwMiCkQOjAEYMxsWSnP7IaUVOa3LakNOWnHbktCenAzkdyelETmdyupDTlZxu5HQnpwc5PcnpRU5vcvqQ05ecfuREkBMgJ0hONDkhcmLJiSMngZwwOS2WxPxHzCtiXhPzhpi3xLwj5j0xH4j5SMwnYj4T84WYr8R8I+Y7MT+I+UnML2J+E/OHmL/E/CNmgpgBMUNipokZETNLzBwxC8SMifkfC8kDrodjvvMAAAAASUVORK5CYII=",
      ),
      (c) => c.charCodeAt(0),
    ),
  ],
  "error-rate.png",
  { type: "image/png" },
);

const backgroundTalk = conversationOf(
  {
    kind: "message",
    data: {
      at: AT(0),
      id: "b1",
      user_id: ME,
      parts: [{ type: "text", text: "Refund the duplicate charge on order 4411." }],
    },
  },
  { kind: "run_started", data: { at: AT(1), run_id: "rb", agent: "support-lead" } },
  { kind: "message_consumed", data: { at: AT(1), run_id: "rb", message_ids: ["b1"] } },
  { kind: "step_started", data: { at: AT(2), run_id: "rb", step: 1 } },
  {
    kind: "tool_call_chunk",
    data: {
      at: AT(2),
      run_id: "rb",
      tool_call_id: "c1",
      name: "delegate",
      arguments: '{"agent":"billing","background":true}',
    },
  },
  {
    kind: "other",
    name: "custom",
    data: {
      name: "delegated",
      value: { call_id: "c1", agent: "billing", run_id: "rbill", depth: 1, background: true },
    },
  },
  {
    kind: "run_started",
    data: { at: AT(3), run_id: "rbill", agent: "billing", parent_run_id: "rb" },
  },
  {
    kind: "tool_call_result",
    data: {
      at: AT(3),
      run_id: "rb",
      tool_call_id: "c1",
      name: "delegate",
      content: "billing is working on it in the background.",
      duration_ms: 38,
    },
  },
  { kind: "run_waiting", data: { at: AT(4), run_id: "rb", reason: "delegates", said: "" } },
  {
    kind: "message",
    data: {
      at: AT(9),
      id: "b2",
      user_id: ME,
      parts: [{ type: "text", text: "Also email me the receipt." }],
      state: "pending",
    },
  },
);

const people = {
  nameOf: (id: string) => (id === "user-ann" ? "ann@team.test" : null),
  accountOf: (id: string) => (id === "user-ann" ? "ann@team.test" : null),
  me: ME,
};

function ConversationDemo() {
  return (
    <div className="grid gap-8 lg:grid-cols-2">
      <State label="Finished: folded working, the answer, a handed run, a failure">
        <ConversationView
          conversation={finishedTalk}
          sessionId="s-demo"
          rows={[]}
          people={people}
          files={{ open: () => {}, load: async () => picture }}
        />
      </State>
      <State label="Waiting for its delegates: one in the background, a message read now">
        <ConversationView
          conversation={backgroundTalk}
          sessionId="s-demo"
          rows={[]}
          people={people}
        />
      </State>
      <State label="Live: thinking open, a tool running, text as it is written, a message waiting">
        <ConversationView conversation={liveTalk} sessionId="s-demo" rows={[]} people={people} />
        <div className="mt-4 border-t border-rule pt-3">
          <Composer
            teamId="t-demo"
            writes={{ kind: "reply", sessionId: "s-demo" }}
            label="Reply"
            placeholder="Write a reply…"
          />
        </div>
      </State>
      <State label="Files in the composer: a picture, a long name cut before its extension, refused, and going up">
        <ul className="flex flex-wrap gap-1.5">
          <AttachedChip file={picture} refused={false} sending={false} onRemove={() => {}} />
          <AttachedChip
            file={demoFile(
              "quarterly-revenue-by-region-final-v3-approved.xlsx.zip",
              "application/zip",
              4_404_019,
            )}
            refused={false}
            sending={false}
            onRemove={() => {}}
          />
          <AttachedChip
            file={demoFile("screen-recording.mov", "video/quicktime", 88_000_000)}
            refused
            sending={false}
            onRemove={() => {}}
          />
          <AttachedChip
            file={demoFile("report.pdf", "application/pdf", 1_258_291)}
            refused={false}
            sending
            progress={0.42}
            onRemove={() => {}}
          />
        </ul>
      </State>
    </div>
  );
}

type MemoryDemo = Pick<Improvement, "kind" | "memory" | "changes" | "speaker" | "conversation">;

const MEMORY_STATES: { label: string; item: MemoryDemo }[] = [
  {
    label: "a new team memory, in every prompt, said in a group conversation",
    item: {
      kind: "memory_new",
      changes: [
        {
          field: "text",
          type: "text",
          before: null,
          after: "Prod runs on GKE in europe-west1.",
        },
        { field: "always", type: "value", before: "off", after: "on" },
      ],
      memory: {
        text: "Prod runs on GKE in europe-west1.",
        scope: "team",
        always: true,
        valid_until: null,
      },
      speaker: { id: "u1", name: "Priya Raman" },
      conversation: {
        id: "s1",
        kind: "group",
        channel: "#release",
        readable: true,
      },
    },
  },
  {
    label: "an edit: the fact it replaces above the one it becomes, with a last day",
    item: {
      kind: "memory_edit",
      changes: [
        {
          field: "text",
          type: "text",
          before: "Deploys freeze on Fridays.",
          after: "Deploys freeze on Fridays until the audit ends.",
        },
        {
          field: "valid_until",
          type: "value",
          before: "none",
          after: "2026-12-31",
        },
      ],
      memory: {
        text: "Deploys freeze on Fridays until the audit ends.",
        scope: "team",
        always: false,
        valid_until: "2026-12-31",
      },
      speaker: { id: "u2", name: "Arun" },
      conversation: {
        id: "s2",
        kind: "thread",
        channel: "#ops",
        readable: true,
      },
    },
  },
  {
    label: "an edit that keeps the wording, and only puts it in every prompt",
    item: {
      kind: "memory_edit",
      changes: [{ field: "always", type: "value", before: "off", after: "on" }],
      memory: {
        text: "Releases ship on Tuesdays.",
        scope: "team",
        always: true,
        valid_until: null,
      },
      speaker: { id: "u3", name: "Meera" },
      conversation: {
        id: "s3",
        kind: "direct",
        channel: "dashboard",
        readable: true,
      },
    },
  },
  {
    label: "a drop",
    item: {
      kind: "memory_drop",
      changes: [
        {
          field: "text",
          type: "text",
          before: "The staging database is on port 5433.",
          after: null,
        },
      ],
      memory: {
        text: "The staging database is on port 5433.",
        scope: "agent",
        always: false,
        valid_until: null,
      },
      speaker: null,
      conversation: null,
    },
  },
  {
    label: "a group conversation's own memory, with no speaker",
    item: {
      kind: "memory_new",
      changes: [
        {
          field: "text",
          type: "text",
          before: null,
          after: "Invoices go out on the 1st of each month.",
        },
      ],
      memory: {
        text: "Invoices go out on the 1st of each month.",
        scope: "conversation",
        always: false,
        valid_until: null,
      },
      speaker: null,
      conversation: { id: "s4", kind: "group", channel: "#finance", readable: true },
    },
  },
];

/** A surface a run showed: quotes side by side, then a choice of one supplier. */
const QUOTES = {
  createSurface: {
    components: [
      { id: "root", component: "Column", children: ["t", "tab", "note", "pick"] },
      { id: "t", component: "Text", text: "Chair quotes, 40 chairs" },
      {
        id: "tab",
        component: "Table",
        columns: ["Supplier", "Total", "Delivery", "Warranty"],
        rows: [
          ["Northwind", "$11,960", "3 weeks", "5 years"],
          ["Fabrikam", "$10,400", "6 weeks", "2 years"],
          ["Contoso", "$12,880", "2 weeks", "10 years"],
        ],
      },
      {
        id: "note",
        component: "Text",
        text: "Prices include delivery and tax.",
        variant: "caption",
      },
      {
        id: "pick",
        component: "ChoicePicker",
        label: "Which supplier should I draft the order for?",
        options: [
          { label: "Northwind", value: "nw" },
          { label: "Fabrikam", value: "fb" },
          { label: "Contoso", value: "co" },
        ],
      },
    ],
  },
};

const EXTRAS = {
  createSurface: {
    components: [
      {
        id: "root",
        component: "ChoicePicker",
        label: "Which extras should the order include?",
        variant: "multipleSelection",
        options: [
          { label: "Armrests", value: "a" },
          { label: "Headrests", value: "h" },
          { label: "Assembly on site", value: "s" },
        ],
      },
    ],
  },
};

const DATE = {
  createSurface: {
    components: [{ id: "root", component: "TextField", label: "Which delivery date suits you?" }],
  },
};

const LONG_TABLE = {
  createSurface: {
    components: [
      {
        id: "root",
        component: "Table",
        columns: ["Run", "Agent", "Tokens"],
        rows: Array.from({ length: 14 }, (_, i) => [
          `#${101 + i}`,
          i % 2 ? "billing" : "triage",
          String(1200 + i * 37),
        ]),
      },
    ],
  },
};

const UNKNOWN = {
  createSurface: {
    components: [{ id: "root", component: "Slider", label: "Volume, from 0 to 10" }],
  },
};

const chart = (fields: Record<string, unknown>) => ({
  createSurface: { components: [{ id: "root", component: "Chart", ...fields }] },
});

const BARS = chart({
  kind: "bar",
  title: "Spend by agent, 1–14 December",
  unit: "US dollars",
  categories: ["Researcher", "Triage", "Digest", "Builder", "Watcher"],
  series: [{ name: "Spend", values: [1140, 412.3, 286, 96, 58] }],
});

const GROUPED = chart({
  kind: "bar",
  title: "Runs this week, by outcome",
  categories: ["Researcher", "Triage", "Digest"],
  series: [
    { name: "Succeeded", values: [42, 118, 14] },
    { name: "Failed", values: [3, 9, 0] },
  ],
});

const LINES = chart({
  kind: "line",
  title: "Tokens a day, by agent",
  categories: Array.from({ length: 14 }, (_, i) => `${i + 1} Dec`),
  series: [
    {
      name: "Researcher",
      values: [38, 42, 35, 61, 72, 68, 40, 44, 81, 90, 77, 52, 64, 70].map((v) => v * 1000),
    },
    {
      name: "Triage",
      values: [22, 25, 24, 27, 26, 30, 28, 24, 29, 31, 30, 27, 26, 28].map((v) => v * 1000),
    },
    {
      name: "Digest",
      values: [12, 11, 14, 12, 13, 11, 12, 15, 13, 12, 14, 13, 12, 11].map((v) => v * 1000),
    },
  ],
});

function SurfaceDemo() {
  const yours = (extra: Partial<Extract<Answering, { kind: "yours" }>> = {}): Answering => ({
    kind: "yours",
    choose: () => {},
    sending: null,
    error: null,
    restarts: null,
    ...extra,
  });
  const at = "2026-12-13T10:04:00Z";
  const draw = (
    spec: unknown,
    answering: Answering,
    settled: Parameters<typeof SurfaceView>[0]["settled"] = null,
    fieldOpen = true,
  ) => {
    const surface = parseSurface(spec);
    return surface ? (
      <SurfaceView
        surface={surface}
        agent="researcher"
        answering={answering}
        settled={settled}
        fieldOpen={fieldOpen}
      />
    ) : null;
  };
  return (
    <Grid>
      <State label="Open, yours">{draw(QUOTES, yours())}</State>
      <State label="Sending">{draw(QUOTES, yours({ sending: [1] }))}</State>
      <State label="Did not go">
        {draw(
          QUOTES,
          yours({
            error:
              "Your choice may not have been sent: the brain did not answer. Tap again; it is sent once.",
          }),
        )}
      </State>
      <State label="Sent">
        {draw(QUOTES, yours(), { values: ["fb"], by: "You", at, where: "" })}
      </State>
      <State label="Chosen elsewhere first">
        {draw(
          QUOTES,
          { kind: "elsewhere", said: "" },
          { values: ["nw"], by: "priya@acme.test", at, where: " in Slack" },
        )}
      </State>
      <State label="Run ended">{draw(QUOTES, yours({ restarts: "researcher" }))}</State>
      <State label="A channel's conversation">
        {draw(QUOTES, {
          kind: "elsewhere",
          said: "Waiting for an answer in Telegram. It can be answered only there.",
        })}
      </State>
      <State label="Another member's">
        {draw(QUOTES, {
          kind: "elsewhere",
          said: "Waiting for meera@acme.test. It can be answered only in their conversation.",
        })}
      </State>
      <State label="Choice of several">{draw(EXTRAS, yours())}</State>
      <State label="A field">{draw(DATE, yours())}</State>
      <State label="A long table">{draw(LONG_TABLE, yours())}</State>
      <State label="A part this dashboard does not know">{draw(UNKNOWN, yours())}</State>
      <State label="A bar chart">{draw(BARS, yours())}</State>
      <State label="Bars, two series">{draw(GROUPED, yours())}</State>
      <State label="A line chart">{draw(LINES, yours())}</State>
    </Grid>
  );
}

const APP_WORDS = "Nine window desks are free on floor 3 on Thursday: 3A to 3G, 3J and 3L.";
const APP_DOMAINS = ["https://api.floorplan.test", "https://cdn.floorplan.test"];

/** A tool's own screen in each state it is drawn in; the app's page itself is a stand-in. */
/** A question drawn anew, its answers held for a moment until it has been read. */
function AskedAgainDemo() {
  const [n, setN] = useState(0);
  return (
    <div className="space-y-2">
      <AppConsent
        key={n}
        name="plan_desks"
        server="floorplan"
        tool="release_desk"
        args={{ desk: "3G" }}
        onAnswer={() => {}}
      />
      <Button variant="outline" size="sm" onClick={() => setN((x) => x + 1)}>
        Ask again
      </Button>
    </div>
  );
}

/** The link an app asks to open, in its dialog. */
function OpenLinkDemo() {
  const [link, setLink] = useState<string | null>(null);
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => setLink("https://floorplan.example.com/floors/3?date=2026-12-18")}
      >
        Show the link question
      </Button>
      <OpenLink link={link} name="plan_desks" server="floorplan" onAnswer={() => setLink(null)} />
    </>
  );
}

function AppDemo() {
  return (
    <Grid>
      <State label="Opening">
        <AppFigure name="plan_desks" server="floorplan" domains={APP_DOMAINS}>
          <AppOpening name="plan_desks" height={180} />
        </AppFigure>
      </State>
      <State label="Someone else's conversation">
        <AppFigure
          name="plan_desks"
          server="floorplan"
          domains={APP_DOMAINS}
          onFullscreen={() => {}}
          footer={appReaderText(
            {
              known: true,
              held: "dashboard",
              place: "",
              mine: false,
              owner: "asha@acme.test",
            },
            "run:write",
          )}
        >
          <div className="grid h-28 grid-cols-6 content-start gap-1.5 p-4">
            {["3A", "3B", "3C", "3D", "3E", "3F"].map((d) => (
              <span key={d} className="grid h-8 place-items-center rounded bg-muted text-xs">
                {d}
              </span>
            ))}
          </div>
        </AppFigure>
      </State>
      <State label="Apps are off for its server">
        <AppFigure name="plan_desks" server="floorplan" domains={[]}>
          <AppWords words={APP_WORDS}>{appOffText("floorplan")}</AppWords>
        </AppFigure>
      </State>
      <State label="Did not open">
        <AppFigure name="plan_desks" server="floorplan" domains={[]}>
          <AppFailed reason={notOpenedText("plan_desks")} words={APP_WORDS} onRetry={() => {}} />
        </AppFigure>
      </State>
      <State label="Asks before a first call">
        <AppConsent
          name="plan_desks"
          server="floorplan"
          tool="reserve_desks"
          args={{
            desks: ["3A", "3B", "3C", "3D", "3E", "3F"],
            date: "2026-12-18",
            note: "Window side, near the kitchen",
          }}
          onAnswer={() => {}}
        />
      </State>
      <State label="Its person's own, held in another chat">
        <AppFigure
          name="plan_desks"
          server="floorplan"
          domains={APP_DOMAINS}
          onFullscreen={() => {}}
          footer={appReaderText(
            { known: true, held: "channel", place: "Slack", mine: false, owner: null },
            "run:write",
          )}
        >
          <AppWords words={APP_WORDS}>The frame is drawn here.</AppWords>
        </AppFigure>
      </State>
      <State label="Asks before sending as you">
        <AppSay
          name="plan_desks"
          text={"Reserve 3A to 3F for Thursday, and tell the team.\nI'll release 3G."}
          onAnswer={() => {}}
        />
      </State>
      <State label="Its person, without run:write">
        <AppFigure
          name="plan_desks"
          server="floorplan"
          domains={APP_DOMAINS}
          onFullscreen={() => {}}
          footer={appReaderText(
            { known: true, held: "dashboard", place: "", mine: true, owner: null },
            "run:write",
          )}
        >
          <AppWords words={APP_WORDS}>The frame is drawn here.</AppWords>
        </AppFigure>
      </State>
      <State label="Apps address is the dashboard's own">
        <AppFigure name="plan_desks" server="floorplan" domains={[]}>
          <AppWords words={APP_WORDS}>{AT_HOME_TEXT}</AppWords>
        </AppFigure>
      </State>
      <State label="Full screen (drawn in this box)">
        {/* A transform makes this box hold the figure's fixed position. */}
        <div className="relative h-64 overflow-hidden rounded-lg [transform:translateZ(0)]">
          <AppFigure
            name="plan_desks"
            server="floorplan"
            domains={APP_DOMAINS}
            fullscreen
            onFullscreen={() => {}}
          >
            <div className="grid flex-1 grid-cols-6 content-start gap-1.5 p-4">
              {["3A", "3B", "3C", "3D", "3E", "3F"].map((d) => (
                <span key={d} className="grid h-8 place-items-center rounded bg-muted text-xs">
                  {d}
                </span>
              ))}
            </div>
          </AppFigure>
        </div>
      </State>
      <State label="A long call, its box scrolling">
        <AppConsent
          name="plan_desks"
          server="floorplan"
          tool="reserve_desks"
          args={{
            desks: ["3A", "3B", "3C", "3D", "3E", "3F", "3G", "3J", "3L"],
            date: "2026-12-18",
            attendees_with_a_long_field_name: ["asha@acme.test", "ravi@acme.test"],
            note: "Window side, near the kitchen.\u202Eexe.txt",
            recurrence: { every: "week", until: "2027-03-31" },
          }}
          onAnswer={() => {}}
        />
      </State>
      <State label="Paced, and a tool refused">
        <div className="space-y-2">
          <AppPaced tool="plan_desks" calls={2} onStop={() => {}} />
          <AppRefused
            name="plan_desks"
            tools={["release_desk"]}
            tooLarge={["import_floor"]}
            onAskAgain={() => {}}
          />
        </div>
      </State>
      <State label="Where its chat cannot be found">
        <AppFigure
          name="plan_desks"
          server="floorplan"
          domains={APP_DOMAINS}
          onFullscreen={() => {}}
          footer={appReaderText(
            { known: true, held: "unknown", place: "", mine: false, owner: null },
            "run:write",
          )}
        >
          <AppWords words={APP_WORDS}>The frame is drawn here.</AppWords>
        </AppFigure>
      </State>
      <State label="A question in full screen (drawn in this box)">
        <div className="relative h-[28rem] overflow-hidden rounded-lg [transform:translateZ(0)]">
          <AppFigure
            name="plan_desks"
            server="floorplan"
            domains={APP_DOMAINS}
            fullscreen
            onFullscreen={() => {}}
            tray={
              <AppConsent
                name="plan_desks"
                server="floorplan"
                tool="reserve_desks"
                args={{
                  desks: ["3A", "3B"],
                  date: "2026-12-18",
                  note: "Window side, near the kitchen. ".repeat(40),
                }}
                pinned
                onAnswer={() => {}}
              />
            }
          >
            <div className="grid flex-1 grid-cols-6 content-start gap-1.5 p-4">
              {["3A", "3B", "3C", "3D", "3E", "3F"].map((d) => (
                <span key={d} className="grid h-8 place-items-center rounded bg-muted text-xs">
                  {d}
                </span>
              ))}
            </div>
          </AppFigure>
        </div>
      </State>
      <State label="Asked again: held until read">
        <AskedAgainDemo />
      </State>
      <State label="Asks before opening a link">
        <OpenLinkDemo />
      </State>
      <State label="Words with something hidden in them">
        <AppSay
          name="plan_desks"
          text={"Reserve 3A\u200B\u{E0049}\u{E0047}\u{E004E} for Thursday ❤\u{FE0F}\nمی\u200Cخواهم"}
          onAnswer={() => {}}
        />
      </State>
      <State label="What it called">
        <AppCalls
          calls={[
            { tool: "reserve_desks", by: "u1", status: "done", at: "2026-12-17T11:07:00Z", seq: 1 },
            {
              tool: "release_desk",
              by: "u1",
              status: "failed",
              at: "2026-12-17T11:09:00Z",
              seq: 2,
            },
          ]}
        />
      </State>
    </Grid>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="space-y-3 border-t border-border pt-6">
      <h2 id={id} className="text-sm font-semibold">
        {title}
      </h2>
      {children}
    </section>
  );
}

/** One labelled state, so a screenshot says which is which. */
function State({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <p className="text-xs text-muted-foreground">{label}</p>
      {children}
    </div>
  );
}

function Grid({ children }: { children: ReactNode }) {
  return <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">{children}</div>;
}

const AGENTS = [
  { name: "ops-lead", pattern: "react", runs: 1_204, tokens: 3_733_120 },
  { name: "log-reader", pattern: "react", runs: 86, tokens: 412_880 },
  { name: "runbook-writer", pattern: "plan", runs: 9, tokens: 61_002 },
];

function TableDemo() {
  const [opened, setOpened] = useState<string | null>(null);
  return (
    <div className="space-y-2">
      <Table>
        <TableHeader>
          <tr>
            <TableHead>Agent</TableHead>
            <TableHead>Pattern</TableHead>
            <TableHead numeric>Runs</TableHead>
            <TableHead numeric>Tokens</TableHead>
            <TableHead>
              <span className="sr-only">Actions</span>
            </TableHead>
          </tr>
        </TableHeader>
        <TableBody>
          {AGENTS.map((a) => (
            <TableRow key={a.name} onOpen={() => setOpened(a.name)}>
              <TableCell className="font-medium">{a.name}</TableCell>
              <TableCell label="Pattern">
                <Tag>{a.pattern}</Tag>
              </TableCell>
              <TableCell label="Runs" numeric>
                {a.runs.toLocaleString("en-US")}
              </TableCell>
              <TableCell label="Tokens" numeric>
                {a.tokens.toLocaleString("en-US")}
              </TableCell>
              <TableCell>
                <RowActions>
                  <Button variant="ghost" size="sm">
                    Edit
                  </Button>
                </RowActions>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <p className="text-xs text-muted-foreground" role="status">
        {opened
          ? `Opened ${opened}`
          : "Click a row, or Tab to the table and use the arrows and Enter."}
      </p>
    </div>
  );
}

function SheetDemo() {
  return (
    <Sheet>
      <SheetTrigger asChild>
        <Button variant="outline" size="sm">
          Open the sheet
        </Button>
      </SheetTrigger>
      <SheetContent>
        <SheetHeader>
          <SheetTitle>Edit log-reader</SheetTitle>
          <SheetDescription>Changes apply to the next run.</SheetDescription>
        </SheetHeader>
        <Field label="Model" htmlFor="g-sheet-model" hint="As the model gateway names it.">
          <Input id="g-sheet-model" defaultValue="gemini-3.8-flash" />
        </Field>
        <SwitchField label="Web" description="Search the web and fetch pages." defaultChecked />
        <SheetFooter>
          <Button>Save</Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}

function DialogDemo() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>
        Open the dialog
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Delete platform?</DialogTitle>
            <DialogDescription>{LONG}</DialogDescription>
          </DialogHeader>
          <Field label="Type the team's name to confirm" htmlFor="gallery-confirm">
            <Input id="gallery-confirm" placeholder="platform" />
          </Field>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button variant="destructive" disabled>
              Delete platform
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

export default function Gallery() {
  const { theme, toggle } = useTheme();

  return (
    <div className="mx-auto max-w-6xl space-y-6 px-4 py-6 sm:px-6">
      <PageHeader
        title="States gallery"
        description="Every shared component in every state, from fixtures. Dev builds only."
        actions={
          <Button variant="outline" size="sm" onClick={toggle}>
            {theme === "dark" ? "Light" : "Dark"}
          </Button>
        }
      />

      <Section title="Buttons">
        <div className="space-y-3">
          {VARIANTS.map((variant) => (
            <div key={variant} className="flex flex-wrap items-center gap-2">
              <Button variant={variant}>{variant}</Button>
              <Button variant={variant} disabled>
                {variant}
              </Button>
              <Button variant={variant} loading>
                {variant}
              </Button>
            </div>
          ))}
          <div className="flex flex-wrap items-center gap-2">
            {SIZES.map((size) => (
              <Button key={size} size={size} variant="outline">
                size {size}
              </Button>
            ))}
          </div>
        </div>
      </Section>

      <Section title="Fields">
        <Grid>
          <State label="empty">
            <Field label="Name" htmlFor="g-empty" hint="Lowercase, as people will type it.">
              <Input id="g-empty" placeholder="platform" />
            </Field>
          </State>
          <State label="filled">
            <Field label="Name" htmlFor="g-filled">
              <Input id="g-filled" defaultValue="platform-observability-oncall" />
            </Field>
          </State>
          <State label="invalid">
            <Field
              label="Name"
              htmlFor="g-invalid"
              hint="Lowercase, as people will type it."
              error="A team with that name already exists. Pick another name."
            >
              <Input id="g-invalid" defaultValue="platform" />
            </Field>
          </State>
          <State label="with a limit">
            <Field label="Description" htmlFor="g-limit" limit="58 of 280">
              <Input
                id="g-limit"
                defaultValue="Reads stack traces and log excerpts, names the cause."
              />
            </Field>
          </State>
          <State label="disabled">
            <Field label="Name" htmlFor="g-disabled">
              <Input id="g-disabled" defaultValue="platform" disabled />
            </Field>
          </State>
          <State label="text area, long">
            <Field label="Instructions" htmlFor="g-area">
              <TextArea id="g-area" defaultValue={LONG} />
            </Field>
          </State>
        </Grid>
      </Section>

      <Section title="Page header">
        <State label="title only">
          <PageHeader title="Agents" />
        </State>
        <State label="description and actions">
          <PageHeader
            title="Agents"
            description={LONG}
            actions={<Button size="sm">Define agent</Button>}
          />
        </State>
      </Section>

      <Section title="Entry page">
        <Grid>
          <State label="one thing to press">
            <EntryWords title="Link this Mac to platform?" why="Dana's MacBook Air">
              <div className="flex gap-2">
                <Button className="flex-1">Link this Mac</Button>
                <Button variant="outline">Cancel</Button>
              </div>
            </EntryWords>
          </State>
          <State label="nothing to press, and long">
            <EntryWords title="None of your teams has turned the app on yet" why={LONG} />
          </State>
          <State label="its read failed">
            <EntryWords title="Link this Mac" why="Dana's MacBook Air">
              <ErrorState
                what="your teams"
                error={new Error("The brain took too long to answer.")}
                onRetry={() => {}}
              />
            </EntryWords>
          </State>
        </Grid>
      </Section>

      <Section title="Block states">
        <Grid>
          <State label="body only">
            <EmptyState
              title="No sessions yet"
              body="A conversation appears here once a channel delivers a message."
            />
          </State>
          <State label="with action and hint">
            <EmptyState
              title="No agents"
              body={LONG}
              action={<Button size="sm">Define agent</Button>}
              hint="Only members with agent:write can define one."
            />
          </State>
          <State label="failed to load">
            <ErrorState
              what="the agents"
              error={new Error("The brain took too long to answer.")}
              onRetry={() => {}}
            />
          </State>
          <State label="failed, retrying">
            <ErrorState what="the agents" error={null} onRetry={() => {}} retrying />
          </State>
          <State label="forbidden">
            <ForbiddenState what="this team's sessions" permission="session:read" />
          </State>
        </Grid>
      </Section>

      <Section title="Load more">
        <State label="more to load">
          <LoadMore hasMore loading={false} onClick={() => {}} loadedLabel="50 loaded" />
        </State>
        <State label="loading">
          <LoadMore hasMore loading onClick={() => {}} loadedLabel="50 loaded" />
        </State>
        <State label="end">
          <LoadMore hasMore={false} loading={false} onClick={() => {}} loadedLabel="128 loaded" />
        </State>
      </Section>

      <Section title="Marks">
        <div className="flex flex-wrap items-center gap-4 text-sm">
          {(["active", "idle", "closed", "paused"] as const).map((tone) => (
            <span key={tone} className="inline-flex items-center gap-1.5">
              <StatusDot tone={tone} /> {tone}
            </span>
          ))}
          <Tag>github</Tag>
          <Tag>streamable-http</Tag>
          <Mono>6f1b8f4e-6d2a-4d1e-9a1e-2b8f4e6d2a4d</Mono>
          <Avatar name="alice@example.com" />
          <Avatar name="Platform On-call" />
          <FilterChip label="Everyone" on onClick={() => {}} />
          <FilterChip label="From a channel" on={false} onClick={() => {}} />
          <ChannelChip id="c1" name="Acme Slack" provider="slack" />
          <ChannelChip id="c2" name="Support line" provider="whatsapp" />
          <ChannelChip id="c2" name="Support line" provider="whatsapp">
            <Mono className="truncate">919800000001</Mono>
          </ChannelChip>
        </div>
      </Section>

      <Section title="Search and rename">
        <div className="flex flex-wrap items-start gap-4">
          <DebouncedSearch
            value=""
            onCommit={() => {}}
            label="Search people by name or email"
            placeholder="Search by name or email"
            maxBytes={MAX_QUERY_BYTES}
          />
          <RenameChannel
            teamId="t1"
            channel={{ id: "c1", name: "Acme Slack" }}
            onChanged={() => {}}
          />
        </div>
      </Section>

      <Section title="Status">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-4">
            {(
              [
                [new Date().toISOString(), 4],
                ["2026-10-01T00:00:00Z", 0],
                [null, 0],
              ] as const
            ).map(([last, n]) => (
              <span key={String(last)} className="inline-flex items-center gap-2">
                <PlatformIcon provider="slack" />
                <ChannelStateWord
                  channel={{
                    id: "c",
                    team_id: "t",
                    provider: "slack",
                    name: "Acme Slack",
                    takes_reply_url: false,
                    last_message_at: last,
                    sessions_24h: n,
                  }}
                  readsAll
                />
              </span>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-4">
            {RUN_STATES.map((s) => (
              <StatusPill key={s} status={s} />
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {RUN_STATES.map((s) => (
              <StatusPill key={s} status={s} pill />
            ))}
            <LiveBadge />
          </div>
          <div className="flex flex-wrap items-center gap-4">
            {["open", "idle", "closed", "pending", "archived"].map((s) => (
              <StatusPill key={s} status={s} />
            ))}
            <span className="inline-flex items-center gap-2 text-sm">
              Approvals <Count n="5" />
            </span>
            <span className="inline-flex items-center gap-2 text-sm">
              Approvals <Count n="50+" />
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-4">
            {[
              "active",
              "paused",
              "proposed",
              "needs its secret",
              "done",
              "missed",
              "skipped",
              "changed",
              "unchanged",
            ].map((s) => (
              <StatusPill key={s} status={s} />
            ))}
            <StatusPill status="needs your yes" pill />
            <StatusPill status="needs an agent" pill />
          </div>
        </div>
      </Section>

      <Section title="Facts">
        <Grid>
          <State label="a run's facts">
            <KeyValues>
              <KeyValue label="Model">gemini-3.8-flash</KeyValue>
              <KeyValue label="Tokens">2,722</KeyValue>
              <KeyValue label="Run">
                <CopyId value="6f1b8f4e-6d2a-4d1e-9a1e-2b8f4e6d2a4d" label="run id" />
              </KeyValue>
              <KeyValue label="Started">
                <Time iso={MINUTES_AGO} />
              </KeyValue>
            </KeyValues>
          </State>
          <State label="a long value">
            <KeyValues>
              <KeyValue label="Description">{LONG}</KeyValue>
            </KeyValues>
          </State>
        </Grid>
      </Section>

      <Section title="Code">
        <Grid>
          <State label="short">
            <CodeBlock code="make check db=openarity_test" label="the command" />
          </State>
          <State label="JSON, folded past a dozen lines">
            <JsonView value={JSON_SAMPLE} label="the request" />
          </State>
          <State label="does not parse">
            <JsonView value="{ truncated" label="output" />
          </State>
        </Grid>
      </Section>

      <Section title="Switches">
        <Grid>
          <State label="on">
            <SwitchField label="Web" description="Search the web and fetch pages." defaultChecked />
          </State>
          <State label="off">
            <SwitchField label="Graph" description="Read and write the team's graph." />
          </State>
          <State label="disabled">
            <SwitchField label="Delegate" description="Hand work to other agents." disabled />
          </State>
          <State label="checkboxes">
            <div className="flex items-center gap-4 text-sm">
              <span className="flex items-center gap-2">
                <Checkbox id="g-cb-web_search" defaultChecked />
                <label htmlFor="g-cb-web_search">web_search</label>
              </span>
              <span className="flex items-center gap-2">
                <Checkbox id="g-cb-web_fetch" />
                <label htmlFor="g-cb-web_fetch">web_fetch</label>
              </span>
              <span className="flex items-center gap-2 opacity-50">
                <Checkbox id="g-cb-graph" disabled />
                <label htmlFor="g-cb-graph">graph</label>
              </span>
            </div>
          </State>
        </Grid>
      </Section>

      <Section title="Table">
        <TableDemo />
      </Section>

      <Section title="Sheet">
        <SheetDemo />
      </Section>

      <Section title="Read-only note">
        <ReadOnlyNote permission="agent:write" what="agents" />
      </Section>

      <Section title="Loading">
        <Grid>
          <State label="skeleton rows">
            <div className="space-y-2">
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-4 w-1/2" />
              <Skeleton className="h-4 w-2/3" />
            </div>
          </State>
        </Grid>
      </Section>

      <Section title="Markdown">
        <div className="max-w-2xl rounded-md border border-border bg-card p-4">
          <Markdown>{MARKDOWN}</Markdown>
        </div>
      </Section>

      <Section title="Dialog">
        <DialogDemo />
      </Section>

      <Section title="Run">
        <RunDemo />
      </Section>

      <Section title="Run with work in the background">
        <BackgroundRunDemo />
      </Section>

      <Section title="Run on a person's computer">
        <ComputerRunDemo />
      </Section>

      <Section title="Runs waiting on delegates">
        <BackgroundRunsDemo />
      </Section>

      <Section title="Started by a schedule or watcher">
        <Grid>
          {(["schedule", "watcher"] as const).flatMap((kind) =>
            [true, false].map((opens) => (
              <State
                key={`${kind}-${opens}`}
                label={`${kind}, ${opens ? "" : "not "}the reader's to open`}
              >
                <StartedByView
                  trigger={{ kind, id: "gallery", name: "Morning receivables digest" }}
                  opens={opens}
                />
              </State>
            )),
          )}
          <State label="a long name">
            <StartedByView trigger={{ kind: "schedule", id: "gallery", name: LONG }} opens />
          </State>
        </Grid>
        <Grid>
          <State label="answers in a chat">
            <KeyValues>
              <TriggerAnswers
                item={{ target: { kind: "chat", label: "platform-ops" }, session_id: "gallery" }}
                inChat
              />
            </KeyValues>
          </State>
          <State label="in a chat, with earlier runs left behind">
            <KeyValues>
              <TriggerAnswers
                item={{
                  target: { kind: "chat", label: "platform-ops" },
                  session_id: "gallery",
                  earlier_session_id: "gallery-own",
                }}
                inChat
              />
            </KeyValues>
          </State>
          <State label="in its own conversation">
            <KeyValues>
              <TriggerAnswers
                item={{ target: { kind: "own" }, session_id: "gallery" }}
                inChat={false}
              />
            </KeyValues>
          </State>
        </Grid>
      </Section>

      <Section title="Script">
        <ScriptDemo />
      </Section>

      <Section title="Conversation">
        <ConversationDemo />
      </Section>

      <Section title="Hand-overs">
        <HandoversDemo />
      </Section>

      <Section title="Surface">
        <SurfaceDemo />
      </Section>

      <Section title="App">
        <AppDemo />
      </Section>

      <Section title="Memory proposals">
        <Grid>
          {MEMORY_STATES.map((s) => (
            <State key={s.label} label={s.label}>
              <div className="rounded-lg bg-card px-4 py-3">
                <MemoryProposal item={s.item} />
              </div>
            </State>
          ))}
        </Grid>
      </Section>

      <Section title="Schedules">
        <Grid>
          <State label="an agent's ask, waiting for a yes">
            <AskStrip
              says="to change its objective, when it runs"
              since={new Date(Date.now() - 12 * 60_000).toISOString()}
              canConfirm
              pending={false}
              onConfirm={() => {}}
            />
          </State>
          <State label="an ask, for a reader who cannot confirm">
            <AskStrip
              says="to delete it"
              since={new Date(Date.now() - 50 * 60_000).toISOString()}
              canConfirm={false}
              pending={false}
              onConfirm={() => {}}
            />
          </State>
          <State label="a webhook's secret, shown once">
            <SecretReveal
              url="https://brain.example/hooks/watchers/Zk3n9QpLr2vX8yTq1mWbHa"
              secret="oawh_EXAMPLEsecretNotReal0123456789abcdefghijklm"
              onDone={() => {}}
            />
          </State>
        </Grid>
      </Section>
    </div>
  );
}
