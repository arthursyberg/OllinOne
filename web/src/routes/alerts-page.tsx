import { AlertTriangle, ChevronRight, PartyPopper } from "lucide-react";
import { Link } from "react-router";

import { api, type Alert } from "@/api";
import { Illustration } from "@/components/illustration";
import { LoadedView } from "@/components/loaded-view";
import { PageHeader } from "@/components/page-header";
import { Card } from "@/components/ui/card";
import { when } from "@/lib/format";
import { useLoad } from "@/lib/use-load";

const backups = { to: "/settings/backups", label: "Go to Backups" };
const updates = { to: "/settings/updates", label: "Go to Updates" };
const apps = { to: "/settings/apps", label: "Go to Apps" };

/** Where an Alert of each kind (internal/alerts) can be dealt with; kinds not listed have no one place. */
const sectionFor: Record<string, { to: string; label: string } | undefined> = {
  backup_failed: backups,
  backup_overdue: backups,
  test_restore_failed: backups,
  restore_failed: backups,
  update_rolled_back: updates,
  update_rollback_failed: updates,
  app_unhealthy: apps,
};

/**
 * AlertsPage lists what the Hub has raised for Admins to look at. An Alert
 * clears by itself once what raised it is fixed.
 */
export function AlertsPage() {
  const [alerts, reload] = useLoad(async () => (await api.alerts()).alerts);
  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Alerts" lede="What the Hub needs you to look at. Each one clears by itself once it is fixed." />
      <LoadedView value={alerts} retry={reload}>
        {(list) =>
          list.length === 0 ? (
            <Card className="flex flex-col items-center gap-2 px-6 py-8 text-center">
              <Illustration icon={PartyPopper} className="mb-2" />
              <p className="font-display text-xl font-black">Nothing needs a look</p>
              <p className="text-muted-foreground">Your Hub is doing fine. Alerts show up here, and on the bell at the top.</p>
            </Card>
          ) : (
            <ul className="flex flex-col gap-3">
              {list.map((a) => (
                <AlertItem key={`${a.kind}/${a.subject}`} alert={a} />
              ))}
            </ul>
          )
        }
      </LoadedView>
    </div>
  );
}

function AlertItem({ alert }: { alert: Alert }) {
  const go = sectionFor[alert.kind];
  return (
    <li>
      <Card className="flex gap-3.5 p-4">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
          <AlertTriangle className="size-5 text-primary" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="leading-snug font-semibold break-words">{alert.message}</p>
          <p className="mt-1 text-sm text-muted-foreground">
            Since {when(alert.raisedAt)}
            {alert.updatedAt !== alert.raisedAt && <> · last seen {when(alert.updatedAt)}</>}
          </p>
          {go && (
            <Link
              to={go.to}
              className="mt-2 inline-flex min-h-9 items-center gap-1 rounded-full text-[15px] font-semibold text-link hover:underline"
            >
              {go.label}
              <ChevronRight className="size-4" aria-hidden="true" />
            </Link>
          )}
        </div>
      </Card>
    </li>
  );
}
