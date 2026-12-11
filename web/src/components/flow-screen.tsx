import { ArrowLeft, type LucideIcon } from "lucide-react";
import * as React from "react";

import { Illustration } from "@/components/illustration";
import { Wordmark } from "@/components/wordmark";
import { Button } from "@/components/ui/button";
import { useScreenTitle } from "@/lib/use-screen-title";
import { cn } from "@/lib/utils";

/**
 * FlowScreen is a full-screen step, such as sign-in: one question per
 * screen, with a kicker, a big heading, a short lede and the main action at
 * the bottom, laid out for a phone first. In a flow of several steps,
 * progress says which one this is, and onBack goes to the one before.
 */
export function FlowScreen({
  icon,
  kicker,
  title,
  lede,
  progress,
  onBack,
  children,
}: {
  icon: LucideIcon;
  kicker?: string;
  title: string;
  lede?: React.ReactNode;
  progress?: { step: number; of: number };
  onBack?: () => void;
  children?: React.ReactNode;
}) {
  const heading = useScreenTitle(title);
  return (
    <div className="flex min-h-dvh flex-col print:block print:min-h-0">
      <header className="mx-auto flex h-16 w-full max-w-md shrink-0 items-center justify-center px-4 print:hidden">
        {progress ? (
          <>
            <span className="w-11">
              {onBack && (
                <Button type="button" variant="secondary" size="icon" aria-label="Back" onClick={onBack}>
                  <ArrowLeft aria-hidden="true" />
                </Button>
              )}
            </span>
            <Progress {...progress} />
            <span className="w-11" aria-hidden="true" />
          </>
        ) : (
          <Wordmark />
        )}
      </header>
      <main className="mx-auto flex w-full max-w-md flex-1 flex-col px-6 pb-8 print:block print:max-w-none print:p-0">
        <Illustration icon={icon} className="mt-2 mb-5 print:hidden" />
        {kicker && <p className="font-display text-[13px] font-extrabold tracking-wide text-link print:hidden">{kicker}</p>}
        <h1
          ref={heading}
          tabIndex={-1}
          className="mt-1 mb-2 font-display text-[30px] leading-9 font-black tracking-tight break-words outline-none print:hidden"
        >
          {title}
        </h1>
        {lede && <p className="mb-5 text-base leading-relaxed text-muted-foreground print:hidden">{lede}</p>}
        {children}
      </main>
    </div>
  );
}

/** Progress is a row of dots, the one for the current step drawn longer. */
function Progress({ step, of }: { step: number; of: number }) {
  return (
    <div
      role="progressbar"
      aria-label="Setup"
      aria-valuemin={1}
      aria-valuemax={of}
      aria-valuenow={step}
      aria-valuetext={`Step ${step} of ${of}`}
      className="flex flex-1 items-center justify-center gap-1.5"
    >
      {Array.from({ length: of }, (_, i) => (
        <span
          key={i}
          className={cn("h-2 rounded-full", i + 1 === step ? "w-7" : "w-2", i + 1 <= step ? "bg-primary" : "bg-input")}
        />
      ))}
    </div>
  );
}

/** Loading fills the screen while the Hub answers. */
export function Loading({ label = "Loading…" }: { label?: string }) {
  return (
    <div className="flex min-h-[50dvh] items-center justify-center" role="status">
      <span className="size-3 animate-pulse rounded-full bg-primary" aria-hidden="true" />
      <span className="ml-3 text-muted-foreground">{label}</span>
    </div>
  );
}
