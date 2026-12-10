import { cn } from "@/lib/utils";

/** Tone is how a line went: fine, failed, or not yet at all. */
export type Tone = "ok" | "failed" | "none";

/** toneOf is the Tone of a backup or Test Restore glance's state. */
export function toneOf(state: "ok" | "failed" | "never"): Tone {
  return state === "never" ? "none" : state;
}

/** StatusDot marks a line with its Tone; the line's words must say it too. */
export function StatusDot({ tone }: { tone: Tone }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "mt-1.5 size-2.5 shrink-0 rounded-full",
        tone === "ok" && "bg-shape-c ring-2 ring-shape-c/40",
        tone === "failed" && "bg-destructive",
        tone === "none" && "border-2 border-muted-foreground",
      )}
    />
  );
}
