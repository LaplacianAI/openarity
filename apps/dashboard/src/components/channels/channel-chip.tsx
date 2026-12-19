/** A channel by its platform's mark and name, linked to its page. */
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { PlatformMark } from "@/components/channels/platform";

/**
 * A channel as a small chip that opens its page: on a waiting row, where
 * someone wrote; on a person, one of their accounts, with who they are there
 * as children.
 */
export function ChannelChip({
  id,
  name,
  provider,
  children,
}: {
  id: string;
  name: string;
  provider: string;
  children?: ReactNode;
}) {
  return (
    <Link
      to="/ui/channels/$channelId"
      params={{ channelId: id }}
      className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border-strong px-2 py-0.5 text-xs transition-colors duration-150 hover:bg-foreground/6 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
    >
      <PlatformMark provider={provider} className="text-muted-foreground" />
      <span className="truncate">{name}</span>
      {children}
    </Link>
  );
}
