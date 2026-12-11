import { Globe } from "lucide-react";
import * as React from "react";

import { api, ApiError, type Tunnel, type TunnelChange } from "@/api";
import { CopyButton } from "@/components/copy-button";
import { ConfirmDialog } from "@/components/dialog";
import { LoadedView } from "@/components/loaded-view";
import { PageHeader, SectionHeading } from "@/components/page-header";
import { StatusDot } from "@/components/status-dot";
import { CloudflareCosts, ConnectorLogs, ContinueAtHub, DomainField, RouteList, TokenGuide, TunnelTokenField } from "@/components/tunnel-parts";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Working } from "@/components/working";
import { countdown } from "@/lib/people";
import { changeEffects, changeUnderWay, missedAnswer, routesFor, tidyDomain } from "@/lib/tunnel-change";
import { cn } from "@/lib/utils";
import { useAction } from "@/lib/use-action";
import { useLoad } from "@/lib/use-load";
import { useNow } from "@/lib/use-now";
import { useWatch } from "@/lib/use-watch";

const watchEvery = 2000;

/** Watched is a change under way: link is its one-time link, known only to the page that asked for it. */
type Watched = { change: TunnelChange; link?: string };

/** TunnelPage shows how every device reaches the Hub, and changes the Tunnel's token or domain. */
export function TunnelPage() {
  const [data, reload] = useLoad(async () => {
    const [tunnel, last] = await Promise.all([
      api.tunnel(),
      api.tunnelChange().catch((err) => {
        if (err instanceof ApiError && err.code === "no_tunnel_change") return null;
        throw err;
      }),
    ]);
    return { tunnel, last };
  });
  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="Tunnel"
        lede="Every device reaches the Hub and every App through a Cloudflare Tunnel in your own Cloudflare account, at home and away alike."
      />
      <LoadedView value={data} retry={reload}>
        {(d) => <TunnelBody tunnel={d.tunnel} last={d.last} reload={reload} />}
      </LoadedView>
    </div>
  );
}

function TunnelBody({ tunnel, last, reload }: { tunnel: Tunnel; last: TunnelChange | null; reload: () => Promise<void> }) {
  const [watched, setWatched] = React.useState<Watched | null>(last && changeUnderWay(last) ? { change: last } : null);
  // How the last change ended. One made before this page opened is worth
  // telling only if it was not saved, or not wholly.
  const [ended, setEnded] = React.useState<TunnelChange | "dropped" | null>(
    last && !changeUnderWay(last) && (last.state === "failed" || last.state === "expired" || (last.state === "done" && last.error))
      ? last : null,
  );
  // The state of the old tunnel says nothing while a change is checked.
  if (watched)
    return (
      <ChangeUnderWay
        {...watched}
        tunnel={tunnel}
        onChange={(change) => setWatched({ ...watched, change })}
        onEnd={async (outcome) => {
          await reload();
          setWatched(null);
          setEnded(outcome);
        }}
      />
    );
  return (
    <>
      {ended && <ChangeEnded outcome={ended} />}
      <TunnelStatus tunnel={tunnel} />
      <ChangeForm
        tunnel={tunnel}
        onStarted={(change) => {
          setEnded(null);
          setWatched({ change, link: change.url });
        }}
      />
    </>
  );
}

function TunnelStatus({ tunnel }: { tunnel: Tunnel }) {
  return (
    <Card className="flex flex-col gap-4 p-4">
      <div className="flex items-center gap-3">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
          <Globe className="size-5 text-primary" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <a
            href={tunnel.hubUrl}
            className="rounded-sm font-semibold text-link underline-offset-4 [overflow-wrap:anywhere] hover:underline"
          >
            {tunnel.hubUrl}
          </a>
          <p className="flex items-start gap-2 text-[15px] text-muted-foreground">
            <StatusDot tone={tunnel.connected ? "ok" : "failed"} />
            {tunnel.connected ? "Connected to Cloudflare" : "Not connected to Cloudflare right now"}
          </p>
        </div>
      </div>
      <dl className="grid gap-3 border-t-2 border-border pt-4 text-[15px]">
        <Fact name="Domain" value={tunnel.domain ?? ""} />
        <Fact name="Tunnel id" value={tunnel.tunnelId ?? ""} mono copy />
        <Fact name="Its routes lead to" value={tunnel.origin} mono copy />
      </dl>
    </Card>
  );
}

function Fact({ name, value, mono = false, copy = false }: { name: string; value: string; mono?: boolean; copy?: boolean }) {
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3">
      <dt className="text-sm text-muted-foreground">{name}</dt>
      <dd className={cn("col-start-1 font-semibold [overflow-wrap:anywhere]", mono && "font-mono text-sm")}>
        {value || "Unknown"}
      </dd>
      {copy && value && (
        <dd className="col-start-2 row-span-2 row-start-1">
          <CopyButton text={value} what={name} variant="secondary" size="sm" />
        </dd>
      )}
    </div>
  );
}

/** ChangeForm asks for a new token, a new domain or both, and says what the change does before it starts. */
function ChangeForm({ tunnel, onStarted }: { tunnel: Tunnel; onStarted: (change: TunnelChange) => void }) {
  const [token, setToken] = React.useState("");
  const [domain, setDomain] = React.useState("");
  const [confirming, setConfirming] = React.useState(false);
  const current = tunnel.domain ?? "";
  const effects = changeEffects({ token, domain }, current);
  const nothing = !effects.newToken && !effects.movesDomain;
  const next = tidyDomain(domain) || current;
  return (
    <section aria-labelledby="change-tunnel" className="flex flex-col gap-4">
      <SectionHeading
        id="change-tunnel"
        title="Change the tunnel or the domain"
        lede="The Hub checks the change first. It saves nothing until your browser has reached it through the changed Tunnel, and goes back to how it was otherwise."
      />
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          setConfirming(true);
        }}
      >
        <TunnelTokenField
          label="New install command or tunnel token (leave empty to keep the tunnel)"
          rows={3}
          value={token}
          onChange={(e) => setToken(e.target.value)}
        />
        <TokenGuide />
        <DomainField
          label={`New domain (leave empty to keep ${current})`}
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
        />
        {!nothing && (
          <div className="flex flex-col gap-3">
            {effects.movesDomain ? (
              <p className="text-[15px] font-semibold">Add these routes {effects.newToken ? "to the new tunnel " : ""}first</p>
            ) : (
              <p className="text-[15px] leading-relaxed">
                <strong>The routes the tunnel needs.</strong> A new token for the same tunnel keeps them. For another tunnel,
                start the change here first, then move them to it: a name leads to one tunnel at a time, so moving them earlier
                cuts the Hub off.
              </p>
            )}
            <RouteList routes={routesFor(next, tunnel.origin)} />
          </div>
        )}
        <div>
          <Button type="submit" disabled={nothing}>
            Change the Tunnel
          </Button>
        </div>
      </form>
      <CloudflareCosts />
      <ConfirmDialog
        open={confirming}
        onClose={() => setConfirming(false)}
        title={effects.movesDomain ? `Move the Hub to ${next}?` : "Change the tunnel now?"}
        confirmLabel={effects.movesDomain ? "Move the Hub" : "Change the tunnel"}
        pendingLabel="Starting…"
        confirm={async () => onStarted(await api.startTunnelChange(token, domain))}
      >
        {effects.newToken && (
          <p>
            <strong className="text-foreground">Nobody can reach the Hub while the new tunnel is checked.</strong> Once its
            routes are in place that is about a minute. If they are missing it lasts up to about 10 minutes, then the Hub goes back
            to the old tunnel.
          </p>
        )}
        {effects.movesDomain ? (
          <>
            <p>Once the new domain works:</p>
            <ul className="list-disc pl-5">
              <li>every App restarts, at its new address;</li>
              <li>every User signs in again;</li>
              <li>phones must be paired again.</li>
            </ul>
          </>
        ) : (
          <p>The domain stays the same, so no App restarts and nobody is signed out.</p>
        )}
      </ConfirmDialog>
    </section>
  );
}

const progress: Partial<Record<TunnelChange["state"], string>> = {
  connecting: "Connecting the new tunnel to Cloudflare.",
  verifying: "Waiting for your browser to reach the Hub through the changed Tunnel.",
  moving: "Saved. Apps are restarting at their new addresses.",
  undoing: "Putting everything back as it was.",
};

/**
 * ChangeUnderWay follows a change until it ends. While a new token is
 * checked the Hub cannot answer this page, which is at its old tunnel, so
 * silence only means trying again.
 */
function ChangeUnderWay({
  change,
  link,
  tunnel,
  onChange,
  onEnd,
}: Watched & {
  tunnel: Tunnel;
  onChange: (change: TunnelChange) => void;
  onEnd: (outcome: TunnelChange | "dropped") => Promise<void>;
}) {
  const [silence, setSilence] = React.useState<"" | "unreachable" | "signed-out" | "moved">("");
  const now = useNow(1000);
  useWatch(async () => {
    let latest: TunnelChange;
    try {
      latest = await api.tunnelChange();
    } catch (err) {
      const why = missedAnswer(change, tunnel.domain ?? "", err instanceof ApiError ? err : null);
      if (why === "dropped") return onEnd("dropped");
      return setSilence(why);
    }
    setSilence("");
    if (changeUnderWay(latest)) onChange(latest);
    else await onEnd(latest);
  }, watchEvery);
  const cancel = useAction(async () => onChange(await api.cancelTunnelChange()));

  const host = new URL(change.hubUrl).host;
  if (silence === "moved")
    return (
      <Card className="flex flex-col items-start gap-3 p-5" role="status">
        <SectionHeading title="The Hub has moved" />
        <p className="leading-relaxed text-muted-foreground">
          It is now at <strong className="text-foreground">{host}</strong>, and this address no longer works. Sign in again
          there. Apps that are still restarting are back in a few minutes.
        </p>
        <Button asChild>
          <a href={change.hubUrl}>Go to the Hub</a>
        </Button>
      </Card>
    );
  if (silence === "signed-out")
    return (
      <Card className="flex flex-col items-start gap-3 p-5" role="status">
        <p>You have been signed out. Sign in again to see how the change went.</p>
        <Button asChild>
          <a href="/sign-in?next=/settings/tunnel">Sign in</a>
        </Button>
      </Card>
    );

  const open = change.state === "connecting" || change.state === "verifying";
  return (
    <section aria-labelledby="changing" className="flex flex-col gap-4">
      <SectionHeading
        id="changing"
        title={change.domain === tunnel.domain ? "Changing the tunnel" : `Moving to ${change.domain}`}
      />
      <Working>{progress[change.state]}</Working>
      {change.state === "verifying" && change.expiresAt && silence === "" && (
        <p className="text-[15px] text-muted-foreground">
          {countdown(change.expiresAt, now)} left, then everything goes back as it was.
        </p>
      )}
      {silence === "unreachable" && (
        <Alert>
          The Hub does not answer here right now, which is expected while a new tunnel is checked. If nothing reaches it
          through the new tunnel in about 10 minutes, it goes back to the old one by itself.
          {change.domain !== tunnel.domain && (
            <>
              {" "}
              If the other tab says the Tunnel is changed, go on at{" "}
              <a href={change.hubUrl} className="font-semibold text-link underline underline-offset-4">
                {host}
              </a>
              : this address no longer works.
            </>
          )}
        </Alert>
      )}
      {open && (
        <>
          <RouteList routes={change.routes} />
          {link ? (
            <ContinueAtHub hubUrl={change.hubUrl} link={() => Promise.resolve(link)} />
          ) : (
            <Alert>
              The link that finishes this change was on the page that started it. If that page is gone, call the change off and
              start again.
            </Alert>
          )}
          {cancel.error && <Alert variant="destructive">{cancel.error}</Alert>}
          <Button type="button" variant="ghost" disabled={cancel.pending} onClick={() => void cancel.run()}>
            {cancel.pending ? "Calling it off…" : "Call the change off"}
          </Button>
        </>
      )}
    </section>
  );
}

function ChangeEnded({ outcome }: { outcome: TunnelChange | "dropped" }) {
  if (outcome === "dropped")
    return <Alert variant="destructive">The Hub restarted during the change, so it was not saved. Start it again.</Alert>;
  switch (outcome.state) {
    case "done":
      return (
        <Alert variant={outcome.error ? "destructive" : "default"}>
          {outcome.error ? `The change is saved, but: ${outcome.error}` : "The Tunnel is changed, and the Hub is reachable through it."}
        </Alert>
      );
    case "cancelled":
      // The error says it was called off, and what could not be put back.
      return <Alert>Nothing was saved: {outcome.error ?? "the change was called off"}.</Alert>;
    default:
      return (
        <div className="flex flex-col gap-3">
          <Alert variant="destructive">
            The last change {outcome.state === "expired" ? "ran out of time" : "failed"}, and nothing was saved
            {outcome.error ? `: ${outcome.error}` : "."}
          </Alert>
          <ConnectorLogs lines={outcome.logs ?? []} />
        </div>
      );
  }
}
