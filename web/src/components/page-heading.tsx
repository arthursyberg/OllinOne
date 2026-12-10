import * as React from "react";

/** PageHeading opens a screen in the shell: its title, and a short lede under it. */
export function PageHeading({ title, lede, children }: { title: string; lede?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <div className="mb-5 flex flex-wrap items-end justify-between gap-3">
      <div className="min-w-0">
        <h1 className="font-display text-[26px] leading-8 font-black tracking-tight">{title}</h1>
        {lede && <p className="mt-1 max-w-prose leading-relaxed text-muted-foreground">{lede}</p>}
      </div>
      {children}
    </div>
  );
}

/** SectionHeading titles one part of a screen. */
export function SectionHeading({ id, title, lede }: { id?: string; title: string; lede?: React.ReactNode }) {
  return (
    <div className="mb-3">
      <h2 id={id} className="font-display text-xl font-extrabold">
        {title}
      </h2>
      {lede && <p className="mt-0.5 text-[15px] leading-relaxed text-muted-foreground">{lede}</p>}
    </div>
  );
}
