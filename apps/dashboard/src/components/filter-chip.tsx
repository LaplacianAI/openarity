import { cn } from "@/lib/utils";

/** One choice of a list's filter, pressed while it is the one shown. */
export function FilterChip({
  label,
  on,
  onClick,
}: {
  label: string;
  on: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cn(
        "inline-flex h-8 items-center rounded-full border px-3 text-xs transition-colors duration-150 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none",
        on
          ? "border-foreground bg-foreground text-background"
          : "border-border-strong hover:bg-foreground/6",
      )}
    >
      {label}
    </button>
  );
}
