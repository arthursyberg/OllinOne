import * as React from "react";
import { useNavigate, useSearchParams } from "react-router";

import { useSession } from "@/session";

import type { LegacyScreenName } from "./legacy";

/**
 * LegacyScreen mounts one screen of the old renderer, for screens not yet
 * ported to React. The old code loads only when such a screen opens.
 */
export function LegacyScreen({ screen }: { screen: LegacyScreenName }) {
  const ref = React.useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const { session, userChanged } = useSession();
  // The old screens keep their own state once drawn; they are drawn again
  // only when another screen opens, not when the session changes under them.
  const latest = React.useRef({ session, userChanged, navigate, params });
  latest.current = { session, userChanged, navigate, params };
  const query = params.toString();

  React.useEffect(() => {
    const root = ref.current;
    if (!root) return;
    let cancelled = false;
    void import("./legacy").then(({ mountLegacy }) => {
      if (cancelled) return;
      const { session, userChanged, navigate, params } = latest.current;
      mountLegacy(root, screen, {
        user: session.state === "signed-in" ? session.user : null,
        params,
        navigate: (path) => navigate(path),
        userChanged,
      });
    });
    return () => {
      cancelled = true;
      root.replaceChildren();
    };
  }, [screen, query]);

  return <div ref={ref} className="legacy" />;
}
