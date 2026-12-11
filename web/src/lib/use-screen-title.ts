import * as React from "react";

/**
 * useScreenTitle names the page after the screen that is open, and returns
 * the ref for that screen's heading. The heading takes the focus when what
 * had it went away with the screen before, such as the link followed or the
 * step just finished: the keyboard goes on from the top of the new screen,
 * and a screen reader says which one it is.
 */
export function useScreenTitle(title: string): React.RefObject<HTMLHeadingElement | null> {
  const heading = React.useRef<HTMLHeadingElement>(null);
  React.useEffect(() => {
    document.title = title ? `${title} · OllinOne` : "OllinOne Hub";
    if (document.activeElement === document.body) heading.current?.focus({ preventScroll: true });
  }, [title]);
  return heading;
}
