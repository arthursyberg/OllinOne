import * as React from "react";

/**
 * announce has a screen reader say text, politely. Text that appears on the
 * page together with its live region often goes unsaid, so it is put into a
 * region that is already there: one for the page, and one for each modal
 * dialog, since everything outside an open one is inert. near is the element
 * the text is about.
 */
export function announce(text: string, near: Element | null) {
  const host = near?.closest("dialog") ?? document.body;
  let region = host.querySelector(":scope > [data-announcer]");
  if (!region) {
    region = document.createElement("div");
    region.setAttribute("data-announcer", "");
    region.setAttribute("role", "status");
    region.className = "sr-only";
    host.append(region);
  }
  // Emptied first, so that the same text twice is said twice; and taken away
  // once said, so that nobody reading through the page comes across old news.
  const line = document.createElement("p");
  region.replaceChildren();
  const said = region;
  setTimeout(() => {
    line.textContent = text;
    said.replaceChildren(line);
  }, 100);
  setTimeout(() => line.remove(), 10_000);
}

/** useAnnounced announces the text of the element ref is put on, when it appears and whenever it changes. */
export function useAnnounced<T extends Element>(on = true): React.RefObject<T | null> {
  const ref = React.useRef<T>(null);
  const said = React.useRef("");
  React.useEffect(() => {
    const text = ref.current?.textContent?.trim() ?? "";
    if (!on || !text || text === said.current) return;
    said.current = text;
    announce(text, ref.current);
  });
  return ref;
}
