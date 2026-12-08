import "./style.css";
import { api, ApiError, type SetupStarted, type User } from "./api";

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
  try {
    const { user } = await api.session();
    return showHome(user);
  } catch (err) {
    if (!(err instanceof ApiError && err.status === 401)) return show(h("p", { class: "error" }, errorText(err)));
  }
  const status = await api.setupStatus();
  if (!status.open) return showSignIn();
  if (!status.homeNetwork) {
    return show(
      h("p", {}, "This Hub has not been set up yet. First-run setup is only available from the home network the Hub is on."),
    );
  }
  showSetup();
}

function showSetup() {
  show(
    h("h2", {}, "Welcome! Create the first Admin"),
    h("p", {}, "The first Admin can install Apps and manage the Hub."),
    form(
      [field("Username", "username", "text", "username"), field("Password (at least 12 characters)", "password", "password", "new-password")],
      "Continue",
      async (d) => {
        const started = await api.startSetup(String(d.get("username")), String(d.get("password")));
        showRecoveryKit(started);
      },
    ),
  );
}

function recoveryKitText(code: string): string {
  return [
    "OllinOne Recovery Kit",
    "",
    `Hub: ${location.host}`,
    `Created: ${new Date().toISOString().slice(0, 10)}`,
    "",
    "Emergency Admin recovery code:",
    code,
    "",
    "Keep this outside the Hub, somewhere safe. It lets you regain Admin access.",
  ].join("\n");
}

function showRecoveryKit(started: SetupStarted) {
  const code = started.recoveryKit.recoveryCode;
  const print = h("button", { type: "button" }, "Print");
  print.addEventListener("click", () => window.print());
  const download = h("button", { type: "button" }, "Download");
  download.addEventListener("click", () => {
    const url = URL.createObjectURL(new Blob([recoveryKitText(code)], { type: "text/plain" }));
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
      h("p", {}, "Keep this outside the Hub. It lets you regain Admin access if you lose your password."),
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

function showSignIn() {
  show(
    h("h2", {}, "Sign in"),
    form(
      [field("Username", "username", "text", "username"), field("Password", "password", "password", "current-password")],
      "Sign in",
      async (d) => {
        const { user } = await api.signIn(String(d.get("username")), String(d.get("password")));
        showHome(user);
      },
    ),
  );
}

function showHome(user: User) {
  const signOut = h("button", { type: "button" }, "Sign out");
  signOut.addEventListener("click", async () => {
    await api.signOut();
    showSignIn();
  });
  show(
    h("p", {}, `Signed in as ${user.username}${user.role === "admin" ? " (Admin)" : ""}.`),
    signOut,
  );
}

start().catch((err) => show(h("p", { class: "error" }, errorText(err))));
