import { Info } from "lucide-react";
import type { ReactNode } from "react";

/** A quiet line about a chain. */
export function Said({
  children,
  ...props
}: {
  children: ReactNode;
  "data-chain-stopped"?: boolean;
}) {
  return (
    <p {...props} className="flex items-start gap-1.5 text-xs text-muted-foreground">
      <Info aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}
