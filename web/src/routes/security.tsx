import { KeyRound, Laptop, RotateCw, ShieldCheck, ShieldOff } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

import { api, type Device, type SessionInfo } from "@/api";
import { DeviceList } from "@/components/device-list";
import { PageHeading, SectionHeading } from "@/components/page-heading";
import { QrCode } from "@/components/qr-code";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useAction } from "@/lib/use-action";
import { errorText, useSession, useUser } from "@/session";

/**
 * SecurityPage is a User's own "Password and sign-in": two-factor
 * sign-in, where they are signed in, the phones they connected by
 * Pairing, and changing their password.
 */
export function SecurityPage() {
  const { userChanged } = useSession();
  // The Hub may know better than this page (a second factor cleared by an
  // Admin), so ask once on opening. userChanged changes with the session,
  // so the effect reads it through a ref rather than depending on it.
  const changed = React.useRef(userChanged);
  changed.current = userChanged;
  React.useEffect(() => {
    api
      .session()
      .then(({ user }) => changed.current(user))
      .catch(() => {});
  }, []);
  return (
    <div className="mx-auto flex w-full max-w-2xl flex-col gap-8 px-5 pt-6 pb-10">
      <PageHeading title="Password and sign-in" lede="How you sign in to this Hub, and where you are signed in." />
      <SecondFactor />
      <Sessions />
      <Phones />
      <ChangePassword />
    </div>
  );
}

type Setup = { secret: string; uri: string };

function SecondFactor() {
  const user = useUser();
  const { userChanged } = useSession();
  const [setup, setSetup] = React.useState<Setup | null>(null);
  const [notice, setNotice] = React.useState("");
  const start = useAction(async () => {
    setNotice("");
    setSetup(await api.startSecondFactor());
  });
  const confirm = useAction(async (code: string) => {
    await api.confirmSecondFactor(code);
    setSetup(null);
    userChanged({ ...user, secondFactor: true });
    setNotice("Two-factor sign-in is on. Next time you sign in, have your authenticator app ready.");
  });
  const turnOff = useAction(async (code: string) => {
    await api.turnOffSecondFactor(code);
    userChanged({ ...user, secondFactor: false });
    setNotice("Two-factor sign-in is off.");
  });

  return (
    <section aria-labelledby="two-factor">
      <SectionHeading
        id="two-factor"
        title="Two-factor sign-in"
        lede="With it on, signing in also takes a six-digit code from an authenticator app on your phone."
      />
      <Card className="flex flex-col gap-4 p-5">
        <div className="flex items-center gap-3">
          <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-secondary">
            {user.secondFactor ? (
              <ShieldCheck className="size-5 text-primary" aria-hidden="true" />
            ) : (
              <ShieldOff className="size-5 text-muted-foreground" aria-hidden="true" />
            )}
          </span>
          <p className="flex-1 font-bold">{user.secondFactor ? "It is on" : "It is off"}</p>
          {!user.secondFactor && !setup && (
            <Button onClick={() => void start.run()} disabled={start.pending}>
              {start.pending ? "Starting…" : "Turn on"}
            </Button>
          )}
        </div>
        {notice && <Alert>{notice}</Alert>}
        {start.error && <Alert variant="destructive">{start.error}</Alert>}

        {!user.secondFactor && setup && (
          <div className="flex flex-col gap-4 border-t-2 border-border pt-4">
            <ol className="flex list-decimal flex-col gap-1 pl-5 leading-relaxed">
              <li>Open your authenticator app and add an account.</li>
              <li>Scan this code, or type the key under it by hand.</li>
              <li>Type the six-digit code the app now shows.</li>
            </ol>
            <QrCode text={setup.uri} label="QR code for your authenticator app" className="mx-auto max-w-60" />
            <p className="text-center font-mono text-lg tracking-wider break-all select-all">
              {setup.secret.replace(/(.{4})/g, "$1 ").trim()}
            </p>
            <CodeForm
              id="confirm-code"
              label="Code the app shows"
              submit="Turn on two-factor sign-in"
              pending={confirm.pending}
              error={confirm.error}
              onSubmit={(c) => void confirm.run(c)}
              onCancel={() => setSetup(null)}
            />
          </div>
        )}

        {user.secondFactor && user.role === "admin" && (
          <p className="text-[15px] text-muted-foreground">Admins must keep it on to manage the Hub.</p>
        )}
        {user.secondFactor && user.role !== "admin" && (
          <details className="group border-t-2 border-border pt-3">
            <summary className="flex min-h-11 cursor-pointer list-none items-center font-semibold text-link outline-none focus-visible:underline [&::-webkit-details-marker]:hidden">
              Turn off two-factor sign-in
            </summary>
            <div className="pt-2">
              <CodeForm
                id="off-code"
                label="Code from your authenticator app"
                submit="Turn off"
                destructive
                pending={turnOff.pending}
                error={turnOff.error}
                onSubmit={(c) => void turnOff.run(c)}
              />
            </div>
          </details>
        )}
      </Card>
    </section>
  );
}

function CodeForm({
  id,
  label,
  submit,
  pending,
  error,
  destructive = false,
  onSubmit,
  onCancel,
}: {
  id: string;
  label: string;
  submit: string;
  pending: boolean;
  error: string;
  destructive?: boolean;
  onSubmit: (code: string) => void;
  onCancel?: () => void;
}) {
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit(String(new FormData(e.currentTarget).get("code")).replace(/\s/g, ""));
      }}
    >
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        name="code"
        inputMode="numeric"
        autoComplete="one-time-code"
        pattern="[0-9 ]*"
        required
        className="text-center font-mono text-2xl tracking-[0.3em]"
      />
      {error && <Alert variant="destructive">{error}</Alert>}
      <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        {onCancel && (
          <Button type="button" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        )}
        <Button type="submit" variant={destructive ? "destructive" : "default"} disabled={pending}>
          {pending ? "Checking…" : submit}
        </Button>
      </div>
    </form>
  );
}

type Loaded<T> = { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; items: T[] };

function Sessions() {
  const [sessions, setSessions] = React.useState<Loaded<SessionInfo>>({ state: "loading" });
  const load = React.useCallback(() => {
    api
      .sessions()
      .then(({ sessions }) => setSessions({ state: "loaded", items: sessions }))
      .catch((err) => setSessions({ state: "failed", message: errorText(err) }));
  }, []);
  React.useEffect(load, [load]);
  const revoke = useAction(async (id: number) => {
    await api.revokeSession(id);
    load();
  });

  return (
    <section aria-labelledby="sessions">
      <SectionHeading id="sessions" title="Where you are signed in" lede="Sign out a browser you no longer use." />
      {revoke.error && <Alert variant="destructive" className="mb-3">{revoke.error}</Alert>}
      <LoadedList list={sessions} retry={load}>
        {(items: SessionInfo[]) => (
          <Card className="overflow-hidden">
            <ul className="divide-y-2 divide-border">
              {items.map((s) => (
                <li key={s.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                  <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
                    <Laptop className="size-5 text-primary" aria-hidden="true" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block font-semibold break-words">{s.device || "Unknown device"}</span>
                    <span className="block text-sm text-muted-foreground">
                      Signed in {new Date(s.createdAt).toLocaleDateString()} · last seen{" "}
                      {new Date(s.lastSeenAt).toLocaleString()}
                    </span>
                  </span>
                  {s.current ? (
                    <span className="rounded-full bg-secondary px-3 py-1 text-sm font-bold">This device</span>
                  ) : (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={revoke.pending}
                      onClick={() => void revoke.run(s.id)}
                      aria-label={`Sign out ${s.device || "the unknown device"}`}
                    >
                      Sign out
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          </Card>
        )}
      </LoadedList>
    </section>
  );
}

function Phones() {
  const [devices, setDevices] = React.useState<Loaded<Device>>({ state: "loading" });
  const [busy, setBusy] = React.useState<number | null>(null);
  const load = React.useCallback(() => {
    api
      .devices()
      .then(({ devices }) => setDevices({ state: "loaded", items: devices }))
      .catch((err) => setDevices({ state: "failed", message: errorText(err) }));
  }, []);
  React.useEffect(load, [load]);
  const disconnect = useAction(async (id: number) => {
    setBusy(id);
    try {
      await api.disconnectDevice(id);
      load();
    } finally {
      setBusy(null);
    }
  });

  return (
    <section aria-labelledby="phones">
      <SectionHeading
        id="phones"
        title="Connected phones"
        lede={
          <>
            Disconnecting a phone signs its app out at once. Connect one from an App on your{" "}
            <Link to="/" className="font-semibold text-link underline-offset-4 hover:underline">
              home screen
            </Link>
            .
          </>
        }
      />
      {disconnect.error && <Alert variant="destructive" className="mb-3">{disconnect.error}</Alert>}
      <LoadedList list={devices} retry={load}>
        {(items: Device[]) => (
          <DeviceList devices={items} busy={busy} onDisconnect={(d) => void disconnect.run(d.id)} />
        )}
      </LoadedList>
    </section>
  );
}

function LoadedList<T>({
  list,
  retry,
  children,
}: {
  list: Loaded<T>;
  retry: () => void;
  children: (items: T[]) => React.ReactNode;
}) {
  if (list.state === "loading") return <div className="h-16 animate-pulse rounded-2xl bg-muted" role="status" aria-label="Loading" />;
  if (list.state === "failed") {
    return (
      <div className="flex flex-col items-start gap-3">
        <Alert variant="destructive">{list.message}</Alert>
        <Button variant="secondary" onClick={retry}>
          <RotateCw aria-hidden="true" />
          Try again
        </Button>
      </div>
    );
  }
  return children(list.items);
}

function ChangePassword() {
  const [done, setDone] = React.useState(false);
  const change = useAction(async (form: HTMLFormElement) => {
    setDone(false);
    const d = new FormData(form);
    const next = String(d.get("next"));
    if (next !== String(d.get("again"))) throw new Error("The two new passwords are not the same.");
    await api.changePassword(String(d.get("current")), next);
    form.reset();
    setDone(true);
  });
  return (
    <section aria-labelledby="password">
      <SectionHeading
        id="password"
        title="Change your password"
        lede="This signs you out everywhere else, phones included."
      />
      <Card className="p-5">
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            void change.run(e.currentTarget);
          }}
        >
          <Label htmlFor="current-password">Current password</Label>
          <Input id="current-password" name="current" type="password" autoComplete="current-password" required />
          <Label htmlFor="new-password" className="mt-2">
            New password
          </Label>
          <Input
            id="new-password"
            name="next"
            type="password"
            autoComplete="new-password"
            minLength={12}
            required
            aria-describedby="new-password-hint"
          />
          <p id="new-password-hint" className="text-sm text-muted-foreground">
            At least 12 characters.
          </p>
          <Label htmlFor="new-password-again">New password again</Label>
          <Input id="new-password-again" name="again" type="password" autoComplete="new-password" minLength={12} required />
          {change.error && <Alert variant="destructive">{change.error}</Alert>}
          {done && <Alert>Your password is changed. Everywhere else is signed out.</Alert>}
          <Button type="submit" className="mt-2 self-end" disabled={change.pending}>
            <KeyRound aria-hidden="true" />
            {change.pending ? "Changing…" : "Change password"}
          </Button>
        </form>
      </Card>
    </section>
  );
}
