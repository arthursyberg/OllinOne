import { CheckCircle2, Smartphone, TimerOff, X } from "lucide-react";
import * as React from "react";
import { Link, useParams } from "react-router";

import { api, type Device, type InstalledApp, type PairingCode } from "@/api";
import { DeviceList } from "@/components/device-list";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { QrCode } from "@/components/qr-code";
import { Wordmark } from "@/components/wordmark";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { countdown } from "@/lib/people";
import { useAction } from "@/lib/use-action";
import { useNow } from "@/lib/use-now";
import { useScreenTitle } from "@/lib/use-screen-title";
import { errorText } from "@/session";

// How often the page asks whether the phone has connected.
const watchEvery = 2000;

type Code =
  | { state: "making" }
  | { state: "live"; code: PairingCode }
  | { state: "expired" }
  | { state: "connected"; device: Device }
  | { state: "failed"; message: string };

/**
 * PairingPage is /pairing/:app, where a User connects their phone to one
 * App by Pairing: its Sister App scans a large QR code holding the Hub's
 * address and a one-time code, which works for a few minutes. The page
 * counts the time down, says when the phone has connected, and lists the
 * phones already connected to the App.
 */
export function PairingPage() {
  const { app: appId = "" } = useParams();
  const [app, setApp] = React.useState<{ state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; app: InstalledApp }>({
    state: "loading",
  });
  React.useEffect(() => {
    setApp({ state: "loading" });
    api
      .apps()
      .then(({ apps }) => {
        const a = apps.find((x) => x.id === appId);
        if (!a?.sisterApp) setApp({ state: "failed", message: "This App has no phone app to connect." });
        else setApp({ state: "loaded", app: a });
      })
      .catch((err) => setApp({ state: "failed", message: errorText(err) }));
  }, [appId]);

  if (app.state === "loading") return <Loading />;
  if (app.state === "failed") {
    return (
      <FlowScreen icon={Smartphone} title="Cannot connect a phone" lede={app.message}>
        <Button asChild size="lg" className="mt-auto w-full">
          <Link to="/">Back to your Apps</Link>
        </Button>
      </FlowScreen>
    );
  }
  return <Pairing key={app.app.id} app={app.app} />;
}

function Pairing({ app }: { app: InstalledApp }) {
  const [code, setCode] = React.useState<Code>({ state: "making" });
  const [devices, setDevices] = React.useState<Device[] | null>(null);
  // The phones connected before this page opened: a new one is the phone
  // that just scanned the code.
  const known = React.useRef<Set<number> | null>(null);

  const loadDevices = React.useCallback(async () => {
    const mine = (await api.devices()).devices.filter((d) => d.appId === app.id);
    setDevices(mine);
    return mine;
  }, [app.id]);

  const make = React.useCallback(async () => {
    setCode({ state: "making" });
    try {
      if (!known.current) known.current = new Set((await loadDevices()).map((d) => d.id));
      setCode({ state: "live", code: await api.startPairing(app.id) });
    } catch (err) {
      setCode({ state: "failed", message: errorText(err) });
    }
  }, [app.id, loadDevices]);

  // One code on opening, even when React runs the effect twice.
  const started = React.useRef(false);
  React.useEffect(() => {
    if (started.current) return;
    started.current = true;
    void make();
  }, [make]);

  // While the code is live, watch for the phone and for the code expiring.
  const live = code.state === "live" ? code.code : null;
  React.useEffect(() => {
    if (!live) return;
    let cancelled = false;
    let timer: number | undefined;
    const tick = async () => {
      try {
        const mine = await loadDevices();
        const connected = mine.find((d) => !known.current?.has(d.id));
        if (cancelled) return;
        if (connected) {
          known.current?.add(connected.id);
          return setCode({ state: "connected", device: connected });
        }
      } catch {
        // Try again on the next tick.
      }
      if (cancelled) return;
      if (Date.now() >= Date.parse(live.expiresAt)) return setCode({ state: "expired" });
      timer = window.setTimeout(tick, watchEvery);
    };
    timer = window.setTimeout(tick, watchEvery);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [live, loadDevices]);

  const disconnect = useAction(async (d: Device) => {
    await api.disconnectDevice(d.id);
    await loadDevices();
  });

  const title = `Connect your phone to ${app.name}`;
  const heading = useScreenTitle(title);
  const stores = app.sisterApp?.stores ?? {};
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="mx-auto flex h-16 w-full max-w-md shrink-0 items-center justify-between px-4">
        <Wordmark />
        <Button asChild variant="secondary" size="icon" aria-label="Close and go back to your Apps">
          <Link to="/">
            <X aria-hidden="true" />
          </Link>
        </Button>
      </header>
      <main className="mx-auto flex w-full max-w-md flex-1 flex-col gap-5 px-6 pt-2 pb-10">
        <div>
          <p className="font-display text-[13px] font-extrabold tracking-wide text-link">Pairing</p>
          <h1
            ref={heading}
            tabIndex={-1}
            className="mt-1 font-display text-[30px] leading-9 font-black tracking-tight break-words outline-none"
          >
            {title}
          </h1>
        </div>
        <ol className="flex list-decimal flex-col gap-1 pl-5 leading-relaxed">
          <li>
            Install the {app.name} phone app
            {stores.appStore || stores.playStore ? " from " : ""}
            {stores.appStore && <StoreLink href={stores.appStore}>the App Store</StoreLink>}
            {stores.appStore && stores.playStore ? " or " : ""}
            {stores.playStore && <StoreLink href={stores.playStore}>Google Play</StoreLink>}.
          </li>
          <li>Open it and scan this code.</li>
        </ol>

        <CodeArea code={code} appName={app.name} onNewCode={() => void make()} />

        <section aria-labelledby="connected-phones" className="flex flex-col gap-3">
          <h2 id="connected-phones" className="font-display text-lg font-extrabold">
            Your phones connected to {app.name}
          </h2>
          {disconnect.error && <Alert variant="destructive">{disconnect.error}</Alert>}
          {devices === null ? (
            <div className="h-16 animate-pulse rounded-2xl bg-muted" role="status" aria-label="Loading your phones" />
          ) : (
            <DeviceList
              devices={devices}
              empty="None yet."
              onDisconnect={disconnect.run}
            />
          )}
        </section>
      </main>
    </div>
  );
}

function StoreLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className="rounded-sm font-semibold text-link underline underline-offset-4">
      {children}
    </a>
  );
}

function CodeArea({ code, appName, onNewCode }: { code: Code; appName: string; onNewCode: () => void }) {
  switch (code.state) {
    case "making":
      return <div className="aspect-square w-full animate-pulse rounded-3xl bg-muted" role="status" aria-label="Making a code" />;
    case "live":
      return <LiveCode code={code.code} appName={appName} />;
    case "expired":
      return (
        <Ended icon={TimerOff} title="This code has expired" detail="Codes work for a few minutes. Make a new one when your phone is ready.">
          <Button size="lg" className="w-full" onClick={onNewCode}>
            Make a new code
          </Button>
        </Ended>
      );
    case "connected":
      return (
        <Ended icon={CheckCircle2} title={`Connected ${code.device.name}`} detail={`Your phone is signed in to ${appName}. You can close this page.`}>
          <Button asChild size="lg" className="w-full">
            <Link to="/">Done</Link>
          </Button>
        </Ended>
      );
    case "failed":
      return (
        <div className="flex flex-col gap-3">
          <Alert variant="destructive">{code.message}</Alert>
          <Button size="lg" variant="secondary" className="w-full" onClick={onNewCode}>
            Try again
          </Button>
        </div>
      );
  }
}

function LiveCode({ code, appName }: { code: PairingCode; appName: string }) {
  const now = useNow(1000);
  const left = countdown(code.expiresAt, now);
  // The bar shows how much of the code's life is left, from when it was shown.
  const [total] = React.useState(() => Math.max(1, Date.parse(code.expiresAt) - Date.now()));
  const fraction = Math.min(1, Math.max(0, (Date.parse(code.expiresAt) - now) / total));
  return (
    <div className="flex flex-col gap-3">
      <div className="rounded-3xl bg-white p-3 shadow-soft">
        <QrCode text={code.uri} label={`QR code to connect your phone to ${appName}`} className="rounded-xl" />
      </div>
      <div className="flex items-center gap-3">
        <div className="h-2.5 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
          <div className="h-full rounded-full bg-primary transition-[width] duration-1000 ease-linear" style={{ width: `${fraction * 100}%` }} />
        </div>
        <p className="font-mono text-lg font-bold tabular-nums">
          <span className="sr-only">Time left: </span>
          {left}
        </p>
      </div>
      <p className="text-[15px] leading-relaxed text-muted-foreground">
        It works once, until {new Date(code.expiresAt).toLocaleTimeString()}. Anyone who scans it is signed in as you, so
        show it only to your own phone.
      </p>
    </div>
  );
}

function Ended({
  icon: Icon,
  title,
  detail,
  children,
}: {
  icon: typeof TimerOff;
  title: string;
  detail: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-3xl bg-secondary p-6 text-center" role="status">
      <Icon className="size-12 text-primary" aria-hidden="true" />
      <p className="font-display text-xl font-black">{title}</p>
      <p className="text-muted-foreground">{detail}</p>
      {children}
    </div>
  );
}
