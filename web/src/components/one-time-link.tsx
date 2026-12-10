import { Link as LinkIcon, X } from "lucide-react";
import * as React from "react";

import type { Link } from "@/api";
import { CopyButton } from "@/components/copy-button";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

/**
 * OneTimeLink shows a link for an Admin to pass on themselves, such as an
 * invite or a password reset: the Hub sends no email.
 */
export function OneTimeLink({ title, link, onDismiss }: { title: string; link: Link; onDismiss: () => void }) {
  const inputId = React.useId();
  return (
    <Card className="flex flex-col gap-3 border-primary/40 p-4">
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
        <CopyButton text={link.url} label="Copy link" />
      </div>
    </Card>
  );
}
