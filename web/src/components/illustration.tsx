import type { LucideIcon } from "lucide-react";

import { cn } from "@/lib/utils";

/**
 * Illustration is the direction's simple picture: soft circles behind a
 * rounded card holding a line icon.
 */
export function Illustration({ icon: Icon, className }: { icon: LucideIcon; className?: string }) {
  return (
    <div className={cn("relative mx-auto h-[150px] w-[200px] shrink-0", className)} aria-hidden="true">
      <span className="absolute top-[18px] left-[10px] size-[120px] rounded-full bg-shape-a" />
      <span className="absolute top-0 left-[100px] size-[96px] rounded-full bg-shape-b" />
      <span className="absolute top-[74px] left-[130px] size-[70px] rounded-full bg-shape-c" />
      <span className="absolute top-[37px] left-[61px] flex size-[76px] items-center justify-center rounded-3xl bg-card shadow-soft">
        <Icon className="size-[38px] text-primary" strokeWidth={2} />
      </span>
    </div>
  );
}
