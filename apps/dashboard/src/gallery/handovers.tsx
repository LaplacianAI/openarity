/** Hand-overs in every state: the chain's line, each mark, a stopped chain, and a run in one. */
import { useRef } from "react";
import type { Handover, Run, SessionChain, SessionEnvelope, SessionEvent } from "@/api/types";
import { ConversationView } from "@/components/conversation-view";
import { ChainLines } from "@/components/handovers/chain-lines";
import { RunView } from "@/components/run-detail";
import { empty, fold } from "@/lib/session-stream";

const AT = (s: number) => new Date(Date.UTC(2026, 10, 13, 10, 0, s)).toISOString();
const TEAM = "gallery-team";
const SESSION = "s-demo";
const people = {
  nameOf: (id: string) => (id === "user-ann" ? "ann@team.test" : null),
  accountOf: (id: string) => (id === "user-ann" ? "ann@team.test" : null),
  me: "user-me",
};

const handover = (id: string, extra: Partial<Handover> = {}): Handover => ({
  id,
  from_run_id: "ho-scout",
  from_agent: "scout",
  to_agent: "ledger",
  hop: 1,
  state: "started",
  reason: null,
  run_id: "ho-ledger",
  run_status: "running",
  ...extra,
});

const chain = (extra: Partial<SessionChain> = {}): SessionChain => ({
  id: "ho-chain",
  max_handovers: 5,
  path: ["scout", "ledger"],
  spent: 38_200,
  budget: 1_000_000,
  at_work: true,
  stoppable: true,
  run_id: "ho-ledger",
  stopped_at: null,
  stopped_by: null,
  called_off: 0,
  handovers: [handover("h1")],
  ...extra,
});

const none = { run_id: null, run_status: null };
/** One hand-over in each state, and the mentions, as the post's event names them. */
const EVERY: { to: string; is: Handover | string | null }[] = [
  { to: "ledger", is: handover("h1") },
  { to: "biller", is: handover("h2", { state: "pending", ...none }) },
  { to: "archivist", is: handover("h3", { run_id: "x3", run_status: "succeeded" }) },
  { to: "courier", is: handover("h4", { run_id: "x4", run_status: "failed" }) },
  { to: "planner", is: handover("h5", { state: "steered", run_id: "x5" }) },
  {
    to: "auditor",
    is: handover("h6", { state: "refused", reason: "the chain's budget is spent", ...none }),
  },
  { to: "translator", is: "it has no bot in this chat" },
  { to: "reviewer", is: null },
];

function talk(...events: SessionEvent[]) {
  return events.map((e, i) => ({ ...e, seq: i + 1 }) as SessionEnvelope).reduce(fold, empty);
}

const asked: SessionEvent = {
  kind: "message",
  data: {
    at: AT(0),
    id: "hm1",
    user_id: "user-ann",
    parts: [{ type: "text", text: "@scout find the unpaid invoices from November" }],
  },
};
const scout: SessionEvent[] = [
  asked,
  { kind: "run_started", data: { at: AT(1), run_id: "ho-scout", agent: "scout" } },
  { kind: "message_consumed", data: { at: AT(1), run_id: "ho-scout", message_ids: ["hm1"] } },
  { kind: "step_started", data: { at: AT(2), run_id: "ho-scout", step: 1 } },
  {
    kind: "said",
    data: {
      at: AT(3),
      run_id: "ho-scout",
      tool_call_id: "hc1",
      agent: "scout",
      text: "Found 4, 18,400 € in all, the oldest 41 days overdue. @ledger please send each a reminder.",
    },
  },
];
const handed = (names: Record<string, unknown>[]): SessionEvent => ({
  kind: "other",
  name: "custom",
  data: { run_id: "ho-scout", name: "handed", value: { tool_call_id: "hc1", handed: names } },
});
const over = (to: string, id: string) => ({ to, state: "pending", handover_id: id });
const scoutEnds: SessionEvent = {
  kind: "run_finished",
  data: {
    at: AT(73),
    run_id: "ho-scout",
    status: "succeeded",
    output: "Ledger is sending the reminders and will report here.",
  },
};
const ledgerBegins: SessionEvent = {
  kind: "run_started",
  data: { at: AT(74), run_id: "ho-ledger", agent: "ledger" },
};

const working = talk(...scout, handed([over("ledger", "h1")]), scoutEnds, ledgerBegins);
const everyMark = talk(
  ...scout,
  handed(
    EVERY.map(({ to, is }) =>
      is !== null && typeof is === "object"
        ? over(to, is.id)
        : is === null
          ? over(to, "past-the-chains-read")
          : { to, state: "mentioned", reason: is },
    ),
  ),
  scoutEnds,
);
/** People and a bot called on by name: told, told with what may keep an answer away, and not told. */
const peopleCalled = talk(
  asked,
  { kind: "run_started", data: { at: AT(1), run_id: "ho-scout", agent: "scout" } },
  { kind: "message_consumed", data: { at: AT(1), run_id: "ho-scout", message_ids: ["hm1"] } },
  { kind: "step_started", data: { at: AT(2), run_id: "ho-scout", step: 1 } },
  {
    kind: "said",
    data: {
      at: AT(3),
      run_id: "ho-scout",
      tool_call_id: "hc1",
      agent: "scout",
      text: "Found 4, 18,400 € in all. @Raj, is it all right to send reminders today?",
    },
  },
  handed([
    { to: "Raj", state: "notified", person: true },
    {
      to: "Tom",
      state: "notified",
      person: true,
      reason:
        "an admin must let them in first, and scout hears only a reply to it, its @mention or its word",
    },
    {
      to: "Sam",
      state: "mentioned",
      person: true,
      reason: 'two people here are called "Sam", so neither was told',
    },
    {
      to: "Priya",
      state: "mentioned",
      person: true,
      reason:
        "they are not known to be in this chat, so they may not be notified, and scout hears only a reply to it, its @mention or its word",
    },
    { to: "Omar", state: "mentioned", person: true, reason: "they are not in this chat" },
    {
      to: "Auditor",
      state: "notified",
      person: true,
      reason: "a bot's answer is not read yet",
    },
  ]),
  {
    kind: "run_finished",
    data: {
      at: AT(73),
      run_id: "ho-scout",
      status: "succeeded",
      output: "The reminders are ready, and go out once one of them agrees.",
    },
  },
);
const stoppedTalk = talk(...scout, handed([over("ledger", "h1")]), scoutEnds, ledgerBegins, {
  kind: "run_finished",
  data: { at: AT(130), run_id: "ho-ledger", status: "cancelled", output: "Sent 2 of 4 reminders." },
});
const everyChain = chain({
  handovers: EVERY.flatMap((e) => (e.is !== null && typeof e.is === "object" ? [e.is] : [])),
});
const stoppedChain = chain({
  at_work: false,
  stoppable: false,
  stopped_at: AT(125),
  stopped_by: "user-ann",
  called_off: 1,
  handovers: [
    handover("h1", { run_status: "cancelled" }),
    handover("h2", { state: "refused", reason: "the chain was stopped", ...none }),
  ],
});

const LONG = "quarterly-revenue-reconciliation-and-reporting-agent";
const LINES: { label: string; chain: SessionChain; canStop: boolean }[] = [
  { label: "At work", chain: chain(), canStop: true },
  { label: "At work, to someone who may not run things", chain: chain(), canStop: false },
  { label: "Stopping", chain: chain({ stopped_at: AT(125), stoppable: false }), canStop: true },
  { label: "A run could not be asked", chain: chain({ stopped_at: AT(125) }), canStop: true },
  {
    label: "Twenty hand-overs, a long path, a budget nearly spent",
    chain: chain({
      max_handovers: 20,
      path: ["scout", LONG, "ledger", "scout", LONG, "courier", "ledger", "scout"],
      spent: 1_960_000,
      budget: 2_000_000,
      handovers: Array.from({ length: 7 }, (_, i) => handover(`l${i}`, { hop: i + 1 })),
    }),
    canStop: true,
  },
];

const run: Run = {
  id: "ho-ledger",
  session_id: SESSION,
  agent: "ledger",
  status: "succeeded",
  input: "Send each customer with an unpaid November invoice a reminder.",
  output: "All 4 reminders are sent.",
  error: null,
  input_tokens: 6_210,
  output_tokens: 200,
  created_at: AT(74),
  started_at: AT(74),
  finished_at: AT(98),
  parent_run_id: null,
  depth: 0,
  hub: false,
  chain: {
    id: "ho-chain",
    hop: 1,
    max_handovers: 5,
    path: ["scout", "ledger", "scout"],
    spent: 38_200,
    budget: 1_000_000,
  },
  handed_over_by: { run_id: "ho-scout", agent: "scout" },
};
const runEvents = [
  { kind: "step", data: { step: 1 } },
  { kind: "tool_call", data: { id: "k1", name: "invoices.remind", arguments: '{"count":4}' } },
  {
    kind: "tool_result",
    data: { id: "k1", name: "invoices.remind", output: "ok", duration_ms: 812 },
  },
  { kind: "tool_call", data: { id: "k2", name: "reply", arguments: '{"text":"@scout all sent"}' } },
  { kind: "handed", data: { tool_call_id: "k2", handed: [over("scout", "h9")] } },
  { kind: "tool_result", data: { id: "k2", name: "reply", output: "Sent.", duration_ms: 204 } },
  { kind: "usage", data: { input_tokens: 6_210, output_tokens: 200 } },
  { kind: "finished", data: { status: "succeeded" } },
  { kind: "end", data: { status: "succeeded" } },
].map((e, i) => ({ ...e, seq: i + 1 }));
const back = chain({ handovers: [handover("h9", { run_id: "x9", run_status: "succeeded" })] });

function State({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0 space-y-1.5">
      <p className="text-xs text-muted-foreground">{label}</p>
      {children}
    </div>
  );
}

export function HandoversDemo() {
  const home = useRef<HTMLDivElement>(null);
  return (
    <div ref={home} className="grid gap-8 lg:grid-cols-2">
      <div className="min-w-0 space-y-6">
        {LINES.map((l) => (
          <State key={l.label} label={l.label}>
            <ChainLines
              teamId={TEAM}
              sessionId={SESSION}
              read={{ chains: [l.chain], error: null, retry: () => {}, retrying: false }}
              canStop={l.canStop}
              home={home}
            />
          </State>
        ))}
        <State label="They could not be read">
          <ChainLines
            teamId={TEAM}
            sessionId={SESSION}
            read={{
              chains: [],
              error: new Error("the store is away"),
              retry: () => {},
              retrying: false,
            }}
            canStop
            home={home}
          />
        </State>
      </div>
      <State label="Every mark under one reply">
        <ConversationView
          conversation={everyMark}
          sessionId={SESSION}
          rows={[]}
          people={people}
          chains={[everyChain]}
        />
      </State>
      <State label="People called on">
        <ConversationView
          conversation={peopleCalled}
          sessionId={SESSION}
          rows={[]}
          people={people}
          chains={[]}
        />
      </State>
      <State label="A chain at work">
        <ConversationView
          conversation={working}
          sessionId={SESSION}
          rows={[]}
          people={people}
          chains={[chain()]}
        />
      </State>
      <State label="A chain stopped">
        <ConversationView
          conversation={stoppedTalk}
          sessionId={SESSION}
          rows={[]}
          people={people}
          chains={[stoppedChain]}
        />
      </State>
      <State label="A handed-over run, which handed back">
        <RunView
          teamId={TEAM}
          run={run}
          canCancel={false}
          onChanged={() => {}}
          events={runEvents}
          failed={null}
          chains={[back]}
        />
      </State>
    </div>
  );
}
