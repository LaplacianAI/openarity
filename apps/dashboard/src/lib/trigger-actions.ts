/**
 * What a schedule's page and a watcher's page both do: who may do what, as
 * the brain decides it, and the writes they share, each refreshing what it
 * changed and saying so.
 */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";

import { usePermissions } from "@/api/permissions";
import { MANAGE_SCHEDULES, type TriggerKind, triggerKeys, WRITE_SCHEDULES } from "@/api/scheduled";
import { useMe } from "@/api/session";
import type { Schedule, Watcher } from "@/api/types";
import { isOrphaned } from "@/lib/schedules";

type Item = Schedule | Watcher;

export type TriggerRights = {
  /** Until the reader's permissions have arrived. */
  pending: boolean;
  /** The reader made it; null until who they are has arrived. */
  mine: boolean | null;
  /** Pause, resume and delete: anyone with schedule:write who may see it. */
  write: boolean;
  /**
   * Confirm, run or look now, change what it does, make a secret: its maker
   * alone, as its runs are theirs. A manager reading another's has write only.
   */
  drive: boolean;
  /** Take over one whose maker is gone or may no longer run it. */
  takeOver: boolean;
};

export function useTriggerRights(teamId: string, item: Item | undefined): TriggerRights {
  const perms = usePermissions(teamId);
  const me = useMe();
  const write = !perms.isPending && perms.can(WRITE_SCHEDULES);
  const mine = me === null || item === undefined ? null : item.created_by === me;
  return {
    pending: perms.isPending,
    mine,
    write,
    drive: write && mine === true,
    takeOver: write && perms.can(MANAGE_SCHEDULES) && item !== undefined && isOrphaned(item),
  };
}

type Status = "active" | "paused";

export function useTriggerActions<T extends Item, U extends { status?: Status }>({
  kind,
  teamId,
  item,
  api,
  onEdited,
}: {
  kind: TriggerKind;
  teamId: string;
  item: T;
  api: {
    update: (teamId: string, id: string, body: U) => Promise<T>;
    confirm: (teamId: string, id: string) => Promise<T>;
    takeOver: (teamId: string, id: string) => Promise<T>;
    remove: (teamId: string, id: string) => Promise<unknown>;
  };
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

  const patch = useMutation({
    mutationFn: (body: U) => api.update(teamId, item.id, body),
    onSuccess: (next, body) => {
      if (!body.status) {
        onEdited();
        setProblem(null);
      }
      saved(
        next,
        body.status === "paused"
          ? `Paused ${next.name}`
          : body.status === "active"
            ? `Resumed ${next.name}`
            : `Saved ${next.name}`,
      );
    },
    onError: (err: Error, body) => (body.status ? fail(err) : setProblem(err.message)),
  });
  const confirm = useMutation({
    mutationFn: () => api.confirm(teamId, item.id),
    onSuccess: (next) => saved(next, `Confirmed ${next.name}`),
    onError: fail,
  });
  const takeOver = useMutation({
    mutationFn: () => api.takeOver(teamId, item.id),
    // A webhook's answer carries its new secret: dropped once the page goes.
    gcTime: 0,
    onSuccess: (next) => saved(next, `${next.name} is yours; it stays paused until you resume it`),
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

  return { saved, fail, problem, setProblem, patch, confirm, takeOver, remove };
}
