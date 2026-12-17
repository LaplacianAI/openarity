/**
 * Why the brain refused what was asked, said where it was asked: on Home,
 * in a conversation's composer and in ⌘K.
 */
import { Link } from "@tanstack/react-router";
import { ArrowRight, TriangleAlert } from "lucide-react";

import type { AskRefusal } from "@/lib/ask";

/** Why the brain refused, with the way to Team settings when that is where the fix is. */
export function Refusal({ refusal }: { refusal: AskRefusal }) {
  return (
    <div role="alert" className="flex items-start gap-2 text-sm">
      <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-failed" />
      <p className="min-w-0">
        {refusal.text}
        {refusal.settings ? (
          <>
            {" "}
            <Link
              to="/ui/settings/general"
              className="inline-flex items-center gap-1 font-medium underline underline-offset-4"
            >
              Open team settings
              <ArrowRight aria-hidden className="size-3" />
            </Link>
          </>
        ) : null}
      </p>
    </div>
  );
}
