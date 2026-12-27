/**
 * A search-first picker for lists too long to show whole: what is chosen as
 * chips, and an "Add" popover that asks the brain as you type.
 *
 * The popover is a combobox over a multi-select listbox, after the WAI-ARIA
 * pattern: focus stays in the search, arrows move the active option, Enter
 * toggles it and the popover stays open for the next. Matches come back in
 * the brain's order, never reshuffled, and the list says when more match than
 * it shows, so a person knows to keep typing rather than scroll.
 */
import { useQuery } from "@tanstack/react-query";
import { Check, ChevronDown, Plus, X } from "lucide-react";
import { Popover } from "radix-ui";
import { type ReactNode, type RefObject, useEffect, useId, useRef, useState } from "react";

import { SEARCH_PAUSE_MS, useSettled } from "@/lib/settle";
import { cn } from "@/lib/utils";

export type Picked = { id: string; name: string };

export type SearchResult = { items: Picked[]; more: boolean };

export function Picker({
  label,
  noun,
  value,
  onChange,
  search,
  searchKey,
  exclude = [],
  unavailable = {},
  extra,
  max,
  field,
}: {
  /** Names the chips' list and the search, as a person reads them. */
  label: string;
  /** One of what is picked, for "Add skill" and "No skill matches". */
  noun: string;
  value: Picked[];
  onChange: (next: Picked[]) => void;
  search: (q: string) => Promise<SearchResult>;
  /** Caches results apart per list: the query key's prefix. */
  searchKey: readonly unknown[];
  /** Ids never offered, such as the agent being edited. */
  exclude?: string[];
  /**
   * Ids listed but not choosable, each with why: shown so a person who
   * looks for one learns why it can't be picked, rather than that it is gone.
   */
  unavailable?: Record<string, string>;
  /** More on a chip, after its name. */
  extra?: (p: Picked) => ReactNode;
  /** At most this many: a pick past it drops the oldest, so 1 replaces. */
  max?: number;
  /**
   * One pick shown in a field of its own, as a select is, rather than as a
   * chip and an "Add" link: for a form where it sits in a row of fields.
   * Only with max 1, where nothing is hidden by it; with more it is
   * ignored, so a pick is never chosen out of sight. The field is named by
   * its label and then by what is chosen, as a select is.
   */
  field?: {
    id: string;
    labelId: string;
    placeholder: string;
    /** Borderless until hovered or open: for a field in a table row, where a box per row is noise. */
    quiet?: boolean;
    /** The id of what says more of it, a problem included. */
    describedBy?: string;
    /** Drawn as needing an answer. */
    wrong?: boolean;
    /** The field itself, for a form that moves the focus to it. */
    ref?: RefObject<HTMLButtonElement | null>;
  };
}) {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [q] = useSettled(typed, SEARCH_PAUSE_MS);
  // The active option belongs to one search: a new search starts at its first match.
  const [cursor, setCursor] = useState({ q: "", i: 0 });
  const active = cursor.q === q ? cursor.i : 0;
  const setActive = (next: (i: number) => number) => setCursor({ q, i: next(active) });
  const listId = useId();
  const own = useRef<HTMLButtonElement>(null);
  const trigger = field?.ref ?? own;

  const results = useQuery({
    queryKey: [...searchKey, "search", q],
    queryFn: () => search(q),
    enabled: open,
    placeholderData: (previous) => previous,
  });
  const options = (results.data?.items ?? []).filter((o) => !exclude.includes(o.id));
  const chosen = new Set(value.map((v) => v.id));

  const single = max === 1;
  const asField = single ? field : undefined;
  const full = max !== undefined && value.length >= max;
  const toggle = (o: Picked) => {
    if (unavailable[o.id] !== undefined) return;
    if (chosen.has(o.id)) {
      onChange(value.filter((v) => v.id !== o.id));
      return;
    }
    onChange(max === undefined ? [...value, o] : [...value, o].slice(-max));
    // One pick is the whole choice: nothing more to add.
    if (single) {
      setOpen(false);
      setTyped("");
    }
  };

  const optionId = (i: number) => `${listId}-${i}`;

  const onKey = (e: React.KeyboardEvent<HTMLInputElement>) => {
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        setActive((i) => Math.min(i + 1, Math.max(options.length - 1, 0)));
        break;
      case "ArrowUp":
        e.preventDefault();
        setActive((i) => Math.max(i - 1, 0));
        break;
      case "Enter": {
        e.preventDefault();
        const o = options[active];
        if (o) toggle(o);
        break;
      }
      case "Backspace":
        if (typed === "" && value.length > 0) onChange(value.slice(0, -1));
        break;
    }
  };

  // The active option follows the keyboard into view: the focus never leaves
  // the search, so the browser does not scroll to it.
  useEffect(() => {
    document.getElementById(optionId(active))?.scrollIntoView?.({ block: "nearest" });
  });

  return (
    <div className="space-y-1.5">
      {value.length > 0 && !asField ? (
        <ul aria-label={label} className="flex flex-wrap gap-1">
          {value.map((p) => (
            <li
              key={p.id}
              className="inline-flex max-w-full items-center gap-1 rounded border border-border bg-surface py-0.5 pr-0.5 pl-1.5 text-xs"
            >
              <span className="truncate">{p.name}</span>
              {extra?.(p)}
              <button
                type="button"
                aria-label={`Remove ${p.name}`}
                onClick={() => onChange(value.filter((v) => v.id !== p.id))}
                className="rounded p-0.5 text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
              >
                <X aria-hidden className="size-3" />
              </button>
            </li>
          ))}
        </ul>
      ) : null}
      <Popover.Root
        open={open}
        onOpenChange={(o) => {
          setOpen(o);
          if (!o) setTyped("");
        }}
      >
        <Popover.Trigger asChild>
          {asField ? (
            <button
              ref={trigger}
              id={asField.id}
              type="button"
              aria-labelledby={`${asField.labelId} ${asField.id}-value`}
              aria-describedby={asField.describedBy}
              className={cn(
                "flex h-9 w-full items-center justify-between gap-2 rounded-md border border-input bg-transparent px-3 text-left text-sm transition-[color,border-color,box-shadow] outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50",
                asField.quiet &&
                  "h-8 w-auto max-w-full border-transparent px-2 hover:border-input data-[state=open]:border-ring",
                value.length === 0 && "text-muted-foreground",
                asField.wrong && "border-destructive",
              )}
            >
              <span id={`${asField.id}-value`} className="truncate">
                {value[0]?.name ?? asField.placeholder}
              </span>
              <ChevronDown aria-hidden className="size-4 shrink-0 opacity-50" />
            </button>
          ) : (
            <button
              ref={trigger}
              type="button"
              className="inline-flex items-center gap-1 rounded border border-dashed border-border px-1.5 py-0.5 text-xs text-muted-foreground hover:border-border-strong hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
            >
              <Plus aria-hidden className="size-3" />
              {full ? "Change" : "Add"} {noun}
            </button>
          )}
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            align="start"
            sideOffset={4}
            onCloseAutoFocus={(e) => {
              e.preventDefault();
              trigger.current?.focus();
            }}
            className="z-50 w-72 min-w-(--radix-popover-trigger-width) origin-(--radix-popover-content-transform-origin) rounded-lg bg-popover p-1 text-popover-foreground shadow-lg ring-1 ring-sheet-edge duration-(--dur-pop) ease-out data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-96"
          >
            <input
              role="combobox"
              aria-label={`Search ${label.toLowerCase()}`}
              aria-expanded
              aria-controls={listId}
              aria-autocomplete="list"
              aria-activedescendant={options[active] ? optionId(active) : undefined}
              // biome-ignore lint/a11y/noAutofocus: the popover opens to search; focus belongs here
              autoFocus
              value={typed}
              placeholder={`Search ${label.toLowerCase()}…`}
              onChange={(e) => setTyped(e.target.value)}
              onKeyDown={onKey}
              className="mb-1 h-8 w-full rounded border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-1 focus-visible:ring-ring"
            />
            <div
              id={listId}
              role="listbox"
              aria-label={label}
              aria-multiselectable={single ? undefined : "true"}
              className="relative max-h-64 overflow-y-auto"
            >
              {options.map((o, i) => (
                // biome-ignore lint/a11y/useKeyWithClickEvents: the combobox takes the keys, pointing at this option with aria-activedescendant
                <div
                  key={o.id}
                  id={optionId(i)}
                  role="option"
                  tabIndex={-1}
                  aria-selected={chosen.has(o.id)}
                  aria-disabled={unavailable[o.id] !== undefined || undefined}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => toggle(o)}
                  onMouseEnter={() => setActive(() => i)}
                  className={cn(
                    "flex cursor-pointer items-center gap-2 rounded px-2 py-1 text-xs",
                    i === active && unavailable[o.id] === undefined && "bg-secondary",
                    unavailable[o.id] !== undefined && "cursor-default text-muted-foreground",
                  )}
                >
                  <span
                    aria-hidden
                    className={cn(
                      "flex size-3.5 shrink-0 items-center justify-center rounded-sm border border-border",
                      chosen.has(o.id) && "border-primary bg-primary text-primary-foreground",
                    )}
                  >
                    {chosen.has(o.id) ? <Check className="size-3" /> : null}
                  </span>
                  <span className="min-w-0">
                    <span className="block truncate">{o.name}</span>
                    {unavailable[o.id] !== undefined ? (
                      <span className="block truncate text-muted-foreground">
                        {unavailable[o.id]}
                      </span>
                    ) : null}
                  </span>
                </div>
              ))}
            </div>
            <p role="status" className="px-2 py-1 text-xs text-muted-foreground">
              {results.isError
                ? results.error.message
                : results.isPending
                  ? "Searching…"
                  : options.length === 0
                    ? `No ${noun} matches.`
                    : results.data?.more
                      ? "More match — keep typing to narrow it."
                      : ""}
            </p>
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
    </div>
  );
}
