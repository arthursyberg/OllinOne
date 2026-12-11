import * as React from "react";

import type { AppRestriction } from "@/api";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/use-action";
import { cn } from "@/lib/utils";

/**
 * RestrictionForm sets who may open an App: every User, or only those
 * ticked. Both the App's own page and the Restrictions screen use it.
 */
export function RestrictionForm({
  appName,
  saved,
  usernames,
  onSave,
  onCancel,
}: {
  appName: string;
  /** saved is the Restriction as the Hub has it. */
  saved: AppRestriction;
  usernames: string[];
  onSave: (r: AppRestriction) => Promise<void>;
  onCancel?: () => void;
}) {
  const [restricted, setRestricted] = React.useState(saved.restricted);
  const [chosen, setChosen] = React.useState(() => new Set(saved.users));
  const [everSaved, setEverSaved] = React.useState(false);
  const users = usernames.filter((u) => chosen.has(u));
  const changed =
    restricted !== saved.restricted || (restricted && [...users].sort().join() !== [...saved.users].sort().join());
  const save = useAction(async () => {
    await onSave({ restricted, users: restricted ? users : [] });
    setEverSaved(true);
  });
  const name = React.useId();
  const toggle = (u: string) => {
    const next = new Set(chosen);
    if (!next.delete(u)) next.add(u);
    setChosen(next);
  };

  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void save.run();
      }}
    >
      <fieldset className="flex flex-col gap-2" disabled={save.pending}>
        <legend className="mb-2 font-semibold">Who can open {appName}?</legend>
        <Choice name={name} checked={!restricted} onChange={() => setRestricted(false)}>
          Every User
        </Choice>
        <Choice name={name} checked={restricted} onChange={() => setRestricted(true)}>
          Only the Users I choose
        </Choice>
      </fieldset>
      {restricted && (
        <fieldset className="flex flex-col gap-1 rounded-2xl bg-secondary/60 p-3" disabled={save.pending}>
          <legend className="sr-only">Users who can open {appName}</legend>
          {usernames.map((u) => (
            <label key={u} className="flex min-h-11 cursor-pointer items-center gap-3 rounded-xl px-2 hover:bg-secondary">
              <input
                type="checkbox"
                checked={chosen.has(u)}
                onChange={() => toggle(u)}
                className="size-5 shrink-0 accent-primary"
              />
              <span className="font-semibold break-all">{u}</span>
            </label>
          ))}
          {users.length === 0 && (
            <p className="px-2 pt-1 text-sm text-muted-foreground">With nobody ticked, nobody can open it.</p>
          )}
        </fieldset>
      )}
      {save.error && <Alert variant="destructive">{save.error}</Alert>}
      {everSaved && !changed && !save.pending && <Alert>Saved.</Alert>}
      <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        {onCancel && (
          <Button type="button" variant="ghost" onClick={onCancel} disabled={save.pending}>
            Cancel
          </Button>
        )}
        <Button type="submit" disabled={!changed || save.pending}>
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
        "flex min-h-12 cursor-pointer items-center gap-3 rounded-2xl border-2 px-4",
        checked ? "border-primary bg-secondary/60" : "border-border",
      )}
    >
      <input type="radio" name={name} checked={checked} onChange={onChange} className="size-5 shrink-0 accent-primary" />
      <span className="font-semibold">{children}</span>
    </label>
  );
}
