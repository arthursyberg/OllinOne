// Client for the Hub API (/api/v1). Every front-end action goes through it.

export interface User {
  username: string;
  role: "admin" | "user";
}

export interface SetupStatus {
  open: boolean;
  homeNetwork: boolean;
}

export interface SetupStarted {
  setupToken: string;
  recoveryKit: { recoveryCode: string; diskRecoveryKey?: string };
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
  startSetup: (username: string, password: string) =>
    call<SetupStarted>("POST", "/setup", { username, password }),
  completeSetup: (setupToken: string, recoveryCode: string) =>
    call<{ user: User }>("POST", "/setup/complete", { setupToken, recoveryCode }),
  session: () => call<{ user: User }>("GET", "/session"),
  signIn: (username: string, password: string) =>
    call<{ user: User }>("POST", "/session", { username, password }),
  signOut: () => call<void>("DELETE", "/session"),
  shop: () => call<{ apps: ShopApp[] }>("GET", "/shop"),
  apps: () => call<{ apps: InstalledApp[] }>("GET", "/apps"),
  install: (appId: string) => call<{ app: InstalledApp }>("POST", "/apps", { appId }),
};
