/**
 * Where a schedule or watcher answers: one searchable list over its own
 * conversation, the chats the person talked in, channels, and their direct
 * messages. An agent answers through its own bot, so the list is of where the
 * chosen one can.
 */
import { skipToken, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Check, ChevronDown, Hash, Lock, MessageSquare, Search, User } from "lucide-react";
import { Popover } from "radix-ui";
import { type KeyboardEvent, useEffect, useId, useRef, useState } from "react";

import { listScheduleTargets } from "@/api";
import { nextCursorOf } from "@/api/client";
import { triggerKeys } from "@/api/scheduled";
import type { SchedulePlace, ScheduleTargetPick } from "@/api/types";
import type { AgentPick } from "@/lib/schedule-draft";
import { placeReason } from "@/lib/schedules";
import { SEARCH_PAUSE_MS, useSettled } from "@/lib/settle";
import { cn } from "@/lib/utils";

const GROUPS: { kind: SchedulePlace["kind"]; label: string }[] = [
  { kind: "chat", label: "Chats you talked in" },
  { kind: "channel", label: "Channels" },
  { kind: "direct", label: "Your direct messages" },
];

const OWN: SchedulePlace = {
  kind: "chat",
  label: "Its own conversation",
  detail: "On the dashboard, where you can read every run",
  channel: { id: "", name: "", provider: "" },
  available: true,
  target: { kind: "own" },
};

function placeKey(t: ScheduleTargetPick): string {
  return [t.kind, t.session_id ?? "", t.channel_id ?? "", t.ref ?? ""].join(":");
}

function PlaceIcon({ p, dim }: { p: SchedulePlace; dim: boolean }) {
  const Icon =
    p.target.kind === "own"
      ? MessageSquare
      : p.kind === "direct"
        ? User
        : p.kind === "channel"
          ? p.detail.startsWith("Private")
            ? Lock
            : Hash
          : MessageSquare;
  return (
    <Icon
      aria-hidden
      className={cn("size-4 shrink-0 text-muted-foreground", dim && "opacity-60")}
    />
  );
}

/**
 * Why a place picked before is not one `agent` can answer in, or null while
 * it is, or is not known not to be: the brain says so again when it is saved.
 */
function usePlaceLost(
  teamId: string,
  agent: AgentPick,
  value: ScheduleTargetPick | null,
  label: string,
): string | null {
  const asked = agent !== null && value !== null;
  const found = useQuery({
    queryKey: triggerKeys.place(teamId, agent?.id ?? null, value ? placeKey(value) : ""),
    queryFn: asked
      ? ({ signal }) =>
          listScheduleTargets(
            teamId,
            {
              q: label,
              agentId: agent.id,
              ...(value.kind !== "own" ? { kind: value.kind } : {}),
            },
            null,
            signal,
          )
      : skipToken,
    staleTime: 60_000,
  });
  if (!asked || !found.data) return null;
  const here = found.data.items.find((p) => placeKey(p.target) === placeKey(value));
  const unread = found.data.problems.some((p) => p.channel_id === value.channel_id);
  if (here ? here.available : found.data.next_cursor || unread) return null;
  // The place is no longer shown once it is let go, so it is named here.
  const why = here
    ? `It no longer answers in ${label}. ${placeReason(here, agent.name)}`
    : `${agent.name} cannot answer in ${label}`;
  return `${why}. It answers in its own conversation until you choose another place.`;
}

/**
 * Where it answers: one searchable list over its own conversation, the chats
 * the person talked in, channels, and their direct messages. A place they
 * cannot use is shown with why, never left out; there is no box for an id.
 * Choosing another agent after the place keeps it where that agent can answer
 * there, and otherwise goes back to its own conversation, saying so.
 */
export function PlacePicker({
  teamId,
  agent,
  value,
  label,
  onChange,
}: {
  teamId: string;
  /** Who answers there. The place waits for one: where it can answer depends on it. */
  agent: AgentPick;
  value: ScheduleTargetPick | null;
  label: string;
  onChange: (pick: ScheduleTargetPick | null, label: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [q] = useSettled(typed, SEARCH_PAUSE_MS);
  const [active, setActive] = useState(0);
  const listId = useId();
  const labelId = useId();
  const input = useRef<HTMLInputElement>(null);

  const agentId = agent?.id ?? null;
  // Who the place was picked for: that it can answer there is known.
  const [pickedFor, setPickedFor] = useState(agentId);
  const lost = usePlaceLost(teamId, agentId === pickedFor ? null : agent, value, label);
  const [note, setNote] = useState<{ of: string | null; text: string } | null>(null);
  useEffect(() => {
    if (lost === null) return;
    setNote({ of: agentId, text: lost });
    onChange(null, "");
  }, [lost, agentId, onChange]);

  const places = useInfiniteQuery({
    queryKey: triggerKeys.places(teamId, agentId, q),
    queryFn: ({ pageParam, signal }) =>
      listScheduleTargets(teamId, { q, agentId: agentId ?? "" }, pageParam, signal),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    enabled: open && agentId !== null,
    staleTime: 60_000,
  });
  const found = places.data?.pages.flatMap((p) => p.items) ?? [];
  const problems = places.data?.pages[0]?.problems ?? [];
  const showOwn = !q.trim() || "its own conversation".includes(q.trim().toLowerCase());
  const rows = [
    ...(showOwn ? [OWN] : []),
    ...GROUPS.flatMap((g) => found.filter((p) => p.kind === g.kind)),
  ];
  const pickable = rows.map((p, i) => (p.available ? i : -1)).filter((i) => i >= 0);
  const indexed = rows.map((p, i) => ({ p, i }));
  const sections = [
    { key: "own", label: "", rows: indexed.filter(({ p }) => p.target.kind === "own") },
    ...GROUPS.map((g) => ({
      key: g.kind,
      label: g.label,
      rows: indexed.filter(({ p }) => p.target.kind !== "own" && p.kind === g.kind),
    })),
  ].filter((sec) => sec.rows.length > 0);
  const current = value ? placeKey(value) : placeKey(OWN.target);

  const pick = (p: SchedulePlace) => {
    if (!p.available) return;
    setNote(null);
    setPickedFor(agentId);
    onChange(p.target.kind === "own" ? null : p.target, p.target.kind === "own" ? "" : p.label);
    setOpen(false);
  };
  const move = (by: number) => {
    if (pickable.length === 0) return;
    const at = pickable.indexOf(active);
    const next = pickable[(at + by + pickable.length) % pickable.length] ?? 0;
    setActive(next);
    document.getElementById(`${listId}-${next}`)?.scrollIntoView?.({ block: "nearest" });
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      move(1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      move(-1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const p = rows[active];
      if (p) pick(p);
    }
  };

  return (
    <div className="space-y-1.5">
      <span id={labelId} className="text-sm font-medium">
        Where it answers
      </span>
      <Popover.Root
        open={open}
        onOpenChange={(o) => {
          setOpen(o);
          if (o) {
            setTyped("");
            setActive(0);
          }
        }}
      >
        <Popover.Trigger asChild>
          <button
            type="button"
            disabled={agent === null}
            aria-labelledby={`${labelId} ${labelId}-value`}
            aria-describedby={`${labelId}-says`}
            className="flex h-9 w-full max-w-md items-center gap-2 rounded-md border border-input bg-transparent px-3 text-left text-sm outline-none transition-[transform] duration-(--dur-press) ease-out focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 active:scale-[0.99] disabled:cursor-not-allowed disabled:opacity-50 disabled:active:scale-100 motion-reduce:active:scale-100"
          >
            <span id={`${labelId}-value`} className="min-w-0 flex-1 truncate">
              {value ? label || "A place you picked" : "Its own conversation"}
            </span>
            <ChevronDown aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          </button>
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            align="start"
            sideOffset={4}
            onOpenAutoFocus={(e) => {
              e.preventDefault();
              input.current?.focus();
            }}
            className="z-50 w-(--radix-popover-trigger-width) min-w-72 origin-(--radix-popover-content-transform-origin) rounded-lg bg-popover text-popover-foreground shadow-lg ring-1 ring-sheet-edge outline-none duration-(--dur-pop) ease-out data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-96 data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-96"
          >
            <div className="relative border-b border-rule">
              <Search
                aria-hidden
                className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
              />
              <input
                ref={input}
                role="combobox"
                aria-label="Search places"
                aria-expanded="true"
                aria-controls={listId}
                aria-activedescendant={rows[active] ? `${listId}-${active}` : undefined}
                value={typed}
                onChange={(e) => {
                  setTyped(e.target.value);
                  setActive(0);
                }}
                onKeyDown={onKey}
                placeholder="Search chats and channels"
                className="h-10 w-full bg-transparent pr-3 pl-9 text-sm outline-none placeholder:text-muted-foreground"
              />
            </div>
            <div
              id={listId}
              role="listbox"
              aria-label="Places"
              className="relative max-h-80 overflow-y-auto p-1"
            >
              {sections.map((sec) => (
                // biome-ignore lint/a11y/useSemanticElements: a listbox holds options in groups; a fieldset is not one
                <div
                  key={sec.key}
                  role="group"
                  aria-labelledby={sec.label ? `${listId}-${sec.key}` : undefined}
                  aria-label={sec.label ? undefined : "Its own conversation"}
                >
                  {sec.label ? (
                    <div
                      id={`${listId}-${sec.key}`}
                      className="px-2 pt-2 pb-1 text-xs text-muted-foreground"
                    >
                      {sec.label}
                    </div>
                  ) : null}
                  {sec.rows.map(({ p, i }) => {
                    const why = placeReason(p, agent?.name ?? "");
                    const selected = placeKey(p.target) === current;
                    return (
                      // biome-ignore lint/a11y/useKeyWithClickEvents: the search field takes the keys, pointing at this option with aria-activedescendant
                      <div
                        key={placeKey(p.target)}
                        id={`${listId}-${i}`}
                        role="option"
                        tabIndex={-1}
                        aria-selected={selected}
                        aria-disabled={!p.available || undefined}
                        onMouseDown={(e) => e.preventDefault()}
                        onMouseMove={() => p.available && setActive(i)}
                        onClick={() => pick(p)}
                        className={cn(
                          "flex cursor-default items-start gap-2 rounded-md px-2 py-1.5 text-sm",
                          i === active && p.available && "bg-accent-wash",
                        )}
                      >
                        {/* Dimmed but for why, which is there to be read. */}
                        <PlaceIcon p={p} dim={!p.available} />
                        <span className="min-w-0 flex-1">
                          <span className={cn("block truncate", !p.available && "opacity-60")}>
                            {p.label}
                          </span>
                          <span
                            className={cn(
                              "block text-xs text-muted-foreground",
                              // Why it cannot be picked says what to do last.
                              why ? "text-pretty" : "truncate",
                            )}
                          >
                            {why ?? [p.channel.name, p.detail].filter(Boolean).join(" · ")}
                          </span>
                        </span>
                        {selected ? (
                          <Check aria-hidden className="mt-0.5 size-4 shrink-0 text-primary" />
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              ))}
            </div>
            <div className="px-1 pb-1">
              {places.isPending ? (
                <p className="px-2 py-2 text-xs text-muted-foreground" role="status">
                  Looking…
                </p>
              ) : places.isError ? (
                <p className="px-2 py-2 text-xs text-destructive" role="alert">
                  {places.error.message}
                </p>
              ) : rows.length === 0 ? (
                <p className="px-2 py-2 text-xs text-muted-foreground" role="status">
                  Nothing matches “{q}”.
                </p>
              ) : null}
              {places.hasNextPage ? (
                <button
                  type="button"
                  onClick={() => places.fetchNextPage()}
                  className="w-full rounded-md px-2 py-1.5 text-left text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                >
                  {places.isFetchingNextPage ? "Loading…" : "Show more"}
                </button>
              ) : null}
            </div>
            {problems.length > 0 ? (
              <div className="space-y-1 border-t border-rule px-3 py-2 text-xs text-muted-foreground">
                {problems.map((p) => (
                  <p key={p.channel_id}>
                    {p.provider}: {p.message}
                  </p>
                ))}
              </div>
            ) : null}
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
      <div className="text-xs">
        {/* Here before there is anything in it: a screen reader says what
            changes in a region it knows, not one that appears with its words. */}
        <div role="status">
          {note && note.of === agentId ? (
            <p className="pb-1.5 text-pretty text-foreground">{note.text}</p>
          ) : null}
        </div>
        <p id={`${labelId}-says`} className="text-muted-foreground">
          {agent
            ? `Its own conversation is on the dashboard. In a chat or channel, ${agent.name}'s bot posts the answer.`
            : "Choose the agent first: it can answer only where it has a bot, or on the dashboard."}
        </p>
      </div>
    </div>
  );
}
