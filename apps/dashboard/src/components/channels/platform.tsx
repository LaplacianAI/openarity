/** A channel's platform as an icon, and how it is doing as an icon and a word. */
import {
  CircleCheck,
  CircleDashed,
  Clock,
  Hash,
  LayoutDashboard,
  type LucideIcon,
  MessageCircle,
  Send,
  Webhook,
} from "lucide-react";

import type { ListedChannel } from "@/api/types";
import { channelState, DASHBOARD, SLACK, TELEGRAM, WHATSAPP } from "@/lib/channels";
import { cn } from "@/lib/utils";

const ICONS: Record<string, LucideIcon> = {
  [SLACK]: Hash,
  [TELEGRAM]: Send,
  [WHATSAPP]: MessageCircle,
  [DASHBOARD]: LayoutDashboard,
};

/** The platform's icon on a Stone tile; decoration, as its name is always beside it. */
export function PlatformIcon({ provider, className }: { provider: string; className?: string }) {
  const Icon = ICONS[provider] ?? Webhook;
  return (
    <span
      aria-hidden
      className={cn(
        "flex size-7 shrink-0 items-center justify-center rounded-lg bg-card",
        className,
      )}
    >
      <Icon className="size-4" />
    </span>
  );
}

/**
 * Receiving, quiet or not used yet, worked out from the last message: an
 * icon and a word in the status colour, never colour alone. The brain counts
 * only the conversations the reader may open, so only someone who reads
 * every one is told a channel is quiet; anyone else is told nothing here.
 */
export function ChannelStateWord({
  channel,
  readsAll,
}: {
  channel: ListedChannel;
  /** session:read_all: whether what the brain counted is every conversation. */
  readsAll: boolean;
}) {
  if (!readsAll) return null;
  const state = channelState(channel);
  if (state === "receiving") {
    return (
      <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-succeeded">
        <CircleCheck aria-hidden className="size-3.5" />
        Receiving
      </span>
    );
  }
  if (state === "quiet") {
    return (
      <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-waiting">
        <Clock aria-hidden className="size-3.5" />
        Quiet for a day
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-muted-foreground">
      <CircleDashed aria-hidden className="size-3.5" />
      No messages yet
    </span>
  );
}
