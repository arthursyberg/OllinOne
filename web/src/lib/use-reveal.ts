import * as React from "react";

/**
 * useReveal scrolls the element its ref is on into view whenever what it
 * says changes, for a message that may be off the screen of who asked for
 * it. said is what it says now, or empty for nothing.
 */
export function useReveal<T extends Element>(said: unknown): React.RefObject<T | null> {
  const ref = React.useRef<T>(null);
  React.useEffect(() => {
    if (said) ref.current?.scrollIntoView({ block: "nearest" });
  }, [said]);
  return ref;
}
