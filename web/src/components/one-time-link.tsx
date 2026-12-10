import { Check, Copy, Link as LinkIcon, X } from "lucide-react";
import * as React from "react";

import type { Link } from "@/api";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

/**
 * OneTimeLink shows a link for an Admin to pass on themselves, such as an
 * invite or a password reset: the Hub sends no email.
 */
export function OneTimeLink({ title, link, onDismiss }: { title: string; link: Link; onDismiss: () => void }) {
  const [copied, setCopied] = React.useState(false);
  const inputId = React.useId();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(link.url);
      setCopied(true);
    } catch {
      // Clipboard refused (an older browser or an insecure page): select the
      // link so it can be copied by hand.
      const input = document.getElementById(inputId) as HTMLInputElement | null;
      input?.select();
    }
  };
  return (
    <Card className="flex flex-col gap-3 border-primary/40 p-4" role="status">
      <div className="flex items-start gap-3">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
          <LinkIcon className="size-5 text-primary" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="font-bold">{title}</p>
          <p className="text-sm text-muted-foreground">
            Send it yourself. It works once, until {new Date(link.expiresAt).toLocaleString()}.
          </p>
        </div>
        <Button type="button" variant="ghost" size="icon" aria-label="Hide the link" onClick={onDismiss}>
          <X aria-hidden="true" />
        </Button>
      </div>
      <div className="flex flex-col gap-2 sm:flex-row">
        <label htmlFor={inputId} className="sr-only">
          {title}
        </label>
        <input
          id={inputId}
          readOnly
          value={link.url}
          onFocus={(e) => e.currentTarget.select()}
          className="h-11 min-w-0 flex-1 rounded-full border-2 border-input bg-background px-4 font-mono text-sm outline-none focus-visible:border-ring focus-visible:ring-4 focus-visible:ring-ring/25"
        />
        <Button type="button" onClick={() => void copy()}>
          {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
          {copied ? "Copied" : "Copy link"}
        </Button>
      </div>
    </Card>
  );
}
