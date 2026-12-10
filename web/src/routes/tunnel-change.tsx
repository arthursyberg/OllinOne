import { ArrowLeftRight, CheckCircle2, type LucideIcon } from "lucide-react";
import * as React from "react";
import { useSearchParams } from "react-router";

import { api, ApiError } from "@/api";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { errorText } from "@/session";

/**
 * TunnelChangePage is where the link of a Tunnel change made in settings
 * leads, at the Hub's address under the changed Tunnel: arriving finishes
 * the change. A minimal screen: #67 gives it its final design.
 */
export function TunnelChangePage() {
  const [params] = useSearchParams();
  return (
    <FinishTunnelChange
      token={params.get("token") ?? ""}
      icon={ArrowLeftRight}
      kicker="Tunnel"
      failed="The change did not finish"
      title="The Tunnel is changed"
      lede="If the Hub moved to a new domain, everyone signs in again here, and Apps that are still restarting are back in a few minutes."
    />
  );
}

/** FinishTunnelChange finishes the change its one-time token is for. */
export function FinishTunnelChange(props: {
  token: string;
  icon: LucideIcon;
  kicker: string;
  failed: string;
  title: string;
  lede: string;
}) {
  const { token, icon, kicker, failed, title, lede } = props;
  const [state, setState] = React.useState<{ done: boolean; error?: string; hubUrl?: string; warning?: string } | null>(null);
  React.useEffect(() => {
    let cancelled = false;
    const finish = async () => {
      try {
        const t = await api.verifyTunnelChange(token);
        if (!cancelled) setState({ done: true, hubUrl: t.hubUrl, warning: t.warning });
      } catch (err) {
        if (cancelled) return;
        // The new tunnel is still connecting: ask again in a moment.
        if (err instanceof ApiError && err.code === "change_connecting") setTimeout(() => void finish(), 1000);
        else setState({ done: false, error: errorText(err) });
      }
    };
    void finish();
    return () => {
      cancelled = true;
    };
  }, [token]);
  if (!state) return <Loading label="Checking the Tunnel…" />;
  if (!state.done) return <FlowScreen icon={icon} kicker={kicker} title={failed} lede={state.error ?? ""} />;
  return (
    <FlowScreen icon={CheckCircle2} kicker={kicker} title={title} lede={lede}>
      {state.warning && <Alert>{state.warning}</Alert>}
      <Button asChild size="lg" className="mt-auto w-full">
        <a href={state.hubUrl ?? "/"}>Open your Hub</a>
      </Button>
    </FlowScreen>
  );
}
