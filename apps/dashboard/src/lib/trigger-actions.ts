/**
 * What a schedule's page and a watcher's page both do: who may do what, as
 * the brain decides it, and the writes they share, each refreshing what it
 * changed and saying so.
 */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { markScheduledNewsSeen } from "@/api";
import { usePermissions } from "@/api/permissions";
import {
  MANAGE_SCHEDULES,
  type TriggerKind,
  triggerKeys,
  useScheduledNews,
  WRITE_SCHEDULES,
} from "@/api/scheduled";
import { useWhoami } from "@/api/session";
import type { Schedule, Watcher } from "@/api/types";
import { isOrphaned } from "@/lib/schedules";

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
};

export function useTriggerRights(teamId: string, item: Item | undefined): TriggerRights {
  const perms = usePermissions(teamId);
  const me = useWhoami();
  const write = !perms.isPending && perms.can(WRITE_SCHEDULES);
  const mine = me.id === null || item === undefined ? null : item.created_by === me.id;
  return {
    pending: perms.isPending,
    mine,
    unknown: me.failed && me.id === null,
    write,
    drive: write && mine === true,
    takeOver:
      !perms.isPending && perms.can(MANAGE_SCHEDULES) && item !== undefined && isOrphaned(item),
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

/**
 * Its page shows each fire or look that failed or was skipped, so opening it
 * marks them seen. Not while an answer is among them: seen is marked for all
 * of one's news at once, and an answer is read in its conversation, not here.
 * Nor when the news goes on past what was read, where one may be.
 */
export function useSeenHere(teamId: string, whose: Whose) {
  const news = useScheduledNews(teamId).data;
  const key = "schedule_id" in whose ? "schedule_id" : "watcher_id";
  const id = "schedule_id" in whose ? whose.schedule_id : whose.watcher_id;
  const its = news?.items.filter((i) => i[key] === id) ?? [];
  const shown = its.length > 0 && !news?.more && its.every((i) => i.outcome !== "answered");
  const mark = useMarkSeen(teamId).mutate;
  useEffect(() => {
    if (shown) mark(key === "schedule_id" ? { schedule_id: id } : { watcher_id: id });
  }, [shown, key, id, mark]);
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
      if (!body.status) {
        onEdited();
        setProblem(null);
      }
      saved(next, `${DID[body.status ?? "edited"]} ${next.name}`);
    },
    onError: (err: Error, body) => (body.status ? fail(err) : setProblem(err.message)),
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
          ? `${next.name} is yours; it stays paused until you resume it`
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
