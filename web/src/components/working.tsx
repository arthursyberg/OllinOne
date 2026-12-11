import * as React from "react";

import { useAnnounced } from "@/lib/announce";

/** Working says what the Hub is busy doing, for steps that take a while. */
export function Working({ children }: { children: React.ReactNode }) {
  const ref = useAnnounced<HTMLDivElement>();
  return (
    <div ref={ref} className="flex items-start gap-3 rounded-2xl bg-secondary px-4 py-3 text-[15px] leading-snug">
      <span className="mt-1.5 size-2.5 shrink-0 animate-pulse rounded-full bg-primary" aria-hidden="true" />
      <span>{children}</span>
    </div>
  );
}
