import { ChevronLeft } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

import { useScreenTitle } from "@/lib/use-screen-title";

/**
 * PageHeader heads a screen in the shell: a way back when it is nested, its
 * title with an App's icon and badges where it has them, a lede and its
 * actions.
 */
export function PageHeader({
  title,
  lede,
  back,
  icon,
  details,
  actions,
}: {
  title: string;
  lede?: React.ReactNode;
  back?: { to: string; label: string };
  icon?: React.ReactNode;
  /** details are lines under the title, beside the icon. */
  details?: React.ReactNode;
  actions?: React.ReactNode;
}) {
  const heading = useScreenTitle(title);
  return (
    <div className="flex flex-col gap-2">
      {back && <BackLink {...back} />}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        {icon}
        <div className="min-w-0 flex-1 basis-40">
          <h1
            ref={heading}
            tabIndex={-1}
            className="font-display text-[26px] leading-8 font-black tracking-tight outline-none [overflow-wrap:anywhere]"
          >
            {title}
          </h1>
          {details}
        </div>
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
      className="-ml-1 inline-flex min-h-11 items-center gap-1 self-start rounded-full pr-3 pl-1 text-[15px] font-semibold text-link hover:underline"
    >
      <ChevronLeft className="size-5" aria-hidden="true" />
      {label}
    </Link>
  );
}

/** SectionHeading titles one part of a screen, with a short lede under it. */
export function SectionHeading({ id, title, lede }: { id?: string; title: React.ReactNode; lede?: React.ReactNode }) {
  return (
    <div>
      <h2 id={id} className="font-display text-xl font-extrabold">
        {title}
      </h2>
      {lede && <p className="mt-1 max-w-prose text-[15px] leading-relaxed text-muted-foreground">{lede}</p>}
    </div>
  );
}
