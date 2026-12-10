import { Link } from "react-router";

import { cn } from "@/lib/utils";

/** Wordmark is the Hub's name, in place of a logo; it leads home. */
export function Wordmark({ className }: { className?: string }) {
  return (
    <Link
      to="/"
      aria-label="OllinOne, home"
      className={cn(
        "rounded-full font-display text-xl font-black tracking-tight text-foreground",
        className,
      )}
    >
      Ollin<span className="text-primary">One</span>
    </Link>
  );
}
