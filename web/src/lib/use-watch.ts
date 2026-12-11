import * as React from "react";

/**
 * useWatch calls check again and again while the screen is open, `every`
 * milliseconds after the last one ended, for changes the Hub makes by
 * itself. A check that fails is only tried again.
 */
export function useWatch(check: () => Promise<void>, every: number) {
  const latest = React.useRef(check);
  latest.current = check;
  React.useEffect(() => {
    let timer: number | undefined;
    let over = false;
    const tick = async () => {
      await latest.current().catch(() => undefined);
      if (!over) timer = window.setTimeout(tick, every);
    };
    timer = window.setTimeout(tick, every);
    return () => {
      over = true;
      window.clearTimeout(timer);
    };
  }, [every]);
}
