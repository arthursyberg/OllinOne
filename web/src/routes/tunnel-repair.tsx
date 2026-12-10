import { CheckCircle2, Wrench } from "lucide-react";
import * as React from "react";
import { useSearchParams } from "react-router";

import { api, ApiError, type TunnelChange, type TunnelRepairStatus } from "@/api";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useAction } from "@/lib/use-action";
import { errorText } from "@/session";

/**
 * TunnelRepairPage is Tunnel Repair. At the Core's own address it takes the
 * recovery code and a new tunnel token, then shows the routes to add and
 * the link that proves them; through the Tunnel, with the link's token, it
 * finishes the repair. A minimal screen: #67 gives it its final design.
 */
export function TunnelRepairPage() {
  const [params] = useSearchParams();
  const token = params.get("token");
  return token ? <FinishRepair token={token} /> : <StartRepair />;
}

function StartRepair() {
  const [status, setStatus] = React.useState<TunnelRepairStatus | null>(null);
  const [change, setChange] = React.useState<TunnelChange | null>(null);
  const [logs, setLogs] = React.useState<string[]>([]);
  const [loadError, setLoadError] = React.useState("");
  const changeRef = React.useRef(change);
  changeRef.current = change;

  // Ask again every few seconds: the page closes once the Tunnel is back.
  React.useEffect(() => {
    let cancelled = false;
    const load = async () => {
      const before = changeRef.current;
      try {
        const st = await api.tunnelRepair();
        if (cancelled) return;
        setStatus(st);
        setLoadError("");
        // The Hub gave the change up: back to the form. A change begun
        // while this answer was on its way stays.
        if (!st.change) setChange((c) => (c === before ? null : c));
      } catch (err) {
        if (!cancelled) setLoadError(errorText(err));
      }
    };
    void load();
    const timer = setInterval(load, 5000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, []);

  const repair = useAction(async (d: FormData) => {
    setLogs([]);
    try {
      const res = await api.repairTunnel(
        String(d.get("recoveryCode")).trim(),
        String(d.get("token")).trim(),
        String(d.get("domain")).trim(),
      );
      setChange(res.change);
    } catch (err) {
      // cloudflared's last lines say why a tunnel did not connect.
      if (err instanceof ApiError && Array.isArray(err.data.logs)) setLogs(err.data.logs.map(String));
      throw err;
    }
  });

  if (loadError && !status) {
    return <FlowScreen icon={Wrench} title="Tunnel Repair" lede={loadError} />;
  }
  if (!status) return <Loading />;
  if (!status.open) {
    return (
      <FlowScreen
        icon={CheckCircle2}
        kicker="Tunnel Repair"
        title="Your Hub is reachable"
        lede="The Tunnel is connected, so there is nothing to repair here."
      >
        {status.hubUrl && (
          <Button asChild size="lg" className="mt-auto w-full">
            <a href={status.hubUrl}>Open your Hub</a>
          </Button>
        )}
      </FlowScreen>
    );
  }

  if (change) {
    return (
      <FlowScreen
        icon={Wrench}
        kicker="Tunnel Repair"
        title="Add the routes, then open the link"
        lede={`The new tunnel is connected. In the Cloudflare dashboard, give it these two published applications, then open the link: it proves ${change.hubUrl} reaches this Hub. Nothing is saved until it does.`}
      >
        <ul className="mb-5 flex flex-col gap-2">
          {change.routes.map((r) => (
            <li key={r.hostname} className="rounded-2xl bg-secondary px-4 py-3 font-mono text-sm">
              {r.hostname} → {r.service}
            </li>
          ))}
        </ul>
        <div className="mt-auto flex flex-col gap-3">
          {/* In a new tab, so this page stays for another try. */}
          <Button asChild size="lg" className="w-full">
            <a href={change.url} target="_blank" rel="noreferrer">
              Open {change.hubUrl}
            </a>
          </Button>
          <Button variant="secondary" size="lg" className="w-full" onClick={() => setChange(null)}>
            Start over
          </Button>
        </div>
      </FlowScreen>
    );
  }

  return (
    <FlowScreen
      icon={Wrench}
      kicker="Tunnel Repair"
      title="Repair your Tunnel"
      lede="The Tunnel has been down for a while, so nobody can reach your Hub. Paste a new tunnel token from the Cloudflare dashboard, with the recovery code from your Recovery Kit."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void repair.run(new FormData(e.currentTarget));
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="recoveryCode">Recovery code</Label>
          <Input
            id="recoveryCode"
            name="recoveryCode"
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            required
            autoFocus
            className="font-mono"
          />
          <Label htmlFor="token" className="mt-2">
            Tunnel token, or the whole install command
          </Label>
          <Input id="token" name="token" autoComplete="off" spellCheck={false} required className="font-mono" />
          <Label htmlFor="domain" className="mt-2">
            New domain (leave empty to keep {status.domain ?? "the current one"})
          </Label>
          <Input id="domain" name="domain" autoComplete="off" autoCapitalize="none" spellCheck={false} />
        </div>
        <div className="mt-auto flex flex-col gap-3 pt-6">
          {repair.error && <Alert variant="destructive">{repair.error}</Alert>}
          {logs.length > 0 && (
            <pre className="max-h-48 overflow-auto rounded-2xl bg-secondary px-4 py-3 text-xs whitespace-pre-wrap">
              {logs.join("\n")}
            </pre>
          )}
          <Button type="submit" size="lg" className="w-full" disabled={repair.pending}>
            {repair.pending ? "Connecting…" : "Repair the Tunnel"}
          </Button>
        </div>
      </form>
    </FlowScreen>
  );
}

function FinishRepair({ token }: { token: string }) {
  const [state, setState] = React.useState<{ done: boolean; error: string; hubUrl?: string; warning?: string } | null>(null);
  React.useEffect(() => {
    api
      .verifyTunnelRepair(token)
      .then((t) => setState({ done: true, error: "", hubUrl: t.hubUrl, warning: t.warning }))
      .catch((err) => setState({ done: false, error: errorText(err) }));
  }, [token]);
  if (!state) return <Loading label="Checking the Tunnel…" />;
  if (!state.done) return <FlowScreen icon={Wrench} kicker="Tunnel Repair" title="The repair did not finish" lede={state.error} />;
  return (
    <FlowScreen icon={CheckCircle2} kicker="Tunnel Repair" title="Your Hub is back" lede="The new tunnel is saved, and your Hub is reachable again.">
      {state.warning && <Alert>{state.warning}</Alert>}
      <Button asChild size="lg" className="mt-auto w-full">
        <a href={state.hubUrl ?? "/"}>Open your Hub</a>
      </Button>
    </FlowScreen>
  );
}
