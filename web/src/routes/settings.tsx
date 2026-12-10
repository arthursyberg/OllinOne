import {
  Archive,
  Bell,
  ChevronRight,
  Globe,
  KeyRound,
  LayoutGrid,
  LockKeyhole,
  type LucideIcon,
  RefreshCw,
  ShieldAlert,
  Store,
  Users,
} from "lucide-react";
import * as React from "react";
import { Link, Navigate, NavLink, Outlet, useLocation, useMatch } from "react-router";

import { Loading } from "@/components/flow-screen";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { useScreenTitle } from "@/lib/use-screen-title";
import { useUser } from "@/session";

interface Section {
  path: string;
  label: string;
  detail: string;
  icon: LucideIcon;
}

// The settings area's sections, in sidebar order.
const sections: Section[] = [
  { path: "apps", label: "Apps", detail: "Running Apps, Restrictions, updates and logs", icon: LayoutGrid },
  { path: "shop", label: "Shop", detail: "Find and install Apps", icon: Store },
  { path: "users", label: "Users", detail: "Invite, promote and delete Users", icon: Users },
  { path: "restrictions", label: "Restrictions", detail: "Who may open each App", icon: LockKeyhole },
  { path: "backups", label: "Backups", detail: "Where backups go, and test restores", icon: Archive },
  { path: "updates", label: "Updates", detail: "The Release this Hub runs, and App updates", icon: RefreshCw },
  { path: "alerts", label: "Alerts", detail: "What needs a look", icon: Bell },
  { path: "tunnel", label: "Tunnel", detail: "How the Hub is reached", icon: Globe },
  { path: "ssh", label: "SSH", detail: "The key that may log in for repairs", icon: KeyRound },
];

/**
 * SettingsLayout is the Admins' settings area: a sidebar of sections
 * beside the open one. On a phone the sidebar becomes a row of tabs.
 */
export function SettingsLayout() {
  const user = useUser();
  // On a phone the overview is the list of sections, so the tabs show only
  // once a section is open.
  const atOverview = useMatch("/settings") !== null;
  // The tabs scroll sideways: keep the open section's in the middle, also
  // when the sidebar turns into tabs, as a phone or a window does on turning
  // or narrowing. Only the row scrolls, never the page.
  const tabs = React.useRef<HTMLUListElement>(null);
  const { pathname } = useLocation();
  React.useEffect(() => {
    const row = tabs.current;
    if (!row) return;
    const centre = () => {
      const open = row.querySelector("[aria-current=page]")?.getBoundingClientRect();
      if (!open) return;
      const { left, width } = row.getBoundingClientRect();
      row.scrollLeft += open.left + open.width / 2 - (left + width / 2);
    };
    centre();
    const resized = new ResizeObserver(centre);
    resized.observe(row);
    return () => resized.disconnect();
  }, [pathname]);
  if (user.role !== "admin") return <Navigate to="/" replace />;
  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 px-4 pt-6 pb-10 md:flex-row md:gap-10">
      <aside className="md:w-60 md:shrink-0">
        {/* An open section has a title of its own; then this one is only the sidebar's. */}
        {atOverview || !user.secondFactor ? <OverviewTitle /> : <p className={areaTitle}>Hub settings</p>}
        <nav aria-label="Settings" className={cn(atOverview && "hidden md:block")}>
          <ul
            ref={tabs}
            className="-mx-4 flex gap-2 overflow-x-auto px-4 py-1.5 [scrollbar-width:none] md:mx-0 md:flex-col md:gap-1 md:overflow-visible md:px-0 md:py-0"
          >
            {sections.map((s) => (
              <li key={s.path} className="shrink-0">
                <NavLink
                  to={s.path}
                  className={({ isActive }) =>
                    cn(
                      "flex min-h-11 items-center gap-3 rounded-full px-4 text-[15px] font-semibold whitespace-nowrap",
                      isActive ? "bg-primary text-primary-foreground" : "bg-secondary md:bg-transparent md:hover:bg-secondary",
                    )
                  }
                >
                  <s.icon className="size-5 shrink-0" aria-hidden="true" />
                  {s.label}
                </NavLink>
              </li>
            ))}
          </ul>
        </nav>
      </aside>
      <div className="min-w-0 flex-1">
        <React.Suspense fallback={<Loading />}>{user.secondFactor ? <Outlet /> : <SecondFactorNeeded />}</React.Suspense>
      </div>
    </div>
  );
}

const areaTitle = "mb-3 px-1 font-display text-[26px] font-black tracking-tight outline-none";

function OverviewTitle() {
  const heading = useScreenTitle("Hub settings");
  return (
    <h1 ref={heading} tabIndex={-1} className={areaTitle}>
      Hub settings
    </h1>
  );
}

/** SettingsOverview lists the sections, the way in on a phone. */
export function SettingsOverview() {
  return (
    <Card className="divide-y-2 divide-border overflow-hidden">
      {sections.map((s) => (
        <Link
          key={s.path}
          to={s.path}
          className="focus-inset flex min-h-16 items-center gap-3.5 px-4 py-3 hover:bg-secondary"
        >
          <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
            <s.icon className="size-5 text-primary" aria-hidden="true" />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block font-semibold">{s.label}</span>
            <span className="block truncate text-sm text-muted-foreground">{s.detail}</span>
          </span>
          <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
        </Link>
      ))}
    </Card>
  );
}

function SecondFactorNeeded() {
  return (
    <Card className="flex flex-col items-start gap-3 p-6">
      <ShieldAlert className="size-8 text-primary" aria-hidden="true" />
      <h2 className="font-display text-xl font-black">Turn on two-factor sign-in first</h2>
      <p className="text-muted-foreground">
        Admins must use two-factor sign-in to manage the Hub. Turn it on, then come back.
      </p>
      <Button asChild>
        <Link to="/security">Turn on two-factor sign-in</Link>
      </Button>
    </Card>
  );
}
