/**
 * copyText puts text on the clipboard and says whether it did. Browsers
 * offer navigator.clipboard only on secure pages, and the Core's own
 * address is plain HTTP: there the text is selected in a hidden box and
 * copied the old way.
 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Refused: try the old way.
    }
  }
  const focused = document.activeElement as HTMLElement | null;
  const box = document.createElement("textarea");
  box.value = text;
  box.readOnly = true;
  box.style.position = "fixed";
  box.style.opacity = "0";
  // Everything outside an open modal dialog is inert, so stay inside it.
  (focused?.closest("dialog") ?? document.body).append(box);
  box.select();
  box.setSelectionRange(0, text.length);
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    box.remove();
    focused?.focus();
  }
}
