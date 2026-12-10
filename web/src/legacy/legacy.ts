// The old hand-built renderer, mounted by the React shell for every
// screen not yet ported (see LegacyScreen.tsx). It goes once all are.
import "./legacy.css";
import {
  api,
  ApiError,
  type Destination,
  type Tunnel,
  type TunnelChange,
  type SetupStarted,
  type SetupStatus,
  type User,
} from "../api";
import { recoveryKitText } from "../lib/recovery-kit";
import { errorText } from "../session";

// app is the element the current screen renders into, set by mountLegacy.
let app: HTMLElement = document.createElement("div");

// leave reloads the front end at path, for changes the shell must start
// over from: signing in or out, and finishing setup.
function leave(path: string) {
  location.assign(path);
}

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
  app.replaceChildren(...nodes);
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

/** The screens the old renderer still draws, by the shell's name for them. */
export type LegacyScreenName = "setup" | "tunnel";

/** mountLegacy draws one old screen into root; user is null on the screens reached signed out. */
export function mountLegacy(root: HTMLElement, screen: LegacyScreenName, user: User | null): void {
  app = root;
  if (screen === "setup") return void showSetupFlow();
  if (!user) return leave("/sign-in");
  void showTunnel(user);
}

// showSetupFlow is first-run setup, at the Core's own address or, once the
// setup link carried the browser here through the Tunnel, at the Hub's.
async function showSetupFlow() {
  const setupToken = location.pathname === "/setup" ? new URLSearchParams(location.search).get("token") : null;
  if (setupToken) {
    history.replaceState(null, "", "/");
    try {
      await api.claimSetup(setupToken);
    } catch (err) {
      return show(h("p", { class: "error" }, errorText(err)));
    }
  }
  let status: SetupStatus;
  try {
    status = await api.setupStatus();
  } catch (err) {
    return show(h("p", { class: "error" }, errorText(err)));
  }
  if (status.restore?.state === "restoring") return showRestoring();
  if (!status.open) return leave("/sign-in");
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
      "Bring back a Hub whose machine died: its Users, settings, Apps and their data. It keeps the Tunnel and domain you just set up, even if the backup had others, and every App moves to this domain. You need the backup encryption key from your Recovery Kit and the drive, share or bucket the Hub backed up to.",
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
// restarts for it, and stays at this address, on the Tunnel set up just
// before, after.
function showRestoring() {
  show(
    h("h2", {}, "Restoring your Hub"),
    h(
      "p",
      {},
      "The Hub restarts, puts back its own state, then brings back each App with its data. This can take a while; keep this page open. The Hub stays at this address, on the Tunnel you just set up, whatever domain the backup had.",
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
    leave(problems.length ? "/sign-in?restored=partly" : "/sign-in?restored=1");
  };
  setTimeout(poll, 2000);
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
      await api.completeSetup(started.setupToken, String(d.get("recoveryCode")));
      leave("/");
    }),
  );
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

// input is a labelled text box, filled in with value; optional ones may
// stay empty.
function input(label: string, name: string, value = "", opts: { type?: string; optional?: boolean; hint?: string } = {}) {
  const el = h("input", { name, type: opts.type ?? "text", autocomplete: "off" });
  el.value = value;
  if (!opts.optional) el.required = true;
  return h("label", {}, label, el, ...(opts.hint ? [h("span", { class: "meta" }, opts.hint)] : []));
}

// The Tunnel, set up in first-run setup: how every device reaches the Hub.
async function showTunnel(_user: User) {
  let tun: Tunnel;
  try {
    tun = await api.tunnel();
  } catch (err) {
    return show(h("p", { class: "error" }, errorText(err)));
  }
  show(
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
    tunnelChangeSection(),
  );
}

// tunnelChangeSection replaces the tunnel's token or moves the Hub to a
// new domain. The Hub checks the new tunnel connects, then a browser
// follows a link to the Hub's address under the changed Tunnel; nothing is
// saved until it gets there. It also shows a change already under way.
function tunnelChangeSection(): HTMLElement {
  const progress = h("div", {});
  const error = h("p", { class: "error", role: "alert" });
  const logs = h("pre", { class: "logs", hidden: "" });
  const says: Record<TunnelChange["state"], string> = {
    connecting: "Connecting the new tunnel to Cloudflare.",
    verifying: "Connected. Once the routes are in place, continue at the Hub's address below.",
    moving: "Saved. Apps are moving to the new domain.",
    undoing: "Putting everything back as it was.",
    done: "The change is saved.",
    failed: "The change failed, and was not saved.",
    expired: "The change ran out of time, and was not saved.",
    cancelled: "The change was called off.",
  };
  const draw = (c: TunnelChange, link?: string) => {
    const open = c.state === "connecting" || c.state === "verifying";
    // Opened in a tab of its own, so this page stays if the routes are not there yet.
    const go = h("a", { href: link ?? "#", target: "_blank", rel: "noopener" }, `Continue at ${c.hubUrl}`);
    progress.replaceChildren(
      h("p", { role: "status" }, says[c.state]),
      ...(open
        ? [
            h("p", {}, "In the Cloudflare dashboard, the tunnel needs these routes:"),
            h("ul", {}, ...c.routes.map((r) => h("li", {}, h("code", {}, r.hostname), " to ", h("code", {}, r.service)))),
            link
              ? h("p", {}, go, ". If it does not open, the routes are missing or still on their way: try again in a moment.")
              : h("p", {}, "The link that finishes this change was on the page that started it. Without it, call the change off and start again."),
            button("Call the change off", async () => draw(await api.cancelTunnelChange(), link), error),
          ]
        : []),
    );
    error.textContent = c.error ?? "";
    logs.hidden = !c.logs?.length;
    logs.textContent = "What the tunnel said:\n" + (c.logs ?? []).join("\n");
  };
  let watching = 0;
  // watch redraws the change until it ends. While cloudflared is replaced
  // the Hub is out of reach, so a failed request only means trying again.
  const watch = (c: TunnelChange, link?: string) => {
    const me = ++watching;
    let shown = c.state;
    draw(c, link);
    const tick = async () => {
      if (me !== watching || !progress.isConnected) return;
      const now = await api.tunnelChange().catch(() => null);
      if (now && now.state !== shown) {
        shown = now.state;
        draw(now, link);
      }
      if (["connecting", "verifying", "moving", "undoing"].includes(shown)) setTimeout(() => void tick(), 2000);
    };
    setTimeout(() => void tick(), 1000);
  };
  api.tunnelChange().then((c) => watch(c), () => undefined);
  return h(
    "section",
    {},
    h("h2", {}, "Change the tunnel or domain"),
    h(
      "p",
      { class: "notice" },
      h("strong", {}, "Moving to a new domain restarts every App and signs every User out. "),
      "With a new tunnel, nobody can reach the Hub while it is checked, for up to 10 minutes if its routes are missing: add them in the Cloudflare dashboard first. " +
        "The Hub saves nothing until the new tunnel connects and your browser reaches it there; otherwise it puts everything back as it was.",
    ),
    form(
      [
        h("label", {}, "New install command or tunnel token (leave empty to keep the tunnel)", h("input", { name: "token", type: "password", autocomplete: "off" })),
        h("label", {}, "New domain (leave empty to keep the domain)", h("input", { name: "domain", type: "text", autocomplete: "off" })),
      ],
      "Change",
      async (d) => {
        const token = String(d.get("token") ?? "");
        const domain = String(d.get("domain") ?? "");
        if (!confirm("Every App may restart and every User may have to sign in again. Change the Tunnel now?")) return;
        const c = await api.startTunnelChange(token, domain);
        watch(c, c.url);
      },
    ),
    progress,
    error,
    logs,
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
