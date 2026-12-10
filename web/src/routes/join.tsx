import { CheckCircle2, KeyRound, LinkIcon, UserPlus } from "lucide-react";
import * as React from "react";
import { Link, useNavigate } from "react-router";

import { api } from "@/api";
import { FlowScreen } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useAction } from "@/lib/use-action";
import { useSession } from "@/session";

/**
 * linkToken is the one-time token of a link an Admin handed out. It sits
 * in the fragment, which never reaches a server log.
 */
function linkToken(): string {
  return location.hash.slice(1);
}

/** JoinPage is /join#token, where someone invited makes their User. */
export function JoinPage() {
  const token = React.useMemo(linkToken, []);
  const { signedIn } = useSession();
  const navigate = useNavigate();
  const join = useAction(async (form: HTMLFormElement) => {
    const d = new FormData(form);
    const password = String(d.get("password"));
    if (password !== String(d.get("again"))) throw new Error("The two passwords are not the same.");
    const { user } = await api.join(token, String(d.get("username")).trim(), password);
    signedIn(user);
    navigate("/", { replace: true });
  });
  if (!token) return <IncompleteLink />;
  return (
    <FlowScreen
      icon={UserPlus}
      kicker="You are invited"
      title="Join this Hub"
      lede="Choose the username and password you will sign in with."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void join.run(e.currentTarget);
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="username">Username</Label>
          <Input id="username" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus />
          <PasswordFields />
        </div>
        <Footer error={join.error} pending={join.pending} label="Join" pendingLabel="Joining…" />
      </form>
    </FlowScreen>
  );
}

/** ResetPasswordPage is /reset-password#token, where a User an Admin gave a reset link chooses a new password. */
export function ResetPasswordPage() {
  const token = React.useMemo(linkToken, []);
  const [done, setDone] = React.useState(false);
  const reset = useAction(async (form: HTMLFormElement) => {
    const d = new FormData(form);
    const password = String(d.get("password"));
    if (password !== String(d.get("again"))) throw new Error("The two passwords are not the same.");
    await api.completePasswordReset(token, password);
    setDone(true);
  });
  if (!token) return <IncompleteLink />;
  if (done) {
    return (
      <FlowScreen icon={CheckCircle2} kicker="All set" title="Your password is changed" lede="Sign in with your new password.">
        <Button asChild size="lg" className="mt-auto w-full">
          <Link to="/sign-in" replace>
            Sign in
          </Link>
        </Button>
      </FlowScreen>
    );
  }
  return (
    <FlowScreen
      icon={KeyRound}
      kicker="Password reset"
      title="Choose a new password"
      lede="Your Admin sent you this link. It works once."
    >
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => {
          e.preventDefault();
          void reset.run(e.currentTarget);
        }}
      >
        <div className="flex flex-col gap-3">
          <PasswordFields autoFocus />
        </div>
        <Footer error={reset.error} pending={reset.pending} label="Set password" pendingLabel="Saving…" />
      </form>
    </FlowScreen>
  );
}

function PasswordFields({ autoFocus = false }: { autoFocus?: boolean }) {
  return (
    <>
      <Label htmlFor="password" className="mt-2">
        Password
      </Label>
      <Input
        id="password"
        name="password"
        type="password"
        autoComplete="new-password"
        minLength={12}
        required
        autoFocus={autoFocus}
        aria-describedby="password-hint"
      />
      <p id="password-hint" className="text-sm text-muted-foreground">
        At least 12 characters.
      </p>
      <Label htmlFor="again">Password again</Label>
      <Input id="again" name="again" type="password" autoComplete="new-password" minLength={12} required />
    </>
  );
}

function Footer({ error, pending, label, pendingLabel }: { error: string; pending: boolean; label: string; pendingLabel: string }) {
  return (
    <div className="mt-auto flex flex-col gap-2 pt-6">
      {error && <Alert variant="destructive">{error}</Alert>}
      <Button type="submit" size="lg" disabled={pending} className="w-full">
        {pending ? pendingLabel : label}
      </Button>
    </div>
  );
}

function IncompleteLink() {
  return (
    <FlowScreen
      icon={LinkIcon}
      title="This link is incomplete"
      lede="Open the whole link your Admin sent you, or ask them for a new one."
    >
      <Button asChild size="lg" className="mt-auto w-full">
        <Link to="/">Go to the Hub</Link>
      </Button>
    </FlowScreen>
  );
}
