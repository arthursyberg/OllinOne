import * as React from "react";

import { errorText } from "@/session";

/** Loaded is what a screen asked the Hub for: still coming, in, or failed. */
export type Loaded<T> = { state: "loading" } | { state: "loaded"; data: T } | { state: "failed"; message: string };

/**
 * useLoad asks the Hub for what a screen shows, once and again on reload.
 * A reload keeps showing what was loaded until the new answer comes.
 */
export function useLoad<T>(load: () => Promise<T>): [Loaded<T>, () => Promise<void>] {
  const [value, setValue] = React.useState<Loaded<T>>({ state: "loading" });
  const latest = React.useRef(load);
  latest.current = load;
  const reload = React.useCallback(async () => {
    try {
      const data = await latest.current();
      setValue({ state: "loaded", data });
    } catch (err) {
      setValue({ state: "failed", message: errorText(err) });
    }
  }, []);
  React.useEffect(() => {
    void reload();
  }, [reload]);
  return [value, reload];
}
