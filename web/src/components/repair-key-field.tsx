import * as React from "react";

import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";

/** RepairKeyField takes the SSH public key that becomes the Repair Key. */
export function RepairKeyField({ label = "SSH public key", autoFocus = false }: { label?: string; autoFocus?: boolean }) {
  const id = React.useId();
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Textarea
        id={id}
        name="key"
        rows={4}
        required
        autoFocus={autoFocus}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        placeholder="ssh-ed25519 AAAA…"
        aria-describedby={`${id}-hint`}
        className="font-mono text-[15px] break-all"
      />
      <p id={`${id}-hint`} className="text-sm text-muted-foreground">
        The one line in the .pub file on your computer, such as{" "}
        <code className="font-mono">~/.ssh/id_ed25519.pub</code>. Never the private key.
      </p>
    </div>
  );
}
