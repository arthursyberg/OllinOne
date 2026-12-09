import { AlertTriangle, ChevronRight, PartyPopper } from "lucide-react";
import { Link } from "react-router";

import { api, type Alert } from "@/api";
import { Illustration } from "@/components/illustration";
import { LoadedView, SectionPage, useLoad, when } from "@/components/section-page";
import { Card } from "@/components/ui/card";

/** The settings section where an Alert of each kind can be dealt with. */
function sectionFor(kind: string): { to: string; label: string } | null {
  if (kind.startsWith("backup_") || kind === "test_restore_failed" || kind === "restore_failed")
    return { to: "/settings/backups", label: "Go to Backups" };
  if (kind.startsWith("update_")) return { to: "/settings/updates", label: "Go to Updates" };
  if (kind.startsWith("app_")) return { to: "/settings/apps", label: "Go to Apps" };
  if (kind.startsWith("tunnel_")) return { to: "/settings/tunnel", label: "Go to Tunnel" };
  return null;
}

/**
 * AlertsPage lists what the Hub has raised for Admins to look at. An Alert
 * clears by itself once what raised it is fixed.
 */
export function AlertsPage() {
  const [alerts] = useLoad(async () => (await api.alerts()).alerts);
  return (
    <SectionPage title="Alerts" lede="What the Hub needs you to look at. Each one clears by itself once it is fixed.">
      <LoadedView value={alerts}>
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
    </SectionPage>
  );
}

function AlertItem({ alert }: { alert: Alert }) {
  const go = sectionFor(alert.kind);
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
              className="mt-2 inline-flex min-h-9 items-center gap-1 text-[15px] font-semibold text-link outline-none hover:underline focus-visible:underline"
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
