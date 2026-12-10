import { ArrowRight, CircleCheck, PackageCheck } from "lucide-react";
import * as React from "react";

import { api, ApiError, type AppUpdate, type Update } from "@/api";
import { LoadedView } from "@/components/loaded-view";
import { PageHeader, SectionHeading } from "@/components/page-header";
import { StatusDot } from "@/components/status-dot";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { when } from "@/lib/format";
import { useAction } from "@/lib/use-action";
import { useLoad } from "@/lib/use-load";
import { useReveal } from "@/lib/use-reveal";

const outcomes: Record<Update["outcome"], { text: string; ok: boolean }> = {
  updated: { text: "Updated", ok: true },
  "rolled-back": { text: "Failed, rolled back", ok: false },
  "rollback-failed": { text: "Failed, and rolling back failed", ok: false },
};

/** releaseName names a Release; an empty one is what the Core was installed with. */
function releaseName(v: string | null): string {
  return v ? `OllinOne ${v}` : "The Release it was installed with";
}

/**
 * UpdatesPage is the Release this Hub runs and how updating it went, and
 * the new versions of installed Apps waiting for an Admin's approval, with
 * what changed in each.
 */
export function UpdatesPage() {
  const [release, reloadRelease] = useLoad(() => api.updates());
  const [apps, reloadApps] = useLoad(async () => {
    try {
      return (await api.appUpdates()).updates;
    } catch (err) {
      // A Hub without App updates has nothing to offer.
      if (err instanceof ApiError && err.status === 404) return [];
      throw err;
    }
  });
  const [feedback, setFeedback] = React.useState("");
  const said = useReveal<HTMLDivElement>(feedback);

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Updates" lede="The Release this Hub runs, and new versions of your Apps." />
      <LoadedView value={release} retry={reloadRelease}>
        {(u) => (
          <Card className="flex flex-col gap-3 p-5">
            <div className="flex items-center gap-3">
              <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-secondary">
                <PackageCheck className="size-6 text-primary" aria-hidden="true" />
              </span>
              <div className="min-w-0">
                <p className="text-sm text-muted-foreground">This Hub runs</p>
                <p className="font-display text-xl font-black">
                  {releaseName(u.release)}
                </p>
              </div>
            </div>
            <p className="text-[15px] leading-relaxed text-muted-foreground">
              The Core installs OllinOne updates by itself every night, and rolls an update back if the Hub does not
              start properly with it. Debian security updates install by themselves too. Checking for updates is the
              only time the Core contacts OllinOne, and it sends nothing about you.
            </p>
            {u.checkError ? (
              <Alert variant="destructive">
                The last check for updates{u.checkedAt && <>, {when(u.checkedAt)},</>} failed: {u.checkError}
              </Alert>
            ) : (
              <p className="text-sm text-muted-foreground">
                {u.checkedAt ? `Last checked ${when(u.checkedAt)}.` : "The Core has not checked for updates yet."}
              </p>
            )}
          </Card>
        )}
      </LoadedView>

      <section aria-labelledby="app-updates" className="flex flex-col gap-3">
        <SectionHeading id="app-updates" title="App updates" />
        <div ref={said} className="empty:hidden">
          {feedback && <Alert>{feedback}</Alert>}
        </div>
        <LoadedView value={apps} retry={reloadApps}>
          {(list) =>
            list.length === 0 ? (
              <Card className="flex items-center gap-3 p-4">
                <CircleCheck className="size-5 shrink-0 text-primary" aria-hidden="true" />
                <p>Every App is up to date.</p>
              </Card>
            ) : (
              <ul className="flex flex-col gap-3">
                {list.map((u) => (
                  <AppUpdateItem
                    key={u.appId}
                    update={u}
                    onUpdated={async (text) => {
                      setFeedback(text);
                      await reloadApps();
                    }}
                  />
                ))}
              </ul>
            )
          }
        </LoadedView>
      </section>

      {release.state === "loaded" && <ReleaseHistory history={release.data.history} />}
    </div>
  );
}

/** AppUpdateItem offers one App's new version, with its notes, for the Admin to approve. */
function AppUpdateItem({ update: u, onUpdated }: { update: AppUpdate; onUpdated: (feedback: string) => Promise<void> }) {
  const action = useAction(async () => {
    await api.updateApp(u.appId, u.version);
    await onUpdated(`${u.name} was updated to ${u.version}.`);
  });
  return (
    <li>
      <Card className="flex flex-col gap-3 p-4">
        <div>
          <p className="font-display text-lg font-extrabold">{u.name}</p>
          <p className="flex flex-wrap items-center gap-1.5 text-sm text-muted-foreground">
            <span>{u.from}</span>
            <ArrowRight className="size-4" aria-label="to" />
            <span className="font-semibold text-foreground">{u.version}</span>
          </p>
        </div>
        <div className="rounded-2xl bg-secondary p-3.5">
          <p className="mb-1 text-sm font-semibold">What changed</p>
          <p className="text-[15px] leading-relaxed break-words whitespace-pre-line">
            {u.changes || "The App Author did not say what changed."}
          </p>
        </div>
        {action.error && <Alert variant="destructive">{action.error}</Alert>}
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <Button type="button" disabled={action.pending} onClick={() => void action.run()}>
            {action.pending ? "Updating…" : `Update to ${u.version}`}
          </Button>
          <p className="text-sm text-muted-foreground">
            The Hub backs the App up just before updating it, so the update can be rolled back from Apps.
          </p>
        </div>
      </Card>
    </li>
  );
}

/** ReleaseHistory is how each update of the Release went. */
function ReleaseHistory({ history }: { history: Update[] }) {
  return (
    <section aria-labelledby="release-history" className="flex flex-col gap-3">
      <SectionHeading id="release-history" title="Release history" />
      {history.length === 0 ? (
        <p className="text-muted-foreground">No updates yet.</p>
      ) : (
        <Card className="overflow-hidden">
          <ul className="divide-y-2 divide-border">
            {history.map((e) => (
              <HistoryItem key={`${e.startedAt}/${e.to}`} entry={e} />
            ))}
          </ul>
        </Card>
      )}
    </section>
  );
}

function HistoryItem({ entry: e }: { entry: Update }) {
  const outcome = outcomes[e.outcome] ?? { text: e.outcome, ok: false };
  const details = e.reason ?? e.notes;
  return (
    <li className="flex gap-3 px-4 py-3">
      <StatusDot tone={outcome.ok ? "ok" : "failed"} />
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-1.5 font-semibold">
          <span>{releaseName(e.from)}</span>
          <ArrowRight className="size-4 text-muted-foreground" aria-label="to" />
          <span>{releaseName(e.to)}</span>
        </p>
        <p className="text-sm text-muted-foreground">
          {outcome.text}, {when(e.finishedAt)}
        </p>
        {details && <p className="mt-1 text-sm break-words whitespace-pre-line">{details}</p>}
      </div>
    </li>
  );
}
