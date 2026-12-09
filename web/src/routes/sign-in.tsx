import { ArrowLeft, KeyRound, LifeBuoy, LogIn, ShieldCheck, Smartphone } from "lucide-react";
import * as React from "react";
import { Navigate, useNavigate, useSearchParams } from "react-router";

import { api, ApiError, type SignInRequest, type User } from "@/api";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { download, recoveryKitText } from "@/lib/recovery-kit";
import { useAction } from "@/lib/use-action";
import { errorText, useSession } from "@/session";

type Step =
  | { step: "password" }
  | { step: "code"; req: SignInRequest }
  | { step: "recovery"; req: SignInRequest }
  | { step: "new-code"; code: string; user: User };

/**
 * SignIn signs a User in: password, then the second factor if they have
 * one, or the Recovery Kit's code for an Admin who lost theirs. onDone gets
 * the signed-in User.
 */
export function SignIn({ intro, onDone }: { intro?: React.ReactNode; onDone: (user: User) => void }) {
  const [step, setStep] = React.useState<Step>({ step: "password" });
  switch (step.step) {
    case "password":
      return <PasswordStep intro={intro} onDone={onDone} onSecondFactor={(req) => setStep({ step: "code", req })} />;
    case "code":
      return (
        <CodeStep
          req={step.req}
          onDone={onDone}
          onBack={() => setStep({ step: "password" })}
          onLost={() => setStep({ step: "recovery", req: step.req })}
        />
      );
    case "recovery":
      return (
        <RecoveryStep
          req={step.req}
          onBack={() => setStep({ step: "code", req: step.req })}
          onDone={(signed) =>
            signed.recoveryKit
              ? setStep({ step: "new-code", code: signed.recoveryKit.recoveryCode, user: signed.user })
              : onDone(signed.user)
          }
        />
      );
    case "new-code":
      return <NewCodeStep code={step.code} onDone={() => onDone(step.user)} />;
  }
}

function PasswordStep({
  intro,
  onDone,
  onSecondFactor,
}: {
  intro?: React.ReactNode;
  onDone: (user: User) => void;
  onSecondFactor: (req: SignInRequest) => void;
}) {
  const action = useAction(async (req: SignInRequest) => {
    try {
      onDone((await api.signIn(req)).user);
    } catch (err) {
      if (err instanceof ApiError && err.code === "second_factor_required") return onSecondFactor(req);
      throw err;
    }
  });
  return (
    <FlowScreen icon={LogIn} kicker="Welcome back" title="Sign in to your Hub" lede={intro}>
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          const d = new FormData(e.currentTarget);
          void action.run({ username: String(d.get("username")), password: String(d.get("password")) });
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="username">Username</Label>
          <Input id="username" name="username" autoComplete="username" autoCapitalize="none" required autoFocus />
          <Label htmlFor="password" className="mt-2">
            Password
          </Label>
          <Input id="password" name="password" type="password" autoComplete="current-password" required />
        </div>
        <FormFooter error={action.error} pending={action.pending} label="Sign in" />
      </form>
    </FlowScreen>
  );
}

function CodeStep({
  req,
  onDone,
  onBack,
  onLost,
}: {
  req: SignInRequest;
  onDone: (user: User) => void;
  onBack: () => void;
  onLost: () => void;
}) {
  const action = useAction(async (code: string) => {
    onDone((await api.signIn({ ...req, code })).user);
  });
  return (
    <FlowScreen
      icon={Smartphone}
      kicker="Two-factor sign-in"
      title="One more step"
      lede="Type the six-digit code your authenticator app shows for this Hub."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void action.run(String(new FormData(e.currentTarget).get("code")).replace(/\s/g, ""));
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="code">Code from your authenticator app</Label>
          <Input
            id="code"
            name="code"
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9 ]*"
            required
            autoFocus
            className="text-center font-mono text-2xl tracking-[0.3em]"
          />
          <Button
            type="button"
            variant="link"
            className="mt-1 h-auto min-h-11 self-start px-0 text-left whitespace-normal"
            onClick={onLost}
          >
            Lost your authenticator? Admins can use the Recovery Kit
          </Button>
        </div>
        <FormFooter error={action.error} pending={action.pending} label="Sign in" onBack={onBack} />
      </form>
    </FlowScreen>
  );
}

function RecoveryStep({
  req,
  onBack,
  onDone,
}: {
  req: SignInRequest;
  onBack: () => void;
  onDone: (signed: Awaited<ReturnType<typeof api.signIn>>) => void;
}) {
  const action = useAction(async (recoveryCode: string) => {
    onDone(await api.signIn({ ...req, recoveryCode }));
  });
  return (
    <FlowScreen
      icon={LifeBuoy}
      kicker="Recovery Kit"
      title="Use your recovery code"
      lede="Type the emergency Admin recovery code from your Recovery Kit. It works once: you get a new code to keep in its place, and you set up two-factor sign-in again."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void action.run(String(new FormData(e.currentTarget).get("recoveryCode")).trim());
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
        </div>
        <FormFooter error={action.error} pending={action.pending} label="Sign in" onBack={onBack} />
      </form>
    </FlowScreen>
  );
}

/** NewCodeStep shows the recovery code that replaces the one just used, once. */
function NewCodeStep({ code, onDone }: { code: string; onDone: () => void }) {
  const action = useAction(async (typed: string) => {
    if (typed.toUpperCase().replace(/[\s-]/g, "") !== code.replace(/-/g, "")) throw new Error("That is not the new code.");
    onDone();
  });
  return (
    <FlowScreen
      icon={ShieldCheck}
      kicker="Keep this safe"
      title="Your new recovery code"
      lede="The code you used no longer works. Replace it in your Recovery Kit with this one, which is shown only now."
    >
      <Card className="flex flex-col gap-2 border-dashed p-5">
        <p className="text-[15px] font-semibold">Emergency Admin recovery code</p>
        <p className="font-mono text-2xl tracking-wider break-all">{code}</p>
      </Card>
      <div className="mt-3 flex gap-2 print:hidden">
        <Button type="button" variant="secondary" onClick={() => window.print()}>
          Print
        </Button>
        <Button
          type="button"
          variant="secondary"
          onClick={() => download("ollinone-recovery-code.txt", recoveryKitText(code))}
        >
          Download
        </Button>
      </div>
      <form
        className="mt-6 flex flex-1 flex-col print:hidden"
        onSubmit={(e) => {
          e.preventDefault();
          void action.run(String(new FormData(e.currentTarget).get("confirm")));
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="confirm">Type the new code to confirm you saved it</Label>
          <Input id="confirm" name="confirm" autoComplete="off" spellCheck={false} required className="font-mono" />
        </div>
        <FormFooter error={action.error} pending={action.pending} label="Continue" />
      </form>
    </FlowScreen>
  );
}

/** FormFooter holds a step's error and its main action at the bottom. */
function FormFooter({
  error,
  pending,
  label,
  pendingLabel = "Signing in…",
  onBack,
}: {
  error: string;
  pending: boolean;
  label: string;
  pendingLabel?: string;
  onBack?: () => void;
}) {
  return (
    <div className="mt-auto flex flex-col gap-2 pt-6">
      {error && <Alert variant="destructive">{error}</Alert>}
      <Button type="submit" size="lg" disabled={pending} className="w-full">
        {pending ? pendingLabel : label}
      </Button>
      {onBack && (
        <Button type="button" variant="ghost" size="lg" className="w-full" onClick={onBack}>
          <ArrowLeft aria-hidden="true" />
          Back
        </Button>
      )}
    </div>
  );
}

/** safeNext is where to go after signing in: a path on this Hub, or home. */
function safeNext(next: string | null): string {
  return next && next.startsWith("/") && !next.startsWith("//") ? next : "/";
}

/** SignInPage is /sign-in. */
export function SignInPage() {
  const { session, signedIn } = useSession();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const next = safeNext(params.get("next"));
  if (session.state === "loading") return <Loading />;
  if (session.state === "signed-in") return <Navigate to={next} replace />;
  const restored = params.get("restored");
  return (
    <SignIn
      intro={
        restored === "partly"
          ? "Your Hub is back, but some Apps could not be restored: see Alerts once you are in."
          : restored
            ? "Your Hub is back. Sign in as before."
            : "Good to see you. Sign in to reach your Apps."
      }
      onDone={(user) => {
        signedIn(user);
        navigate(next, { replace: true });
      }}
    />
  );
}

/**
 * AppSignInPage is /app-sign-in?request=…, where an App sends a User to
 * sign in: once they are, the Hub sends them back to the App.
 */
export function AppSignInPage() {
  const { session, signedIn } = useSession();
  const [params] = useSearchParams();
  const request = params.get("request") ?? "";
  if (session.state === "loading") return <Loading />;
  if (session.state === "signed-in") return <ContinueToApp request={request} />;
  return <SignIn intro="Sign in to the Hub to continue to the App." onDone={signedIn} />;
}

function ContinueToApp({ request }: { request: string }) {
  const [error, setError] = React.useState("");
  // The App's sign-in request is answered once, even when React runs the
  // effect twice.
  const started = React.useRef(false);
  React.useEffect(() => {
    if (started.current) return;
    started.current = true;
    api
      .appSignIn(request)
      .then(({ redirect }) => location.replace(redirect))
      .catch((err) => setError(errorText(err)));
  }, [request]);
  if (!error) return <Loading label="Signing you in to the App…" />;
  return (
    <FlowScreen icon={KeyRound} title="Could not sign you in to the App" lede={error}>
      <Button asChild size="lg" className="mt-auto w-full">
        <a href="/">Go to the Hub</a>
      </Button>
    </FlowScreen>
  );
}
