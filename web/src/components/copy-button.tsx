import { Check, Copy } from "lucide-react";
import * as React from "react";

import { Button } from "@/components/ui/button";
import { copyText } from "@/lib/clipboard";

/**
 * CopyButton copies text and says so for a moment. what names the text for
 * screen readers where several buttons read the same.
 */
export function CopyButton({
  text,
  label = "Copy",
  what,
  ...props
}: { text: string; label?: string; what?: string } & Omit<React.ComponentProps<typeof Button>, "onClick" | "children">) {
  const [result, setResult] = React.useState<"" | "copied" | "failed">("");
  React.useEffect(() => {
    if (!result) return;
    const t = setTimeout(() => setResult(""), 3000);
    return () => clearTimeout(t);
  }, [result]);
  const says = result === "copied" ? "Copied" : result === "failed" ? "Copy by hand" : label;
  return (
    <Button type="button" {...props} onClick={() => void copyText(text).then((ok) => setResult(ok ? "copied" : "failed"))}>
      {result === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
      <span aria-live="polite">{says}</span>
      {what && <span className="sr-only"> {what}</span>}
    </Button>
  );
}
