/**
 * What a schedule's page and a watcher's page both do: who may do what, as
 * the brain decides it, and the writes they share, each refreshing what it
 * changed and saying so.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { markScheduledNewsSeen } from "@/api";
import { useTeamMembers } from "@/api/members";
import { usePermissions } from "@/api/permissions";
import {
  MANAGE_SCHEDULES,
  type TriggerKind,
  triggerKeys,
  useScheduledNews,
  WRITE_SCHEDULES,
} from "@/api/scheduled";
import { useWhoami } from "@/api/session";
import { sessionMeta } from "@/api/session-meta";
import type { Schedule, Watcher } from "@/api/types";
import { answersInChat, isOrphaned } from "@/lib/schedules";

type Item = Schedule | Watcher;

export type TriggerRights = {
  /** Until the reader's permissions have arrived. */
  pending: boolean;
  /** The reader made it; null until who they are has arrived. */
  mine: boolean | null;
  /** Who the reader is could not be read, so what is its maker's is not offered. */
  unknown: boolean;
  /** Pause, resume and delete: anyone with schedule:write who may see it. */
  write: boolean;
  /**
   * Confirm, run or look now, change what it does, make a secret: its maker
   * alone, as its runs are theirs. A manager reading another's has write only.
   */
  drive: boolean;
  /** Take over one whose maker is gone or may no longer run it: schedule:manage, as the brain asks. */
  takeOver: boolean;
  /** Its maker left the team since it paused, which its own reason does not say. Asked only for a manager. */
  makerLeft: boolean;
};

export function useTriggerRights(teamId: string, item: Item | undefined): TriggerRights {
  const perms = usePermissions(teamId);
  const me = useWhoami();
  const write = !perms.isPending && perms.can(WRITE_SCHEDULES);
  const mine = me.id === null || item === undefined ? null : item.created_by === me.id;
  const manage = !perms.isPending && perms.can(MANAGE_SCHEDULES);
  const paused = item !== undefined && item.status === "paused";
  const { read } = useTeamMembers(teamId, { when: manage && paused && mine === false });
  // Not while there are more members than were read: the maker may be one of them.
  const makerLeft =
    manage &&
    paused &&
    mine === false &&
    read.data !== undefined &&
    !read.data.next_cursor &&
    !read.data.items.some((m) => m.user_id === item.created_by);
  return {
    pending: perms.isPending,
    mine,
    unknown: me.failed && me.id === null,
    write,
    drive: write && mine === true,
    takeOver: manage && item !== undefined && (isOrphaned(item) || makerLeft),
    makerLeft,
  };
}

/** Which one's news: exactly one of the two, as the brain takes it. */
export type Whose = { schedule_id: string } | { watcher_id: string };

/** Marks what one did as seen, and reads the news again. */
export function useMarkSeen(teamId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (whose: Whose) => markScheduledNewsSeen(teamId, whose),
    onSuccess: () => void qc.invalidateQueries({ queryKey: triggerKeys.news(teamId) }),
  });
}

export function whoseOf(kind: TriggerKind, id: string): Whose {
  return kind === "schedule" ? { schedule_id: id } : { watcher_id: id };
}

/**
 * Its page shows each fire or look that failed or was skipped, so showing
 * them marks them seen: `listed` is when each one on the page was. Not while
 * one of its news is not on the page, nor while an answer is among them: seen
 * is marked for all of one's news at once, and an answer is read in its
 * conversation, not here. Nor when the news goes on past what was read, where
 * one may be. Decided on news read since the page opened, never on what
 * another screen left: an answer may have come since. One that comes between
 * that read and the mark is still marked; only the brain could tell.
 */
export function useSeenHere(teamId: string, kind: TriggerKind, id: string, listed: string[]) {
  const news = useScheduledNews(teamId, 60_000, false, 0);
  const fresh = news.isFetchedAfterMount && !news.isFetching && news.isSuccess;
  const its =
    news.data?.items.filter((i) => (kind === "schedule" ? i.schedule_id : i.watcher_id) === id) ??
    [];
  const on = new Set(listed.map((at) => Date.parse(at)));
  const shown =
    fresh &&
    !news.data?.more &&
    its.every((i) => i.outcome !== "answered" && on.has(Date.parse(i.fired_at)));
  // What to mark, by when each was: the same ones are marked once, new ones again.
  const those = shown ? its.map((i) => i.fired_at).join() : "";
  const marked = useRef("");
  const mark = useMarkSeen(teamId).mutate;
  useEffect(() => {
    if (those === "" || those === marked.current) return;
    marked.current = those;
    mark(whoseOf(kind, id));
  }, [those, kind, id, mark]);
}

/**
 * Whether its runs are in a chat's conversation rather than its own. The
 * conversation itself says so: a channel's top level is a chat on some
 * platforms, and a chat that was closed is one no longer. Until it is read,
 * or where the reader may not read it, by where it answers.
 */
export function useInChat(teamId: string, item: Item): boolean {
  const held = useQuery({
    ...sessionMeta(teamId, item.session_id),
    enabled: item.target.kind !== "own",
    staleTime: 60_000,
  }).data;
  return held ? !held.schedule_id && !held.watcher_id : answersInChat(item.target);
}

type Status = "active" | "paused";

/** Pause and resume send the status alone. */
type StatusBody = { status: Status };

/** What a patch said it did, for its toast. */
const DID: Record<Status | "edited", string> = {
  active: "Resumed",
  paused: "Paused",
  edited: "Saved",
};

/**
 * Whether a patch came from the form, which says why it was refused: Pause
 * and Resume send the status alone, and one given its first agent sends both.
 */
function isEdit(body: object): boolean {
  return Object.keys(body).some((k) => k !== "status");
}

/** One write a page offers: whether it is on its way, and what starts it. */
export type Act = { pending: boolean; run: () => void };

/** The writes every schedule's and watcher's page shares. */
export type TriggerActs = {
  resume: Act;
  pause: Act;
  takeOver: Act;
  remove: Act & { problem: string | null };
};

export function useTriggerActions<T extends Item, U extends { status?: Status }>({
  kind,
  teamId,
  item,
  api,
  rights,
  onEdited,
}: {
  kind: TriggerKind;
  teamId: string;
  item: T;
  api: {
    update: (teamId: string, id: string, body: U | StatusBody) => Promise<T>;
    confirm: (teamId: string, id: string) => Promise<T>;
    takeOver: (teamId: string, id: string) => Promise<T>;
    remove: (teamId: string, id: string) => Promise<unknown>;
  };
  /** What the reader may do: Take over's toast promises a resume only to one who may make it. */
  rights: TriggerRights;
  /** An edit was saved: the page leaves its form. */
  onEdited: () => void;
}) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  // Why the edit was not saved, said under the form.
  const [problem, setProblem] = useState<string | null>(null);

  // A watcher's secret is kept out of the query cache: an answer carrying one is stored without it.
  const saved = (next: T, said: string) => {
    const { secret: _once, ...kept } = next as T & { secret?: string };
    qc.setQueryData(triggerKeys.one(kind, teamId, item.id), kept);
    void qc.invalidateQueries({ queryKey: triggerKeys.lists(kind, teamId) });
    void qc.invalidateQueries({ queryKey: triggerKeys.news(teamId) });
    toast.success(said);
  };
  const fail = (err: Error) => toast.error(err.message);

  // Patch, confirm and take over answer with the item, and a watcher's may
  // carry its secret, so each is gcTime 0: no answer stays in the mutation
  // cache once the page goes. Delete answers with nothing to keep.
  const patch = useMutation({
    mutationFn: (body: U | StatusBody) => api.update(teamId, item.id, body),
    gcTime: 0,
    onSuccess: (next, body) => {
      if (isEdit(body)) {
        onEdited();
        setProblem(null);
      }
      saved(next, `${DID[body.status ?? "edited"]} ${next.name}`);
    },
    onError: (err: Error, body) => (isEdit(body) ? setProblem(err.message) : fail(err)),
  });
  const confirm = useMutation({
    mutationFn: () => api.confirm(teamId, item.id),
    gcTime: 0,
    onSuccess: (next) => saved(next, `Confirmed ${next.name}`),
    onError: fail,
  });
  const takeOver = useMutation({
    mutationFn: () => api.takeOver(teamId, item.id),
    gcTime: 0,
    onSuccess: (next) =>
      saved(
        next,
        rights.write
          ? `${next.name} is yours; it stays paused until you ${next.agent_id ? "resume it" : "choose its agent"}`
          : `${next.name} is yours; it stays paused, and resuming it needs ${WRITE_SCHEDULES}`,
      ),
    onError: fail,
  });
  const remove = useMutation({
    mutationFn: () => api.remove(teamId, item.id),
    onSuccess: async () => {
      void qc.invalidateQueries({ queryKey: triggerKeys.lists(kind, teamId) });
      toast.success(`Deleted ${item.name}`);
      await navigate(
        kind === "schedule"
          ? { to: "/ui/schedules" }
          : { to: "/ui/schedules", search: { view: "watchers" } },
      );
    },
  });

  // What the shared actions run; a page adds only what is its own.
  const acts: TriggerActs = {
    resume: { pending: patch.isPending, run: () => patch.mutate({ status: "active" }) },
    pause: { pending: patch.isPending, run: () => patch.mutate({ status: "paused" }) },
    takeOver: { pending: takeOver.isPending, run: () => takeOver.mutate() },
    remove: {
      pending: remove.isPending,
      run: () => remove.mutate(),
      problem: remove.error?.message ?? null,
    },
  };

  return { saved, fail, problem, setProblem, patch, confirm, takeOver, acts };
}
