/**
 * A webhook watcher's address and secret, shown the once the brain gives
 * them. The secret lives in the caller's state only: never the query cache,
 * storage or the address bar, and gone when the page is left.
 */
import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

/**
 * Copies the text, or says it could not: the clipboard is refused on a plain
 * http address or by the browser's permission, and this is shown only once.
 * A refusal selects the text, so it can be copied by hand.
 */
function CopyButton({ text, what, select }: { text: string; what: string; select: () => void }) {
  const [state, setState] = useState<"idle" | "copied" | "refused">("idle");
  useEffect(() => {
    if (state !== "copied") return;
    const t = setTimeout(() => setState("idle"), 2000);
    return () => clearTimeout(t);
  }, [state]);
  const copy = async () => {
    try {
      if (!navigator.clipboard) throw new Error("no clipboard");
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("refused");
      select();
    }
  };
  const copied = state === "copied";
  return (
    <>
      <Button
        type="button"
        size="sm"
        variant="outline"
        aria-label={copied ? `${what} copied` : `Copy the ${what}`}
        onClick={() => void copy()}
      >
        {copied ? (
          <Check
            aria-hidden
            className="size-3.5 text-succeeded animate-in fade-in-0 duration-(--dur-press)"
          />
        ) : (
          <Copy aria-hidden className="size-3.5" />
        )}
        {copied ? "Copied" : "Copy"}
      </Button>
      {state === "refused" ? (
        <p role="alert" className="basis-full text-xs text-destructive">
          This browser would not copy it. It is selected: copy it by hand.
        </p>
      ) : null}
    </>
  );
}

/**
 * One value to copy once, labelled, with its copy button: a secret, an
 * address, or a command, which keeps its lines (pre).
 */
export function SecretLine({
  label,
  value,
  what,
  pre = false,
}: {
  label: string;
  value: string;
  what: string;
  pre?: boolean;
}) {
  const code = useRef<HTMLElement>(null);
  const select = () => {
    const el = code.current;
    const sel = window.getSelection();
    if (!el || !sel) return;
    const range = document.createRange();
    range.selectNodeContents(el);
    sel.removeAllRanges();
    sel.addRange(range);
  };
  return (
    <div className="space-y-1">
      <p className="text-xs text-muted-foreground">{label}</p>
      <div className="flex flex-wrap items-center gap-2">
        <code
          ref={code}
          className={cn(
            "min-w-0 flex-1 break-all rounded bg-secondary px-2 py-1 font-mono text-xs",
            pre && "whitespace-pre-wrap",
          )}
        >
          {value}
        </code>
        <CopyButton text={value} what={what} select={select} />
      </div>
    </div>
  );
}

export function SecretReveal({
  url,
  secret,
  onDone,
}: {
  url?: string | undefined;
  secret: string;
  onDone: () => void;
}) {
  return (
    <section
      aria-label="The watcher's secret"
      className="space-y-3 rounded-lg bg-surface px-4 py-3 duration-200 ease-out animate-in fade-in-0 motion-safe:slide-in-from-bottom-1"
    >
      <p className="text-sm font-medium">Shown this once. Copy it now: it cannot be shown again.</p>
      {url ? <SecretLine label="Its address" value={url} what="address" /> : null}
      <SecretLine label="Its secret" value={secret} what="secret" />
      <div className="space-y-1 text-xs text-muted-foreground">
        <p>
          On GitHub: Settings › Webhooks › Add webhook. Paste the address as the payload URL, choose
          application/json, and paste the secret.
        </p>
        <p>
          Anything else signs each request as a custom channel's webhook does: a timestamp and an
          HMAC of the body, keyed by the secret.
        </p>
      </div>
      <Button type="button" size="sm" variant="ghost" onClick={onDone}>
        I have copied it
      </Button>
    </section>
  );
}
