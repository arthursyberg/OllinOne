import * as React from "react";

import { cn } from "@/lib/utils";

// Tile colours for Apps whose icon cannot be shown, picked by App id so an
// App keeps its colour. White text reads on each.
const tileColours = ["#6d5ce8", "#c46a00", "#d63a70", "#2f6fd6", "#2e8a52", "#0f8a85", "#d24a35", "#8a45cc"];

function tileColour(id: string): string {
  let n = 0;
  for (const ch of id) n = (n * 31 + ch.charCodeAt(0)) >>> 0;
  return tileColours[n % tileColours.length];
}

/** AppIcon is an App's icon, or a coloured tile with its initial when it has none. */
export function AppIcon({ id, name, src, className }: { id: string; name: string; src?: string; className?: string }) {
  const [failed, setFailed] = React.useState(!src);
  const base = cn("flex size-[76px] shrink-0 items-center justify-center overflow-hidden rounded-3xl shadow-soft", className);
  if (failed) {
    return (
      <span className={base} style={{ background: tileColour(id) }} aria-hidden="true">
        <span className="font-display text-3xl font-black text-white uppercase">{name.trim().slice(0, 1) || "?"}</span>
      </span>
    );
  }
  return (
    <span className={cn(base, "bg-card")} aria-hidden="true">
      <img src={src} alt="" className="size-full object-contain" onError={() => setFailed(true)} />
    </span>
  );
}
