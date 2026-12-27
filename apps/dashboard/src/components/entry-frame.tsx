import { type ReactNode, useEffect, useRef } from "react";

import { Mark } from "@/components/mark";
import { LANDING } from "@/lib/focus";

type Entry = {
  title: string;
  why: ReactNode;
  /** Whether it stands in place of what was just pressed: focus goes to its title, which says what came of that. */
  arrived?: boolean;
  children?: ReactNode;
};

/**
 * A page outside the shell, with one thing to do on it: signing in, or
 * linking the computer a person is at. The product's name, what this is in a
 * sentence, and room for the one thing.
 */
export function EntryFrame(entry: Entry) {
  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-sm flex-col justify-center px-4 py-10">
      <EntryWords {...entry} />
    </main>
  );
}

/** What stands on such a page. */
export function EntryWords({ title, why, arrived = false, children }: Entry) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (arrived) heading.current?.focus();
  }, [arrived]);
  return (
    <div className="space-y-6">
      <div className="space-y-4">
        <div className="flex items-center gap-2.5">
          <Mark className="size-8" />
          <span className="text-lg font-semibold tracking-tight">openarity</span>
        </div>
        <div className="space-y-1">
          <h1
            ref={heading}
            tabIndex={-1}
            {...{ [LANDING]: "" }}
            className="text-2xl font-semibold tracking-tight text-balance break-words"
          >
            {title}
          </h1>
          <div className="text-sm text-muted-foreground">{why}</div>
        </div>
      </div>
      {children}
    </div>
  );
}
