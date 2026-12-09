import * as React from "react";

import { cn } from "@/lib/utils";

function Label({ className, ...props }: React.ComponentProps<"label">) {
  return <label data-slot="label" className={cn("text-[15px] font-semibold leading-none", className)} {...props} />;
}

export { Label };
