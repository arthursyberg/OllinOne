import * as React from "react";

import { cn } from "@/lib/utils";

/**
 * Dialog asks before a step that matters, over the page: the browser's own
 * modal <dialog>, which keeps focus inside and closes on Escape. (Radix's
 * dialog locks scrolling with an injected <style>, which the Hub's
 * Content-Security-Policy refuses.)
 */
export function Dialog({
  open,
  onClose,
  busy = false,
  title,
  description,
  children,
  className,
}: {
  open: boolean;
  onClose: () => void;
  /** While busy, Escape does not close it: the step it started is still running. */
  busy?: boolean;
  title: string;
  description?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) {
  const ref = React.useRef<HTMLDialogElement>(null);
  const titleId = React.useId();
  React.useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    else if (!open && d.open) d.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClose={() => open && onClose()}
      className={cn(
        "fixed inset-0 m-auto h-fit max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md overflow-y-auto rounded-3xl border-2 border-border bg-card p-6 text-card-foreground shadow-soft backdrop:bg-black/50",
        className,
      )}
    >
      {open && (
        <>
          <h2 id={titleId} className="font-display text-2xl leading-tight font-black">
            {title}
          </h2>
          {description && <div className="mt-2 leading-relaxed text-muted-foreground">{description}</div>}
          <div className="mt-5">{children}</div>
        </>
      )}
    </dialog>
  );
}
