import { Check, LockKeyhole, Users } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

import { api, type AppRestriction, type InstalledApp } from "@/api";
import { AppIcon } from "@/components/app-icon";
import { LoadFailed } from "@/components/load-failed";
import { PageHeading } from "@/components/page-heading";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { restrictionSummary } from "@/lib/people";
import { useAction } from "@/lib/use-action";
import { cn } from "@/lib/utils";
import { errorText } from "@/session";

type Data =
  | { state: "loading" }
  | { state: "failed"; message: string }
  | { state: "loaded"; apps: InstalledApp[]; usernames: string[] };

/**
 * RestrictionsPage shows who may open each installed App, and lets an
 * Admin choose: every User, or only the Users they tick. Anyone left out
 * does not see the App and is refused when signing in to it.
 */
export function RestrictionsPage() {
  const [data, setData] = React.useState<Data>({ state: "loading" });
  const load = React.useCallback(() => {
    setData({ state: "loading" });
    Promise.all([api.allApps(), api.users()])
      .then(([{ apps }, { users }]) => setData({ state: "loaded", apps, usernames: users.map((u) => u.username) }))
      .catch((err) => setData({ state: "failed", message: errorText(err) }));
  }, []);
  React.useEffect(load, [load]);

  return (
    <div>
      <PageHeading
        title="Restrictions"
        lede="Who may open each App. Anyone left out does not see it on their home screen and cannot sign in to it."
      />
      {data.state === "loading" && (
        <div className="flex flex-col gap-3" role="status" aria-label="Loading the Apps">
          {Array.from({ length: 3 }, (_, i) => (
            <div key={i} className="h-20 animate-pulse rounded-2xl bg-muted" />
          ))}
        </div>
      )}
      {data.state === "failed" && (
        <LoadFailed message={`The Apps could not be loaded. ${data.message}`} retry={load} />
      )}
      {data.state === "loaded" && data.apps.length === 0 && (
        <Card className="flex flex-col items-start gap-3 p-6">
          <LockKeyhole className="size-8 text-primary" aria-hidden="true" />
          <p className="text-muted-foreground">No Apps are installed yet, so there is nothing to restrict.</p>
          <Button asChild variant="secondary">
            <Link to="/settings/shop">Browse the Shop</Link>
          </Button>
        </Card>
      )}
      {data.state === "loaded" && data.apps.length > 0 && (
        <ul className="flex flex-col gap-3">
          {data.apps.map((a) => (
            <RestrictionCard key={a.id} app={a} usernames={data.usernames} />
          ))}
        </ul>
      )}
    </div>
  );
}

type Current = { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; r: AppRestriction };

function RestrictionCard({ app, usernames }: { app: InstalledApp; usernames: string[] }) {
  const [current, setCurrent] = React.useState<Current>({ state: "loading" });
  const [editing, setEditing] = React.useState(false);
  const [saved, setSaved] = React.useState(false);
  // Focus goes back to Change once the form closes.
  const change = React.useRef<HTMLButtonElement>(null);
  const opened = React.useRef(false);
  React.useEffect(() => {
    if (editing) opened.current = true;
    else if (opened.current) change.current?.focus();
  }, [editing]);

  React.useEffect(() => {
    api
      .appRestriction(app.id)
      .then((r) => setCurrent({ state: "loaded", r }))
      .catch((err) => setCurrent({ state: "failed", message: errorText(err) }));
  }, [app.id]);

  return (
    <li>
      <Card className="p-4">
        <div className="flex flex-wrap items-center gap-3">
          <AppIcon id={app.id} name={app.name} src={app.icon} className="size-12 rounded-2xl shadow-none" />
          <span className="min-w-0 flex-1">
            <span className="block font-bold break-words">{app.name}</span>
            <span className="flex items-center gap-1.5 text-sm text-muted-foreground">
              {current.state === "loaded" ? (
                <>
                  {current.r.restricted ? (
                    <LockKeyhole className="size-4 shrink-0 text-primary" aria-hidden="true" />
                  ) : (
                    <Users className="size-4 shrink-0" aria-hidden="true" />
                  )}
                  <span>{restrictionSummary(current.r)} can open it</span>
                  <span role="status">
                    {saved && (
                      <span className="inline-flex items-center gap-1 font-semibold text-foreground">
                        <Check className="size-4 text-primary" aria-hidden="true" />
                        Saved
                      </span>
                    )}
                  </span>
                </>
              ) : current.state === "loading" ? (
                "Checking…"
              ) : (
                <span className="text-destructive">{current.message}</span>
              )}
            </span>
          </span>
          {current.state === "loaded" && !editing && (
            <Button
              ref={change}
              variant="outline"
              size="sm"
              aria-label={`Change who can open ${app.name}`}
              onClick={() => {
                setSaved(false);
                setEditing(true);
              }}
            >
              Change
            </Button>
          )}
        </div>
        {current.state === "loaded" && editing && (
          <RestrictionForm
            appName={app.name}
            initial={current.r}
            usernames={usernames}
            onCancel={() => setEditing(false)}
            onSave={async (r) => {
              const got = await api.setAppRestriction(app.id, r);
              setCurrent({ state: "loaded", r: got });
              setEditing(false);
              setSaved(true);
            }}
          />
        )}
      </Card>
    </li>
  );
}

function RestrictionForm({
  appName,
  initial,
  usernames,
  onCancel,
  onSave,
}: {
  appName: string;
  initial: AppRestriction;
  usernames: string[];
  onCancel: () => void;
  onSave: (r: AppRestriction) => Promise<void>;
}) {
  const [restricted, setRestricted] = React.useState(initial.restricted);
  const [chosen, setChosen] = React.useState(() => new Set(initial.users));
  const save = useAction(() => onSave({ restricted, users: restricted ? usernames.filter((u) => chosen.has(u)) : [] }));
  const name = React.useId();
  const toggle = (u: string) =>
    setChosen((s) => {
      const next = new Set(s);
      if (next.has(u)) next.delete(u);
      else next.add(u);
      return next;
    });

  return (
    <form
      className="mt-4 flex flex-col gap-3 border-t-2 border-border pt-4"
      onSubmit={(e) => {
        e.preventDefault();
        void save.run();
      }}
    >
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-2 font-semibold">Who can open {appName}?</legend>
        <Choice name={name} checked={!restricted} onChange={() => setRestricted(false)}>
          Every User
        </Choice>
        <Choice name={name} checked={restricted} onChange={() => setRestricted(true)}>
          Only the Users I choose
        </Choice>
      </fieldset>
      {restricted && (
        <fieldset className="flex flex-col gap-1 rounded-2xl bg-secondary/60 p-3">
          <legend className="sr-only">Users who can open {appName}</legend>
          {usernames.map((u) => (
            <label
              key={u}
              className="flex min-h-11 cursor-pointer items-center gap-3 rounded-xl px-2 hover:bg-secondary has-focus-visible:ring-4 has-focus-visible:ring-ring/40"
            >
              <input
                type="checkbox"
                checked={chosen.has(u)}
                onChange={() => toggle(u)}
                className="size-5 shrink-0 accent-primary outline-none"
              />
              <span className="font-semibold break-all">{u}</span>
            </label>
          ))}
          {chosen.size === 0 && (
            <p className="px-2 pt-1 text-sm text-muted-foreground">With nobody ticked, nobody can open it.</p>
          )}
        </fieldset>
      )}
      {save.error && <Alert variant="destructive">{save.error}</Alert>}
      <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <Button type="button" variant="ghost" onClick={onCancel} disabled={save.pending}>
          Cancel
        </Button>
        <Button type="submit" disabled={save.pending}>
          {save.pending ? "Saving…" : "Save"}
        </Button>
      </div>
    </form>
  );
}

function Choice({
  name,
  checked,
  onChange,
  children,
}: {
  name: string;
  checked: boolean;
  onChange: () => void;
  children: React.ReactNode;
}) {
  return (
    <label
      className={cn(
        "flex min-h-12 cursor-pointer items-center gap-3 rounded-2xl border-2 px-4 has-focus-visible:ring-4 has-focus-visible:ring-ring/40",
        checked ? "border-primary bg-secondary/60" : "border-border",
      )}
    >
      <input type="radio" name={name} checked={checked} onChange={onChange} className="size-5 shrink-0 accent-primary outline-none" />
      <span className="font-semibold">{children}</span>
    </label>
  );
}
