import { cva, type VariantProps } from "class-variance-authority";
import * as React from "react";

import { useAnnounced } from "@/lib/announce";
import { cn } from "@/lib/utils";

const alertVariants = cva("rounded-2xl px-4 py-3 text-[15px] leading-snug", {
  variants: {
    variant: {
      default: "bg-secondary text-secondary-foreground",
      destructive: "border-2 border-destructive/40 bg-card text-destructive",
    },
  },
  defaultVariants: { variant: "default" },
});

/**
 * Alert is a message about what just happened: success, progress or an
 * error. A screen reader says it when it appears: an error at once, anything
 * else once it is done talking.
 */
function Alert({ className, variant, ...props }: React.ComponentProps<"div"> & VariantProps<typeof alertVariants>) {
  const error = variant === "destructive";
  const ref = useAnnounced<HTMLDivElement>(!error);
  return (
    <div
      ref={ref}
      data-slot="alert"
      role={error ? "alert" : undefined}
      className={cn(alertVariants({ variant }), className)}
      {...props}
    />
  );
}

export { Alert };
