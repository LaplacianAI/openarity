/**
 * A search box whose text reaches the address once typing rests: the brain is
 * asked once a word, not once a letter. The address stays the truth: when it
 * changes from outside (back, a "Show everyone"), the box follows it.
 */
import { Search } from "lucide-react";
import { useEffect, useEffectEvent, useState } from "react";

import { Input } from "@/components/ui/input";
import { clampBytes } from "@/lib/text";
import { cn } from "@/lib/utils";

/** How long typing rests before the search is asked of the brain. */
export const TYPING_REST_MS = 250;

export function DebouncedSearch({
  value,
  onCommit,
  label,
  placeholder,
  maxBytes,
  className,
}: {
  /** The search as the address holds it. */
  value: string;
  /** Called with the trimmed text once typing rests, when it differs from value. */
  onCommit: (q: string) => void;
  label: string;
  placeholder: string;
  /** The most the brain takes, in bytes of UTF-8: what is typed or pasted past it is cut. */
  maxBytes: number;
  /** The box's width and place in its row; it fills a phone's width by default. */
  className?: string;
}) {
  const [typed, setTyped] = useState(value);
  const [synced, setSynced] = useState(value);
  if (value !== synced) {
    setSynced(value);
    setTyped(value);
  }
  // Read when the rest ends, so the commit sees the filters as they are then.
  const commit = useEffectEvent((q: string) => {
    setSynced(q);
    onCommit(q);
  });
  useEffect(() => {
    const q = typed.trim();
    if (q === value) return;
    const rest = setTimeout(() => commit(q), TYPING_REST_MS);
    return () => clearTimeout(rest);
  }, [typed, value]);

  return (
    <div className={cn("relative w-full sm:w-72", className)}>
      <Search
        aria-hidden
        className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
      />
      <Input
        type="search"
        aria-label={label}
        placeholder={placeholder}
        className="pl-8"
        value={typed}
        // The brain counts bytes, which a maxLength cannot: what is typed or
        // pasted past them is cut here, never inside a character.
        onChange={(e) => setTyped(clampBytes(e.target.value, maxBytes))}
      />
    </div>
  );
}
