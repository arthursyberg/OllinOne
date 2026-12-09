import "./style.css";
import qrcode from "qrcode-generator";
import {
  api,
  ApiError,
  type Backup,
  type AppRestriction,
  type AppSetting,
  type AppStatus,
  type Destination,
  type Device,
  type InstalledApp,
  type KeptData,
  type Link,
  type Tunnel,
  type SettingValues,
  type SetupStarted,
  type SetupStatus,
  type ShopApp,
  type ShopQuery,
  type SignInRequest,
  type SisterApp,
  type User,
  type UserDeletion,
} from "./api";

const app = document.getElementById("app")!;

// h builds an element: h("p", { class: "x" }, "text", child).
function h<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Record<string, string> = {},
  ...children: (Node | string)[]
): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  el.append(...children);
  return el;
}

function show(...nodes: Node[]) {
  app.replaceChildren(h("h1", {}, "OllinOne Hub"), ...nodes);
}

// button builds a button whose click handler shows errors in errorEl.
function button(label: string, onClick: () => Promise<void>, errorEl?: HTMLElement): HTMLButtonElement {
  const b = h("button", { type: "button" }, label);
  b.addEventListener("click", async () => {
    b.disabled = true;
    if (errorEl) errorEl.textContent = "";
    try {
      await onClick();
    } catch (err) {
      if (errorEl) errorEl.textContent = errorText(err);
    } finally {
      b.disabled = false;
    }
  });
  return b;
}

function when(iso: string | null): string {
  return iso ? new Date(iso).toLocaleString() : "never";
}

function errorText(err: unknown): string {
  return err instanceof ApiError ? err.message : "The Hub could not be reached.";
}

// form builds a form whose submit handler shows errors inline.
function form(
  fields: HTMLElement[],
  submitLabel: string,
  onSubmit: (data: FormData) => Promise<void>,
): HTMLFormElement {
  const error = h("p", { class: "error", role: "alert" });
  const button = h("button", { type: "submit" }, submitLabel);
  const f = h("form", {}, ...fields, error, button);
  f.addEventListener("submit", async (e) => {
    e.preventDefault();
    error.textContent = "";
    button.disabled = true;
    try {
      await onSubmit(new FormData(f));
    } catch (err) {
      error.textContent = errorText(err);
    } finally {
      button.disabled = false;
    }
  });
  return f;
}

function field(label: string, name: string, type = "text", autocomplete = ""): HTMLElement {
  const input = h("input", { name, type, required: "", autocomplete });
  return h("label", {}, label, input);
}

async function start() {
  // Links an Admin hands out carry their one-time token in the fragment,
  // which never reaches a server log.
  const token = location.hash.slice(1);
  if (location.pathname === "/join") return showJoin(token);
  if (location.pathname === "/reset-password") return showPasswordReset(token);
  if (location.pathname === "/app-sign-in") {
    appSignInRequest = new URLSearchParams(location.search).get("request");
  }
  // The setup link carried the browser here through the Tunnel.
  const setupToken = location.pathname === "/setup" ? new URLSearchParams(location.search).get("token") : null;
  if (setupToken) {
    history.replaceState(null, "", "/");
    try {
      await api.claimSetup(setupToken);
    } catch (err) {
      return show(h("p", { class: "error" }, errorText(err)));
    }
  }
  try {
    const { user } = await api.session();
    return goHome(user);
  } catch (err) {
    if (!(err instanceof ApiError && err.status === 401)) return show(h("p", { class: "error" }, errorText(err)));
  }
  const status = await api.setupStatus();
  if (status.restore?.state === "restoring") return showRestoring();
  if (!status.open) return showSignIn();
  if (status.door === "core") return showTunnelSetup(status);
  if (status.step === "admin" && status.claimed) return showSetup(status);
  show(
    h(
      "p",
      {},
      "This Hub has not been set up yet. Open setup at the Core's own address on the home network the Hub is on, and follow its link here.",
    ),
  );
}

function showSetup(status: SetupStatus) {
  const failed =
    status.restore?.state === "failed"
      ? [h("p", { class: "error", role: "alert" }, `Restoring from the backup failed: ${status.restore.error ?? "unknown error"}`)]
      : [];
  show(
    h("h2", {}, "Welcome! Create the first Admin"),
    ...failed,
    h("p", {}, "The first Admin can install Apps and manage the Hub."),
    form(
      [
        field("Username", "username", "text", "username"),
        field("Password (at least 12 characters)", "password", "password", "new-password"),
      ],
      "Continue",
      async (d) => {
        const started = await api.startSetup(String(d.get("username")), String(d.get("password")));
        showRecoveryKit(started);
      },
    ),
    ...(status.canRestore ? [restoreSection(status.filesystems ?? [])] : []),
  );
}

// restoreSection offers, in place of creating an Admin, to restore a
// whole Hub from its backups after the machine it ran on died.
function restoreSection(filesystems: string[]): HTMLElement {
  const where = h(
    "select",
    { name: "kind" },
    h("option", { value: "drive" }, "A drive plugged into this machine"),
    h("option", { value: "smb" }, "A Windows or NAS share (SMB)"),
    h("option", { value: "nfs" }, "An NFS share"),
    h("option", { value: "folder" }, "A folder where a drive or share is already mounted"),
    h("option", { value: "s3" }, "A bucket (S3-compatible, such as Backblaze B2)"),
  );
  const groups = { ...externalFields(filesystems), s3: bucketFields() };
  const sync = () => {
    for (const [k, g] of Object.entries(groups)) {
      g.hidden = k !== where.value;
      for (const el of g.querySelectorAll("input, select")) (el as HTMLInputElement).disabled = k !== where.value;
    }
  };
  where.addEventListener("change", sync);
  sync();
  return h(
    "details",
    {},
    h("summary", {}, "Or restore from backup"),
    h(
      "p",
      {},
      "Bring back a Hub whose machine died: its Users, settings, Apps and their data, and the certificate your devices trust. You need the backup encryption key from your Recovery Kit and the drive, share or bucket the Hub backed up to.",
    ),
    form(
      [
        input("Backup encryption key", "backupKey", "", { hint: "As your Recovery Kit shows it." }),
        h("label", {}, "Where are the backups?", where),
        ...Object.values(groups),
      ],
      "Restore",
      async (d) => {
        await api.restoreHub(formSettings(d));
        showRestoring();
      },
    ),
  );
}

// showRestoring follows a whole-Hub restore until it ends. The Hub
// restarts for it, and serves the restored certificate after.
function showRestoring() {
  show(
    h("h2", {}, "Restoring your Hub"),
    h(
      "p",
      {},
      "The Hub restarts, puts back its own state, then brings back each App with its data. This can take a while; keep this page open. If your browser warns about the Hub's certificate, the restored one has taken over: reload the page.",
    ),
  );
  const poll = async () => {
    let st: SetupStatus | undefined;
    try {
      st = await api.setupStatus();
    } catch {
      // The Hub is restarting.
    }
    if (!st || st.restore?.state === "restoring") {
      setTimeout(poll, 2000);
      return;
    }
    if (st.restore?.state === "failed" && st.open) return showSetup(st);
    const problems = st.restore?.problems ?? [];
    showSignIn();
    app.prepend(
      h(
        "p",
        { role: "status" },
        problems.length
          ? `Your Hub is back, but some Apps could not be restored (see Alerts): ${problems.join("; ")}`
          : "Your Hub is back. Sign in as before.",
      ),
    );
  };
  setTimeout(poll, 2000);
}

function recoveryKitText(code: string, diskKey?: string, backupKey?: string): string {
  const lines = [
    "OllinOne Recovery Kit",
    "",
    `Hub: ${location.host}`,
    `Created: ${new Date().toISOString().slice(0, 10)}`,
    "",
  ];
  if (code) lines.push("Emergency Admin recovery code:", code);
  else lines.push("Emergency Admin recovery code: keep the one from your earlier Recovery Kit.");
  if (backupKey) lines.push("", "Backup encryption key (opens your backups; type it exactly as printed):", backupKey);
  if (diskKey) lines.push("", "Disk recovery key (unlocks the data disk if the machine cannot):", diskKey);
  lines.push("", "Keep this outside the Hub, somewhere safe. Anyone holding it can take over your Hub.");
  return lines.join("\n");
}

function showRecoveryKit(started: SetupStarted) {
  const code = started.recoveryKit.recoveryCode;
  const diskKey = started.recoveryKit.diskRecoveryKey;
  const backupKey = started.recoveryKit.backupKey;
  const print = h("button", { type: "button" }, "Print");
  print.addEventListener("click", () => window.print());
  const download = h("button", { type: "button" }, "Download");
  download.addEventListener("click", () => {
    const url = URL.createObjectURL(new Blob([recoveryKitText(code, diskKey, backupKey)], { type: "text/plain" }));
    const a = h("a", { href: url, download: "ollinone-recovery-kit.txt" });
    a.click();
    URL.revokeObjectURL(url);
  });
  show(
    h("h2", {}, "Your Recovery Kit"),
    h(
      "section",
      { class: "kit" },
      h("p", {}, "Emergency Admin recovery code"),
      h("pre", { class: "code" }, code),
      ...(backupKey ? [h("p", {}, "Backup encryption key"), h("pre", { class: "code" }, backupKey)] : []),
      ...(diskKey ? [h("p", {}, "Disk recovery key"), h("pre", { class: "code" }, diskKey)] : []),
      h(
        "p",
        {},
        "Keep this outside the Hub. It lets you regain Admin access if you lose your password, and open your backups if the machine dies.",
      ),
    ),
    h("p", { class: "actions" }, print, " ", download),
    h("p", {}, "To finish setup, type the recovery code back to confirm you saved it."),
    form([field("Recovery code", "recoveryCode", "text", "off")], "Finish setup", async (d) => {
      const { user } = await api.completeSetup(started.setupToken, String(d.get("recoveryCode")));
      history.replaceState(null, "", "/");
      showHome(user);
    }),
  );
}

// appSignInRequest is an App's sign-in request this page was opened for:
// once the User is signed in at the Hub, they go back to the App.
let appSignInRequest: string | null = null;

async function continueToApp(request: string) {
  show(h("p", {}, "Signing you in to the App…"));
  try {
    const { redirect } = await api.appSignIn(request);
    location.replace(redirect);
  } catch (err) {
    appSignInRequest = null;
    show(
      h("h2", {}, "Could not sign you in to the App"),
      h("p", { class: "error" }, errorText(err)),
      h("p", {}, h("a", { href: "/" }, "Go to the Hub")),
    );
  }
}

function goHome(user: User) {
  if (appSignInRequest) return void continueToApp(appSignInRequest);
  history.replaceState(null, "", "/");
  showHome(user);
}

// trustLink points to the Hub's guide for trusting its certificate on
// each device, which the Hub also serves over plain HTTP.
function trustLink(): HTMLElement {
  return h("p", { class: "meta" }, h("a", { href: "/trust" }, "Set up your other devices to trust this Hub"));
}

function showSignIn() {
  show(
    h("h2", {}, "Sign in"),
    ...(appSignInRequest ? [h("p", {}, "Sign in to the Hub to continue to the App.")] : []),
    form(
      [
        field("Username", "username", "text", "username"),
        field("Password", "password", "password", "current-password"),
      ],
      "Sign in",
      async (d) => {
        const req = { username: String(d.get("username")), password: String(d.get("password")) };
        try {
          goHome((await api.signIn(req)).user);
        } catch (err) {
          if (err instanceof ApiError && err.code === "second_factor_required") return showSecondFactorSignIn(req);
          throw err;
        }
      },
    ),
    trustLink(),
  );
}

function showSecondFactorSignIn(req: SignInRequest) {
  const lost = h(
    "button",
    { type: "button", class: "link" },
    "Lost your authenticator? Admins can use the Recovery Kit",
  );
  lost.addEventListener("click", () => showRecoverySignIn(req));
  show(
    h("h2", {}, "Two-factor sign-in"),
    form([field("Code from your authenticator app", "code", "text", "one-time-code")], "Sign in", async (d) => {
      goHome((await api.signIn({ ...req, code: String(d.get("code")) })).user);
    }),
    h("p", {}, lost),
  );
}

function showRecoverySignIn(req: SignInRequest) {
  show(
    h("h2", {}, "Sign in with your Recovery Kit"),
    h(
      "p",
      {},
      "Type the emergency Admin recovery code from your Recovery Kit. It works once: you get a new code to keep in its place, and you set up two-factor sign-in again.",
    ),
    form([field("Recovery code", "recoveryCode", "text", "off")], "Sign in", async (d) => {
      const signed = await api.signIn({ ...req, recoveryCode: String(d.get("recoveryCode")) });
      if (!signed.recoveryKit) return goHome(signed.user);
      showNewRecoveryCode(signed.recoveryKit.recoveryCode, signed.user);
    }),
  );
}

function showNewRecoveryCode(code: string, user: User) {
  const download = h("button", { type: "button" }, "Download");
  download.addEventListener("click", () => {
    const url = URL.createObjectURL(new Blob([recoveryKitText(code)], { type: "text/plain" }));
    h("a", { href: url, download: "ollinone-recovery-code.txt" }).click();
    URL.revokeObjectURL(url);
  });
  const print = h("button", { type: "button" }, "Print");
  print.addEventListener("click", () => window.print());
  show(
    h("h2", {}, "Your new recovery code"),
    h(
      "p",
      {},
      "The code you used no longer works. Replace it in your Recovery Kit with this one, which is shown only now.",
    ),
    h("section", { class: "kit" }, h("p", {}, "Emergency Admin recovery code"), h("pre", { class: "code" }, code)),
    h("p", { class: "actions" }, print, " ", download),
    form([field("Type the new code to confirm you saved it", "confirm", "text", "off")], "Continue", async (d) => {
      const typed = String(d.get("confirm")).toUpperCase().replace(/[\s-]/g, "");
      if (typed !== code.replace(/-/g, "")) throw new Error("That is not the new code.");
      goHome(user);
    }),
  );
}

function showJoin(token: string) {
  show(
    h("h2", {}, "Join this Hub"),
    h("p", {}, "You were invited to this Hub. Choose your username and password."),
    form(
      [
        field("Username", "username", "text", "username"),
        field("Password (at least 12 characters)", "password", "password", "new-password"),
      ],
      "Join",
      async (d) => {
        goHome((await api.join(token, String(d.get("username")), String(d.get("password")))).user);
      },
    ),
  );
}

function showPasswordReset(token: string) {
  show(
    h("h2", {}, "Choose a new password"),
    form(
      [field("New password (at least 12 characters)", "password", "password", "new-password")],
      "Set password",
      async (d) => {
        await api.completePasswordReset(token, String(d.get("password")));
        history.replaceState(null, "", "/");
        showSignIn();
      },
    ),
  );
}

function nav(
  user: User,
  current: "home" | "security" | "users" | "shop" | "manage" | "updates" | "tunnel" | "backups",
): HTMLElement {
  const items: [string, typeof current, () => void][] = [
    ["Home", "home", () => showHome(user)],
    ["Your security", "security", () => showSecurity(user)],
  ];
  if (user.role === "admin") {
    items.push(["Shop", "shop", () => showShop(user)]);
    items.push(["Manage Apps", "manage", () => showManageApps(user)]);
    items.push(["Users", "users", () => showUsers(user)]);
    items.push(["Backups", "backups", () => showBackups(user)]);
    items.push(["Updates", "updates", () => showUpdates(user)]);
    items.push(["Tunnel", "tunnel", () => showTunnel(user)]);
  }
  const signOut = button("Sign out", async () => {
    await api.signOut();
    showSignIn();
  });
  return h(
    "nav",
    {},
    ...items.map(([label, key, go]) => {
      const b = h("button", { type: "button", class: key === current ? "current" : "" }, label);
      b.addEventListener("click", go);
      return b;
    }),
    signOut,
  );
}

function showHome(user: User) {
  const notes: Node[] = [];
  if (user.role === "admin" && !user.secondFactor) {
    const go = h("button", { type: "button" }, "Turn on two-factor sign-in");
    go.addEventListener("click", () => showSecurity(user));
    notes.push(
      h("p", { class: "notice" }, "Admins must use two-factor sign-in. Turn it on to reach the Admin screens. ", go),
    );
  }
  const apps = h("ul", { class: "apps" });
  const alerts = h("div", {});
  const kit = h("div", {});
  show(
    nav(user, "home"),
    h("p", {}, `Signed in as ${user.username}${user.role === "admin" ? " (Admin)" : ""}.`),
    ...notes,
    kit,
    alerts,
    h("h2", {}, "Apps"),
    apps,
    trustLink(),
  );
  api
    .apps()
    .then(({ apps: list }) => {
      if (list.length === 0) {
        apps.replaceWith(
          h("p", {}, user.role === "admin" ? "No Apps yet. Install some from the Shop." : "No Apps yet."),
        );
        return;
      }
      apps.append(
        ...list.map((a) => {
          const item = h("li", {}, h("a", { href: a.url }, a.name));
          if (a.sisterApp) {
            const connect = h("button", { type: "button" }, "Connect phone");
            const sister = a.sisterApp;
            connect.addEventListener("click", () => showConnectPhone(user, a, sister));
            item.append(" ", connect);
          }
          return item;
        }),
      );
    })
    .catch((err) => apps.replaceWith(h("p", { class: "error" }, errorText(err))));
  if (user.role === "admin" && user.secondFactor) {
    api
      .recoveryKit()
      .then((k) => {
        if (!k.backupKeySaved && k.backupKey) kit.replaceChildren(updatedKitPrompt(k.backupKey, user));
      })
      .catch((err) => kit.replaceChildren(h("p", { class: "error" }, errorText(err))));
    api
      .alerts()
      .then(({ alerts: list }) => {
        if (list.length === 0) return;
        alerts.replaceChildren(
          h("h2", {}, "Alerts"),
          h(
            "ul",
            { class: "alerts" },
            ...list.map((a) => h("li", {}, h("p", {}, a.message), h("p", { class: "meta" }, `Since ${when(a.raisedAt)}`))),
          ),
        );
      })
      .catch((err) => alerts.replaceChildren(h("p", { class: "error" }, errorText(err))));
  }
}

// updatedKitPrompt asks an Admin to save the backup key in their Recovery
// Kit, which a Hub set up before backups existed did not include.
function updatedKitPrompt(backupKey: string, user: User): HTMLElement {
  const download = h("button", { type: "button" }, "Download the updated Kit");
  download.addEventListener("click", () => {
    const url = URL.createObjectURL(new Blob([recoveryKitText("", undefined, backupKey)], { type: "text/plain" }));
    h("a", { href: url, download: "ollinone-recovery-kit.txt" }).click();
    URL.revokeObjectURL(url);
  });
  const print = h("button", { type: "button" }, "Print");
  print.addEventListener("click", () => window.print());
  return h(
    "section",
    { class: "notice kit" },
    h("h2", {}, "Update your Recovery Kit"),
    h(
      "p",
      {},
      "Your Hub now backs everything up every night, encrypted with the key below. Without it, nobody can open the backups, not even you, if this machine dies. Add it to your Recovery Kit and keep it outside the Hub.",
    ),
    h("p", {}, "Backup encryption key"),
    h("pre", { class: "code" }, backupKey),
    h("p", { class: "actions" }, print, " ", download),
    h("p", {}, "Type the backup encryption key back to confirm you saved it."),
    form([field("Backup encryption key", "backupKey", "text", "off")], "I saved it", async (d) => {
      await api.recoveryKitSaved(String(d.get("backupKey")));
      showHome(user);
    }),
  );
}

async function showBackups(user: User, notice = "") {
  const body = h("div", {}, h("p", {}, "Loading…"));
  show(nav(user, "backups"), h("h2", {}, "Backups"), ...(notice ? [h("p", { class: "notice" }, notice)] : []), body);
  let data;
  let installed: InstalledApp[] = [];
  let kept: KeptData[] = [];
  let dests: { destinations: Destination[]; filesystems: string[] };
  try {
    [data, { apps: installed }, { keptData: kept }, dests] = await Promise.all([
      api.backups(),
      api.apps(),
      api.keptData(),
      api.destinations(),
    ]);
  } catch (err) {
    body.replaceChildren(h("p", { class: "error" }, errorText(err)));
    return;
  }
  const names = new Map<string, string>();
  for (const a of installed) names.set(a.id, a.name);
  for (const k of kept) names.set(k.appId, `${k.name} (Uninstalled)`);
  const err = h("p", { class: "error" });
  const now = button(
    "Back up now",
    async () => {
      await api.takeBackup();
      await showBackups(user, "Backup taken.");
    },
    err,
  );
  const status = data.lastSuccessAt
    ? `Every night the Hub backs up all Apps' data and its own state, encrypted, to its own disk and to every destination below. Last successful backup to its disk: ${when(data.lastSuccessAt)}.`
    : "Every night the Hub backs up all Apps' data and its own state, encrypted, to its own disk and to every destination below. No backup has been taken yet.";
  const entries = data.backups.map((b) => {
    const pick = h("select", { name: "app" }, ...b.apps.map((id) => h("option", { value: id }, names.get(id) ?? id)));
    const rerr = h("p", { class: "error" });
    const restore = button(
      "Restore this App",
      async () => {
        const app = (pick as HTMLSelectElement).value;
        const name = names.get(app) ?? app;
        if (!confirm(`Restore ${name} to this backup? Its data now will be replaced by the backup's.`)) return;
        await api.restoreApp(b.id, app);
        await showBackups(user, `${name} was restored to the backup of ${when(b.takenAt)}.`);
      },
      rerr,
    );
    return h(
      "li",
      {},
      h("p", {}, `${when(b.takenAt)} (${backupKindText[b.kind]})`),
      h("p", { class: "meta" }, `${b.apps.length} App${b.apps.length === 1 ? "" : "s"} · ${b.id.slice(0, 8)}`),
      ...(b.apps.length ? [h("p", { class: "actions" }, pick, " ", restore), rerr] : []),
    );
  });
  body.replaceChildren(
    h("p", {}, status),
    ...(data.lastError && (!data.lastSuccessAt || (data.lastFailureAt ?? "") > data.lastSuccessAt)
      ? [h("p", { class: "error" }, `The last backup failed: ${data.lastError}`)]
      : []),
    h("p", { class: "actions" }, now),
    err,
    destinationsSection(user, dests.destinations, dests.filesystems, names),
    h("h3", {}, "Backups on the Hub's disk"),
    h("p", {}, "Kept: the last backup of each of 7 days, 4 weeks and 12 months."),
    data.backups.length ? h("ul", { class: "backups" }, ...entries) : h("p", {}, "No backups yet."),
  );
}

// destinationsSection lists where backups go, with how backing up to each
// and test-restoring from it went, and lets an Admin add, replace or
// remove the external drive or share and the bucket. The Hub tests each
// before saving it.
function destinationsSection(
  user: User,
  destinations: Destination[],
  filesystems: string[],
  names: Map<string, string>,
): HTMLElement {
  const sampleName = (app: string) => (app === "hub" ? "the Hub's own state" : (names.get(app) ?? app));
  const items = destinations.map((d) => {
    const lines: HTMLElement[] = [h("p", {}, capitalize(d.description))];
    lines.push(h("p", { class: "meta" }, `Last successful backup: ${when(d.lastSuccessAt)}`));
    if (d.lastError && (!d.lastSuccessAt || (d.lastFailureAt ?? "") > d.lastSuccessAt))
      lines.push(h("p", { class: "error" }, `The last backup here failed: ${d.lastError}`));
    if (d.lastTestAt)
      lines.push(
        d.lastTestError
          ? h("p", { class: "error" }, `The test restore of ${when(d.lastTestAt)} failed: ${d.lastTestError}`)
          : h("p", { class: "meta" }, `Test-restored ${sampleName(d.lastTestApp)} on ${when(d.lastTestAt)}: it came back intact.`),
      );
    if (d.name !== "hub-disk") {
      const rerr = h("p", { class: "error" });
      lines.push(
        h(
          "p",
          { class: "actions" },
          button(
            "Stop backing up here",
            async () => {
              if (!confirm(`Stop backing up to ${d.description}? The backups already there stay.`)) return;
              await api.removeDestination(d.name);
              await showBackups(user, `Backups no longer go to ${d.description}.`);
            },
            rerr,
          ),
        ),
        rerr,
      );
    }
    return h("li", {}, ...lines);
  });
  const terr = h("p", { class: "error" });
  const test = button(
    "Test restore now",
    async () => {
      const { results } = await api.testRestore();
      const failed = results.filter((r) => !r.ok);
      await showBackups(
        user,
        failed.length
          ? `The test restore failed for ${failed
              .map((r) => destinations.find((d) => d.name === r.destination)?.description ?? r.destination)
              .join(" and ")}; see below.`
          : results.length
            ? "Every destination test-restored intact."
            : "There is no backup to test yet.",
      );
    },
    terr,
  );
  const external = destinations.find((d) => d.name === "external");
  const bucket = destinations.find((d) => d.name === "bucket");
  return h(
    "section",
    {},
    h("h3", {}, "Where backups go"),
    h(
      "p",
      {},
      "Keep copies off this machine too: on a drive or a share on your network, and in a bucket you own with an S3-compatible provider such as Backblaze B2. Every week the Hub checks each place and restores a sampled App from it, to prove the backups can be read back.",
    ),
    h("ul", { class: "backups" }, ...items),
    h("p", { class: "actions" }, test),
    terr,
    h("details", {}, h("summary", {}, external ? "Replace the drive or share" : "Add a drive or share"), externalForm(user, filesystems, external)),
    h("details", {}, h("summary", {}, bucket ? "Replace the bucket" : "Add a bucket"), bucketForm(user, bucket)),
  );
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

// input is a labelled text box, filled in with value; optional ones may
// stay empty.
function input(label: string, name: string, value = "", opts: { type?: string; optional?: boolean; hint?: string } = {}) {
  const el = h("input", { name, type: opts.type ?? "text", autocomplete: "off" });
  el.value = value;
  if (!opts.optional) el.required = true;
  return h("label", {}, label, el, ...(opts.hint ? [h("span", { class: "meta" }, opts.hint)] : []));
}

function externalForm(user: User, filesystems: string[], current?: Destination): HTMLElement {
  const kind = h(
    "select",
    { name: "kind" },
    h("option", { value: "drive" }, "A drive plugged into this machine"),
    h("option", { value: "smb" }, "A Windows or NAS share (SMB)"),
    h("option", { value: "nfs" }, "An NFS share"),
    h("option", { value: "folder" }, "A folder where a drive or share is already mounted"),
  );
  if (current) kind.value = current.kind;
  const groups = externalFields(filesystems, current);
  const sync = () => {
    for (const [k, g] of Object.entries(groups)) {
      g.hidden = k !== kind.value;
      for (const el of g.querySelectorAll("input, select")) (el as HTMLInputElement).disabled = k !== kind.value;
    }
  };
  kind.addEventListener("change", sync);
  sync();
  return form([h("label", {}, "What is it?", kind), ...Object.values(groups)], "Test and save", async (d) => {
    await api.setDestination("external", formSettings(d));
    await showBackups(user, "The Hub reached it, checked it and will back up there every night.");
  });
}

// externalFields are the fields of each kind of drive or share.
function externalFields(filesystems: string[], current?: Destination): Record<string, HTMLElement> {
  const fs = h("select", { name: "filesystem" }, ...filesystems.map((f) => h("option", { value: f }, f)));
  fs.value = current?.filesystem ?? "exfat";
  return {
    drive: h(
      "div",
      {},
      input("Drive label", "label", current?.label, { hint: "The drive's name, as your computer shows it." }),
      h("label", {}, "Filesystem", fs),
    ),
    smb: h(
      "div",
      {},
      input("Server", "server", current?.kind === "smb" ? current.server : ""),
      input("Share", "share", current?.kind === "smb" ? current.share : ""),
      input("User name", "username", current?.username),
      input("Password", "password", "", {
        type: "password",
        optional: current?.kind === "smb",
        hint: current?.kind === "smb" ? "Leave empty to keep the saved password." : "",
      }),
    ),
    nfs: h(
      "div",
      {},
      input("Server", "server", current?.kind === "nfs" ? current.server : ""),
      input("Exported folder", "share", current?.kind === "nfs" ? current.share : "", { hint: "Such as /srv/backups." }),
    ),
    folder: h("div", {}, input("Folder", "path", current?.path, { hint: "Such as /mnt/backups, on this machine." })),
  };
}

function bucketForm(user: User, current?: Destination): HTMLElement {
  return form(
    [
      bucketFields(current),
      h("input", { type: "hidden", name: "kind", value: "s3" }),
    ],
    "Test and save",
    async (d) => {
      await api.setDestination("bucket", formSettings(d));
      await showBackups(user, "The Hub reached the bucket, checked it and will back up there every night.");
    },
  );
}

// bucketFields are the fields that reach a bucket.
function bucketFields(current?: Destination): HTMLElement {
  return h(
    "div",
    {},
    input("Endpoint", "endpoint", current?.endpoint, { hint: "Your provider's S3 address, such as https://s3.us-west-004.backblazeb2.com." }),
    input("Bucket", "bucket", current?.bucket, { hint: "Create it with your provider first." }),
    input("Folder in the bucket", "prefix", current?.prefix ?? "ollinone", { optional: true }),
    input("Region", "region", current?.region, { optional: true }),
    input("Access key id", "accessKeyId", current?.accessKeyId),
    input("Secret access key", "secretAccessKey", "", {
      type: "password",
      optional: !!current,
      hint: current ? "Leave empty to keep the saved key." : "",
    }),
  );
}

function formSettings(d: FormData): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of d.entries()) if (typeof v === "string") out[k] = v;
  return out;
}

const stateText: Record<AppStatus["state"], string> = {
  running: "Running",
  stopped: "Stopped",
  restarting: "Crashing: restarting",
  down: "Not running",
};

const healthText: Record<AppStatus["health"], string> = {
  healthy: ", healthy",
  unhealthy: ", unhealthy",
  unknown: "",
};

function size(bytes: number): string {
  const units = ["B", "kB", "MB", "GB", "TB"];
  let i = 0;
  while (bytes >= 1000 && i < units.length - 1) {
    bytes /= 1000;
    i++;
  }
  return `${i === 0 ? bytes : bytes.toFixed(1)} ${units[i]}`;
}

// restrictionEditor lets an Admin choose who may open an App: every User, or
// only those ticked. Users left out don't see the App and are refused at
// sign-in to it.
function restrictionEditor(appID: string, usernames: string[]): HTMLElement {
  const error = h("p", { class: "error", role: "alert" });
  const status = h("p", { class: "meta" });
  const group = `restriction-${appID}`;
  const everyone = h("input", { type: "radio", name: group, value: "everyone" });
  const chosen = h("input", { type: "radio", name: group, value: "chosen" });
  const boxes = usernames.map((u) => h("input", { type: "checkbox", value: u }));
  const picks = h(
    "div",
    { class: "restriction-users" },
    ...boxes.map((b) => h("label", {}, b, ` ${b.value}`)),
  );
  const render = (a: AppRestriction) => {
    everyone.checked = !a.restricted;
    chosen.checked = a.restricted;
    for (const b of boxes) b.checked = a.users.includes(b.value);
    picks.hidden = !a.restricted;
    status.textContent = a.restricted
      ? a.users.length === 0
        ? "Nobody can open it."
        : `Only ${a.users.join(", ")} can open it.`
      : "Every User can open it.";
  };
  everyone.addEventListener("change", () => (picks.hidden = true));
  chosen.addEventListener("change", () => (picks.hidden = false));
  const save = button(
    "Save",
    async () =>
      render(
        await api.setAppRestriction(appID, {
          restricted: chosen.checked,
          users: boxes.filter((b) => b.checked).map((b) => b.value),
        }),
      ),
    error,
  );
  api
    .appRestriction(appID)
    .then(render)
    .catch((err) => (error.textContent = errorText(err)));
  return h(
    "fieldset",
    { class: "restriction" },
    h("legend", {}, "Who can open it"),
    h("label", {}, everyone, " Every User"),
    h("label", {}, chosen, " Only these Users:"),
    picks,
    status,
    save,
    error,
  );
}

const backupKindText: Record<Backup["kind"], string> = {
  nightly: "nightly",
  "on-demand": "on demand",
  "pre-update": "just before an update",
};

// manageEntry shows one installed App's state, health and App Data size,
// with buttons to stop, start, restart, Uninstall it and read its logs,
// and who may open it.
function manageEntry(installed: InstalledApp, user: User, usernames: string[]): HTMLElement {
  const error = h("p", { class: "error", role: "alert" });
  const state = h("p", {}, "Checking…");
  const logs = h("pre", { class: "logs", hidden: "" });
  const actions = h("div", {});
  const versions = h("div", {});
  const render = (st: AppStatus) => {
    versions.replaceChildren(...versionControls(st, user, error));
    const health = st.state === "running" ? healthText[st.health] : "";
    state.textContent = `${stateText[st.state]}${health}. App Data: ${size(st.dataBytes)}.`;
    if (st.restarts > 0) state.textContent += ` Crashed ${st.restarts} time${st.restarts === 1 ? "" : "s"} since it started.`;
    if (st.healthDetail) state.textContent += ` Health check: ${st.healthDetail}.`;
    const act = (label: string, action: "stop" | "start" | "restart") =>
      button(label, async () => render((await api.appAction(st.id, action)).app), error);
    actions.replaceChildren(
      st.state === "stopped" ? act("Start", "start") : act("Stop", "stop"),
      act("Restart", "restart"),
      button(
        logs.hidden ? "Show logs" : "Refresh logs",
        async () => {
          const { lines } = await api.appLogs(st.id);
          logs.textContent = lines.map((l) => `${l.time} ${l.container} ${l.text}`).join("\n") || "No logs yet.";
          logs.hidden = false;
          render((await api.appStatus(st.id)).app);
        },
        error,
      ),
      button("Uninstall…", async () => {
        actions.replaceWith(uninstallForm(installed, user));
      }),
    );
  };
  api
    .appStatus(installed.id)
    .then(({ app: st }) => render(st))
    .catch((err) => (error.textContent = errorText(err)));
  return h(
    "li",
    {},
    h("strong", {}, installed.name),
    ` ${installed.version} · `,
    h("a", { href: installed.url }, installed.url),
    state,
    versions,
    actions,
    error,
    logs,
    restrictionEditor(installed.id, usernames),
  );
}

// versionControls offers a new version of the App for the Admin to
// approve, with what changed, and rolling back its last update. Nothing
// updates without the Admin pressing the button.
function versionControls(st: AppStatus, user: User, error: HTMLElement): Node[] {
  const out: Node[] = [];
  if (st.update) {
    const u = st.update;
    out.push(
      h("p", {}, h("strong", {}, `Version ${u.version} is available`), ` (this is ${u.from}).`),
      h("p", { class: "changes" }, u.changes ? `What changed: ${u.changes}` : "The App Author did not say what changed."),
      button(
        `Update to ${u.version}`,
        async () => {
          await api.updateApp(st.id, u.version);
          await showManageApps(user);
        },
        error,
      ),
      h("p", { class: "hint" }, "The Hub backs the App up just before updating it, so you can roll the update back."),
    );
  }
  if (st.rollback) {
    const rb = st.rollback;
    out.push(
      h("p", {}, `Updated from ${rb.version} on ${when(rb.updatedAt)}.`),
      button(
        `Roll back to ${rb.version}`,
        async () => {
          await api.rollBackApp(st.id);
          await showManageApps(user);
        },
        error,
      ),
      h("p", { class: "hint" }, "Rolling back restores the backup taken just before the update: changes made since are lost."),
    );
  }
  return out;
}

// showManageApps shows the installed Apps and kept App Data, with notice
// (an error) above them when one is given.
async function showManageApps(user: User, notice = "") {
  const list = h("ul", { class: "shop" });
  const kept = h("section", {}, h("h2", {}, "Kept App Data of Uninstalled Apps"));
  const top = notice ? h("p", { class: "error", role: "alert" }, notice) : h("span", {});
  show(nav(user, "manage"), h("h2", {}, "Manage Apps"), top, list, kept);
  showKeptData(kept, user);
  try {
    const [{ apps }, { users }] = await Promise.all([api.allApps(), api.users()]);
    if (apps.length === 0) list.replaceWith(h("p", {}, "No Apps installed yet."));
    const usernames = users.map((u) => u.username);
    list.append(...apps.map((a) => manageEntry(a, user, usernames)));
  } catch (err) {
    list.replaceWith(h("p", { class: "error" }, errorText(err)));
  }
}

// purgeField asks the Admin to type the App's name to confirm a Purge.
function purgeField(name: string): HTMLElement {
  const input = h("input", { name: "confirm", autocomplete: "off", required: "" });
  return h("label", {}, `Type "${name}" to confirm. Purged App Data cannot be brought back.`, input);
}

// uninstallForm confirms an Uninstall, which keeps the App's data unless
// the Admin ticks Purge and types the App's name.
function uninstallForm(installed: InstalledApp, user: User): HTMLElement {
  const purge = h("input", { type: "checkbox", name: "purge" });
  const confirm = purgeField(installed.name);
  confirm.hidden = true;
  confirm.querySelector("input")!.required = false;
  purge.addEventListener("change", () => {
    confirm.hidden = !purge.checked;
    confirm.querySelector("input")!.required = purge.checked;
  });
  const f = form(
    [
      h(
        "p",
        {},
        `Uninstalling ${installed.name} removes it and its settings. Its App Data is kept: installing it again from the Shop picks it back up.`,
      ),
      h("label", { class: "check" }, purge, " Also Purge its App Data: destroy its databases, files and secrets for good"),
      confirm,
    ],
    "Uninstall",
    async (d) => {
      try {
        await api.uninstall(installed.id, purge.checked, String(d.get("confirm") ?? ""));
      } catch (err) {
        // The App is Uninstalled all the same: show where it now stands.
        if (err instanceof ApiError && (err.code === "purge_failed" || err.code === "uninstall_incomplete")) {
          showManageApps(user, err.message);
          return;
        }
        throw err;
      }
      showManageApps(user);
    },
  );
  const cancel = button("Cancel", async () => showManageApps(user));
  return h("section", { class: "notice" }, h("h3", {}, `Uninstall ${installed.name}?`), f, cancel);
}

// showKeptData lists the data Uninstalled Apps kept, with a Purge for each.
async function showKeptData(section: HTMLElement, user: User) {
  try {
    const { keptData } = await api.keptData();
    if (keptData.length === 0) {
      section.append(h("p", {}, "None. App Data an App kept when it was Uninstalled shows here."));
      return;
    }
    section.append(h("ul", { class: "shop" }, ...keptData.map((k) => keptEntry(k, user))));
  } catch (err) {
    section.append(h("p", { class: "error" }, errorText(err)));
  }
}

function keptEntry(k: KeptData, user: User): HTMLElement {
  const actions = h("div", {});
  const entry = h(
    "li",
    {},
    h("strong", {}, k.name),
    h(
      "p",
      { class: "meta" },
      (k.bytes === null ? "Size unknown" : size(k.bytes)) + (k.uninstalledAt ? ` · Uninstalled ${when(k.uninstalledAt)}` : ""),
    ),
    h("p", {}, "Installing it again from the Shop picks this App Data back up."),
    actions,
  );
  actions.append(
    button("Purge…", async () => {
      actions.replaceWith(
        h(
          "section",
          { class: "notice" },
          form([purgeField(k.name)], "Purge", async (d) => {
            await api.purge(k.appId, String(d.get("confirm")));
            showManageApps(user);
          }),
          button("Cancel", async () => showManageApps(user)),
        ),
      );
    }),
  );
  return entry;
}

// settingInput is the field for one of an App's settings, filled in with
// its default.
function settingInput(s: AppSetting): HTMLElement {
  const input = h("input", { name: s.key });
  switch (s.type) {
    case "boolean":
      input.type = "checkbox";
      input.checked = s.default === true;
      return h("label", { class: "check" }, input, ` ${s.label}`);
    case "number":
      input.type = "number";
      input.step = "any";
      break;
    case "secret":
      input.type = "password";
      input.autocomplete = "off";
      break;
    default:
      input.type = "text";
  }
  if (s.default !== undefined) input.value = String(s.default);
  if (s.required) input.required = true;
  return h("label", {}, s.label + (s.required ? "" : " (optional)"), input);
}

// settingValues reads the settings form: a field left empty is not sent,
// so the App gets the setting's default, if it has one.
function settingValues(settings: AppSetting[], data: FormData): SettingValues {
  const out: SettingValues = {};
  for (const s of settings) {
    const raw = data.get(s.key);
    if (s.type === "boolean") out[s.key] = raw !== null;
    else if (typeof raw === "string" && raw !== "") out[s.key] = s.type === "number" ? Number(raw) : raw;
  }
  return out;
}

const outcomes: Record<string, string> = {
  updated: "Updated",
  "rolled-back": "Failed, rolled back",
  "rollback-failed": "Failed, rollback failed",
};

// The Tunnel, set up in first-run setup: how every device reaches the Hub.
async function showTunnel(user: User) {
  let tun: Tunnel;
  try {
    tun = await api.tunnel();
  } catch (err) {
    return show(nav(user, "tunnel"), h("p", { class: "error" }, errorText(err)));
  }
  show(
    nav(user, "tunnel"),
    h("h2", {}, "Tunnel"),
    h(
      "p",
      {},
      "Every device reaches the Hub at ",
      h("a", { href: tun.hubUrl ?? "#" }, tun.hubUrl ?? ""),
      ` and every App at its own name under ${tun.domain ?? "your domain"}, at home and away alike, through a Cloudflare Tunnel in your own Cloudflare account. `,
      tun.connected ? "The tunnel is connected to Cloudflare." : "The tunnel is not connected to Cloudflare right now.",
    ),
    h("p", {}, `Tunnel id: ${tun.tunnelId ?? "unknown"}. Its routes point at `, h("code", {}, tun.origin), "."),
    cloudflareNotice(),
  );
}

// cloudflareNotice says plainly what the Tunnel costs.
function cloudflareNotice(): HTMLElement {
  return h(
    "div",
    { class: "notice" },
    h("strong", {}, "Cloudflare can see your traffic, and the Hub needs the internet. "),
    "Every visit to the Hub, at home too, goes through Cloudflare, which ends the secure connection at its own servers and can therefore see pages, files and sign-ins. " +
      "Without the internet, or while Cloudflare is down, no device can reach the Hub.",
  );
}

// showTunnelSetup takes the Admin through the Tunnel steps of first-run
// setup, at the Core's own address on the home network.
function showTunnelSetup(status: SetupStatus) {
  if (!status.homeNetwork) {
    return show(h("p", {}, "This Hub has not been set up yet. First-run setup is only available from the home network the Hub is on."));
  }
  const error = h("p", { class: "error", role: "alert" });
  const logs = h("pre", { class: "logs", hidden: "" });
  const failed = (err: unknown) => {
    error.textContent = errorText(err);
    const lines = err instanceof ApiError ? err.data.logs : undefined;
    if (Array.isArray(lines) && lines.length > 0) {
      logs.textContent = "What the tunnel said:\n" + lines.join("\n");
      logs.hidden = false;
    }
  };
  const next = (st: SetupStatus) => showTunnelSetup(st);
  const step = (title: string, ...body: (Node | string)[]) => h("li", {}, h("strong", {}, title), h("p", {}, ...body));
  const link = (text: string, href: string) => h("a", { href, target: "_blank", rel: "noopener" }, text);

  if (status.step === "tunnel") {
    return show(
      h("h2", {}, "Welcome! Step 1 of 3: connect the Tunnel"),
      h("p", {}, "Every device reaches your Hub, at home and away, at your own domain through a Cloudflare Tunnel in your own Cloudflare account."),
      cloudflareNotice(),
      h(
        "ol",
        { class: "guide" },
        step(
          "Put your domain on Cloudflare.",
          "You need a domain of your own, added to your own Cloudflare account (the free plan is enough). ",
          link("Cloudflare's guide to adding a domain", "https://developers.cloudflare.com/fundamentals/manage-domains/add-site/"),
          " walks you through it.",
        ),
        step(
          "Create a tunnel.",
          "In the Cloudflare dashboard, go to Networking, then Tunnels, select Create a tunnel, and give it a name such as OllinOne. ",
          link("Cloudflare's guide", "https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel/"),
          " has pictures of each screen.",
        ),
        step(
          "Copy the install command and paste it here.",
          "Do not run it anywhere: the Hub runs the connector itself, and checks it reaches Cloudflare before it saves anything. It holds your tunnel's token, so keep it to yourself.",
        ),
      ),
      form(
        [h("label", {}, "Install command or tunnel token", h("input", { name: "token", type: "password", autocomplete: "off" }))],
        "Connect the tunnel",
        async (d) => {
          error.textContent = "";
          logs.hidden = true;
          try {
            next(await api.setupTunnel(String(d.get("token"))));
          } catch (err) {
            failed(err);
          }
        },
      ),
      error,
      logs,
    );
  }

  if (status.step === "domain") {
    return show(
      h("h2", {}, "Step 2 of 3: your domain"),
      h("p", {}, "The tunnel is connected to Cloudflare. Type the domain you added to Cloudflare, such as example.com."),
      form([field("Your domain", "domain", "text", "off")], "Continue", async (d) => {
        error.textContent = "";
        try {
          next(await api.setupDomain(String(d.get("domain"))));
        } catch (err) {
          failed(err);
        }
      }),
      error,
    );
  }

  // Add the routes, then go to the Hub's address through the Tunnel.
  const copy = (text: string) => {
    const b = h("button", { type: "button" }, "Copy");
    b.addEventListener("click", () => void navigator.clipboard?.writeText(text));
    return b;
  };
  const routes = (status.routes ?? []).map((r) =>
    h("li", {}, h("code", {}, r.hostname), " ", copy(r.hostname), " to ", h("code", {}, r.service), " ", copy(r.service)),
  );
  show(
    h("h2", {}, "Step 3 of 3: send your names to the Hub"),
    h(
      "p",
      {},
      "In the Cloudflare dashboard, open your tunnel's Routes and add a published application for each name below, with the service URL shown. " +
        "If Cloudflare does not add a DNS record for the * name by itself, add a proxied CNAME record named * pointing to your tunnel.",
    ),
    h("ul", {}, ...routes),
    h("p", {}, `Then continue at ${status.hubUrl ?? "your Hub's address"}. If the page does not open, the routes are missing or still on their way: check them, come back here and try again.`),
    button(
      `Continue at ${status.hubUrl ?? "the Hub's address"}`,
      async () => {
        const { url } = await api.setupLink();
        location.assign(url);
      },
      error,
    ),
    error,
  );
}

async function showUpdates(user: User) {
  let u;
  try {
    u = await api.updates();
  } catch (err) {
    return show(nav(user, "updates"), h("p", { class: "error" }, errorText(err)));
  }
  const name = (v: string) => (v ? `OllinOne ${v}` : "as installed");
  const check = u.checkedAt
    ? `Last checked for updates ${when(u.checkedAt)}${u.checkError ? `: ${u.checkError}` : "."}`
    : "The Core has not checked for updates yet.";
  show(
    nav(user, "updates"),
    h("h2", {}, "Updates"),
    h("p", {}, `This Hub runs ${u.release ? `OllinOne ${u.release}` : "the release it was installed with"}.`),
    h(
      "p",
      {},
      "The Core installs OllinOne updates by itself every night, and rolls an update back if the Hub does not start properly with it. " +
        "Debian security updates install by themselves too. Checking for updates is the only time the Core contacts OllinOne, and it sends nothing about you.",
    ),
    h("p", { class: u.checkError ? "error" : "" }, check),
    h("h2", {}, "History"),
    u.history.length === 0
      ? h("p", {}, "No updates yet.")
      : h(
          "table",
          {},
          h("thead", {}, h("tr", {}, ...["When", "From", "To", "Result", "Details"].map((t) => h("th", {}, t)))),
          h(
            "tbody",
            {},
            ...u.history.map((e) =>
              h(
                "tr",
                {},
                h("td", {}, when(e.finishedAt)),
                h("td", {}, name(e.from)),
                h("td", {}, name(e.to)),
                h("td", {}, outcomes[e.outcome] ?? e.outcome),
                h("td", {}, e.reason ?? e.notes ?? ""),
              ),
            ),
          ),
        ),
  );
}

// sourceBadge says which Source an App comes from, marking the
// Community Source's Apps as unreviewed.
function sourceBadge(app: ShopApp): HTMLElement {
  return app.unreviewed
    ? h("span", { class: "badge unreviewed", title: "From the Community Source: not reviewed by OllinOne" }, "Unreviewed")
    : h("span", { class: "badge official", title: "From the Official Source: reviewed by OllinOne" }, "Official");
}

function appIcon(app: ShopApp): Node {
  return app.icon ? h("img", { class: "icon", src: app.icon, alt: "" }) : new Text();
}

// installControl is an App's Install button, which asks for the App's
// settings first if it has any.
function installControl(app: ShopApp, user: User): HTMLElement {
  const status = h("p", { class: "error", role: "alert" });
  const install = h("button", { type: "button" }, app.installed ? "Installed" : "Install");
  install.disabled = app.installed;
  const box = h("div", {}, install, status);
  const run = async (settings: SettingValues) => {
    await api.install(app.id, settings);
    showHome(user);
  };
  install.addEventListener("click", async () => {
    // An App with settings asks for them first; the form's own button
    // installs it.
    if (app.settings.length > 0) {
      const f = form(app.settings.map(settingInput), "Install", (data) => run(settingValues(app.settings, data)));
      install.replaceWith(h("section", { class: "settings" }, h("h3", {}, `Settings for ${app.name}`), f));
      status.remove();
      return;
    }
    install.disabled = true;
    install.textContent = "Installing…";
    status.textContent = "";
    try {
      await run({});
    } catch (err) {
      status.textContent = errorText(err);
      install.textContent = "Install";
      install.disabled = false;
    }
  });
  return box;
}

function keptDataNote(app: ShopApp): Node {
  return app.keptData && !app.installed
    ? h("p", {}, "Its App Data was kept when it was Uninstalled: installing it picks it back up.")
    : new Text();
}

function shopEntry(app: ShopApp, user: User, query: ShopQuery): HTMLElement {
  const open = h("button", { type: "button", class: "link" }, app.name);
  open.addEventListener("click", () => showShopApp(user, app.id, query));
  return h(
    "li",
    {},
    h("div", { class: "title" }, appIcon(app), h("strong", {}, open), ` ${app.version} `, sourceBadge(app)),
    h("p", {}, app.description),
    h("p", { class: "meta" }, `${app.author} · ${app.license} · ${app.category}`),
    keptDataNote(app),
    installControl(app, user),
  );
}

async function showShop(user: User, query: ShopQuery = {}) {
  const search = h("input", { type: "search", name: "q", placeholder: "Search by name", "aria-label": "Search by name" });
  search.value = query.q ?? "";
  const category = h("select", { name: "category", "aria-label": "Category" }, h("option", { value: "" }, "All categories"));
  const source = h(
    "select",
    { name: "source", "aria-label": "Source" },
    h("option", { value: "" }, "Both Sources"),
    h("option", { value: "official" }, "Official"),
    h("option", { value: "community" }, "Community (unreviewed)"),
  );
  source.value = query.source ?? "";
  const status = h("p", { class: "error", role: "alert" });
  const refresh = button(
    "Refresh",
    async () => {
      // A Source that could not be fetched keeps what it listed before.
      try {
        await api.refreshShop();
      } finally {
        await load();
      }
    },
    status,
  );
  const list = h("ul", { class: "shop" });
  show(
    nav(user, "shop"),
    h("h2", {}, "Shop"),
    h(
      "p",
      { class: "meta" },
      "Apps from the Official Source are reviewed by OllinOne. Apps from the Community Source pass automated checks but are not reviewed. The Shop refreshes both Sources on its own.",
    ),
    h("div", { class: "filters" }, search, category, source, refresh),
    status,
    list,
  );

  let loaded = 0;
  const load = async () => {
    const mine = ++loaded;
    query = { q: search.value.trim(), category: category.value, source: source.value as ShopQuery["source"] };
    try {
      const { apps, categories } = await api.shop(query);
      if (mine !== loaded) return; // a newer search overtook this one
      const chosen = category.value || query.category || "";
      category.replaceChildren(
        h("option", { value: "" }, "All categories"),
        ...categories.map((c) => h("option", { value: c }, c)),
      );
      category.value = chosen;
      list.replaceChildren(...apps.map((a) => shopEntry(a, user, query)));
      if (apps.length === 0) {
        const filtered = query.q || query.category || query.source;
        list.append(h("li", {}, filtered ? "No App matches." : "No Source lists any Apps yet."));
      }
    } catch (err) {
      if (mine === loaded) status.textContent = errorText(err);
    }
  };
  let typing: number | undefined;
  search.addEventListener("input", () => {
    clearTimeout(typing);
    typing = window.setTimeout(load, 250);
  });
  category.addEventListener("change", load);
  source.addEventListener("change", load);
  // The category list arrives with the first load.
  if (query.category) category.append(h("option", { value: query.category }, query.category));
  category.value = query.category ?? "";
  await load();
}

// showShopApp is an App's page: everything an Admin decides by.
async function showShopApp(user: User, id: string, query: ShopQuery = {}) {
  const back = h("button", { type: "button", class: "link" }, "← Back to the Shop");
  back.addEventListener("click", () => showShop(user, query));
  let app: ShopApp;
  try {
    ({ app } = await api.shopApp(id));
  } catch (err) {
    show(nav(user, "shop"), back, h("p", { class: "error" }, errorText(err)));
    return;
  }
  const n = app.needs;
  const needs: string[] = [
    ...n.databases.map((d) => `${d.engine === "redis" ? "Redis" : "PostgreSQL"} database “${d.name}”`),
    ...n.storage.map((s) => `File storage “${s}”`),
    ...n.secrets.map((s) => `Generated secret “${s}”`),
  ];
  const stores: Node[] = [];
  if (app.sisterApp?.appStore) stores.push(storeLink("App Store", app.sisterApp.appStore));
  if (app.sisterApp?.playStore) stores.push(storeLink("Google Play", app.sisterApp.playStore));
  const row = (label: string, ...value: (Node | string)[]) => h("tr", {}, h("th", {}, label), h("td", {}, ...value));
  show(
    nav(user, "shop"),
    back,
    h("h2", { class: "title" }, appIcon(app), app.name, " ", sourceBadge(app)),
    app.unreviewed
      ? h(
          "p",
          { class: "notice" },
          "This App comes from the Community Source. It passed OllinOne's automated checks, but the OllinOne team has not reviewed it.",
        )
      : new Text(),
    h("p", {}, app.description),
    app.screenshots.length > 0
      ? h("div", { class: "screenshots" }, ...app.screenshots.map((src, i) => h("img", { src, alt: `Screenshot ${i + 1} of ${app.name}` })))
      : new Text(),
    h(
      "table",
      { class: "details" },
      row("Version", app.version),
      row("App Author", app.author),
      row("License", app.license),
      row("Category", app.category),
      row("Source", app.unreviewed ? "Community (unreviewed)" : "Official (reviewed by OllinOne)"),
      row("Needs from the Hub", needs.length > 0 ? h("ul", {}, ...needs.map((x) => h("li", {}, x))) : "Nothing"),
      row(
        "Sister App",
        app.sisterApp ? h("span", {}, "Yes: connect a phone to it once it is installed. ", ...stores) : "No",
      ),
    ),
    keptDataNote(app),
    installControl(app, user),
  );
}

function storeLink(label: string, href: string): HTMLElement {
  const a = h("a", { href, target: "_blank", rel: "noopener noreferrer" }, label);
  return h("span", { class: "store" }, a, " ");
}

// qrSvg draws a QR code as SVG elements (no images, which the Hub's
// content security policy keeps to its own origin).
function qrSvg(text: string, label: string): SVGSVGElement {
  const qr = qrcode(0, "M");
  qr.addData(text);
  qr.make();
  const n = qr.getModuleCount();
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", `-4 -4 ${n + 8} ${n + 8}`);
  svg.setAttribute("class", "qr");
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", label);
  const bg = document.createElementNS(ns, "rect");
  for (const [k, v] of Object.entries({ x: "-4", y: "-4", width: `${n + 8}`, height: `${n + 8}`, fill: "#fff" }))
    bg.setAttribute(k, v);
  svg.append(bg);
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (!qr.isDark(r, c)) continue;
      const cell = document.createElementNS(ns, "rect");
      for (const [k, v] of Object.entries({ x: `${c}`, y: `${r}`, width: "1", height: "1" })) cell.setAttribute(k, v);
      svg.append(cell);
    }
  }
  return svg;
}

// showConnectPhone pairs the User's phone with an App: its Sister App
// scans a QR code holding the Hub's address and a one-time code that works
// for five minutes. The page watches the User's phones and says when the
// new one has connected.
async function showConnectPhone(user: User, installed: InstalledApp, sister: SisterApp) {
  const error = h("p", { class: "error", role: "alert" });
  const area = h("div", {});
  const stores: (Node | string)[] = [];
  if (sister.stores.appStore) stores.push(h("a", { href: sister.stores.appStore, rel: "noopener" }, "App Store"));
  if (sister.stores.playStore) {
    if (stores.length) stores.push(" or ");
    stores.push(h("a", { href: sister.stores.playStore, rel: "noopener" }, "Google Play"));
  }
  const back = h("button", { type: "button" }, "Back to Apps");
  back.addEventListener("click", () => showHome(user));
  show(
    nav(user, "home"),
    h("h2", {}, `Connect your phone to ${installed.name}`),
    h(
      "ol",
      {},
      h("li", {}, `Install the ${installed.name} phone app from `, ...stores, "."),
      h("li", {}, "Open it and scan this code."),
    ),
    area,
    error,
    h("p", { class: "actions" }, back),
  );

  let known: Set<number>;
  try {
    known = new Set((await api.devices()).devices.map((d) => d.id));
  } catch (err) {
    error.textContent = errorText(err);
    return;
  }
  const newCode = async () => {
    error.textContent = "";
    const code = await api.startPairing(installed.id);
    const expires = new Date(code.expiresAt);
    area.replaceChildren(
      qrSvg(code.uri, `QR code to connect your phone to ${installed.name}`),
      h(
        "p",
        {},
        `This code works once, until ${expires.toLocaleTimeString()}. Anyone who scans it is signed in as you, so only show it to your own phone.`,
      ),
    );
    watch(expires);
  };
  let timer: number | undefined;
  const watch = (expires: Date) => {
    window.clearTimeout(timer);
    const tick = async () => {
      if (!area.isConnected) return; // the User went elsewhere
      try {
        const connected = (await api.devices()).devices.find((d) => d.appId === installed.id && !known.has(d.id));
        if (connected) {
          area.replaceChildren(h("p", { class: "notice" }, `Connected ${connected.name}. You can close this page.`));
          return;
        }
      } catch {
        // Try again on the next tick.
      }
      if (Date.now() >= expires.getTime()) {
        area.replaceChildren(h("p", {}, "This code has expired."), button("Make a new code", newCode, error));
        return;
      }
      timer = window.setTimeout(tick, 2000);
    };
    timer = window.setTimeout(tick, 2000);
  };
  try {
    await newCode();
  } catch (err) {
    error.textContent = errorText(err);
  }
}

// deviceList lists connected phones, each with a Disconnect button.
function deviceList(devices: Device[], disconnect: (d: Device) => Promise<void>, error: HTMLElement): HTMLElement {
  if (devices.length === 0) return h("p", {}, "No phones connected.");
  return h(
    "ul",
    { class: "list" },
    ...devices.map((d) =>
      h(
        "li",
        {},
        h("span", {}, `${d.name} · ${d.appName} · connected ${when(d.connectedAt)} · last used ${when(d.lastSeenAt)}`),
        button("Disconnect", () => disconnect(d), error),
      ),
    ),
  );
}

async function refreshUser(): Promise<User> {
  return (await api.session()).user;
}

async function showSecurity(user: User) {
  user = await refreshUser();
  const secondFactor = h("section", {});
  const twoFactorError = h("p", { class: "error", role: "alert" });
  if (user.secondFactor) {
    secondFactor.append(h("p", {}, "Two-factor sign-in is on."));
    if (user.role === "admin") {
      secondFactor.append(h("p", {}, "Admins must keep it on."));
    } else {
      secondFactor.append(
        form(
          [field("Code from your authenticator app", "code", "text", "one-time-code")],
          "Turn off two-factor sign-in",
          async (d) => {
            await api.turnOffSecondFactor(String(d.get("code")));
            showSecurity(user);
          },
        ),
      );
    }
  } else {
    secondFactor.append(
      h(
        "p",
        {},
        "Two-factor sign-in is off. With it on, signing in also takes a code from an authenticator app on your phone.",
      ),
      button(
        "Turn on two-factor sign-in",
        async () => {
          const e = await api.startSecondFactor();
          secondFactor.replaceChildren(
            h("p", {}, "Scan this with your authenticator app, or type the key in by hand:"),
            qrSvg(e.uri, "QR code for your authenticator app"),
            h("pre", { class: "code" }, e.secret.replace(/(.{4})/g, "$1 ").trim()),
            form([field("Code the app now shows", "code", "text", "one-time-code")], "Turn on", async (d) => {
              await api.confirmSecondFactor(String(d.get("code")));
              showSecurity(user);
            }),
          );
        },
        twoFactorError,
      ),
      twoFactorError,
    );
  }

  const sessionsError = h("p", { class: "error", role: "alert" });
  const [{ sessions }, { devices }] = await Promise.all([api.sessions(), api.devices()]);
  const devicesError = h("p", { class: "error", role: "alert" });
  const phones = deviceList(
    devices,
    async (d) => {
      await api.disconnectDevice(d.id);
      showSecurity(user);
    },
    devicesError,
  );
  const sessionList = h(
    "ul",
    { class: "list" },
    ...sessions.map((s) =>
      h(
        "li",
        {},
        h(
          "span",
          {},
          `${s.device || "Unknown device"} · signed in ${when(s.createdAt)} · last seen ${when(s.lastSeenAt)}`,
        ),
        s.current
          ? h("em", {}, "this device")
          : button(
              "Sign out",
              async () => {
                await api.revokeSession(s.id);
                showSecurity(user);
              },
              sessionsError,
            ),
      ),
    ),
  );

  show(
    nav(user, "security"),
    h("h2", {}, "Two-factor sign-in"),
    secondFactor,
    h("h2", {}, "Where you are signed in"),
    sessionList,
    sessionsError,
    h("h2", {}, "Connected phones"),
    h("p", {}, "Disconnecting a phone signs its app out at once. Connect one from an App on the Home page."),
    phones,
    devicesError,
    h("h2", {}, "Change your password"),
    h("p", {}, "This signs you out everywhere else."),
    form(
      [
        field("Current password", "current", "password", "current-password"),
        field("New password (at least 12 characters)", "next", "password", "new-password"),
      ],
      "Change password",
      async (d) => {
        await api.changePassword(String(d.get("current")), String(d.get("next")));
        showSecurity(user);
      },
    ),
  );
}

// linkBox shows a one-time link for the Admin to pass on themselves: the
// Hub sends no email.
function linkBox(what: string, l: Link): HTMLElement {
  const input = h("input", { readonly: "", value: l.url });
  const copy = button("Copy", async () => {
    await navigator.clipboard.writeText(l.url);
  });
  return h(
    "div",
    { class: "notice" },
    h("p", {}, `${what} Send it yourself; it works once, until ${when(l.expiresAt)}.`),
    input,
    copy,
  );
}

// deletedUsers lists User Deletions: those that can still be undone, and
// for erased Users which Apps have confirmed erasing them.
function deletedUsers(deletions: UserDeletion[], reload: () => Promise<void>, error: HTMLElement): Node[] {
  if (deletions.length === 0) return [];
  const items = deletions.map((d) => {
    const who = d.username ?? `A deleted User (#${d.id})`;
    if (d.canUndo) {
      return h(
        "li",
        {},
        h("span", {}, `${who}, deleted by ${d.deletedBy || "a former Admin"}; erased ${when(d.eraseAt)} unless undone.`),
        button(
          "Undo",
          async () => {
            await api.undoUserDeletion(d.id);
            await reload();
          },
          error,
        ),
      );
    }
    const confirmed = d.apps.filter((a) => a.confirmedAt).length;
    const status = d.erasedAt
      ? d.complete
        ? `Erased ${when(d.erasedAt)}; every App has confirmed.`
        : `Erased ${when(d.erasedAt)}; ${confirmed} of ${d.apps.length} Apps have confirmed.`
      : "Being erased now.";
    return h(
      "li",
      {},
      h("span", {}, `${who}: ${status}`),
      h(
        "ul",
        {},
        ...d.apps.map((a) =>
          h(
            "li",
            {},
            a.confirmedAt
              ? `${a.name}: confirmed ${when(a.confirmedAt)}`
              : !a.installed
                ? `${a.name}: waiting until it is installed again`
                : `${a.name}: not yet confirmed` +
                  (a.attempts ? `, ${a.attempts} tries (${a.lastError ?? "no answer"}); trying again ${when(a.nextAttemptAt ?? null)}` : ""),
          ),
        ),
      ),
    );
  });
  return [h("h2", {}, "Deleted Users"), h("ul", { class: "list" }, ...items)];
}

async function showUsers(user: User) {
  const error = h("p", { class: "error", role: "alert" });
  const linkArea = h("div", {});
  let users, invites, deletions;
  try {
    [{ users }, { invites }, { deletions }] = await Promise.all([api.users(), api.invites(), api.userDeletions()]);
  } catch (err) {
    return show(nav(user, "users"), h("p", { class: "error" }, errorText(err)));
  }
  const reload = () => showUsers(user);

  const rows = users.map((u) => {
    const actions: Node[] = [];
    if (u.role === "user") {
      actions.push(
        button(
          "Make Admin",
          async () => {
            await api.setRole(u.username, "admin");
            await reload();
          },
          error,
        ),
      );
    } else {
      actions.push(
        button(
          "Make User",
          async () => {
            await api.setRole(u.username, "user");
            await reload();
          },
          error,
        ),
      );
    }
    actions.push(
      button(
        "Phones",
        async () => {
          const showPhones = async () => {
            const { devices } = await api.userDevices(u.username);
            linkArea.replaceChildren(
              h(
                "div",
                { class: "notice" },
                h("p", {}, `Phones ${u.username} has connected:`),
                deviceList(
                  devices,
                  async (d) => {
                    await api.disconnectUserDevice(u.username, d.id);
                    await showPhones();
                  },
                  error,
                ),
              ),
            );
          };
          await showPhones();
        },
        error,
      ),
    );
    if (u.username !== user.username) {
      actions.push(
        button(
          "Reset password",
          async () => {
            linkArea.replaceChildren(
              linkBox(`Password reset link for ${u.username}.`, await api.createPasswordReset(u.username)),
            );
          },
          error,
        ),
      );
      if (u.secondFactor && u.role === "user") {
        actions.push(
          button(
            "Clear two-factor",
            async () => {
              await api.resetSecondFactor(u.username);
              await reload();
            },
            error,
          ),
        );
      }
      actions.push(
        button(
          "Delete",
          async () => {
            if (
              !confirm(
                `Delete ${u.username}? They are signed out everywhere now, phones included. ` +
                  "You can undo this for 24 hours; after that every App erases everything of theirs, " +
                  'keeping only what they shared with others, credited to "deleted user".',
              )
            )
              return;
            await api.deleteUser(u.username);
            await reload();
          },
          error,
        ),
      );
    }
    return h(
      "tr",
      {},
      h("td", {}, u.username),
      h("td", {}, u.role === "admin" ? "Admin" : "User"),
      h("td", {}, u.secondFactor ? "on" : "off"),
      h("td", {}, when(u.lastSignInAt)),
      h("td", {}, ...actions),
    );
  });

  show(
    nav(user, "users"),
    h("h2", {}, "Users"),
    h(
      "table",
      {},
      h("thead", {}, h("tr", {}, ...["Username", "Role", "Two-factor", "Last sign-in", ""].map((t) => h("th", {}, t)))),
      h("tbody", {}, ...rows),
    ),
    error,
    linkArea,
    ...deletedUsers(deletions, reload, error),
    h("h2", {}, "Invites"),
    button(
      "Create invite link",
      async () => {
        const l = await api.createInvite();
        await showUsers(user);
        app.querySelector("#invite-link")?.replaceChildren(linkBox("Invite link.", l));
      },
      error,
    ),
    h("div", { id: "invite-link" }),
    h(
      "ul",
      { class: "list" },
      ...invites.map((i) =>
        h(
          "li",
          {},
          h(
            "span",
            {},
            `Created by ${i.createdBy || "a former Admin"} ${when(i.createdAt)}, works until ${when(i.expiresAt)}`,
          ),
          button(
            "Revoke",
            async () => {
              await api.revokeInvite(i.id);
              await reload();
            },
            error,
          ),
        ),
      ),
    ),
  );
}

start().catch((err) => show(h("p", { class: "error" }, errorText(err))));
