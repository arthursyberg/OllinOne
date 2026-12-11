// Run with `npm test` (node --test): which screen of first-run setup a
// browser sees.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { SetupStatus } from "../api.ts";
import { setupScreen } from "./setup-screen.ts";

const atCore: SetupStatus = {
  step: "tunnel",
  open: true,
  door: "core",
  homeNetwork: true,
  claimed: false,
  connected: false,
};
const atHub: SetupStatus = { ...atCore, step: "admin", door: "tunnel", homeNetwork: false, claimed: true, connected: true };
const done: SetupStatus = { ...atHub, step: "done", open: false };

test("the Core's address takes the Admin through the Tunnel steps", () => {
  assert.equal(setupScreen(atCore, false), "token");
  assert.equal(setupScreen({ ...atCore, step: "domain" }, false), "domain");
  assert.equal(setupScreen({ ...atCore, step: "verify" }, false), "routes");
});

test("away from the home network the Core's address offers no step", () => {
  assert.equal(setupScreen({ ...atCore, homeNetwork: false }, false), "not-home");
});

test("once a browser arrived through the Tunnel, the Core's address sends the Admin on to the Hub's", () => {
  assert.equal(setupScreen({ ...atCore, step: "admin" }, false), "reachable");
});

test("at the Hub's address only the browser that followed the setup link goes on", () => {
  assert.equal(setupScreen(atHub, false), "admin");
  assert.equal(setupScreen({ ...atHub, claimed: false }, false), "unclaimed");
});

test("a Hub Restore shows whatever step setup is at, until it ends", () => {
  const restore = { state: "restoring", backupTakenAt: "2026-12-01T02:00:00Z", updatedAt: "2026-12-09T10:00:00Z" } as const;
  assert.equal(setupScreen({ ...atHub, claimed: false, restore }, false), "restoring");
  assert.equal(setupScreen({ ...done, restore }, false), "restoring");
  assert.equal(setupScreen({ ...atHub, restore: { ...restore, state: "failed", error: "disk full" } }, false), "admin");
  assert.equal(setupScreen({ ...done, restore: { ...restore, state: "restored" } }, false), "sign-in");
});

test("a Hub already set up offers only the SSH step, to the Admin who just finished", () => {
  assert.equal(setupScreen({ ...done, sshKeyStep: true }, true), "ssh");
  assert.equal(setupScreen({ ...done, sshKeyStep: true }, false), "sign-in");
  assert.equal(setupScreen({ ...done, sshKeyStep: false }, true), "home");
});
