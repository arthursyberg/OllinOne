// Client for the Hub API (/api/v1). Every front-end action goes through it.

export interface User {
  username: string;
  role: "admin" | "user";
  secondFactor: boolean;
}

export interface UserInfo extends User {
  createdAt: string;
  lastSignInAt: string | null;
}

export interface Link {
  id?: number;
  token: string;
  url: string;
  expiresAt: string;
}

export interface Invite {
  id: number;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
}

export interface SessionInfo {
  id: number;
  current: boolean;
  device: string;
  createdAt: string;
  lastSeenAt: string;
}

export interface SignInRequest {
  username: string;
  password: string;
  code?: string;
  recoveryCode?: string;
}

export interface SignedIn {
  user: User;
  // Present when the Recovery Kit's emergency code was used: its
  // replacement, shown only once.
  recoveryKit?: { recoveryCode: string };
}

export interface SetupStatus {
  open: boolean;
  homeNetwork: boolean;
}

export interface SetupStarted {
  setupToken: string;
  recoveryKit: { recoveryCode: string; diskRecoveryKey?: string };
}

export interface Update {
  from: string;
  to: string;
  notes?: string;
  startedAt: string;
  finishedAt: string;
  outcome: "updated" | "rolled-back" | "rollback-failed";
  reason?: string;
}

export interface Updates {
  // null until the Core first updates: it runs what it was installed with.
  release: string | null;
  checkedAt: string | null;
  checkError?: string;
  history: Update[];
}

export interface Alert {
  id: string;
  kind: string;
  title: string;
  detail: string;
  raisedAt: string;
}

export interface ShopApp {
  id: string;
  name: string;
  version: string;
  description: string;
  category: string;
  license: string;
  author: string;
  source: "official" | "community";
  installed: boolean;
}

export interface InstalledApp {
  id: string;
  name: string;
  version: string;
  source: string;
  url: string;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/api/v1${path}`, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = data?.error ?? {};
    throw new ApiError(res.status, err.code ?? "unknown", err.message ?? res.statusText);
  }
  return data as T;
}

export const api = {
  setupStatus: () => call<SetupStatus>("GET", "/setup"),
  startSetup: (username: string, password: string) => call<SetupStarted>("POST", "/setup", { username, password }),
  completeSetup: (setupToken: string, recoveryCode: string) =>
    call<{ user: User }>("POST", "/setup/complete", { setupToken, recoveryCode }),
  session: () => call<{ user: User }>("GET", "/session"),
  signIn: (req: SignInRequest) => call<SignedIn>("POST", "/session", req),
  signOut: () => call<void>("DELETE", "/session"),

  join: (token: string, username: string, password: string) =>
    call<{ user: User }>("POST", "/join", { token, username, password }),
  completePasswordReset: (token: string, password: string) =>
    call<void>("POST", "/password-reset", { token, password }),

  changePassword: (currentPassword: string, newPassword: string) =>
    call<void>("PUT", "/me/password", { currentPassword, newPassword }),
  startSecondFactor: () => call<{ secret: string; uri: string }>("POST", "/me/second-factor"),
  confirmSecondFactor: (code: string) => call<void>("POST", "/me/second-factor/confirm", { code }),
  turnOffSecondFactor: (code: string) => call<void>("DELETE", "/me/second-factor", { code }),
  sessions: () => call<{ sessions: SessionInfo[] }>("GET", "/me/sessions"),
  revokeSession: (id: number) => call<void>("DELETE", `/me/sessions/${id}`),

  users: () => call<{ users: UserInfo[] }>("GET", "/users"),
  setRole: (username: string, role: "admin" | "user") =>
    call<UserInfo>("PUT", `/users/${encodeURIComponent(username)}/role`, { role }),
  createPasswordReset: (username: string) =>
    call<Link>("POST", `/users/${encodeURIComponent(username)}/password-reset`),
  resetSecondFactor: (username: string) => call<void>("DELETE", `/users/${encodeURIComponent(username)}/second-factor`),
  invites: () => call<{ invites: Invite[] }>("GET", "/invites"),
  createInvite: () => call<Link>("POST", "/invites"),
  revokeInvite: (id: number) => call<void>("DELETE", `/invites/${id}`),

  updates: () => call<Updates>("GET", "/updates"),
  alerts: () => call<{ alerts: Alert[] }>("GET", "/alerts"),
  dismissAlert: (id: string) => call<void>("DELETE", `/alerts/${encodeURIComponent(id)}`),

  shop: () => call<{ apps: ShopApp[] }>("GET", "/shop"),
  apps: () => call<{ apps: InstalledApp[] }>("GET", "/apps"),
  install: (appId: string) => call<{ app: InstalledApp }>("POST", "/apps", { appId }),
};
