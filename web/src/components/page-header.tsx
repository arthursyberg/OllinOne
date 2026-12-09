import { ChevronLeft } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

/** PageHeader heads a settings screen: a way back when it is nested, its title, a lede and its actions. */
export function PageHeader({
  title,
  lede,
  back,
  actions,
}: {
  title: React.ReactNode;
  lede?: React.ReactNode;
  back?: { to: string; label: string };
  actions?: React.ReactNode;
}) {
  return (
    <div className="mb-5 flex flex-col gap-2">
      {back && <BackLink {...back} />}
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="mr-auto font-display text-[26px] leading-8 font-black tracking-tight break-words">{title}</h2>
        {actions}
      </div>
      {lede && <p className="max-w-prose leading-relaxed text-muted-foreground">{lede}</p>}
    </div>
  );
}

/** BackLink leads from a nested settings screen back to the one it came from. */
export function BackLink({ to, label }: { to: string; label: string }) {
  return (
    <Link
      to={to}
      className="-ml-1 inline-flex min-h-11 items-center gap-1 self-start rounded-full pr-3 pl-1 text-[15px] font-semibold text-link outline-none hover:underline focus-visible:ring-4 focus-visible:ring-ring/40"
    >
      <ChevronLeft className="size-5" aria-hidden="true" />
      {label}
    </Link>
  );
}

/** Working says what the Hub is busy doing, for steps that take a while. */
export function Working({ children }: { children: React.ReactNode }) {
  return (
    <div role="status" className="flex items-start gap-3 rounded-2xl bg-secondary px-4 py-3 text-[15px] leading-snug">
      <span className="mt-1.5 size-2.5 shrink-0 animate-pulse rounded-full bg-primary" aria-hidden="true" />
      <span>{children}</span>
    </div>
  );
}
