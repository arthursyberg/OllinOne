import { ChevronRight, ExternalLink, FileText, Play, RotateCcw, RotateCw, Square, Store, Trash2 } from "lucide-react";
import * as React from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";

import { api, ApiError, type AppRestriction, type AppStatus, type KeptData, type LogLine } from "@/api";
import { SourceBadge, StateBadge, stateText, Tag } from "@/components/app-badges";
import { AppIcon } from "@/components/app-icon";
import { Dialog } from "@/components/dialog";
import { BackLink, PageHeader } from "@/components/page-header";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Working } from "@/components/working";
import { byteSize, dateTime } from "@/lib/app-format";
import { useAction } from "@/lib/use-action";
import { cn } from "@/lib/utils";
import { errorText } from "@/session";

/** Outcome is what the Apps screen says on arrival, such as how an Uninstall went. */
interface Outcome {
  text: string;
  error?: boolean;
}

type Row = { app: AppStatus; restriction: AppRestriction } | { id: string; name: string; icon: string; failed: string };

/**
 * AppsPage is the running Apps: each installed App's state and health,
 * leading to its own page, and the App Data that Uninstalled Apps kept.
 */
export function AppsPage() {
  const location = useLocation();
  const navigate = useNavigate();
  // An outcome (after an Uninstall) shows once: reloading the page drops it.
  const [outcome] = React.useState(() => (location.state as { outcome?: Outcome } | null)?.outcome);
  React.useEffect(() => {
    if (!outcome) return;
    window.scrollTo(0, 0);
    navigate(".", { replace: true, state: null });
  }, [outcome, navigate]);
  const [rows, setRows] = React.useState<Row[] | null>(null);
  const [error, setError] = React.useState("");
  const [reload, setReload] = React.useState(0);

  React.useEffect(() => {
    let cancelled = false;
    setError("");
    api
      .allApps()
      .then(({ apps }) =>
        Promise.all(
          apps.map((a) =>
            Promise.all([api.appStatus(a.id), api.appRestriction(a.id)])
              .then(([{ app }, restriction]): Row => ({ app, restriction }))
              .catch((err): Row => ({ id: a.id, name: a.name, icon: a.icon, failed: errorText(err) })),
          ),
        ),
      )
      .then((rows) => !cancelled && setRows(rows))
      .catch((err) => !cancelled && setError(errorText(err)));
    return () => {
      cancelled = true;
    };
  }, [reload]);

  return (
    <div className="flex flex-col gap-8">
      <section>
        <PageHeader
          title="Apps"
          lede="The Apps installed on this Hub, whether they are running and healthy, and who may open them."
          actions={
            <Button asChild variant="secondary" size="sm">
              <Link to="/settings/shop">
                <Store className="size-4" aria-hidden="true" />
                Shop
              </Link>
            </Button>
          }
        />
        {outcome && (
          <Alert variant={outcome.error ? "destructive" : "default"} className="mb-4">
            {outcome.text}
          </Alert>
        )}
        {error && (
          <div className="flex flex-col items-start gap-3">
            <Alert variant="destructive">The installed Apps could not be loaded. {error}</Alert>
            <Button variant="secondary" onClick={() => setReload((n) => n + 1)}>
              <RotateCw aria-hidden="true" />
              Try again
            </Button>
          </div>
        )}
        {!error && rows === null && (
          <div className="flex flex-col gap-2" role="status" aria-label="Loading the installed Apps">
            {[0, 1, 2].map((i) => (
              <div key={i} className="h-20 animate-pulse rounded-2xl bg-muted" />
            ))}
          </div>
        )}
        {rows !== null && rows.length === 0 && (
          <Card className="flex flex-col items-start gap-3 p-6">
            <p className="font-display text-lg font-black">No Apps installed yet</p>
            <p className="text-muted-foreground">Find Apps for your household in the Shop.</p>
            <Button asChild>
              <Link to="/settings/shop">Browse the Shop</Link>
            </Button>
          </Card>
        )}
        {rows !== null && rows.length > 0 && (
          <ul className="divide-y-2 divide-border overflow-hidden rounded-2xl border-2 border-border bg-card" aria-label="Installed Apps">
            {rows.map((r) => (
              <li key={"app" in r ? r.app.id : r.id}>
                <AppRow row={r} />
              </li>
            ))}
          </ul>
        )}
      </section>
      <KeptDataSection />
    </div>
  );
}

/** whoCanOpen says who an App's Restriction lets open it. */
function whoCanOpen(r: AppRestriction): string {
  if (!r.restricted) return "Every User can open it";
  return r.users.length === 0 ? "Nobody can open it" : `Only ${r.users.join(", ")} can open it`;
}

function AppRow({ row }: { row: Row }) {
  const id = "app" in row ? row.app.id : row.id;
  const name = "app" in row ? row.app.name : row.name;
  const icon = "app" in row ? row.app.icon : row.icon;
  return (
    <Link
      to={encodeURIComponent(id)}
      className="flex min-h-20 items-center gap-3.5 px-4 py-3 outline-none hover:bg-secondary focus-visible:bg-secondary"
    >
      <AppIcon id={id} name={name} src={icon} className="size-12 rounded-2xl shadow-none [&_span]:text-xl" />
      <span className="min-w-0 flex-1">
        <span className="block truncate font-semibold">
          {name}
          {"app" in row && <span className="font-normal text-muted-foreground"> {row.app.version}</span>}
        </span>
        <span className="mt-1 flex flex-wrap gap-1.5">
          {"app" in row ? (
            <>
              <StateBadge status={row.app} />
              {row.app.update && <Tag className="bg-primary text-primary-foreground">Update to {row.app.update.version}</Tag>}
            </>
          ) : (
            <span className="text-sm text-destructive">{row.failed}</span>
          )}
        </span>
        {"app" in row && (
          <span className="mt-1 block truncate text-sm text-muted-foreground">{whoCanOpen(row.restriction)}</span>
        )}
      </span>
      <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
    </Link>
  );
}

/** KeptDataSection lists the App Data Uninstalled Apps kept, each to install again or Purge. */
function KeptDataSection() {
  const [kept, setKept] = React.useState<KeptData[] | null>(null);
  const [error, setError] = React.useState("");
  const [purging, setPurging] = React.useState<KeptData | null>(null);
  const [purged, setPurged] = React.useState("");
  const load = React.useCallback(() => {
    api
      .keptData()
      .then(({ keptData }) => {
        setKept(keptData);
        setError("");
      })
      .catch((err) => setError(errorText(err)));
  }, []);
  React.useEffect(load, [load]);

  return (
    <section aria-labelledby="kept-data">
      <h2 id="kept-data" className="font-display text-xl font-black">
        Kept App Data
      </h2>
      <p className="mt-1 mb-3 max-w-prose text-muted-foreground">
        An Uninstalled App keeps its App Data, so installing it again from the Shop picks up where it left off. Purge it
        to destroy it for good.
      </p>
      {purged && <Alert className="mb-3">{purged}</Alert>}
      {error && <Alert variant="destructive">The kept App Data could not be loaded. {error}</Alert>}
      {!error && kept === null && <div className="h-16 animate-pulse rounded-2xl bg-muted" role="status" aria-label="Loading" />}
      {kept !== null && kept.length === 0 && (
        <p className="rounded-2xl bg-secondary px-4 py-3 text-[15px]">No App Data is kept. Apps you Uninstall keep theirs here.</p>
      )}
      {kept !== null && kept.length > 0 && (
        <ul className="divide-y-2 divide-border rounded-2xl border-2 border-border bg-card">
          {kept.map((k) => (
            <li key={k.appId} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <span className="min-w-52 flex-1">
                <span className="block font-semibold">{k.name}</span>
                <span className="block text-sm text-muted-foreground">
                  {k.bytes === null ? "Size unknown" : byteSize(k.bytes)}
                  {k.uninstalledAt && ` · Uninstalled ${dateTime(k.uninstalledAt)}`}
                </span>
              </span>
              <span className="flex gap-2">
                <Button asChild variant="secondary" size="sm">
                  <Link to={`/settings/shop/${encodeURIComponent(k.appId)}`}>Install again</Link>
                </Button>
                <Button variant="outline" size="sm" className="text-destructive" onClick={() => setPurging(k)}>
                  Purge…
                </Button>
              </span>
            </li>
          ))}
        </ul>
      )}
      {purging && (
        <PurgeDialog
          kept={purging}
          onClose={() => setPurging(null)}
          onPurged={() => {
            setPurged(`The App Data of ${purging.name} was Purged.`);
            setPurging(null);
            load();
          }}
        />
      )}
    </section>
  );
}

function PurgeDialog({ kept, onClose, onPurged }: { kept: KeptData; onClose: () => void; onPurged: () => void }) {
  const [typed, setTyped] = React.useState("");
  const purge = useAction(async () => {
    await api.purge(kept.appId, typed);
    onPurged();
  });
  return (
    <Dialog
      open
      onClose={onClose}
      busy={purge.pending}
      title={`Purge the App Data of ${kept.name}?`}
      description={
        <>
          This destroys the App Data {kept.name} kept{kept.bytes === null ? "" : ` (${byteSize(kept.bytes)})`} for good: its
          databases, files and secrets, and who may open it. <strong className="text-foreground">It cannot be brought back</strong>,
          and installing {kept.name} again starts it empty.
        </>
      }
    >
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void purge.run();
        }}
      >
        <ConfirmName name={kept.name} value={typed} onChange={setTyped} disabled={purge.pending} />
        {purge.pending && <Working>Purging the App Data of {kept.name}…</Working>}
        {purge.error && <Alert variant="destructive">{purge.error}</Alert>}
        <DialogActions>
          <Button type="button" variant="secondary" onClick={onClose} disabled={purge.pending}>
            Cancel
          </Button>
          <Button type="submit" variant="destructive" disabled={purge.pending || typed !== kept.name}>
            Purge for good
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}

/** ConfirmName asks the Admin to type the App's name before a Purge, which the Hub checks too. */
function ConfirmName({
  name,
  value,
  onChange,
  disabled,
}: {
  name: string;
  value: string;
  onChange: (v: string) => void;
  disabled?: boolean;
}) {
  const id = React.useId();
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>
        Type <span className="rounded-md bg-secondary px-1.5 py-0.5 font-mono">{name}</span> to confirm
      </Label>
      <Input
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete="off"
        autoCapitalize="off"
        spellCheck={false}
        disabled={disabled}
        required
      />
    </div>
  );
}

function DialogActions({ children }: { children: React.ReactNode }) {
  return <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">{children}</div>;
}

/**
 * AppPage manages one installed App: its state, health and logs, stopping
 * and starting it, its updates, who may open it, and Uninstalling it.
 */
export function AppPage() {
  const { id = "" } = useParams();
  const [st, setSt] = React.useState<AppStatus | null>(null);
  const [error, setError] = React.useState<{ text: string; missing: boolean } | null>(null);
  const load = React.useCallback(
    () =>
      api
        .appStatus(id)
        .then(({ app }) => {
          setSt(app);
          setError(null);
        })
        .catch((err) => setError({ text: errorText(err), missing: err instanceof ApiError && err.status === 404 })),
    [id],
  );
  React.useEffect(() => {
    void load();
  }, [load]);
  // The App opens at its top, not wherever the list was scrolled to.
  React.useEffect(() => window.scrollTo(0, 0), [id]);
  const back = { to: "/settings/apps", label: "Apps" };

  if (error && !st) {
    return (
      <div className="flex flex-col gap-3">
        <BackLink {...back} />
        <Alert variant="destructive">{error.missing ? "This App is not installed." : error.text}</Alert>
      </div>
    );
  }
  if (!st) {
    return (
      <div className="flex flex-col gap-3" role="status" aria-label="Loading the App">
        <BackLink {...back} />
        <div className="h-24 animate-pulse rounded-2xl bg-muted" />
        <div className="h-40 animate-pulse rounded-2xl bg-muted" />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <BackLink {...back} />
        <div className="flex flex-wrap items-center gap-4">
          <AppIcon id={st.id} name={st.name} src={st.icon} />
          <div className="min-w-0 flex-1">
            <h2 className="font-display text-[26px] leading-8 font-black tracking-tight break-words">{st.name}</h2>
            <p className="text-muted-foreground">
              Version {st.version}
            </p>
            <div className="mt-1.5 flex flex-wrap gap-1.5">
              <StateBadge status={st} />
              <SourceBadge unreviewed={st.source === "community"} />
            </div>
          </div>
          <Button asChild variant="secondary" className="w-full sm:w-auto">
            <a href={st.url}>
              Open
              <ExternalLink aria-hidden="true" />
            </a>
          </Button>
        </div>
      </div>
      {error && <Alert variant="destructive">The state shown may be out of date. {error.text}</Alert>}
      <RunningCard st={st} onChange={setSt} />
      <VersionCard st={st} onChange={load} />
      <RestrictionCard appId={st.id} />
      <LogsCard appId={st.id} onLoaded={() => void load()} />
      <UninstallCard st={st} />
    </div>
  );
}

function CardSection({ title, children, className }: { title: string; children: React.ReactNode; className?: string }) {
  const id = React.useId();
  return (
    <section aria-labelledby={id}>
      <h3 id={id} className="mb-2 font-display text-lg font-extrabold">
        {title}
      </h3>
      <Card className={cn("flex flex-col gap-4 p-5", className)}>{children}</Card>
    </section>
  );
}

/** RunningCard is the App's state and health, with stopping, starting and restarting it. */
function RunningCard({ st, onChange }: { st: AppStatus; onChange: (st: AppStatus) => void }) {
  const [busy, setBusy] = React.useState<"" | "stop" | "start" | "restart">("");
  const act = useAction(async (action: "stop" | "start" | "restart") => {
    setBusy(action);
    try {
      onChange((await api.appAction(st.id, action)).app);
    } finally {
      setBusy("");
    }
  });
  const facts: [string, string][] = [
    ["State", stateText({ state: st.state, health: "unknown" })],
    ["Health", st.health === "healthy" ? "Healthy" : st.health === "unhealthy" ? "Unhealthy" : "No health check"],
    ["Crashes since it started", String(st.restarts)],
    ["App Data", byteSize(st.dataBytes)],
  ];
  return (
    <CardSection title="Running">
      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 sm:grid-cols-4">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt className="text-sm text-muted-foreground">{k}</dt>
            <dd className="font-semibold">{v}</dd>
          </div>
        ))}
      </dl>
      {st.healthDetail && (
        <p className="rounded-2xl bg-secondary px-4 py-3 text-[15px]">
          <span className="font-semibold">Health check: </span>
          {st.healthDetail}
        </p>
      )}
      {busy && <Working>{busy === "stop" ? "Stopping" : busy === "start" ? "Starting" : "Restarting"} {st.name}…</Working>}
      {act.error && <Alert variant="destructive">{act.error}</Alert>}
      <div className="flex flex-wrap gap-2">
        {st.state === "stopped" ? (
          <Button variant="secondary" onClick={() => void act.run("start")} disabled={act.pending}>
            <Play aria-hidden="true" />
            Start
          </Button>
        ) : (
          <Button variant="secondary" onClick={() => void act.run("stop")} disabled={act.pending}>
            <Square aria-hidden="true" />
            Stop
          </Button>
        )}
        <Button variant="secondary" onClick={() => void act.run("restart")} disabled={act.pending}>
          <RotateCw aria-hidden="true" />
          Restart
        </Button>
      </div>
    </CardSection>
  );
}

/**
 * VersionCard offers a newer version of the App for the Admin to approve,
 * with what changed, and rolling back its last update. Nothing updates
 * without the Admin pressing the button.
 */
function VersionCard({ st, onChange }: { st: AppStatus; onChange: () => Promise<void> }) {
  const [confirmRollback, setConfirmRollback] = React.useState(false);
  const [done, setDone] = React.useState("");
  // Whether a step worked or failed, what is on offer may have changed.
  const update = useAction(async (version: string) => {
    setDone("");
    rollback.setError("");
    try {
      await api.updateApp(st.id, version);
      setDone(`${st.name} was updated to ${version}.`);
    } finally {
      await onChange();
    }
  });
  const rollback = useAction(async (version: string) => {
    setDone("");
    update.setError("");
    try {
      await api.rollBackApp(st.id);
      setDone(`${st.name} was rolled back to ${version}.`);
    } finally {
      setConfirmRollback(false);
      await onChange();
    }
  });
  const error = update.error || rollback.error;
  if (!st.update && !st.rollback && !done && !error) return null;
  return (
    <CardSection title="Version">
      {done && <Alert>{done}</Alert>}
      {error && <Alert variant="destructive">{error}</Alert>}
      {st.update && (
        <div className="flex flex-col gap-3">
          <p>
            <span className="font-semibold">Version {st.update.version} is available</span>{" "}
            <span className="text-muted-foreground">(this is {st.update.from}).</span>
          </p>
          <div className="rounded-2xl bg-secondary px-4 py-3 text-[15px] whitespace-pre-line">
            <p className="mb-1 font-semibold">What changed</p>
            {st.update.changes || "The App Author did not say what changed."}
          </div>
          <p className="text-sm text-muted-foreground">
            The Hub backs {st.name} up just before updating it, so you can roll the update back.
          </p>
          {update.pending && (
            <Working>
              Backing {st.name} up, then updating it to {st.update.version}. This can take a few minutes.
            </Working>
          )}
          <Button className="self-start" onClick={() => void update.run(st.update!.version)} disabled={update.pending || rollback.pending}>
            {update.pending ? "Updating…" : `Update to ${st.update.version}`}
          </Button>
        </div>
      )}
      {st.update && st.rollback && <hr className="border-t-2 border-border" />}
      {st.rollback && (
        <div className="flex flex-col gap-3">
          <p>
            Updated from {st.rollback.version} on {dateTime(st.rollback.updatedAt)}.
          </p>
          <Button
            variant="outline"
            className="self-start"
            onClick={() => setConfirmRollback(true)}
            disabled={update.pending || rollback.pending}
          >
            <RotateCcw aria-hidden="true" />
            Roll back to {st.rollback.version}…
          </Button>
          <Dialog
            open={confirmRollback}
            onClose={() => setConfirmRollback(false)}
            busy={rollback.pending}
            title={`Roll ${st.name} back to ${st.rollback.version}?`}
            description={
              <>
                Rolling back restores the backup taken just before the update, on {dateTime(st.rollback.updatedAt)}.{" "}
                <strong className="text-foreground">Everything changed in {st.name} since then is lost.</strong>
              </>
            }
          >
            <div className="flex flex-col gap-4">
              {rollback.pending && <Working>Restoring the backup and rolling {st.name} back…</Working>}
              <DialogActions>
                <Button variant="secondary" onClick={() => setConfirmRollback(false)} disabled={rollback.pending}>
                  Cancel
                </Button>
                <Button variant="destructive" onClick={() => void rollback.run(st.rollback!.version)} disabled={rollback.pending}>
                  Roll back
                </Button>
              </DialogActions>
            </div>
          </Dialog>
        </div>
      )}
    </CardSection>
  );
}

/**
 * RestrictionCard sets the App's Restriction: every User may open it, or
 * only those ticked. Users left out don't see it and are refused at
 * sign-in to it.
 */
function RestrictionCard({ appId }: { appId: string }) {
  const [saved, setSaved] = React.useState<AppRestriction | null>(null);
  const [draft, setDraft] = React.useState<AppRestriction | null>(null);
  const [usernames, setUsernames] = React.useState<string[]>([]);
  const [loadError, setLoadError] = React.useState("");
  const [justSaved, setJustSaved] = React.useState(false);
  React.useEffect(() => {
    Promise.all([api.appRestriction(appId), api.users()])
      .then(([r, { users }]) => {
        setSaved(r);
        setDraft(r);
        setUsernames(users.map((u) => u.username));
      })
      .catch((err) => setLoadError(errorText(err)));
  }, [appId]);
  const save = useAction(async () => {
    if (!draft) return;
    const r = await api.setAppRestriction(appId, draft);
    setSaved(r);
    setDraft(r);
    setJustSaved(true);
  });
  const group = React.useId();

  if (loadError) {
    return (
      <CardSection title="Who can open it">
        <Alert variant="destructive">{loadError}</Alert>
      </CardSection>
    );
  }
  if (!saved || !draft) {
    return (
      <CardSection title="Who can open it">
        <div className="h-24 animate-pulse rounded-2xl bg-muted" role="status" aria-label="Loading" />
      </CardSection>
    );
  }
  const changed = draft.restricted !== saved.restricted || [...draft.users].sort().join() !== [...saved.users].sort().join();
  const edit = (r: AppRestriction) => {
    setDraft(r);
    setJustSaved(false);
  };
  return (
    <CardSection title="Who can open it">
      <p className="text-muted-foreground">{whoCanOpen(saved)}. Users who can't open it don't see it on their home screen.</p>
      <fieldset className="flex flex-col gap-1" disabled={save.pending}>
        <legend className="sr-only">Who can open it</legend>
        <label className="flex min-h-11 cursor-pointer items-center gap-3 font-semibold">
          <input
            type="radio"
            name={group}
            className="size-5 accent-primary"
            checked={!draft.restricted}
            onChange={() => edit({ ...draft, restricted: false })}
          />
          Every User
        </label>
        <label className="flex min-h-11 cursor-pointer items-center gap-3 font-semibold">
          <input
            type="radio"
            name={group}
            className="size-5 accent-primary"
            checked={draft.restricted}
            onChange={() => edit({ ...draft, restricted: true })}
          />
          Only the Users I pick
        </label>
        {draft.restricted && (
          <ul className="mt-1 ml-8 grid gap-1 sm:grid-cols-2" aria-label="Users who can open it">
            {usernames.map((u) => (
              <li key={u}>
                <label className="flex min-h-11 cursor-pointer items-center gap-3 rounded-xl px-2 hover:bg-secondary">
                  <input
                    type="checkbox"
                    className="size-5 accent-primary"
                    checked={draft.users.includes(u)}
                    onChange={(e) =>
                      edit({
                        ...draft,
                        users: e.target.checked ? [...draft.users, u] : draft.users.filter((x) => x !== u),
                      })
                    }
                  />
                  <span className="truncate">{u}</span>
                </label>
              </li>
            ))}
          </ul>
        )}
      </fieldset>
      {save.error && <Alert variant="destructive">{save.error}</Alert>}
      {justSaved && <Alert>Saved.</Alert>}
      <Button className="self-start" onClick={() => void save.run()} disabled={!changed || save.pending}>
        {save.pending ? "Saving…" : "Save"}
      </Button>
    </CardSection>
  );
}

/** LogsCard shows the App's recent log lines, from all its containers. */
function LogsCard({ appId, onLoaded }: { appId: string; onLoaded: () => void }) {
  const [lines, setLines] = React.useState<LogLine[] | null>(null);
  const load = useAction(async () => {
    setLines((await api.appLogs(appId)).lines);
    // Reading the logs is usually about a problem: show the state alongside.
    onLoaded();
  });
  const end = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    if (lines && end.current) end.current.scrollTop = end.current.scrollHeight;
  }, [lines]);
  return (
    <CardSection title="Logs">
      <p className="text-muted-foreground">The last 200 lines the App wrote, newest at the bottom.</p>
      {load.error && <Alert variant="destructive">{load.error}</Alert>}
      {lines !== null && (
        <div
          ref={end}
          tabIndex={0}
          role="log"
          aria-label="Logs"
          className="max-h-96 overflow-auto rounded-xl bg-[#1d1512] p-3 font-mono text-xs leading-relaxed text-[#fbeee4] outline-none focus-visible:ring-4 focus-visible:ring-ring/40"
        >
          {lines.length === 0 ? (
            <p>No logs yet.</p>
          ) : (
            lines.map((l, i) => (
              <p key={i} className="wrap-anywhere whitespace-pre-wrap">
                <span className="opacity-70">
                  {new Date(l.time).toLocaleString()} {l.container}{" "}
                </span>
                <span className={cn(l.stream === "stderr" && "text-[#ff9e84]")}>{l.text}</span>
              </p>
            ))
          )}
        </div>
      )}
      <Button variant="secondary" className="self-start" onClick={() => void load.run()} disabled={load.pending}>
        <FileText aria-hidden="true" />
        {load.pending ? "Loading…" : lines === null ? "Show logs" : "Refresh logs"}
      </Button>
    </CardSection>
  );
}

/**
 * UninstallCard Uninstalls the App, keeping its App Data unless the Admin
 * also chooses to Purge it and types the App's name.
 */
function UninstallCard({ st }: { st: AppStatus }) {
  const navigate = useNavigate();
  const [open, setOpen] = React.useState(false);
  const [purge, setPurge] = React.useState(false);
  const [typed, setTyped] = React.useState("");
  const leave = (outcome: Outcome) => navigate("/settings/apps", { state: { outcome } });
  const uninstall = useAction(async () => {
    try {
      await api.uninstall(st.id, purge, purge ? typed : "");
    } catch (err) {
      // The App is Uninstalled all the same: show where it now stands.
      if (err instanceof ApiError && (err.code === "purge_failed" || err.code === "uninstall_incomplete")) {
        leave({ text: `${st.name} was Uninstalled, but: ${err.message}`, error: true });
        return;
      }
      throw err;
    }
    leave({
      text: purge
        ? `${st.name} was Uninstalled and its App Data Purged.`
        : `${st.name} was Uninstalled. Its App Data is kept below until you install it again or Purge it.`,
    });
  });
  const close = () => {
    setOpen(false);
    setPurge(false);
    setTyped("");
    uninstall.setError("");
  };
  const size = byteSize(st.dataBytes);
  return (
    <section aria-labelledby="uninstall">
      <h3 id="uninstall" className="mb-2 font-display text-lg font-extrabold">
        Uninstall
      </h3>
      <Card className="flex flex-col gap-3 border-destructive/30 p-5">
        <p className="text-muted-foreground">
          Uninstalling removes {st.name} from the Hub and from everyone's home screen. Its App Data ({size}) is kept, so
          installing it again picks it back up.
        </p>
        <Button variant="outline" className="self-start text-destructive" onClick={() => setOpen(true)}>
          <Trash2 aria-hidden="true" />
          Uninstall {st.name}…
        </Button>
      </Card>
      <Dialog
        open={open}
        onClose={close}
        busy={uninstall.pending}
        title={`Uninstall ${st.name}?`}
        description={
          <>
            {st.name} stops and leaves everyone's home screen, and its settings go. Its App Data (
            {size}) is kept unless you Purge it.
          </>
        }
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void uninstall.run();
          }}
        >
          <label className="flex cursor-pointer items-start gap-3 rounded-2xl border-2 border-border p-3">
            <input
              type="checkbox"
              className="mt-0.5 size-5 shrink-0 accent-destructive"
              checked={purge}
              disabled={uninstall.pending}
              onChange={(e) => setPurge(e.target.checked)}
            />
            <span>
              <span className="block font-semibold">Also Purge its App Data</span>
              <span className="block text-sm text-muted-foreground">
                Destroys {size} of databases, files and secrets, and who may open it, for good. It cannot be brought back.
              </span>
            </span>
          </label>
          {purge && <ConfirmName name={st.name} value={typed} onChange={setTyped} disabled={uninstall.pending} />}
          {uninstall.pending && <Working>{purge ? "Uninstalling and Purging" : "Uninstalling"} {st.name}…</Working>}
          {uninstall.error && <Alert variant="destructive">{uninstall.error}</Alert>}
          <DialogActions>
            <Button type="button" variant="secondary" onClick={close} disabled={uninstall.pending}>
              Cancel
            </Button>
            <Button type="submit" variant="destructive" disabled={uninstall.pending || (purge && typed !== st.name)}>
              {purge ? "Uninstall and Purge" : "Uninstall, keep App Data"}
            </Button>
          </DialogActions>
        </form>
      </Dialog>
    </section>
  );
}
