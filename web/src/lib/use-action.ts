import * as React from "react";

import { errorText } from "@/session";

/**
 * useAction runs an async action from a form or button, tracking whether it
 * is running and what went wrong, so every screen gives the same feedback.
 */
export function useAction<A extends unknown[]>(action: (...args: A) => Promise<void>) {
  const [pending, setPending] = React.useState(false);
  const [error, setError] = React.useState("");
  const run = async (...args: A) => {
    setPending(true);
    setError("");
    try {
      await action(...args);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPending(false);
    }
  };
  return { run, pending, error, setError };
}
