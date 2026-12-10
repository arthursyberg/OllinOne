import * as React from "react";

import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/use-action";

/**
 * ConfirmDialog asks before a step that is hard to take back, such as a
 * User Deletion. It is the browser's own modal <dialog>, which traps focus
 * and closes on Escape without injecting styles the Hub's content security
 * policy would refuse. confirm runs on the confirm button; the dialog
 * closes once it succeeds and shows its error otherwise.
 */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  children,
  confirmLabel,
  pendingLabel = "Working…",
  destructive = false,
  confirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children: React.ReactNode;
  confirmLabel: string;
  pendingLabel?: string;
  destructive?: boolean;
  confirm: () => Promise<void>;
}) {
  const ref = React.useRef<HTMLDialogElement>(null);
  const titleId = React.useId();
  const action = useAction(async () => {
    await confirm();
    onOpenChange(false);
  });
  const { setError } = action;

  React.useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) {
      setError("");
      d.showModal();
    } else if (!open && d.open) d.close();
  }, [open, setError]);

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(e) => action.pending && e.preventDefault()}
      onClose={() => onOpenChange(false)}
      onClick={(e) => e.target === e.currentTarget && !action.pending && onOpenChange(false)}
      className="m-auto w-[calc(100%-2rem)] max-w-md rounded-3xl border-2 border-border bg-card p-0 text-card-foreground shadow-soft backdrop:bg-black/50"
    >
      {open && (
        <div className="flex flex-col gap-3 p-6">
          <h2 id={titleId} className="font-display text-2xl font-black tracking-tight">
            {title}
          </h2>
          <div className="flex flex-col gap-3 leading-relaxed text-muted-foreground">{children}</div>
          {action.error && <Alert variant="destructive">{action.error}</Alert>}
          <div className="mt-2 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} disabled={action.pending}>
              Cancel
            </Button>
            <Button
              type="button"
              variant={destructive ? "destructive" : "default"}
              disabled={action.pending}
              onClick={() => void action.run()}
            >
              {action.pending ? pendingLabel : confirmLabel}
            </Button>
          </div>
        </div>
      )}
    </dialog>
  );
}
