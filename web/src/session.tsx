import * as React from "react";

import { api, ApiError, type User } from "@/api";

export type Session =
  | { state: "loading" }
  | { state: "signed-out" }
  | { state: "signed-in"; user: User }
  | { state: "unreachable"; message: string };

interface SessionValue {
  session: Session;
  /** signedIn records the User the Hub just signed in. */
  signedIn: (user: User) => void;
  /** userChanged records a change to the signed-in User, such as a second factor. */
  userChanged: (user: User) => void;
  signOut: () => Promise<void>;
}

const SessionContext = React.createContext<SessionValue | null>(null);

/** SessionProvider asks the Hub who is signed in, once, and shares the answer. */
export function SessionProvider({ children }: { children: React.ReactNode }) {
  const [session, setSession] = React.useState<Session>({ state: "loading" });

  React.useEffect(() => {
    let cancelled = false;
    api
      .session()
      .then(({ user }) => !cancelled && setSession({ state: "signed-in", user }))
      .catch((err) => {
        if (cancelled) return;
        // 404: the Core's own address has no sessions, only setup and
        // Tunnel Repair.
        if (err instanceof ApiError && (err.status === 401 || err.status === 404)) setSession({ state: "signed-out" });
        else setSession({ state: "unreachable", message: errorText(err) });
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const value = React.useMemo<SessionValue>(
    () => ({
      session,
      signedIn: (user) => setSession({ state: "signed-in", user }),
      userChanged: (user) => setSession({ state: "signed-in", user }),
      signOut: async () => {
        await api.signOut();
        setSession({ state: "signed-out" });
      },
    }),
    [session],
  );
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionValue {
  const v = React.useContext(SessionContext);
  if (!v) throw new Error("useSession outside SessionProvider");
  return v;
}

/** useUser is the signed-in User, for screens only reached signed in. */
export function useUser(): User {
  const { session } = useSession();
  if (session.state !== "signed-in") throw new Error("useUser while not signed in");
  return session.user;
}

/** errorText is what to tell the User about a failed call to the Hub. */
export function errorText(err: unknown): string {
  if (err instanceof ApiError) return err.message;
  if (err instanceof Error && !(err instanceof TypeError)) return err.message;
  return "The Hub could not be reached.";
}
