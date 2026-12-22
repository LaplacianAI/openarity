import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";

import type { Run } from "@/api/types";
import { AgentPath } from "@/components/handovers/agent-path";
import { absoluteTime } from "@/lib/format";

/** On a run's page: who handed it over, its place in the chain, and the budget they share. */
export function ChainFacts({ run }: { run: Run }) {
  const c = run.chain;
  if (!c) return null;
  const from = run.handed_over_by;
  return (
    <dl
      data-chain-facts
      className="grid grid-cols-1 gap-x-4 text-sm sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-1"
    >
      {from ? (
        <Fact label="Handed over by">
          {from.run_id ? (
            <Link
              to="/ui/sessions/$sessionId"
              params={{ sessionId: run.session_id }}
              search={{ tab: "runs", run: from.run_id }}
              className="rounded text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
            >
              {from.agent}
            </Link>
          ) : (
            from.agent
          )}
        </Fact>
      ) : null}
      <Fact label="Chain">
        <AgentPath path={c.path} /> ·{" "}
        {c.hop > 0 ? `hand-over ${c.hop} of ${c.max_handovers}` : "it began here"}
        {c.stopped_at ? (
          <>
            {" "}
            · stopped <time dateTime={c.stopped_at}>{absoluteTime(c.stopped_at)}</time>
          </>
        ) : null}
      </Fact>
      <Fact label="Chain budget">
        <span className="tabular-nums">
          {c.spent.toLocaleString("en-US")} of {c.budget.toLocaleString("en-US")} tokens
        </span>
        , shared by its runs
      </Fact>
    </dl>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words max-sm:mb-2">{children}</dd>
    </>
  );
}
