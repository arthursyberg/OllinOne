import * as React from "react";

import { errorText } from "@/session";

/**
 * useAction runs an async action from a form or button, tracking whether it
 * is running and what went wrong, so every screen gives the same feedback.
 * The button is disabled meanwhile, which takes the keyboard's focus off
 * it; it gets the focus back after, unless something else has it by then.
 */
export function useAction<A extends unknown[]>(action: (...args: A) => Promise<void>) {
  const [pending, setPending] = React.useState(false);
  const [error, setError] = React.useState("");
  const pressed = React.useRef<Element | null>(null);
  React.useEffect(() => {
    if (pending) return;
    const button = pressed.current;
    pressed.current = null;
    if (button instanceof HTMLElement && button.isConnected && document.activeElement === document.body) button.focus();
  }, [pending]);
  const run = async (...args: A) => {
    pressed.current = document.activeElement;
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
