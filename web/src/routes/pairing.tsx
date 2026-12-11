import { CheckCircle2, Smartphone, X } from "lucide-react";
import * as React from "react";
import { Link, useParams } from "react-router";

import { api, type Device, type InstalledApp, type Pairing } from "@/api";
import { CopyButton } from "@/components/copy-button";
import { DeviceList } from "@/components/device-list";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { LoadFailed } from "@/components/load-failed";
import { QrCode } from "@/components/qr-code";
import { Wordmark } from "@/components/wordmark";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useAnnounced } from "@/lib/announce";
import { newPhone } from "@/lib/phones";
import { useAction } from "@/lib/use-action";
import { useReveal } from "@/lib/use-reveal";
import { useScreenTitle } from "@/lib/use-screen-title";
import { useWatch } from "@/lib/use-watch";
import { errorText } from "@/session";

// How often the page asks whether a phone has connected.
const watchEvery = 2000;

/**
 * PairingPage is /pairing/:app, where a User connects their phone to one
 * App by Pairing: its Sister App scans a QR code holding the Hub's address
 * and the App's id, or the User types the address, and then signs in on the
 * phone. The code holds no secret and never runs out. The page says when a
 * phone has connected, and lists the phones already connected to the App.
 */
export function PairingPage() {
  const { app: appId = "" } = useParams();
  const [app, setApp] = React.useState<
    { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; app: InstalledApp; pairing: Pairing }
  >({ state: "loading" });
  React.useEffect(() => {
    setApp({ state: "loading" });
    api
      .apps()
      .then(({ apps }) => {
        const a = apps.find((x) => x.id === appId);
        if (!a?.pairing) setApp({ state: "failed", message: "This App has no phone app to connect." });
        else setApp({ state: "loaded", app: a, pairing: a.pairing });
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
  return <ConnectPhone key={app.app.id} app={app.app} pairing={app.pairing} />;
}

function ConnectPhone({ app, pairing }: { app: InstalledApp; pairing: Pairing }) {
  const [devices, setDevices] = React.useState<Device[] | null>(null);
  const [failed, setFailed] = React.useState("");
  const [connected, setConnected] = React.useState<Device>();
  // Every phone seen since the page opened: one not among them has just
  // connected. One disconnected stays, as a late answer may still list it.
  const known = React.useRef<Set<number> | null>(null);

  const loadDevices = React.useCallback(async () => {
    const now = (await api.devices()).devices.filter((d) => d.appId === app.id);
    const phone = known.current && newPhone(known.current, now);
    known.current = new Set([...(known.current ?? []), ...now.map((d) => d.id)]);
    if (phone) setConnected(phone);
    setDevices(now);
    setFailed("");
  }, [app.id]);
  const firstLoad = React.useCallback(() => {
    loadDevices().catch((err) => setFailed(errorText(err)));
  }, [loadDevices]);
  React.useEffect(firstLoad, [firstLoad]);
  useWatch(loadDevices, watchEvery);

  const phones = React.useRef<HTMLHeadingElement>(null);
  const disconnect = useAction(async (d: Device) => {
    await api.disconnectDevice(d.id);
    await loadDevices();
    // The button goes with the phone: the keyboard goes on from the list.
    phones.current?.focus();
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
          <li>Open it, and scan this code from inside the app or type your Hub's address.</li>
          <li>Sign in on your phone as you do on your Hub.</li>
        </ol>

        {connected && devices?.some((d) => d.id === connected.id) && <Connected phone={connected} appName={app.name} />}

        <div className="flex flex-col gap-3">
          <div className="rounded-3xl bg-white p-3 shadow-soft">
            <QrCode text={pairing.uri} label={`QR code to connect a phone to ${app.name}`} className="rounded-xl" />
          </div>
          <p className="text-[15px] leading-relaxed text-muted-foreground">
            The code only says where your Hub is and which App it is for. It signs nobody in, never runs out and is the
            same for everyone, so you can print it.
          </p>
        </div>

        <section aria-labelledby="hub-address" className="flex flex-col gap-2">
          <h2 id="hub-address" className="font-display text-lg font-extrabold">
            Your Hub's address
          </h2>
          <div className="flex flex-wrap items-center gap-3 rounded-2xl bg-secondary px-4 py-3">
            <span className="min-w-0 flex-1 basis-48 font-mono text-[15px] break-all select-all">{pairing.hub}</span>
            <CopyButton text={pairing.hub} what="your Hub's address" variant="outline" size="sm" />
          </div>
        </section>

        <section aria-labelledby="connected-phones" className="flex flex-col gap-3">
          <h2 id="connected-phones" ref={phones} tabIndex={-1} className="font-display text-lg font-extrabold outline-none">
            Your phones connected to {app.name}
          </h2>
          {disconnect.error && <Alert variant="destructive">{disconnect.error}</Alert>}
          {devices === null && failed ? (
            <LoadFailed message={failed} retry={firstLoad} />
          ) : devices === null ? (
            <div className="h-16 animate-pulse rounded-2xl bg-muted" role="status" aria-label="Loading your phones" />
          ) : (
            <DeviceList devices={devices} empty="None yet." onDisconnect={disconnect.run} />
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

/** Connected says which phone has just connected, wherever the page is scrolled to. */
function Connected({ phone, appName }: { phone: Device; appName: string }) {
  const said = useAnnounced<HTMLDivElement>();
  const shown = useReveal<HTMLDivElement>(phone.id);
  return (
    <div ref={shown} className="flex scroll-my-4 flex-col items-center gap-3 rounded-3xl bg-secondary p-6 text-center">
      <CheckCircle2 className="size-12 text-primary" aria-hidden="true" />
      <div ref={said} className="flex w-full flex-col gap-3">
        <p className="font-display text-xl font-black break-words">Connected {phone.name}</p>{" "}
        <p className="text-muted-foreground">It is signed in to {appName}. You can close this page.</p>
      </div>
      <Button asChild size="lg" className="w-full">
        <Link to="/">Done</Link>
      </Button>
    </div>
  );
}
