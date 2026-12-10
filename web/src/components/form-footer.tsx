import { ArrowLeft } from "lucide-react";
import * as React from "react";

import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

/**
 * FormFooter holds a full-screen step's error and its main action at the
 * bottom, with children, such as a quieter second action, under it.
 */
export function FormFooter({
  error,
  pending,
  label,
  pendingLabel,
  onBack,
  children,
}: {
  error: string;
  pending: boolean;
  label: string;
  pendingLabel: string;
  onBack?: () => void;
  children?: React.ReactNode;
}) {
  return (
    <div className="mt-auto flex flex-col gap-2 pt-6">
      {error && <Alert variant="destructive">{error}</Alert>}
      <Button type="submit" size="lg" disabled={pending} className="w-full">
        {pending ? pendingLabel : label}
      </Button>
      {onBack && (
        <Button type="button" variant="ghost" size="lg" className="w-full" onClick={onBack}>
          <ArrowLeft aria-hidden="true" />
          Back
        </Button>
      )}
      {children}
    </div>
  );
}
