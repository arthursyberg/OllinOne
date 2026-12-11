import * as React from "react";

import { ApiError, type TunnelRoute } from "@/api";
import { CopyButton } from "@/components/copy-button";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Working } from "@/components/working";
import { useAction } from "@/lib/use-action";

// What first-run setup, the Tunnel's settings and Tunnel Repair share: they
// all take a token, show the routes to add, and have the browser prove them.

/** TunnelTokenField takes a tunnel token, or the whole install command it sits in. */
export function TunnelTokenField({ label = "Install command or tunnel token", ...props }: { label?: string } & React.ComponentProps<"textarea">) {
  const id = React.useId();
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id} className="leading-snug">
        {label}
      </Label>
      <Textarea
        id={id}
        name="token"
        rows={4}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        placeholder="Paste it here"
        aria-describedby={`${id}-hint`}
        className="font-mono text-[15px] break-all"
        {...props}
      />
      <p id={`${id}-hint`} className="text-sm text-muted-foreground">
        Do not run the command anywhere: the Hub runs the connector itself. It holds your tunnel's token, so keep it to
        yourself.
      </p>
    </div>
  );
}

/** DomainField takes the domain the Admin added to Cloudflare. */
export function DomainField({ label, ...props }: { label: string } & React.ComponentProps<"input">) {
  const id = React.useId();
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id} className="leading-snug">
        {label}
      </Label>
      <Input
        id={id}
        name="domain"
        inputMode="url"
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        {...props}
      />
    </div>
  );
}

/** TokenGuide says where the Cloudflare dashboard has the token, folded until asked for. */
export function TokenGuide() {
  return (
    <details className="rounded-2xl border-2 border-border bg-card px-4 py-3">
      <summary className="cursor-pointer rounded-lg py-1 text-[15px] font-semibold text-link">
        Where do I find it?
      </summary>
      <ol className="mt-2 flex list-decimal flex-col gap-3 pb-1 pl-5 text-[15px] leading-relaxed">
        <li>
          <strong>Put your domain on Cloudflare.</strong> You need a domain of your own, added to your own Cloudflare
          account; the free plan is enough.{" "}
          <GuideLink href="https://developers.cloudflare.com/fundamentals/manage-domains/add-site/">How to add a domain</GuideLink>
        </li>
        <li>
          <strong>Create a tunnel.</strong> In the Cloudflare dashboard, go to Networking, then Tunnels, select Create a
          tunnel, and give it a name such as OllinOne.{" "}
          <GuideLink href="https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel/">
            How to create a tunnel
          </GuideLink>
        </li>
        <li>
          <strong>Copy the install command</strong> Cloudflare shows, whichever system it is for, and paste it here.
        </li>
      </ol>
    </details>
  );
}

function GuideLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className="font-semibold text-link underline underline-offset-4">
      {children}
    </a>
  );
}

/** CloudflareCosts says plainly what the Tunnel costs. */
export function CloudflareCosts() {
  return (
    <p className="rounded-2xl bg-secondary px-4 py-3 text-[15px] leading-snug">
      <strong>Cloudflare can see your traffic, and the Hub needs the internet.</strong> Every visit to the Hub, at home
      too, goes through Cloudflare, which can see pages, files and sign-ins. Without the internet, or while Cloudflare is
      down, no device can reach the Hub.
    </p>
  );
}

/** connectorLogs are cloudflared's last lines, when err says a tunnel did not connect. */
export function connectorLogs(err: unknown): string[] {
  return err instanceof ApiError && Array.isArray(err.data.logs) ? err.data.logs.map(String) : [];
}

/** ConnectorLogs folds away what cloudflared said when a tunnel did not connect. */
export function ConnectorLogs({ lines }: { lines: string[] }) {
  if (lines.length === 0) return null;
  return (
    <details className="rounded-2xl border-2 border-border bg-card px-4 py-3">
      <summary className="cursor-pointer rounded-lg py-1 text-[15px] font-semibold">
        What the connector said
      </summary>
      <pre className="mt-2 max-h-48 overflow-auto font-mono text-xs leading-relaxed whitespace-pre-wrap text-muted-foreground [overflow-wrap:anywhere]">
        {lines.join("\n")}
      </pre>
    </details>
  );
}

/** RouteList shows the published applications to add in the Cloudflare dashboard, each part with a copy button. */
export function RouteList({ routes }: { routes: TunnelRoute[] }) {
  return (
    <div className="flex flex-col gap-3">
      <ol className="flex flex-col gap-3">
        {routes.map((r, i) => (
          <li key={r.hostname}>
            <Card className="flex flex-col gap-2 p-4">
              <p className="font-display font-extrabold">Route {i + 1}</p>
              <RoutePart name="Hostname" value={r.hostname} />
              <RoutePart name="Service" value={r.service} />
            </Card>
          </li>
        ))}
      </ol>
      <p className="text-sm leading-relaxed text-muted-foreground">
        In the Cloudflare dashboard, open your tunnel's routes and add a published application for each. If Cloudflare adds
        no DNS record for the <code className="font-mono">*</code> name by itself, add a proxied CNAME record named{" "}
        <code className="font-mono">*</code> that points to your tunnel.
      </p>
      <p className="text-sm leading-relaxed text-muted-foreground">
        If another tunnel had these names before, their old DNS records may still lead to it. Under your domain&apos;s DNS
        records, check that both point to this tunnel: its id, then{" "}
        <code className="font-mono [overflow-wrap:anywhere]">.cfargotunnel.com</code>.
      </p>
    </div>
  );
}

function RoutePart({ name, value }: { name: string; value: string }) {
  return (
    <div className="flex items-center gap-3">
      <div className="min-w-0 flex-1">
        <p className="text-sm text-muted-foreground">{name}</p>
        <p className="font-mono text-[15px] font-semibold [overflow-wrap:anywhere]">{value}</p>
      </div>
      <CopyButton text={value} what={value} variant="secondary" size="sm" className="min-h-11" />
    </div>
  );
}

// How long after opening the Hub's address to say it is not reachable yet.
const patience = 15_000;

/**
 * openLink opens the link that link() asks the Hub for in a tab of its own,
 * or here where the browser allows no new tab; it says which. Call it from
 * a click.
 */
export async function openLink(link: () => Promise<string>): Promise<"tab" | "here"> {
  // Opened by the click itself, before the link is here: browsers block a
  // tab opened later.
  const tab = window.open("", "_blank");
  try {
    const url = await link();
    if (!tab) {
      location.assign(url);
      return "here";
    }
    tab.location.replace(url);
    tab.opener = null;
    return "tab";
  } catch (err) {
    tab?.close();
    throw err;
  }
}

/**
 * ContinueAtHub opens the one-time link that proves the routes work, in a
 * tab of its own so this page stays for another try. The page around it
 * watches for the Hub to say a browser arrived, and then replaces it; until
 * then it says the Hub is not reachable yet, and offers to try again.
 */
export function ContinueAtHub({ hubUrl, link }: { hubUrl: string; link: () => Promise<string> }) {
  const [state, setState] = React.useState<"ready" | "waiting" | "not-yet">("ready");
  React.useEffect(() => {
    if (state !== "waiting") return;
    const t = setTimeout(() => setState("not-yet"), patience);
    return () => clearTimeout(t);
  }, [state]);

  const open = useAction(async () => {
    if ((await openLink(link)) === "tab") setState("waiting");
  });
  const host = new URL(hubUrl).host;

  return (
    <div className="flex flex-col gap-3">
      {state === "waiting" && <Working>Waiting for your browser to reach {host} in the other tab…</Working>}
      {state === "not-yet" && (
        <div role="status" className="rounded-2xl border-2 border-primary/50 bg-card px-4 py-3 text-[15px] leading-relaxed">
          <p className="font-display text-lg font-extrabold">Not reachable yet</p>
          <p>
            Your browser has not reached this Hub at {host}. If the other tab shows an error, close it, then:
          </p>
          <ul className="mt-1 list-disc pl-5">
            <li>check both routes are in the Cloudflare dashboard, exactly as shown above;</li>
            <li>check the DNS records of both names point to this tunnel, not an older one;</li>
            <li>if you just added them, give them a few minutes;</li>
            <li>try again. Nothing is lost by trying.</li>
          </ul>
        </div>
      )}
      {open.error && <Alert variant="destructive">{open.error}</Alert>}
      <Button type="button" size="lg" className="w-full" disabled={open.pending} onClick={() => void open.run()}>
        {open.pending ? "Opening…" : state === "ready" ? "Continue at your Hub" : "Try again"}
      </Button>
      {state === "ready" && (
        <p className="text-center text-sm text-muted-foreground">
          Opens <span className="[overflow-wrap:anywhere]">{host}</span> in a new tab
        </p>
      )}
    </div>
  );
}
