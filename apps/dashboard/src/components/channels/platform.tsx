/** A channel's platform as an icon, and how it is doing as an icon and a word. */
import {
  CircleCheck,
  CircleDashed,
  Clock,
  Hash,
  Laptop,
  LayoutDashboard,
  type LucideIcon,
  MessageCircle,
  Send,
  Webhook,
} from "lucide-react";

import type { ListedChannel } from "@/api/types";
import {
  type ChannelState,
  channelState,
  DASHBOARD,
  DEVICE,
  SLACK,
  TELEGRAM,
  WHATSAPP,
} from "@/lib/channels";
import { cn } from "@/lib/utils";

const ICONS: Record<string, LucideIcon> = {
  [SLACK]: Hash,
  [TELEGRAM]: Send,
  [WHATSAPP]: MessageCircle,
  [DEVICE]: Laptop,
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

/** The platform's icon alone, for inside a chip; decoration, as the name is beside it. */
export function PlatformMark({ provider, className }: { provider: string; className?: string }) {
  const Icon = ICONS[provider] ?? Webhook;
  return <Icon aria-hidden className={cn("size-3.5 shrink-0", className)} />;
}

/** Each state's icon, word and status colour. */
const STATES: Record<ChannelState, { icon: LucideIcon; word: string; tone: string }> = {
  receiving: { icon: CircleCheck, word: "Receiving", tone: "text-succeeded" },
  quiet: { icon: Clock, word: "Quiet for a day", tone: "text-waiting" },
  unused: { icon: CircleDashed, word: "No messages yet", tone: "text-muted-foreground" },
};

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
  const { icon: Icon, word, tone } = STATES[channelState(channel)];
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-xs whitespace-nowrap", tone)}>
      <Icon aria-hidden className="size-3.5" />
      {word}
    </span>
  );
}
