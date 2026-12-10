// Which screen of first-run setup a browser sees, worked out from what the
// Hub says. No imports but types, so `node --test` runs it as it is.
import type { SetupStatus } from "../api";

/**
 * SetupScreen is a screen of first-run setup. At the Core's own address:
 * the Tunnel steps (token, domain, routes), "reachable" once a browser
 * arrived through the Tunnel, or "not-home" away from the home network. At
 * the Hub's address: "admin" for the browser that followed the setup link,
 * "unclaimed" for any other, "restoring" during a Hub Restore and the
 * optional "ssh" step. "sign-in" and "home" leave a setup that is over.
 */
export type SetupScreen =
  | "not-home"
  | "token"
  | "domain"
  | "routes"
  | "reachable"
  | "unclaimed"
  | "admin"
  | "restoring"
  | "ssh"
  | "sign-in"
  | "home";

/** setupScreen is the screen for a browser the Hub told status, signed in or not. */
export function setupScreen(status: SetupStatus, signedIn: boolean): SetupScreen {
  if (status.restore?.state === "restoring") return "restoring";
  if (!status.open) {
    if (!signedIn) return "sign-in";
    return status.sshKeyStep ? "ssh" : "home";
  }
  if (status.door === "core") {
    if (!status.homeNetwork) return "not-home";
    if (status.step === "tunnel") return "token";
    if (status.step === "domain") return "domain";
    return status.step === "verify" ? "routes" : "reachable";
  }
  return status.step === "admin" && status.claimed ? "admin" : "unclaimed";
}
