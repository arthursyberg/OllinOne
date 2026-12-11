import { ChevronDown } from "lucide-react";
import * as React from "react";

import { cn } from "@/lib/utils";

/** Select is a native select, styled like the other fields. */
function Select({ className, ...props }: React.ComponentProps<"select">) {
  return (
    <div className={cn("relative min-w-0", className)}>
      <select
        data-slot="select"
        className="h-11 w-full min-w-0 cursor-pointer appearance-none rounded-full border-2 border-input bg-card pr-10 pl-4 text-base text-foreground disabled:opacity-60"
        {...props}
      />
      <ChevronDown
        className="pointer-events-none absolute top-1/2 right-3.5 size-5 -translate-y-1/2 text-muted-foreground"
        aria-hidden="true"
      />
    </div>
  );
}

export { Select };
