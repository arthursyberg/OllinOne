import { ChevronDown } from "lucide-react";
import * as React from "react";

import { Loading } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { errorText } from "@/session";

/** SectionPage is one section of the settings area: its heading, a lede, and the rest. */
export function SectionPage({
  title,
  lede,
  actions,
  children,
}: {
  title: string;
  lede?: React.ReactNode;
  actions?: React.ReactNode;
  children?: React.ReactNode;
}) {
  return (
    <section aria-labelledby="section-title" className="flex flex-col gap-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
        <div className="min-w-0 flex-1">
          <h2 id="section-title" className="font-display text-2xl font-black tracking-tight">
            {title}
          </h2>
          {lede && <p className="mt-1 max-w-prose leading-relaxed text-muted-foreground">{lede}</p>}
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </div>
      {children}
    </section>
  );
}

/** SubHeading heads a part of a section. */
export function SubHeading({ children, id }: { children: React.ReactNode; id?: string }) {
  return (
    <h3 id={id} className="font-display text-lg font-extrabold">
      {children}
    </h3>
  );
}

export type Loaded<T> = { state: "loading" } | { state: "loaded"; data: T } | { state: "failed"; message: string };

/**
 * useLoad asks the Hub for what a screen shows, once and again on reload.
 * A reload keeps showing what was loaded until the new answer comes.
 */
export function useLoad<T>(load: () => Promise<T>): [Loaded<T>, () => Promise<void>] {
  const [value, setValue] = React.useState<Loaded<T>>({ state: "loading" });
  const latest = React.useRef(load);
  latest.current = load;
  const reload = React.useCallback(async () => {
    try {
      const data = await latest.current();
      setValue({ state: "loaded", data });
    } catch (err) {
      setValue({ state: "failed", message: errorText(err) });
    }
  }, []);
  React.useEffect(() => {
    void reload();
  }, [reload]);
  return [value, reload];
}

/** LoadedView shows a load's progress or failure, and children once it is in. */
export function LoadedView<T>({ value, children }: { value: Loaded<T>; children: (data: T) => React.ReactNode }) {
  if (value.state === "loading") return <Loading />;
  if (value.state === "failed") return <Alert variant="destructive">{value.message}</Alert>;
  return <>{children(value.data)}</>;
}

/** when is a moment as the reader's device writes dates and times. */
export function when(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/** StatusDot marks a line as fine, failed or not yet known. */
export function StatusDot({ tone }: { tone: "ok" | "failed" | "none" }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "mt-1.5 size-2.5 shrink-0 rounded-full",
        tone === "ok" && "bg-shape-c ring-2 ring-shape-c/40",
        tone === "failed" && "bg-destructive",
        tone === "none" && "border-2 border-muted-foreground/60",
      )}
    />
  );
}

/**
 * ConfirmButton asks again, in place, before an action that cannot be
 * taken back: the first press shows the question and the real button.
 */
export function ConfirmButton({
  label,
  question,
  confirmLabel,
  pending,
  onConfirm,
  variant = "outline",
  size = "sm",
  disabled,
}: {
  label: string;
  question: React.ReactNode;
  confirmLabel: string;
  pending: boolean;
  onConfirm: () => void;
  variant?: "outline" | "secondary" | "default";
  size?: "sm" | "default";
  disabled?: boolean;
}) {
  const [asking, setAsking] = React.useState(false);
  if (!asking)
    return (
      <Button type="button" variant={variant} size={size} disabled={disabled} onClick={() => setAsking(true)}>
        {label}
      </Button>
    );
  return (
    <div className="flex w-full flex-col gap-2 rounded-2xl bg-secondary p-3" role="group" aria-label={label}>
      <p className="text-[15px]">{question}</p>
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="destructive" size="sm" disabled={pending} onClick={onConfirm} autoFocus>
          {pending ? "Working…" : confirmLabel}
        </Button>
        <Button type="button" variant="ghost" size="sm" disabled={pending} onClick={() => setAsking(false)}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

/** Select is a native select, styled like the other fields. */
export function Select({ className, ...props }: React.ComponentProps<"select">) {
  return (
    <div className={cn("relative min-w-0", className)}>
      <select
        className="h-11 w-full min-w-0 cursor-pointer appearance-none rounded-full border-2 border-input bg-card pr-10 pl-4 text-base text-foreground outline-none focus-visible:border-ring focus-visible:ring-4 focus-visible:ring-ring/25 disabled:opacity-60"
        {...props}
      />
      <ChevronDown
        className="pointer-events-none absolute top-1/2 right-3.5 size-5 -translate-y-1/2 text-muted-foreground"
        aria-hidden="true"
      />
    </div>
  );
}
