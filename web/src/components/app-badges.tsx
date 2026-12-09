import { AlertTriangle, ShieldCheck } from "lucide-react";

import type { AppStatus } from "@/api";
import { cn } from "@/lib/utils";

const badge = "inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[13px] font-bold whitespace-nowrap [&_svg]:size-3.5";

/**
 * SourceBadge says which Source an App comes from: the Official Source,
 * reviewed by OllinOne, or the Community Source, marked unreviewed.
 */
export function SourceBadge({ unreviewed, className }: { unreviewed: boolean; className?: string }) {
  return unreviewed ? (
    <span className={cn(badge, "bg-shape-a text-foreground", className)} title="From the Community Source: not reviewed by OllinOne">
      <AlertTriangle aria-hidden="true" />
      Unreviewed
    </span>
  ) : (
    <span className={cn(badge, "bg-shape-c text-foreground", className)} title="From the Official Source: reviewed by OllinOne">
      <ShieldCheck aria-hidden="true" />
      Official
    </span>
  );
}

/** stateText says whether an installed App is running and healthy. */
export function stateText(st: Pick<AppStatus, "state" | "health">): string {
  switch (st.state) {
    case "running":
      return st.health === "healthy" ? "Running, healthy" : st.health === "unhealthy" ? "Running, unhealthy" : "Running";
    case "stopped":
      return "Stopped";
    case "restarting":
      return "Crashing, restarting";
    case "down":
      return "Not running";
  }
}

/** StateBadge shows an installed App's state and health at a glance. */
export function StateBadge({ status, className }: { status: Pick<AppStatus, "state" | "health">; className?: string }) {
  const good = status.state === "running" && status.health !== "unhealthy";
  const tone =
    status.state === "stopped"
      ? "bg-muted text-muted-foreground"
      : good
        ? "bg-shape-c text-foreground"
        : "border-2 border-destructive/50 bg-card text-destructive";
  return (
    <span className={cn(badge, tone, className)}>
      <span className={cn("size-2 rounded-full", good ? "bg-foreground/70" : "bg-current")} aria-hidden="true" />
      {stateText(status)}
    </span>
  );
}

/** Tag is a quiet label, such as an App's category. */
export function Tag({ children, className }: { children: React.ReactNode; className?: string }) {
  return <span className={cn(badge, "bg-secondary text-secondary-foreground font-semibold", className)}>{children}</span>;
}
