import { ArrowLeftRight, CheckCircle2, LinkIcon, type LucideIcon } from "lucide-react";
import * as React from "react";
import { useSearchParams } from "react-router";

import { api, ApiError } from "@/api";
import { FlowScreen } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Working } from "@/components/working";
import { errorText } from "@/session";

/**
 * TunnelChangePage is where the link of a Tunnel change made in settings
 * leads, at the Hub's address under the changed Tunnel: arriving finishes
 * the change.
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
      lede="Your Hub is reachable here, and the change is saved. If it moved to a new domain, everyone signs in again at this address, phones pair again, and Apps that are still restarting are back in a few minutes."
    />
  );
}

// How long to keep asking a Hub that does not answer.
const patience = 60_000;

type Finish =
  | { state: "checking" }
  | { state: "done"; hubUrl: string; warning?: string }
  | { state: "failed"; message: string }
  | { state: "unanswered"; message: string };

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
  const [finish, setFinish] = React.useState<Finish>({ state: "checking" });
  const run = React.useCallback(async () => {
    setFinish({ state: "checking" });
    const giveUp = Date.now() + patience;
    for (;;) {
      try {
        const t = await api.verifyTunnelChange(token);
        return setFinish({ state: "done", hubUrl: t.hubUrl ?? "/", warning: t.warning });
      } catch (err) {
        const answered = err instanceof ApiError && err.fromHub;
        if (answered && err.code !== "change_connecting") return setFinish({ state: "failed", message: errorText(err) });
        if (!answered && Date.now() > giveUp) return setFinish({ state: "unanswered", message: errorText(err) });
        // The new tunnel is still connecting, and cuts the Hub off while it
        // does: ask again in a moment.
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
    }
  }, [token]);
  // The token works once, even when React runs the effect twice.
  const begun = React.useRef(false);
  React.useEffect(() => {
    if (begun.current) return;
    begun.current = true;
    void run();
  }, [run]);

  switch (finish.state) {
    case "checking":
      return (
        <FlowScreen icon={icon} kicker={kicker} title="Finishing the change" lede="Your browser reached the Hub, which saves the change once its new tunnel is connected.">
          <Working>Checking and saving. If the Hub moves to a new domain, this can take a minute: keep this page open.</Working>
        </FlowScreen>
      );
    case "done":
      return (
        <FlowScreen icon={CheckCircle2} kicker={kicker} title={title} lede={lede}>
          {finish.warning && <Alert>{finish.warning}</Alert>}
          <Button asChild size="lg" className="mt-auto w-full">
            <a href={finish.hubUrl}>Open your Hub</a>
          </Button>
        </FlowScreen>
      );
    case "unanswered":
      return (
        <FlowScreen icon={icon} kicker={kicker} title="No answer yet" lede="The Hub stopped answering. Wait a moment, then try again.">
          <Alert variant="destructive">{finish.message}</Alert>
          <Button size="lg" className="mt-auto w-full" onClick={() => void run()}>
            Try again
          </Button>
        </FlowScreen>
      );
    case "failed":
      return (
        <FlowScreen
          icon={LinkIcon}
          kicker={kicker}
          title={failed}
          lede="Go back to the page this link came from to see how the change stands, or to start it again."
        >
          <Alert variant="destructive">{finish.message}</Alert>
          <Button asChild size="lg" className="mt-auto w-full">
            <a href="/">Open your Hub</a>
          </Button>
        </FlowScreen>
      );
  }
}
