import { cn } from "cn";
import { Tooltip as TooltipPrimitive } from "radix-ui";
import * as React from "react";

import { ROW } from "@/components/ui/table";

// The first tooltip waits 400ms so a passing pointer does not set one off;
// a neighbour opened within 300ms of it comes at once, with no animation.
function TooltipProvider({
  delayDuration = 400,
  skipDelayDuration = 300,
  ...props
}: React.ComponentProps<typeof TooltipPrimitive.Provider>) {
  return (
    <TooltipPrimitive.Provider
      data-slot="tooltip-provider"
      delayDuration={delayDuration}
      skipDelayDuration={skipDelayDuration}
      {...props}
    />
  );
}

const TooltipState = React.createContext<{
  open: boolean;
  setOpen: (open: boolean) => void;
} | null>(null);

// The open state is held here so a tap can set it: Radix opens a tooltip on
// hover and keyboard focus only, and a phone has neither.
function Tooltip({
  children,
  open: openProp,
  defaultOpen = false,
  onOpenChange,
  ...props
}: React.ComponentProps<typeof TooltipPrimitive.Root>) {
  const [ownOpen, setOwnOpen] = React.useState(defaultOpen);
  const open = openProp ?? ownOpen;
  const setOpen = (next: boolean) => {
    if (next === open) return;
    setOwnOpen(next);
    onOpenChange?.(next);
  };
  return (
    <TooltipState value={{ open, setOpen }}>
      <TooltipPrimitive.Root data-slot="tooltip" {...props} open={open} onOpenChange={setOpen}>
        {children}
      </TooltipPrimitive.Root>
    </TooltipState>
  );
}

// What a tap already does something on. Its tooltip stays shut to touch, so
// the tap only does that.
const ACTS_ON_TAP = [
  "a[href], button, input, select, textarea, summary, label",
  '[role="button"], [role="link"], [role="tab"], [role="switch"], [role="checkbox"]',
  '[role="radio"], [role="option"], [role="combobox"], [role="menuitem"]',
  '[role="menuitemcheckbox"], [role="menuitemradio"]',
  ROW,
].join(", ");

function TooltipTrigger({
  onPointerDownCapture,
  onClick,
  ...props
}: React.ComponentProps<typeof TooltipPrimitive.Trigger>) {
  const state = React.useContext(TooltipState);
  // Set by a finger or a pen, with whether the tooltip was open before it: Radix closes
  // an open one as the finger lands, so the click cannot ask then.
  const tap = React.useRef<{ wasOpen: boolean } | null>(null);
  return (
    <TooltipPrimitive.Trigger
      data-slot="tooltip-trigger"
      onPointerDownCapture={(event) => {
        onPointerDownCapture?.(event);
        tap.current = event.pointerType !== "mouse" ? { wasOpen: !!state?.open } : null;
      }}
      onClick={(event) => {
        onClick?.(event);
        const touched = tap.current;
        tap.current = null;
        if (!touched || !state || event.defaultPrevented) return;
        // From what was tapped, which may be a control inside the trigger.
        if ((event.target as Element).closest(ACTS_ON_TAP)) return;
        // Stops Radix closing on this click.
        event.preventDefault();
        state.setOpen(!touched.wasOpen);
      }}
      {...props}
    />
  );
}

function TooltipContent({
  className,
  sideOffset = 6,
  children,
  ...props
}: React.ComponentProps<typeof TooltipPrimitive.Content>) {
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Content
        data-slot="tooltip-content"
        sideOffset={sideOffset}
        className={cn(
          "z-50 w-fit origin-(--radix-tooltip-content-transform-origin) rounded-lg bg-foreground px-2.5 py-1.5 text-xs text-balance text-background duration-125 ease-out data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-95 data-[state=delayed-open]:animate-in data-[state=delayed-open]:fade-in-0 data-[state=delayed-open]:zoom-in-95",
          className,
        )}
        {...props}
      >
        {children}
      </TooltipPrimitive.Content>
    </TooltipPrimitive.Portal>
  );
}

export { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger };
