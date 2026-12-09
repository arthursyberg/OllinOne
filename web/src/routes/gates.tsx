import { CloudOff, Compass } from "lucide-react";
import * as React from "react";
import { Navigate, useLocation, useParams } from "react-router";

import { api } from "@/api";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { Wordmark } from "@/components/wordmark";
import { Button } from "@/components/ui/button";
import { LegacyScreen } from "@/legacy/legacy-screen";
import type { LegacyScreenName } from "@/legacy/legacy";
import { useSession } from "@/session";

/**
 * SignedIn shows children to a signed-in User. Anyone else goes to
 * sign-in, and comes back here after; at the Hub's root, a Hub not yet set
 * up shows first-run setup instead.
 */
export function SignedIn({ children }: { children: React.ReactNode }) {
  const { session } = useSession();
  const location = useLocation();
  switch (session.state) {
    case "loading":
      return <Loading />;
    case "unreachable":
      return <Unreachable message={session.message} />;
    case "signed-out":
      if (location.pathname === "/") return <SignedOutHome />;
      return <Navigate to={`/sign-in?next=${encodeURIComponent(location.pathname + location.search)}`} replace />;
    case "signed-in":
      return children;
  }
}

/** SignedOutHome is the Hub's root signed out: setup while it is open, else sign-in. */
function SignedOutHome() {
  const [setup, setSetup] = React.useState<"loading" | "open" | "closed">("loading");
  React.useEffect(() => {
    api
      .setupStatus()
      .then((st) => setSetup(st.open || st.restore?.state === "restoring" ? "open" : "closed"))
      .catch(() => setSetup("closed"));
  }, []);
  if (setup === "loading") return <Loading />;
  if (setup === "closed") return <Navigate to="/sign-in" replace />;
  return <FlowLegacy screen="setup" />;
}

/** FlowLegacy is a full-screen flow the old renderer still draws, such as setup. */
export function FlowLegacy({ screen }: { screen: LegacyScreenName }) {
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="flex h-16 shrink-0 items-center justify-center px-4 print:hidden">
        <Wordmark />
      </header>
      <main className="flex-1 px-5 pt-2 pb-10">
        <LegacyScreen screen={screen} />
      </main>
    </div>
  );
}

// The old screens a signed-in User reaches outside the settings area.
const userScreens: Record<string, LegacyScreenName> = {
  security: "security",
  pairing: "pairing",
  "recovery-kit": "recovery-kit",
};

/** LegacyRoute is /legacy/:screen, for screens of the old renderer not yet ported. */
export function LegacyRoute() {
  const { screen } = useParams();
  const name = screen ? userScreens[screen] : undefined;
  if (!name) return <Navigate to="/" replace />;
  return (
    <div className="px-5 pt-6 pb-10">
      <LegacyScreen key={name} screen={name} />
    </div>
  );
}

export function NotFound() {
  return (
    <FlowScreen icon={Compass} title="Nothing here" lede="This page does not exist on your Hub.">
      <Button asChild size="lg" className="mt-auto w-full">
        <a href="/">Go home</a>
      </Button>
    </FlowScreen>
  );
}

function Unreachable({ message }: { message: string }) {
  return (
    <FlowScreen icon={CloudOff} title="Your Hub did not answer" lede={message}>
      <Button size="lg" className="mt-auto w-full" onClick={() => location.reload()}>
        Try again
      </Button>
    </FlowScreen>
  );
}
