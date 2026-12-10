import {
  Clock,
  KeyRound,
  MoreHorizontal,
  ShieldCheck,
  ShieldOff,
  Smartphone,
  Trash2,
  Undo2,
  UserCog,
  UserPlus,
  UserRound,
} from "lucide-react";
import * as React from "react";

import { api, type Device, type Invite, type Link, type UserDeletion, type UserInfo } from "@/api";
import { DeviceList } from "@/components/device-list";
import { ConfirmDialog } from "@/components/dialog";
import { LoadFailed } from "@/components/load-failed";
import { OneTimeLink } from "@/components/one-time-link";
import { PageHeader, SectionHeading } from "@/components/page-header";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { when } from "@/lib/format";
import { erasureProgress, timeLeft } from "@/lib/people";
import { useAction } from "@/lib/use-action";
import { useNow } from "@/lib/use-now";
import { useReveal } from "@/lib/use-reveal";
import { cn } from "@/lib/utils";
import { errorText, useSession, useUser } from "@/session";

type Data =
  | { state: "loading" }
  | { state: "failed"; message: string }
  | { state: "loaded"; users: UserInfo[]; invites: Invite[]; deletions: UserDeletion[] };

/** A one-time link just made, shown until the Admin hides it. */
type Shown = { title: string; link: Link };

/**
 * UsersPage is where Admins manage people: invite them, make them Admins
 * or not, reset their password or second factor, see their phones, and
 * delete them, with each User Deletion's 24-hour undo shown until it ends.
 */
export function UsersPage() {
  const me = useUser();
  const [data, setData] = React.useState<Data>({ state: "loading" });
  const [shown, setShown] = React.useState<Shown | null>(null);
  const [notice, setNotice] = React.useState("");
  const [deleting, setDeleting] = React.useState<UserInfo | null>(null);

  // reload never fails: an action that worked must not look failed because
  // the list could not be read again afterwards.
  const reload = React.useCallback(async () => {
    try {
      const [{ users }, { invites }, { deletions }] = await Promise.all([
        api.users(),
        api.invites(),
        api.userDeletions(),
      ]);
      setData({ state: "loaded", users, invites, deletions });
    } catch (err) {
      setData({ state: "failed", message: errorText(err) });
    }
  }, []);
  const load = React.useCallback(() => {
    setData({ state: "loading" });
    void reload();
  }, [reload]);
  React.useEffect(load, [load]);

  // Every action on this screen reports here, above the list.
  const action = useAction(async (run: () => Promise<string | void>) => {
    setNotice("");
    const said = await run();
    if (said) setNotice(said);
  });

  const said = useReveal<HTMLDivElement>(action.error || notice || shown);

  const invite = () =>
    action.run(async () => {
      const link = await api.createInvite();
      setShown({ title: "Invite link", link });
      await reload();
    });

  const header = (
    <PageHeader
      title="Users"
      lede="Everyone who can sign in to this Hub. Admins also manage the Hub."
      actions={
        data.state === "loaded" && (
          <Button onClick={() => void invite()} disabled={action.pending}>
            <UserPlus aria-hidden="true" />
            Invite someone
          </Button>
        )
      }
    />
  );
  if (data.state !== "loaded") {
    return (
      <div className="flex flex-col gap-5">
        {header}
        {data.state === "loading" ? (
          <LoadingList />
        ) : (
          <LoadFailed message={`The Users could not be loaded. ${data.message}`} retry={load} />
        )}
      </div>
    );
  }

  const pending = data.deletions.filter((d) => d.canUndo);
  const past = data.deletions.filter((d) => !d.canUndo);

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-4">
        {header}
        <div ref={said} className="flex flex-col gap-3 empty:hidden">
          {action.error && <Alert variant="destructive">{action.error}</Alert>}
          {notice && <Alert>{notice}</Alert>}
          {shown && <OneTimeLink key={shown.link.url} title={shown.title} link={shown.link} onDismiss={() => setShown(null)} />}
        </div>
      </div>

      {pending.length > 0 && (
        <section aria-labelledby="pending-deletions" className="flex flex-col gap-3">
          <SectionHeading
            id="pending-deletions"
            title="Being deleted"
            lede="They are signed out everywhere. Until the time runs out you can undo it, and no App erases anything."
          />
          <ul className="flex flex-col gap-3">
            {pending.map((d) => (
              <PendingDeletion
                key={d.id}
                deletion={d}
                busy={action.pending}
                onUndo={() =>
                  action.run(async () => {
                    const u = await api.undoUserDeletion(d.id);
                    await reload();
                    return `${u.username} can sign in again. They connect their phones again by Pairing.`;
                  })
                }
              />
            ))}
          </ul>
        </section>
      )}

      <section aria-labelledby="people">
        <h2 id="people" className="sr-only">
          People
        </h2>
        <Card className="overflow-hidden">
          <ul className="divide-y-2 divide-border">
            {data.users.map((u) => (
              <UserRow
                key={u.username}
                user={u}
                me={u.username === me.username}
                busy={action.pending}
                run={action.run}
                reload={reload}
                onLink={setShown}
                onDelete={() => setDeleting(u)}
              />
            ))}
          </ul>
        </Card>
      </section>

      <section aria-labelledby="invites" className="flex flex-col gap-3">
        <SectionHeading
          id="invites"
          title="Open invites"
          lede="Each invite link works once. Revoke one you no longer want used."
        />
        {data.invites.length === 0 ? (
          <p className="text-muted-foreground">No open invites.</p>
        ) : (
          <Card className="overflow-hidden">
            <ul className="divide-y-2 divide-border">
              {data.invites.map((i) => (
                <li key={i.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                  <span className="min-w-0 flex-1">
                    <span className="block font-semibold">
                      Invite by {i.createdBy || "a former Admin"}
                    </span>
                    <span className="block text-sm text-muted-foreground">
                      Made {when(i.createdAt)} · works until{" "}
                      {when(i.expiresAt)}
                    </span>
                  </span>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={action.pending}
                    onClick={() =>
                      void action.run(async () => {
                        await api.revokeInvite(i.id);
                        await reload();
                        return "The invite was revoked: its link no longer works.";
                      })
                    }
                  >
                    Revoke<span className="sr-only"> the invite made {when(i.createdAt)}</span>
                  </Button>
                </li>
              ))}
            </ul>
          </Card>
        )}
      </section>

      {past.length > 0 && (
        <section aria-labelledby="erased" className="flex flex-col gap-3">
          <SectionHeading
            id="erased"
            title="Deleted Users"
            lede="Every App erases everything of theirs, except what they shared with others, which stays credited to “deleted user”."
          />
          <ul className="flex flex-col gap-3">
            {past.map((d) => (
              <ErasedUser key={d.id} deletion={d} />
            ))}
          </ul>
        </section>
      )}

      <ConfirmDialog
        open={deleting !== null}
        onClose={() => setDeleting(null)}
        title={`Delete ${deleting?.username ?? ""}?`}
        confirmLabel="Delete"
        pendingLabel="Deleting…"
        destructive
        confirm={async () => {
          if (!deleting) return;
          const name = deleting.username;
          await api.deleteUser(name);
          action.setError("");
          setNotice(`${name} is deleted. You can undo it for 24 hours.`);
          await reload();
        }}
      >
        <p>They are signed out everywhere right away, phones included.</p>
        <p>
          <strong className="text-foreground">You can undo this for 24 hours.</strong> After that every App erases
          everything of theirs, keeping only what they shared with others, credited to “deleted user”. A restored
          backup never brings them back.
        </p>
      </ConfirmDialog>
    </div>
  );
}

/** deletedName is who a User Deletion is of; the Hub forgets the username once they are erased. */
function deletedName(d: UserDeletion): string {
  return d.username ?? `A deleted User (#${d.id})`;
}

function PendingDeletion({ deletion: d, busy, onUndo }: { deletion: UserDeletion; busy: boolean; onUndo: () => void }) {
  const now = useNow(60_000);
  const who = deletedName(d);
  return (
    <li>
      <Card className="flex flex-wrap items-center gap-3 border-primary/40 p-4">
        <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-secondary">
          <Clock className="size-5 text-primary" aria-hidden="true" />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block font-bold break-words">{who}</span>
          <span className="block text-sm text-muted-foreground">
            Deleted by {d.deletedBy || "a former Admin"}. Erased in{" "}
            <strong className="text-foreground">{timeLeft(d.eraseAt, now)}</strong>, at{" "}
            {when(d.eraseAt)}, unless you undo it.
          </span>
        </span>
        <Button variant="secondary" disabled={busy} onClick={onUndo} aria-label={`Undo deleting ${who}`}>
          <Undo2 aria-hidden="true" />
          Undo
        </Button>
      </Card>
    </li>
  );
}

function ErasedUser({ deletion: d }: { deletion: UserDeletion }) {
  const who = deletedName(d);
  return (
    <li>
      <Card className="p-4">
        <details className="group">
          <summary className="flex min-h-11 cursor-pointer list-none items-center gap-3 rounded-xl [&::-webkit-details-marker]:hidden">
            <span className="min-w-0 flex-1">
              <span className="block font-semibold">{who}</span>
              <span className="block text-sm text-muted-foreground">
                {d.erasedAt ? `Erased ${when(d.erasedAt)}. ` : ""}
                {erasureProgress(d)}.
              </span>
            </span>
            <span className="text-sm font-semibold text-link group-open:hidden">Show Apps</span>
            <span className="hidden text-sm font-semibold text-link group-open:inline">Hide Apps</span>
          </summary>
          {d.apps.length === 0 ? (
            <p className="mt-3 text-sm text-muted-foreground">There were no Apps to tell.</p>
          ) : (
            <ul className="mt-3 flex flex-col gap-1.5 text-sm">
              {d.apps.map((a) => (
                <li key={a.id} className="flex flex-wrap gap-x-2">
                  <span className="font-semibold">{a.name}</span>
                  <span className="text-muted-foreground">
                    {a.confirmedAt
                      ? `confirmed ${when(a.confirmedAt)}`
                      : !a.installed
                        ? "waiting until it is installed again"
                        : "not yet confirmed" +
                          (a.attempts
                            ? `, ${a.attempts} tries (${a.lastError ?? "no answer"}); trying again ${
                                a.nextAttemptAt ? when(a.nextAttemptAt) : "soon"
                              }`
                            : "")}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </details>
      </Card>
    </li>
  );
}

function UserRow({
  user: u,
  me,
  busy,
  run,
  reload,
  onLink,
  onDelete,
}: {
  user: UserInfo;
  me: boolean;
  busy: boolean;
  run: (fn: () => Promise<string | void>) => Promise<void>;
  reload: () => Promise<void>;
  onLink: (s: Shown) => void;
  onDelete: () => void;
}) {
  const [phones, setPhones] = React.useState<Device[] | null>(null);
  const { userChanged } = useSession();
  const admin = u.role === "admin";
  const showPhones = () =>
    run(async () => {
      setPhones((await api.userDevices(u.username)).devices);
    });

  return (
    <li className="px-4 py-3">
      <div className="flex items-center gap-3">
        <span
          className="flex size-11 shrink-0 items-center justify-center rounded-full bg-shape-b font-display text-lg font-black uppercase"
          aria-hidden="true"
        >
          {u.username.slice(0, 1)}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="font-bold break-all">{u.username}</span>
            {me && <span className="text-sm text-muted-foreground">(you)</span>}
            {admin && <Badge>Admin</Badge>}
            {u.secondFactor ? (
              <Badge>
                <ShieldCheck className="size-3.5 text-primary" aria-hidden="true" />
                Two-factor on
              </Badge>
            ) : (
              <Badge muted>Two-factor off</Badge>
            )}
          </span>
          <span className="block text-sm text-muted-foreground">
            {u.lastSignInAt ? `Last signed in ${when(u.lastSignInAt)}` : "Never signed in"}
          </span>
        </span>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" aria-label={`Actions for ${u.username}`} disabled={busy}>
              <MoreHorizontal aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              onSelect={() =>
                void run(async () => {
                  const { role } = await api.setRole(u.username, admin ? "user" : "admin");
                  // No longer an Admin: the shell leaves the settings area.
                  if (me) return userChanged({ username: u.username, role, secondFactor: u.secondFactor });
                  await reload();
                  return admin ? `${u.username} is no longer an Admin.` : `${u.username} is now an Admin.`;
                })
              }
            >
              {admin ? <UserRound aria-hidden="true" /> : <UserCog aria-hidden="true" />}
              {admin ? "Make a User, not an Admin" : "Make Admin"}
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => void showPhones()}>
              <Smartphone aria-hidden="true" />
              Connected phones
            </DropdownMenuItem>
            {!me && (
              <DropdownMenuItem
                onSelect={() =>
                  void run(async () => {
                    onLink({ title: `Password reset link for ${u.username}`, link: await api.createPasswordReset(u.username) });
                  })
                }
              >
                <KeyRound aria-hidden="true" />
                Reset password
              </DropdownMenuItem>
            )}
            {!me && u.secondFactor && !admin && (
              <DropdownMenuItem
                onSelect={() =>
                  void run(async () => {
                    await api.resetSecondFactor(u.username);
                    await reload();
                    return `Two-factor sign-in is off for ${u.username}. They can turn it on again.`;
                  })
                }
              >
                <ShieldOff aria-hidden="true" />
                Clear two-factor sign-in
              </DropdownMenuItem>
            )}
            {!me && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={onDelete} className="text-destructive [&_svg]:text-destructive">
                  <Trash2 aria-hidden="true" />
                  Delete…
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {phones && (
        <div className="mt-3 flex flex-col gap-2 rounded-2xl bg-secondary/60 p-3">
          <div className="flex items-center justify-between gap-2">
            <p className="text-sm font-semibold">Phones {u.username} has connected</p>
            <Button variant="ghost" size="sm" onClick={() => setPhones(null)}>
              Hide
            </Button>
          </div>
          <DeviceList
            devices={phones}
            empty={`${u.username} has no phones connected.`}
            onDisconnect={(d) =>
              run(async () => {
                await api.disconnectUserDevice(u.username, d.id);
                setPhones((await api.userDevices(u.username)).devices);
                return `${d.name} is disconnected and signed out.`;
              })
            }
          />
        </div>
      )}
    </li>
  );
}

function Badge({ children, muted = false }: { children: React.ReactNode; muted?: boolean }) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-bold",
        muted ? "bg-muted text-muted-foreground" : "bg-secondary text-secondary-foreground",
      )}
    >
      {children}
    </span>
  );
}

function LoadingList() {
  return (
    <div className="flex flex-col gap-3" role="status" aria-label="Loading the Users">
      {Array.from({ length: 4 }, (_, i) => (
        <div key={i} className="h-16 animate-pulse rounded-2xl bg-muted" />
      ))}
    </div>
  );
}
