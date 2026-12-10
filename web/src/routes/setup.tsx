import { CheckCircle2, Globe, History, House, KeyRound, LinkIcon, PartyPopper, Route, ShieldCheck, UserPlus, Waypoints } from "lucide-react";
import * as React from "react";
import { Link, Navigate, useNavigate, useSearchParams } from "react-router";

import { api, ApiError, type DestinationKind, type SetupStarted, type SetupStatus } from "@/api";
import { BucketFields, ExternalFields, externalKinds, Field } from "@/components/destination-fields";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { FormFooter } from "@/components/form-footer";
import { NewPasswordFields, newPassword } from "@/components/new-password";
import { RecoveryKitSheet } from "@/components/recovery-kit-sheet";
import { RepairKeyField } from "@/components/repair-key-field";
import { Select } from "@/components/section-page";
import {
  CloudflareCosts,
  ConnectorLogs,
  connectorLogs,
  ContinueAtHub,
  DomainField,
  openLink,
  RouteList,
  TokenGuide,
  TunnelTokenField,
} from "@/components/tunnel-parts";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Working } from "@/components/working";
import { setupScreen } from "@/lib/setup-screen";
import { tidyDomain } from "@/lib/tunnel-change";
import { useAction } from "@/lib/use-action";
import { useWatch } from "@/lib/use-watch";
import { errorText, useSession } from "@/session";

// How often setup asks whether the browser arrived, or a restore ended.
const watchEvery = 2000;

const steps = ["Connect", "Your domain", "Routes", "First Admin", "Recovery Kit", "Repairs"] as const;

/** stepOf is what FlowScreen shows of where a step is in setup. */
function stepOf(name: (typeof steps)[number]) {
  const step = steps.indexOf(name) + 1;
  return { progress: { step, of: steps.length }, kicker: `Step ${step} · ${name}` };
}

type Answer =
  | { state: "loading" }
  | { state: "failed"; title: string; message: string; retry?: () => void }
  | { state: "loaded"; status: SetupStatus };

/**
 * SetupPage is /setup, first-run setup. At the Core's own address it sets
 * up the Tunnel: token, domain and routes. The one-time link then carries
 * the browser here at the Hub's address, through the Tunnel, where the
 * Admin creates the first Admin or starts a Hub Restore, saves the Recovery
 * Kit and may set a Repair Key. The Hub remembers the step, so a reload
 * goes on where setup was.
 */
export function SetupPage() {
  const { session, signedIn } = useSession();
  const [params, setParams] = useSearchParams();
  const token = params.get("token");
  const [answer, setAnswer] = React.useState<Answer>({ state: "loading" });
  // What only this visit knows: the keys shown once, or that setup is over.
  const [started, setStarted] = React.useState<SetupStarted | null>(null);
  const [finished, setFinished] = React.useState(false);

  const load = React.useCallback(async () => {
    setAnswer({ state: "loading" });
    try {
      setAnswer({ state: "loaded", status: await api.setupStatus() });
    } catch (err) {
      setAnswer({ state: "failed", title: "Your Hub did not answer", message: errorText(err), retry: () => void load() });
    }
  }, []);

  const arrive = React.useCallback(
    async (token: string) => {
      setAnswer({ state: "loading" });
      try {
        setAnswer({ state: "loaded", status: await api.claimSetup(token) });
      } catch (err) {
        if (!(err instanceof ApiError && err.fromHub))
          return setAnswer({
            state: "failed",
            title: "Your Hub did not answer",
            message: errorText(err),
            retry: () => void arrive(token),
          });
        // A link opened twice in the browser that used it goes on.
        const status = await api.setupStatus().catch(() => null);
        if (status && (status.claimed || !status.open)) setAnswer({ state: "loaded", status });
        else setAnswer({ state: "failed", title: "This link no longer works", message: errorText(err) });
      }
      // The link is used up: keep it out of the address and the history.
      setParams({}, { replace: true });
    },
    [setParams],
  );

  // The link works once, even when React runs the effect twice.
  const begun = React.useRef(false);
  React.useEffect(() => {
    if (begun.current) return;
    begun.current = true;
    void (token ? arrive(token) : load());
  }, [token, arrive, load]);

  if (finished) return <FinishedStep />;
  if (started)
    return (
      <RecoveryKitStep
        started={started}
        onDone={async (user) => {
          const status = await api.setupStatus().catch(() => null);
          signedIn(user);
          setStarted(null);
          if (status?.sshKeyStep) setAnswer({ state: "loaded", status });
          else setFinished(true);
        }}
      />
    );
  if (answer.state === "loading" || session.state === "loading") return <Loading />;
  if (answer.state === "failed")
    return (
      <FlowScreen icon={LinkIcon} kicker="First-run setup" title={answer.title}>
        <Alert variant="destructive">{answer.message}</Alert>
        {answer.retry && (
          <Button size="lg" className="mt-auto w-full" onClick={answer.retry}>
            Try again
          </Button>
        )}
      </FlowScreen>
    );

  const { status } = answer;
  const next = (status: SetupStatus) => setAnswer({ state: "loaded", status });
  const screen = setupScreen(status, session.state === "signed-in");
  switch (screen) {
    case "not-home":
      return (
        <FlowScreen
          icon={House}
          kicker="First-run setup"
          title="Set your Hub up from home"
          lede="This Hub has not been set up yet. For safety, setup is only open to the home network the Hub is on: connect this device to it, then reload this page."
        />
      );
    case "token":
    case "domain":
    case "routes":
      return <TunnelSteps furthest={screen} status={status} next={next} />;
    case "reachable":
      return <ReachableStep status={status} />;
    case "unclaimed":
      return (
        <FlowScreen
          icon={LinkIcon}
          kicker="First-run setup"
          title="This Hub is not set up yet"
          lede="Open setup at the Core's own address, the one its screen shows, on the home network the Hub is on. Its link brings you back here."
        >
          <RestoreFailed status={status} />
        </FlowScreen>
      );
    case "admin":
      return <AdminStep status={status} onStarted={setStarted} next={next} />;
    case "restoring":
      return <Restoring next={next} />;
    case "ssh":
      return <RepairKeyStep onDone={() => setFinished(true)} />;
    case "sign-in":
      return <Navigate to="/sign-in" replace />;
    case "home":
      return <Navigate to="/" replace />;
  }
}

async function setupLink(): Promise<string> {
  return (await api.setupLink()).url;
}

/** ReachableStep is where setup ends at the Core's own address: the rest is at the Hub's. */
function ReachableStep({ status }: { status: SetupStatus }) {
  const open = useAction(async () => void (await openLink(setupLink)));
  return (
    <FlowScreen
      icon={CheckCircle2}
      {...stepOf("Routes")}
      title="Your Hub is reachable"
      lede={
        <>
          The routes work. Setup goes on at <strong className="text-foreground [overflow-wrap:anywhere]">{status.hubUrl}</strong>, in
          the tab that opened there. If you closed it, open it again.
        </>
      }
    >
      <div className="mt-auto flex flex-col gap-2">
        {open.error && <Alert variant="destructive">{open.error}</Alert>}
        <Button variant="secondary" size="lg" className="w-full" disabled={open.pending} onClick={() => void open.run()}>
          Open it again
        </Button>
      </div>
    </FlowScreen>
  );
}

type TunnelStep = "token" | "domain" | "routes";

/** TunnelSteps are the steps at the Core's own address; until the Tunnel is verified, the Admin may go back. */
function TunnelSteps({
  furthest,
  status,
  next,
}: {
  furthest: TunnelStep;
  status: SetupStatus;
  next: (status: SetupStatus) => void;
}) {
  // The step gone back to, if any: the Hub knows only the furthest.
  const [back, setBack] = React.useState<TunnelStep | null>(null);
  const saved = (status: SetupStatus) => {
    setBack(null);
    next(status);
  };
  switch (back ?? furthest) {
    case "token":
      return <TokenStep replacing={furthest !== "token"} onSaved={saved} onKeep={() => setBack(null)} />;
    case "domain":
      return <DomainStep status={status} onSaved={saved} onBack={() => setBack("token")} />;
    case "routes":
      return <RoutesStep status={status} next={next} onBack={() => setBack("domain")} />;
  }
}

function TokenStep({
  replacing,
  onSaved,
  onKeep,
}: {
  /** Whether a token is connected already, which this one would replace. */
  replacing: boolean;
  onSaved: (status: SetupStatus) => void;
  onKeep: () => void;
}) {
  const [logs, setLogs] = React.useState<string[]>([]);
  const connect = useAction(async (token: string) => {
    setLogs([]);
    try {
      onSaved(await api.setupTunnel(token));
    } catch (err) {
      setLogs(connectorLogs(err));
      throw err;
    }
  });
  return (
    <FlowScreen
      icon={Waypoints}
      {...stepOf("Connect")}
      title="Connect your Tunnel"
      lede="Every device reaches your Hub at your own domain, at home and away, through a Cloudflare Tunnel in your own Cloudflare account. Paste the tunnel's install command to start."
    >
      <form
        className="flex flex-1 flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void connect.run(String(new FormData(e.currentTarget).get("token")));
        }}
      >
        <TunnelTokenField required readOnly={connect.pending} />
        <TokenGuide />
        <CloudflareCosts />
        {connect.pending && <Working>Starting the Tunnel and waiting for Cloudflare. This can take half a minute.</Working>}
        <ConnectorLogs lines={logs} />
        <FormFooter error={connect.error} pending={connect.pending} label="Connect" pendingLabel="Connecting…">
          {replacing && (
            <Button type="button" variant="ghost" size="lg" className="w-full" disabled={connect.pending} onClick={onKeep}>
              Keep the connected tunnel
            </Button>
          )}
        </FormFooter>
      </form>
    </FlowScreen>
  );
}

function DomainStep({
  status,
  onSaved,
  onBack,
}: {
  status: SetupStatus;
  onSaved: (status: SetupStatus) => void;
  onBack: () => void;
}) {
  const [domain, setDomain] = React.useState(status.domain ?? "");
  const save = useAction(async () => onSaved(await api.setupDomain(domain)));
  const tidy = tidyDomain(domain);
  return (
    <FlowScreen
      icon={Globe}
      {...stepOf("Your domain")}
      title="What is your domain?"
      lede={`${status.connected ? "Your Tunnel is connected to Cloudflare. " : ""}Now type the domain you added there: your Hub and every App get a name under it.`}
      onBack={save.pending ? undefined : onBack}
    >
      <form
        className="flex flex-1 flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void save.run();
        }}
      >
        <DomainField
          label="Domain"
          placeholder="example.com"
          required
          autoFocus
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
        />
        <ul aria-label="Names under your domain" className="flex flex-wrap gap-2">
          {["hub", "notes", "photos"].map((name) => (
            <li key={name} className="max-w-full rounded-full bg-secondary px-3.5 py-2 text-sm [overflow-wrap:anywhere]">
              {name}.{tidy || "example.com"}
            </li>
          ))}
        </ul>
        <NotConnected status={status} />
        <FormFooter error={save.error} pending={save.pending} label="Continue" pendingLabel="Saving…" />
      </form>
    </FlowScreen>
  );
}

function RoutesStep({
  status,
  next,
  onBack,
}: {
  status: SetupStatus;
  next: (status: SetupStatus) => void;
  onBack: () => void;
}) {
  useWatch(async () => {
    const now = await api.setupStatus();
    if (now.step !== "verify" || now.connected !== status.connected) next(now);
  }, watchEvery);
  return (
    <FlowScreen
      icon={Route}
      {...stepOf("Routes")}
      title="Send your names to the Hub"
      lede="Add these two routes to your tunnel in the Cloudflare dashboard, then continue: your browser opens the Hub at its own address, which proves they work."
      onBack={onBack}
    >
      <div className="flex flex-1 flex-col gap-4">
        <RouteList routes={status.routes ?? []} />
        <NotConnected status={status} />
        <div className="mt-auto pt-2">
          <ContinueAtHub hubUrl={status.hubUrl ?? ""} link={setupLink} />
        </div>
      </div>
    </FlowScreen>
  );
}

/** NotConnected warns that a tunnel that connected before is not connected now. */
function NotConnected({ status }: { status: SetupStatus }) {
  if (status.connected) return null;
  return (
    <Alert variant="destructive">
      The Tunnel is not connected to Cloudflare right now. Check the Core's internet connection; if the tunnel was deleted,
      go back and paste another token.
    </Alert>
  );
}

function RestoreFailed({ status }: { status: SetupStatus }) {
  if (status.restore?.state !== "failed") return null;
  return (
    <Alert variant="destructive" className="mb-4">
      Restoring from the backup failed: {status.restore.error ?? "unknown error"}
    </Alert>
  );
}

/** AdminStep creates the first Admin, or, for a Hub whose machine died, starts a Hub Restore instead. */
function AdminStep({
  status,
  onStarted,
  next,
}: {
  status: SetupStatus;
  onStarted: (started: SetupStarted) => void;
  next: (status: SetupStatus) => void;
}) {
  // After a failed restore the Admin most likely wants to try it again.
  const [restoring, setRestoring] = React.useState(status.restore?.state === "failed");
  const create = useAction(async (form: HTMLFormElement) => {
    const d = new FormData(form);
    onStarted(await api.startSetup(String(d.get("username")).trim(), newPassword(d)));
  });
  if (restoring && status.canRestore) return <RestoreStep status={status} next={next} onBack={() => setRestoring(false)} />;
  return (
    <FlowScreen
      icon={UserPlus}
      {...stepOf("First Admin")}
      title="Create the first Admin"
      lede="Your Hub is reachable. This is you: the first Admin installs Apps, invites Users and manages the Hub."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void create.run(e.currentTarget);
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="username">Username</Label>
          <Input id="username" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus />
          <NewPasswordFields />
        </div>
        <FormFooter error={create.error} pending={create.pending} label="Continue" pendingLabel="Creating…">
          {status.canRestore && (
            <Button type="button" variant="ghost" size="lg" className="h-auto min-h-14 w-full whitespace-normal" onClick={() => setRestoring(true)}>
              Bringing back an old Hub? Restore from a backup
            </Button>
          )}
        </FormFooter>
      </form>
    </FlowScreen>
  );
}

const places: { kind: DestinationKind; label: string }[] = [
  ...externalKinds,
  { kind: "s3", label: "A bucket (S3-compatible, such as Backblaze B2)" },
];

/** RestoreStep starts a Hub Restore: the backup key, and where the backups are. */
function RestoreStep({
  status,
  next,
  onBack,
}: {
  status: SetupStatus;
  next: (status: SetupStatus) => void;
  onBack: () => void;
}) {
  const [kind, setKind] = React.useState<DestinationKind>("drive");
  const restore = useAction(async (form: HTMLFormElement) => {
    const body: Record<string, string> = {};
    for (const [k, v] of new FormData(form).entries()) if (typeof v === "string") body[k] = v;
    const { backup } = await api.restoreHub(body);
    next({ ...status, restore: { state: "restoring", backupTakenAt: backup.takenAt, updatedAt: new Date().toISOString() } });
  });
  return (
    <FlowScreen
      icon={History}
      {...stepOf("First Admin")}
      title="Restore from a backup"
      lede={
        <>
          Bring back a Hub whose machine died: its Users, settings, Apps and their data. It keeps the Tunnel you just set up,
          so every App moves to {status.domain ?? "this domain"}, even if the backup had another.
        </>
      }
      onBack={restore.pending ? undefined : onBack}
    >
      <RestoreFailed status={status} />
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void restore.run(e.currentTarget);
        }}
      >
        <div className="flex flex-col gap-4">
          <Field label="Backup encryption key" name="backupKey" hint="As your Recovery Kit shows it." />
          <div className="flex flex-col gap-2">
            <Label htmlFor="kind">Where are the backups?</Label>
            <Select id="kind" name="kind" value={kind} onChange={(e) => setKind(e.target.value as DestinationKind)}>
              {places.map((p) => (
                <option key={p.kind} value={p.kind}>
                  {p.label}
                </option>
              ))}
            </Select>
          </div>
          {kind === "s3" ? <BucketFields /> : <ExternalFields kind={kind} filesystems={status.filesystems ?? []} />}
        </div>
        <FormFooter error={restore.error} pending={restore.pending} label="Restore this Hub" pendingLabel="Looking for the backups…" />
      </form>
    </FlowScreen>
  );
}

/** Restoring follows a Hub Restore until it ends; the Hub restarts for it, and stays at this address. */
function Restoring({ next }: { next: (status: SetupStatus) => void }) {
  useWatch(async () => {
    const now = await api.setupStatus();
    if (now.restore?.state === "restoring") return;
    if (now.open) return next(now);
    // A fresh start: the session and everything else this page knew is gone.
    location.assign(now.restore?.problems?.length ? "/sign-in?restored=partly" : "/sign-in?restored=1");
  }, watchEvery);
  return (
    <FlowScreen
      icon={History}
      kicker="Hub Restore"
      title="Bringing your Hub back"
      lede="The Hub restarts, puts back its own state, then brings back each App with its data. It stays at this address, whatever domain the backup had."
    >
      <Working>Restoring. This can take a while: keep this page open, and it moves on by itself.</Working>
    </FlowScreen>
  );
}

function RecoveryKitStep({
  started,
  onDone,
}: {
  started: SetupStarted;
  onDone: (user: Awaited<ReturnType<typeof api.completeSetup>>["user"]) => Promise<void>;
}) {
  const finish = useAction(async (typed: string) => {
    const { user } = await api.completeSetup(started.setupToken, typed);
    await onDone(user);
  });
  return (
    <FlowScreen
      icon={ShieldCheck}
      {...stepOf("Recovery Kit")}
      title="Save your Recovery Kit"
      lede="These are your emergency keys. Print them and keep the page outside the Hub: the recovery code is shown only now."
    >
      <RecoveryKitSheet kit={started.recoveryKit} />
      <form
        className="mt-6 flex flex-1 flex-col print:hidden"
        onSubmit={(e) => {
          e.preventDefault();
          void finish.run(String(new FormData(e.currentTarget).get("recoveryCode")));
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="recoveryCode" className="leading-snug">
            Type the recovery code back to confirm you saved it
          </Label>
          <Input
            id="recoveryCode"
            name="recoveryCode"
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            required
            className="font-mono"
          />
        </div>
        <FormFooter error={finish.error} pending={finish.pending} label="I saved it" pendingLabel="Checking…" />
      </form>
    </FlowScreen>
  );
}

/** RepairKeyStep is setup's optional last step: the Repair Key. */
function RepairKeyStep({ onDone }: { onDone: () => void }) {
  const save = useAction(async (key: string) => {
    await api.setupRepairKey(key);
    onDone();
  });
  const skip = useAction(async () => {
    try {
      await api.skipRepairKey();
    } catch (err) {
      // The step is over already, so there is nothing left to skip.
      if (!(err instanceof ApiError && err.code === "ssh_key_step_taken")) throw err;
    }
    onDone();
  });
  const pending = save.pending || skip.pending;
  return (
    <FlowScreen
      icon={KeyRound}
      {...stepOf("Repairs")}
      title="Add a Repair Key?"
      lede="The Repair Key lets you log in to the machine over SSH, from your home network, if something ever breaks. Without one, nobody can. You can add, change or remove it later in settings."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void save.run(String(new FormData(e.currentTarget).get("key")));
        }}
      >
        <RepairKeyField />
        <FormFooter error={save.error || skip.error} pending={pending} label="Add this key" pendingLabel="Saving…">
          <Button type="button" variant="ghost" size="lg" className="w-full" disabled={pending} onClick={() => void skip.run()}>
            Skip
          </Button>
        </FormFooter>
      </form>
    </FlowScreen>
  );
}

function FinishedStep() {
  const navigate = useNavigate();
  return (
    <FlowScreen
      icon={PartyPopper}
      kicker="All set"
      title="Your Hub is ready"
      lede={
        <>
          From now on, open it at <strong className="text-foreground [overflow-wrap:anywhere]">{location.origin}</strong>, at home
          and away. Turn on two-factor sign-in next: Admins need it to install Apps and manage the Hub.
        </>
      }
    >
      <div className="mt-auto flex flex-col gap-2">
        <Button asChild size="lg" className="w-full">
          <Link to="/security" replace>
            Turn on two-factor sign-in
          </Link>
        </Button>
        <Button variant="ghost" size="lg" className="w-full" onClick={() => navigate("/", { replace: true })}>
          Later
        </Button>
      </div>
    </FlowScreen>
  );
}
