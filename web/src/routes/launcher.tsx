import {
  AlertTriangle,
  ChevronRight,
  type LucideIcon,
  Plus,
  RotateCw,
  Search,
  ShieldAlert,
  Smartphone,
  Sparkles,
} from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

import { useAlerts } from "@/alerts";
import { api, type InstalledApp, type User } from "@/api";
import { AppIcon } from "@/components/app-icon";
import { Illustration } from "@/components/illustration";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { errorText, useUser } from "@/session";

type Apps = { state: "loading" } | { state: "loaded"; apps: InstalledApp[] } | { state: "failed"; message: string };

function greeting(now = new Date()): string {
  const h = now.getHours();
  if (h < 5 || h >= 18) return "Good evening";
  if (h < 12) return "Good morning";
  return "Good afternoon";
}

/**
 * Launcher is every User's home: the Apps they may open, each opening at
 * its own address. The Hub lists only those Apps, so Restrictions never
 * show.
 */
export function Launcher() {
  const user = useUser();
  const [apps, setApps] = React.useState<Apps>({ state: "loading" });
  const [query, setQuery] = React.useState("");

  const load = React.useCallback(() => {
    setApps({ state: "loading" });
    api
      .apps()
      .then(({ apps }) => setApps({ state: "loaded", apps }))
      .catch((err) => setApps({ state: "failed", message: errorText(err) }));
  }, []);
  React.useEffect(load, [load]);

  const shown =
    apps.state === "loaded"
      ? apps.apps.filter((a) => a.name.toLowerCase().includes(query.trim().toLowerCase()))
      : [];

  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-5 pt-6 pb-10">
      <div>
        <p className="text-[15px] text-muted-foreground">{greeting()}</p>
        <h1 className="font-display text-[30px] leading-9 font-black tracking-tight break-words">{user.username}</h1>
      </div>

      {user.role === "admin" && <HubSettingsCard user={user} />}

      {apps.state === "loading" && <LoadingGrid />}
      {apps.state === "failed" && (
        <div className="flex flex-col items-start gap-3">
          <Alert variant="destructive">Your Apps could not be loaded. {apps.message}</Alert>
          <Button variant="secondary" onClick={load}>
            <RotateCw aria-hidden="true" />
            Try again
          </Button>
        </div>
      )}
      {apps.state === "loaded" && apps.apps.length === 0 && <EmptyLauncher admin={user.role === "admin"} />}
      {apps.state === "loaded" && apps.apps.length > 0 && (
        <>
          <div className="flex min-h-13 items-center gap-2.5 rounded-full border-2 border-border bg-card px-5 focus-within:border-ring focus-within:ring-4 focus-within:ring-ring/25">
            <Search className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <label htmlFor="find-app" className="sr-only">
              Find an App
            </label>
            <input
              id="find-app"
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Find an App"
              className="min-h-11 flex-1 bg-transparent text-[17px] outline-none placeholder:text-muted-foreground"
            />
          </div>
          {shown.length === 0 ? (
            <p className="text-center text-muted-foreground" role="status">
              No App is called “{query.trim()}”.
            </p>
          ) : (
            <ul className="grid grid-cols-3 gap-x-3 gap-y-5 sm:grid-cols-4 md:grid-cols-6" aria-label="Your Apps">
              {shown.map((a) => (
                <li key={a.id}>
                  <a
                    href={a.url}
                    className="group flex flex-col items-center gap-2 rounded-3xl p-1 text-center outline-none focus-visible:ring-4 focus-visible:ring-ring/40"
                  >
                    <AppIcon id={a.id} name={a.name} src={a.icon} className="transition-transform group-hover:-translate-y-0.5" />
                    <span className="line-clamp-2 text-sm font-semibold break-words">{a.name}</span>
                  </a>
                </li>
              ))}
            </ul>
          )}
          <PhoneApps apps={apps.apps.filter((a) => a.sisterApp)} />
        </>
      )}
    </div>
  );
}

function LoadingGrid() {
  return (
    <div className="grid grid-cols-3 gap-x-3 gap-y-5 sm:grid-cols-4 md:grid-cols-6" role="status" aria-label="Loading your Apps">
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="flex flex-col items-center gap-2 p-1">
          <span className="size-[76px] animate-pulse rounded-3xl bg-muted" />
          <span className="h-3.5 w-14 animate-pulse rounded-full bg-muted" />
        </div>
      ))}
    </div>
  );
}

function EmptyLauncher({ admin }: { admin: boolean }) {
  return (
    <div className="flex flex-col items-center gap-3 pt-6 text-center">
      <Illustration icon={Plus} />
      <h2 className="font-display text-2xl font-black">Your home is ready</h2>
      <p className="max-w-xs leading-relaxed text-muted-foreground">
        {admin
          ? "Add your first App from the Shop. Everyone you invite will find it right here."
          : "There are no Apps here yet. When an Admin adds Apps for you, they show up right here."}
      </p>
      {admin && (
        <Button asChild size="lg" className="mt-2">
          <Link to="/settings/shop">Browse the Shop</Link>
        </Button>
      )}
    </div>
  );
}

/** PhoneApps leads to Pairing for each App that has a phone app. */
function PhoneApps({ apps }: { apps: InstalledApp[] }) {
  if (apps.length === 0) return null;
  return (
    <section aria-labelledby="phone-apps" className="flex flex-col gap-2">
      <h2 id="phone-apps" className="font-display text-lg font-extrabold">
        On your phone
      </h2>
      <Card className="divide-y-2 divide-border overflow-hidden">
        {apps.map((a) => (
          <Link
            key={a.id}
            to={`/legacy/pairing?app=${encodeURIComponent(a.id)}`}
            className="flex min-h-14 items-center gap-3 px-4 py-2 outline-none hover:bg-secondary focus-visible:bg-secondary"
          >
            <Smartphone className="size-5 shrink-0 text-primary" aria-hidden="true" />
            <span className="flex-1">Connect your phone to {a.name}</span>
            <ChevronRight className="size-5 text-muted-foreground" aria-hidden="true" />
          </Link>
        ))}
      </Card>
    </section>
  );
}

/**
 * HubSettingsCard leads an Admin to settings, naming what needs a look,
 * with the Recovery Kit's missing backup key on a card of its own.
 */
function HubSettingsCard({ user }: { user: User }) {
  const { alerts } = useAlerts();
  const [kitOutdated, setKitOutdated] = React.useState(false);
  React.useEffect(() => {
    if (!user.secondFactor) return;
    api
      .recoveryKit()
      .then((k) => setKitOutdated(!k.backupKeySaved && !!k.backupKey))
      .catch(() => setKitOutdated(false));
  }, [user.secondFactor]);

  let to = "/settings";
  let detail = "Apps, Users, backups and more";
  let warn = false;
  if (!user.secondFactor) {
    to = "/legacy/security";
    detail = "Turn on two-factor sign-in to manage the Hub";
    warn = true;
  } else if (alerts && alerts.length > 0) {
    to = "/settings/alerts";
    detail = alerts.length === 1 ? `1 thing needs a look: ${alerts[0].message}` : `${alerts.length} things need a look`;
    warn = true;
  }
  return (
    <div className="flex flex-col gap-3">
      <NoticeCard to={to} icon={warn ? AlertTriangle : Sparkles} title="Hub settings" detail={detail} />
      {kitOutdated && (
        <NoticeCard
          to="/legacy/recovery-kit"
          icon={ShieldAlert}
          title="Update your Recovery Kit"
          detail="Add your backup key to it, so your backups can be restored"
        />
      )}
    </div>
  );
}

function NoticeCard({ to, icon: Icon, title, detail }: { to: string; icon: LucideIcon; title: string; detail: string }) {
  return (
    <Link
      to={to}
      className="flex items-center gap-3.5 rounded-3xl bg-secondary p-4 outline-none hover:bg-secondary/80 focus-visible:ring-4 focus-visible:ring-ring/40"
    >
      <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-card">
        <Icon className="size-[22px] text-primary" aria-hidden="true" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block font-bold">{title}</span>
        <span className="line-clamp-2 block text-sm text-muted-foreground">{detail}</span>
      </span>
      <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
    </Link>
  );
}
