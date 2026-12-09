import * as React from "react";

import { api, type Alert } from "@/api";
import { useUser } from "@/session";

interface AlertsValue {
  /** The Alerts raised, or null until known (and for Users who are not Admins). */
  alerts: Alert[] | null;
}

const AlertsContext = React.createContext<AlertsValue>({ alerts: null });

// How often an open page asks the Hub for its Alerts.
const pollEvery = 60_000;

/**
 * AlertsProvider keeps an Admin's view of the Hub's Alerts current, for
 * the indicator every screen shows. Users who are not Admins see none.
 */
export function AlertsProvider({ children }: { children: React.ReactNode }) {
  const user = useUser();
  // Admin screens, Alerts included, open only with a second factor.
  const canSee = user.role === "admin" && user.secondFactor;
  const [alerts, setAlerts] = React.useState<Alert[] | null>(null);
  React.useEffect(() => {
    if (!canSee) {
      setAlerts(null);
      return;
    }
    let cancelled = false;
    const load = () =>
      api
        .alerts()
        .then(({ alerts }) => !cancelled && setAlerts(alerts))
        .catch(() => {
          // Keep what was shown; the next poll tries again.
        });
    void load();
    const timer = setInterval(load, pollEvery);
    const onVisible = () => document.visibilityState === "visible" && void load();
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      cancelled = true;
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [canSee]);
  const value = React.useMemo(() => ({ alerts }), [alerts]);
  return <AlertsContext.Provider value={value}>{children}</AlertsContext.Provider>;
}

export function useAlerts(): AlertsValue {
  return React.useContext(AlertsContext);
}
