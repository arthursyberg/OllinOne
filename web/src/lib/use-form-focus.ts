import * as React from "react";

/**
 * useFormFocus moves the focus with a form that opens in place of its
 * button: to the form's first field when it opens, and back to the button
 * when it closes.
 */
export function useFormFocus(open: boolean) {
  const opener = React.useRef<HTMLButtonElement>(null);
  const form = React.useRef<HTMLDivElement>(null);
  const before = React.useRef(open);
  React.useEffect(() => {
    if (before.current === open) return;
    before.current = open;
    if (open) {
      const fields = [...(form.current?.querySelectorAll<HTMLElement>(":is(input, select, textarea):not([type=hidden])") ?? [])];
      // Of a group of radio buttons, the keyboard is on the one chosen.
      (fields.find((f) => !(f instanceof HTMLInputElement && f.type === "radio") || f.checked) ?? fields[0])?.focus();
    } else opener.current?.focus();
  }, [open]);
  return { opener, form };
}
