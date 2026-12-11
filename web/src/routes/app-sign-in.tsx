import { CheckCircle2, CloudOff, Smartphone, TimerOff, UserX } from "lucide-react";
import * as React from "react";
import { useSearchParams } from "react-router";

import { api, ApiError, type AppSignInQuestion } from "@/api";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { afterError, type AppSignInRequest, appSignInScreen } from "@/lib/app-sign-in";
import { useAction } from "@/lib/use-action";
import { SignIn } from "@/routes/sign-in";
import { errorText, useSession } from "@/session";

/**
 * AppSignInPage is /app-sign-in?request=…, where an App or a phone's Sister
 * App sends a User to sign in. Once they are, the Hub sends them back to the
 * App. For a phone it asks first, every time and whoever the browser is
 * already signed in as, so that no app on it gets signed in unnoticed.
 */
export function AppSignInPage() {
  const [params] = useSearchParams();
  const id = params.get("request");
  if (!id) return <Expired />;
  return <AppSignIn key={id} id={id} />;
}

function AppSignIn({ id }: { id: string }) {
  const { session, signedIn, signOut } = useSession();
  const [request, setRequest] = React.useState<AppSignInRequest>({ state: "loading" });
  React.useEffect(() => {
    let cancelled = false;
    api
      .appSignInQuestion(id)
      .then((question) => !cancelled && setRequest({ state: "open", question }))
      .catch((err) => {
        if (cancelled) return;
        const next = err instanceof ApiError ? afterError({ state: "loading" }, null, err.code) : null;
        setRequest(next ?? { state: "failed", message: errorText(err) });
      });
    return () => {
      cancelled = true;
    };
  }, [id]);

  const username = session.state === "signed-in" ? session.user.username : null;

  // agreedAs is only ever given by the button that agrees.
  const approve = async (agreedAs?: string) => {
    if (request.state !== "open" || username === null) return;
    try {
      const { redirect } = await api.approveAppSignIn(id, agreedAs);
      setRequest({ state: "approved", question: request.question, redirect });
      location.replace(redirect);
    } catch (err) {
      if (!(err instanceof ApiError)) throw err;
      if (err.code === "not_signed_in") return signOut();
      if (err.code === "user_changed") return askAgain();
      const next = afterError(request, username, err.code);
      if (!next) throw err;
      setRequest(next);
    }
  };

  // askAgain names the User who signed in in another tab since the question was asked.
  const askAgain = async () => {
    const now = await api.session().catch((err) => {
      if (err instanceof ApiError && err.status === 401) return null;
      throw err;
    });
    if (!now) return signOut();
    signedIn(now.user);
    throw new Error(`This browser is now signed in as ${now.user.username}. Is that who you want to sign in as?`);
  };

  if (session.state === "loading") return <Loading />;
  if (session.state === "unreachable") return <NoAnswer message={session.message} />;
  const screen = appSignInScreen(request, username);
  switch (screen.show) {
    case "loading":
      return <Loading />;
    case "failed":
      return <NoAnswer message={screen.message} />;
    case "expired":
      return <Expired />;
    case "sign-in":
      return (
        <SignIn
          intro={
            screen.question.phone
              ? `Sign in with your usual account to use ${screen.question.appName} on ${screen.question.deviceName}.`
              : `Sign in to the Hub to continue to ${screen.question.appName}.`
          }
          onDone={signedIn}
        />
      );
    case "ask":
      return <Ask key="ask" question={screen.question} username={screen.username} onAgree={() => approve(screen.username)} onOther={signOut} />;
    case "refused":
      return <Refused key="refused" question={screen.question} username={screen.username} onOther={signOut} />;
    case "continue":
      return <ContinueToApp question={screen.question} approve={() => approve()} />;
    case "return":
      return <Return key="return" question={screen.question} redirect={screen.redirect} />;
  }
}

/** Ask is the question before a phone is signed in: which App, on which phone, and as whom. */
function Ask({
  question,
  username,
  onAgree,
  onOther,
}: {
  question: AppSignInQuestion;
  username: string;
  onAgree: () => Promise<void>;
  onOther: () => Promise<void>;
}) {
  const agree = useAction(onAgree);
  const other = useAction(onOther);
  const pending = agree.pending || other.pending;
  const error = agree.error || other.error;
  return (
    <FlowScreen
      icon={Smartphone}
      kicker="Connect a phone"
      title={`Sign in to ${question.appName} on ${question.deviceName}?`}
      lede={
        <>
          You are signed in to the Hub as <strong className="text-foreground">{username}</strong>.
        </>
      }
    >
      <p className="text-[15px] leading-relaxed">
        Go on only if you just started this yourself, in the {question.appName} app on this phone. The app can then use{" "}
        {question.appName} as you, until you sign out in it or disconnect the phone.
      </p>
      <div className="mt-auto flex flex-col gap-2 pt-6">
        {error && <Alert variant="destructive">{error}</Alert>}
        <Button
          type="button"
          size="lg"
          className="w-full"
          disabled={pending}
          onClick={() => {
            other.setError("");
            void agree.run();
          }}
        >
          {agree.pending ? "Signing in…" : `Sign in as ${username}`}
        </Button>
        <AnotherAccount
          pending={pending}
          onPress={() => {
            agree.setError("");
            void other.run();
          }}
        />
        <Cancel question={question} />
      </div>
    </FlowScreen>
  );
}

/** Refused says that an Admin restricted the User out of the App, whose phone may still be signed in as someone else. */
function Refused({ question, username, onOther }: { question: AppSignInQuestion; username: string; onOther: () => Promise<void> }) {
  const other = useAction(onOther);
  return (
    <FlowScreen
      icon={UserX}
      title={`${username} cannot open ${question.appName}`}
      lede={`An Admin chose who may open ${question.appName}, and ${username} is not among them. Ask an Admin for access.`}
    >
      <div className="mt-auto flex flex-col gap-2 pt-6">
        {other.error && <Alert variant="destructive">{other.error}</Alert>}
        {question.phone ? (
          <>
            <AnotherAccount pending={other.pending} onPress={() => void other.run()} />
            <Cancel question={question} />
          </>
        ) : (
          <GoToHub />
        )}
      </div>
    </FlowScreen>
  );
}

/** AnotherAccount signs the browser out of the Hub, so that someone else can answer the same question. */
function AnotherAccount({ pending, onPress }: { pending: boolean; onPress: () => void }) {
  return (
    <Button type="button" variant="secondary" size="lg" className="w-full" disabled={pending} onClick={onPress}>
      Use another account
    </Button>
  );
}

/** Cancel goes back to the Sister App, which learns that the User did not agree. */
function Cancel({ question }: { question: AppSignInQuestion }) {
  return (
    <Button asChild variant="ghost" size="lg" className="w-full">
      <a href={question.cancel}>Cancel</a>
    </Button>
  );
}

/**
 * Return is what stays in the browser while the phone goes back to its app.
 * The link is for browsers that let a page open an app only when pressed.
 */
function Return({ question, redirect }: { question: AppSignInQuestion; redirect: string }) {
  return (
    <FlowScreen
      icon={CheckCircle2}
      kicker="Connect a phone"
      title={`Back to the ${question.appName} app`}
      lede="You agreed. Your phone should now open the app by itself, which finishes signing you in. If it does not, press the button."
    >
      <Button asChild size="lg" className="mt-auto w-full">
        <a href={redirect}>Return to the app</a>
      </Button>
    </FlowScreen>
  );
}

/** ContinueToApp answers an App's own sign-in request, and waits while the browser goes back to the App. */
function ContinueToApp({ question, approve }: { question: AppSignInQuestion; approve: () => Promise<void> }) {
  const [error, setError] = React.useState("");
  // The request is answered once, even when React runs the effect twice.
  const started = React.useRef(false);
  React.useEffect(() => {
    if (started.current) return;
    started.current = true;
    approve().catch((err) => setError(errorText(err)));
  });
  if (!error) return <Loading label={`Signing you in to ${question.appName}…`} />;
  return <NoAnswer message={error} />;
}

function Expired() {
  return (
    <FlowScreen
      icon={TimerOff}
      title="This sign-in is over"
      lede="It has expired or was already used. Go back to the app you came from and sign in again."
    >
      <div className="mt-auto pt-6">
        <GoToHub />
      </div>
    </FlowScreen>
  );
}

/** NoAnswer is for a Hub that did not answer. The request stays open for a while, so loading the page again may do. */
function NoAnswer({ message }: { message: string }) {
  return (
    <FlowScreen icon={CloudOff} title="Could not sign you in to the App" lede={message}>
      <Button type="button" size="lg" className="mt-auto w-full" onClick={() => location.reload()}>
        Try again
      </Button>
    </FlowScreen>
  );
}

function GoToHub() {
  return (
    <Button asChild size="lg" className="w-full">
      <a href="/">Go to the Hub</a>
    </Button>
  );
}
