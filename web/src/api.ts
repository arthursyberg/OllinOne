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

// UserDeletion is a User Deletion: undoable until eraseAt, then sent to
// every App, each of which confirms it. username is null once erased.
export interface UserDeletion {
  id: string;
  username: string | null;
  deletedBy: string;
  deletedAt: string;
  eraseAt: string;
  erasedAt: string | null;
  canUndo: boolean;
  complete: boolean;
  apps: {
    id: string;
    name: string;
    installed: boolean;
    attempts: number;
    lastError?: string;
    nextAttemptAt?: string;
    confirmedAt: string | null;
  }[];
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

/** What a sign-in that an App or a Sister App started is for; see internal/api/app_sign_in.go. */
export interface AppSignInQuestion {
  appId: string;
  appName: string;
  /** Whether a phone's Sister App asks, so the User must agree first. */
  phone: boolean;
  /** The phone's name, as the Sister App gave it. */
  deviceName?: string;
  /** Where the browser goes when the User does not agree to a phone's. */
  cancel?: string;
}

export interface SignedIn {
  user: User;
  // Present when the Recovery Kit's emergency code was used: its
  // replacement, shown only once.
  recoveryKit?: { recoveryCode: string };
}

/** A published application the tunnel needs in the Cloudflare dashboard. */
export interface TunnelRoute {
  hostname: string;
  service: string;
}

/** The steps of first-run setup, in order; see internal/api/tunnel.go. */
export type SetupStep = "tunnel" | "domain" | "verify" | "admin" | "done";

export interface SetupStatus {
  step: SetupStep;
  open: boolean;
  /** The door the page was reached by: the Core's own address, or the Tunnel. */
  door: "core" | "tunnel" | "";
  homeNetwork: boolean;
  /** Whether this browser arrived through the Tunnel with the setup link. */
  claimed: boolean;
  /** Whether the tunnel is connected to Cloudflare now. */
  connected: boolean;
  domain?: string;
  hubUrl?: string;
  /** The routes to add in the Cloudflare dashboard, once the domain is typed. */
  routes?: TunnelRoute[];
  /** Whether the first Admin may still set or skip a Repair Key as setup's last step. */
  sshKeyStep?: boolean;
  // Present when first-run setup can restore a whole Hub from a backup.
  canRestore?: boolean;
  filesystems?: string[];
  // How the last whole-Hub restore went, if there was one.
  restore?: HubRestoreStatus;
}

export interface HubRestoreStatus {
  state: "restoring" | "restored" | "failed";
  backupTakenAt: string;
  error?: string;
  problems?: string[];
  updatedAt: string;
}

/** The keys of a Recovery Kit. */
export interface RecoveryKit {
  recoveryCode?: string;
  diskRecoveryKey?: string;
  backupKey?: string;
}

export interface SetupStarted {
  setupToken: string;
  recoveryKit: RecoveryKit & { recoveryCode: string };
}

export interface RecoveryKitStatus {
  backupKeySaved: boolean;
  // Present until an Admin confirms saving the backup key.
  backupKey?: string;
}

export interface Backup {
  id: string;
  takenAt: string;
  kind: "nightly" | "on-demand" | "pre-update";
  apps: string[];
}

export interface Backups {
  backups: Backup[];
  lastSuccessAt: string | null;
  lastFailureAt: string | null;
  lastError: string;
}

export type DestinationKind = "hub-disk" | "folder" | "drive" | "nfs" | "smb" | "s3";

// A place backups go: the Hub's disk, an external drive or share
// ("external") or an S3-compatible bucket ("bucket"). Secrets are never
// sent back; hasSecret says one is kept.
export interface Destination {
  name: "hub-disk" | "external" | "bucket";
  kind: DestinationKind;
  description: string;
  path?: string;
  label?: string;
  filesystem?: string;
  server?: string;
  share?: string;
  username?: string;
  endpoint?: string;
  bucket?: string;
  prefix?: string;
  region?: string;
  accessKeyId?: string;
  hasSecret: boolean;
  addedAt: string | null;
  lastSuccessAt: string | null;
  lastFailureAt: string | null;
  lastError: string;
  lastTestAt: string | null;
  lastTestApp: string;
  lastTestError: string;
}

export interface TestRestoreResult {
  destination: string;
  app: string;
  ok: boolean;
  error?: string;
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

export interface ShopApp {
  id: string;
  name: string;
  version: string;
  description: string;
  category: string;
  license: string;
  author: string;
  source: "official" | "community";
  // unreviewed marks an App from the Community Source, which the OllinOne
  // team has not reviewed.
  unreviewed: boolean;
  // icon and screenshots are Hub addresses of the package's images.
  icon: string;
  screenshots: string[];
  needs: AppNeeds;
  // sisterApp is set when the App has a phone app, connected by Pairing.
  sisterApp: { appStore?: string; playStore?: string } | null;
  installed: boolean;
  // keptData: installing it picks up the App Data it kept when it was
  // Uninstalled.
  keptData: boolean;
  settings: AppSetting[];
}

// AppNeeds is the App Data an App needs from the Hub.
export interface AppNeeds {
  databases: { name: string; engine: string }[];
  storage: string[];
  secrets: string[];
}

// ShopQuery narrows the Shop; empty fields match everything.
export interface ShopQuery {
  q?: string;
  category?: string;
  source?: "" | "official" | "community";
}

// AppSetting is a setting the App Package asks the Admin to fill in.
export interface AppSetting {
  key: string;
  label: string;
  type: "string" | "number" | "boolean" | "secret";
  default?: string | number | boolean;
  required: boolean;
}

export type SettingValues = Record<string, string | number | boolean>;

export interface InstalledApp {
  id: string;
  name: string;
  version: string;
  source: string;
  url: string;
  // The App's phone app, connected by Pairing; null when it has none.
  sisterApp: SisterApp | null;
  // How a phone learns where the Hub is; null when the App has no phone app.
  pairing: Pairing | null;
  // The Hub's address for the App's icon; it answers 404 when there is none.
  icon: string;
}

export interface Tunnel {
  domain?: string;
  tunnelId?: string;
  connected: boolean;
  hubUrl?: string;
  /** The service the tunnel's published applications point at. */
  origin: string;
}

/**
 * A change of the Tunnel's token or domain, from settings or Tunnel Repair;
 * see internal/api/tunnel_change.go. It ends as done, failed, expired or
 * cancelled, and only done saves it.
 */
export interface TunnelChange {
  state: "connecting" | "verifying" | "moving" | "undoing" | "done" | "failed" | "expired" | "cancelled";
  domain: string;
  tunnelId: string;
  hubUrl: string;
  /** The routes to add in the Cloudflare dashboard for the new tunnel. */
  routes: TunnelRoute[];
  /** When a verifying change is given up. */
  expiresAt?: string;
  /** The one-time link that proves the routes work; shown only when made. */
  url?: string;
  /** cloudflared's last lines, when the new token did not connect. */
  logs?: string[];
  /** Why it failed, or what is left undone. */
  error?: string;
}

/** Tunnel Repair, at the Core's own address; see internal/api/tunnel_repair.go. */
export interface TunnelRepairStatus {
  open: boolean;
  domain?: string;
  hubUrl?: string;
  change?: TunnelChange;
}

/** The Repair Key: the one SSH key that may log in to the Core; see internal/api/ssh_key.go. */
export interface RepairKey {
  type: string;
  fingerprint: string;
  comment: string;
}

export interface SisterApp {
  id: string;
  stores: { appStore?: string; playStore?: string };
}

/** What an App's "Connect phone" screen shows: the same for every User, and not secret. */
export interface Pairing {
  /** The Hub's address, for a User to type. */
  hub: string;
  /** The QR code's text. */
  uri: string;
}

// Device is a phone connected to one App by Pairing.
export interface Device {
  id: number;
  appId: string;
  appName: string;
  name: string;
  connectedAt: string;
  lastSeenAt: string;
}

// AppRestriction is who may open an App: everyone, or only the Users
// named.
export interface AppRestriction {
  restricted: boolean;
  users: string[];
}

export interface AppStatus extends InstalledApp {
  state: "running" | "stopped" | "restarting" | "down";
  health: "healthy" | "unhealthy" | "unknown";
  healthDetail?: string;
  restarts: number;
  dataBytes: number;
  update: AppUpdate | null;
  rollback: AppRollback | null;
}

// AppUpdate is a newer version of an installed App, waiting for an
// Admin's approval.
export interface AppUpdate {
  appId: string;
  name: string;
  from: string;
  version: string;
  changes: string;
  source: string;
}

// AppRollback is what rolling an App's last update back returns it to.
export interface AppRollback {
  version: string;
  backup: string;
  updatedAt: string;
}

export interface LogLine {
  container: string;
  stream: "stdout" | "stderr";
  time: string;
  text: string;
}

// KeptData is the App Data an Uninstalled App kept, until it is installed
// again or Purged.
export interface KeptData {
  appId: string;
  name: string;
  uninstalledAt: string | null;
  // bytes is null when its size could not be measured.
  bytes: number | null;
}

export interface Alert {
  kind: string;
  subject: string;
  message: string;
  raisedAt: string;
  updatedAt: string;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    /** The whole error body, for errors that carry more (such as logs). */
    readonly data: Record<string, unknown> = {},
  ) {
    super(message);
  }

  /** Whether the Hub itself said so, not Cloudflare or a server in between. */
  get fromHub(): boolean {
    return this.code !== "unknown";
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
    throw new ApiError(res.status, err.code ?? "unknown", err.message || `The Hub did not answer (error ${res.status}).`, data);
  }
  return data as T;
}

export const api = {
  setupStatus: () => call<SetupStatus>("GET", "/setup"),
  startSetup: (username: string, password: string) => call<SetupStarted>("POST", "/setup", { username, password }),
  completeSetup: (setupToken: string, recoveryCode: string) =>
    call<{ user: User }>("POST", "/setup/complete", { setupToken, recoveryCode }),
  setupTunnel: (token: string) => call<SetupStatus>("POST", "/setup/tunnel", { token }),
  setupDomain: (domain: string) => call<SetupStatus>("POST", "/setup/domain", { domain }),
  setupLink: () => call<{ url: string }>("POST", "/setup/verify"),
  claimSetup: (token: string) => call<SetupStatus>("POST", "/setup/claim", { token }),
  setupRepairKey: (key: string) => call<{ key: RepairKey }>("POST", "/setup/ssh-key", { key }),
  skipRepairKey: () => call<void>("POST", "/setup/ssh-key/skip"),
  restoreHub: (body: Record<string, string>) => call<{ backup: { id: string; takenAt: string } }>("POST", "/setup/restore", body),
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
  devices: () => call<{ devices: Device[] }>("GET", "/me/devices"),
  disconnectDevice: (id: number) => call<void>("DELETE", `/me/devices/${id}`),
  userDevices: (username: string) =>
    call<{ devices: Device[] }>("GET", `/users/${encodeURIComponent(username)}/devices`),
  disconnectUserDevice: (username: string, id: number) =>
    call<void>("DELETE", `/users/${encodeURIComponent(username)}/devices/${id}`),

  users: () => call<{ users: UserInfo[] }>("GET", "/users"),
  setRole: (username: string, role: "admin" | "user") =>
    call<UserInfo>("PUT", `/users/${encodeURIComponent(username)}/role`, { role }),
  createPasswordReset: (username: string) =>
    call<Link>("POST", `/users/${encodeURIComponent(username)}/password-reset`),
  resetSecondFactor: (username: string) => call<void>("DELETE", `/users/${encodeURIComponent(username)}/second-factor`),
  deleteUser: (username: string) => call<UserDeletion>("DELETE", `/users/${encodeURIComponent(username)}`),
  userDeletions: () => call<{ deletions: UserDeletion[] }>("GET", "/user-deletions"),
  undoUserDeletion: (id: string) => call<UserInfo>("POST", `/user-deletions/${encodeURIComponent(id)}/undo`),
  invites: () => call<{ invites: Invite[] }>("GET", "/invites"),
  createInvite: () => call<Link>("POST", "/invites"),
  revokeInvite: (id: number) => call<void>("DELETE", `/invites/${id}`),

  updates: () => call<Updates>("GET", "/updates"),
  alerts: () => call<{ alerts: Alert[] }>("GET", "/alerts"),
  tunnel: () => call<Tunnel>("GET", "/tunnel"),
  startTunnelChange: (token: string, domain: string) => call<TunnelChange>("POST", "/tunnel/change", { token, domain }),
  tunnelChange: () => call<TunnelChange>("GET", "/tunnel/change"),
  cancelTunnelChange: () => call<TunnelChange>("DELETE", "/tunnel/change"),
  /** Finishes a change, from settings or Tunnel Repair, whose link was followed. */
  verifyTunnelChange: (token: string) => call<Tunnel & { warning?: string }>("POST", "/tunnel/change/verify", { token }),
  tunnelRepair: () => call<TunnelRepairStatus>("GET", "/tunnel-repair"),
  repairTunnel: (recoveryCode: string, token: string, domain: string) =>
    call<{ change: TunnelChange }>("POST", "/tunnel-repair", { recoveryCode, token, domain }),

  repairKey: () => call<{ key: RepairKey | null }>("GET", "/ssh-key"),
  setRepairKey: (key: string) => call<{ key: RepairKey }>("PUT", "/ssh-key", { key }),
  removeRepairKey: () => call<void>("DELETE", "/ssh-key"),

  shop: (query: ShopQuery = {}) => {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) if (v) params.set(k, v);
    const qs = params.toString();
    return call<{ apps: ShopApp[]; categories: string[] }>("GET", "/shop" + (qs ? "?" + qs : ""));
  },
  shopApp: (id: string) => call<{ app: ShopApp }>("GET", `/shop/${encodeURIComponent(id)}`),
  refreshShop: () => call<{ apps: ShopApp[]; categories: string[] }>("POST", "/shop/refresh"),
  // apps are the Apps the signed-in User may open; allApps every installed
  // App, for Admins.
  apps: () => call<{ apps: InstalledApp[] }>("GET", "/apps"),
  allApps: () => call<{ apps: InstalledApp[] }>("GET", "/apps?all=true"),
  appRestriction: (id: string) => call<AppRestriction>("GET", `/apps/${encodeURIComponent(id)}/restriction`),
  setAppRestriction: (id: string, r: AppRestriction) =>
    call<AppRestriction>("PUT", `/apps/${encodeURIComponent(id)}/restriction`, r),
  appSignInQuestion: (request: string) => call<AppSignInQuestion>("GET", `/app-sign-in/${encodeURIComponent(request)}`),
  // agreedAs is the User who agreed to sign a phone in, as the question named them. The Hub
  // refuses a phone's without it, or if the browser is signed in as someone else by now.
  approveAppSignIn: (request: string, agreedAs?: string) =>
    call<{ redirect: string }>("POST", "/app-sign-in", { request, confirmed: agreedAs !== undefined, username: agreedAs }),
  install: (appId: string, settings: SettingValues = {}) =>
    call<{ app: InstalledApp }>("POST", "/apps", { appId, settings }),
  appUpdates: () => call<{ updates: AppUpdate[] }>("GET", "/apps/updates"),
  updateApp: (id: string, version: string) =>
    call<{ app: InstalledApp; backup: string }>("POST", `/apps/${encodeURIComponent(id)}/update`, { version }),
  rollBackApp: (id: string) => call<{ app: InstalledApp }>("POST", `/apps/${encodeURIComponent(id)}/rollback`),
  appStatus: (id: string) => call<{ app: AppStatus }>("GET", `/apps/${encodeURIComponent(id)}`),
  appAction: (id: string, action: "stop" | "start" | "restart") =>
    call<{ app: AppStatus }>("POST", `/apps/${encodeURIComponent(id)}/${action}`),
  appLogs: (id: string, tail = 200) =>
    call<{ lines: LogLine[] }>("GET", `/apps/${encodeURIComponent(id)}/logs?tail=${tail}`),
  uninstall: (id: string, purge = false, confirm = "") =>
    call<void>("DELETE", `/apps/${encodeURIComponent(id)}`, { purge, confirm }),
  backups: () => call<Backups>("GET", "/backups"),
  takeBackup: () => call<{ backup: Backup }>("POST", "/backups"),
  restoreApp: (backupId: string, appId: string) =>
    call<void>("POST", `/backups/${encodeURIComponent(backupId)}/restore`, { app: appId }),
  destinations: () => call<{ destinations: Destination[]; filesystems: string[] }>("GET", "/backups/destinations"),
  setDestination: (name: "external" | "bucket", settings: Record<string, string>) =>
    call<void>("PUT", `/backups/destinations/${name}`, settings),
  removeDestination: (name: string) => call<void>("DELETE", `/backups/destinations/${encodeURIComponent(name)}`),
  testRestore: () => call<{ results: TestRestoreResult[] }>("POST", "/backups/test-restore"),
  recoveryKit: () => call<RecoveryKitStatus>("GET", "/recovery-kit"),
  recoveryKitSaved: (backupKey: string) => call<{ backupKeySaved: boolean }>("POST", "/recovery-kit/saved", { backupKey }),
  keptData: () => call<{ keptData: KeptData[] }>("GET", "/kept-data"),
  purge: (id: string, confirm: string) =>
    call<void>("POST", `/kept-data/${encodeURIComponent(id)}/purge`, { confirm }),
};
