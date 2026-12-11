import { Bell, LogOut, Settings, ShieldCheck } from "lucide-react";
import * as React from "react";
import { Link, Outlet, useNavigate } from "react-router";

import { AlertsProvider, useAlerts } from "@/alerts";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Loading } from "@/components/flow-screen";
import { Wordmark } from "@/components/wordmark";
import { useSession, useUser } from "@/session";

/**
 * AppShell frames every screen of a signed-in User: the wordmark home, and
 * for Admins the way to settings and the Alerts indicator.
 */
export function AppShell() {
  return (
    <AlertsProvider>
      <div className="flex min-h-dvh flex-col">
        <a
          href="#main"
          className="sr-only z-50 rounded-full bg-primary px-4 py-2 text-primary-foreground focus:not-sr-only focus:fixed focus:top-2 focus:left-2"
        >
          Skip to content
        </a>
        <TopBar />
        <main id="main" tabIndex={-1} className="flex-1 outline-none">
          <React.Suspense fallback={<Loading />}>
            <Outlet />
          </React.Suspense>
        </main>
      </div>
    </AlertsProvider>
  );
}

function TopBar() {
  const user = useUser();
  const admin = user.role === "admin";
  return (
    <header className="sticky top-0 z-40 border-b-2 border-border bg-background/90 backdrop-blur">
      <div className="mx-auto flex h-16 max-w-6xl items-center gap-2 px-4">
        <Wordmark className="mr-auto" />
        {admin && (
          <Button asChild variant="secondary" size="icon" aria-label="Hub settings">
            <Link to="/settings">
              <Settings aria-hidden="true" />
            </Link>
          </Button>
        )}
        {admin && <AlertsIndicator />}
        <UserMenu />
      </div>
    </header>
  );
}

/** AlertsIndicator is the bell every screen shows an Admin, marked when something needs a look. */
export function AlertsIndicator() {
  const { alerts } = useAlerts();
  const count = alerts?.length ?? 0;
  const label = alerts === null ? "Alerts" : count === 0 ? "Alerts, nothing needs a look" : `Alerts, ${count} need a look`;
  return (
    <Button asChild variant="secondary" size="icon" className="relative" aria-label={label}>
      <Link to="/settings/alerts">
        <Bell aria-hidden="true" />
        {count > 0 && (
          <span
            className="absolute top-2 right-2.5 size-2.5 rounded-full border-2 border-secondary bg-primary"
            aria-hidden="true"
          />
        )}
      </Link>
    </Button>
  );
}

/** UserMenu is the signed-in User: their sign-in security, and signing out. */
function UserMenu() {
  const user = useUser();
  const { signOut } = useSession();
  const navigate = useNavigate();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`Signed in as ${user.username}`}
          className="flex size-11 cursor-pointer items-center justify-center rounded-full bg-shape-b font-display text-lg font-black text-foreground uppercase"
        >
          {user.username.slice(0, 1)}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuLabel>
          Signed in as <span className="font-semibold text-foreground">{user.username}</span>
          {user.role === "admin" && " (Admin)"}
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => navigate("/security")}>
          <ShieldCheck aria-hidden="true" />
          Password and sign-in
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={() => {
            void signOut().then(() => navigate("/sign-in", { replace: true }));
          }}
        >
          <LogOut aria-hidden="true" />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
