// Run with `npm test` (node --test): what the Tunnel screens tell an Admin
// before and during a change of the Tunnel.
import assert from "node:assert/strict";
import { test } from "node:test";

import { changeEffects, changeUnderWay, missedAnswer, routesFor } from "./tunnel-change.ts";

test("a new token cuts the Hub off while it is checked, and restarts nothing", () => {
  const { unreachable, movesDomain } = changeEffects({ token: "eyJ", domain: " " }, "example.com");
  assert.equal(unreachable, true);
  assert.equal(movesDomain, false);
});

test("a new domain moves the Hub; the one it has, however it is typed, does not", () => {
  assert.deepEqual(changeEffects({ token: "", domain: "new.example.org" }, "example.com"), { unreachable: false, movesDomain: true });
  for (const typed of ["example.com", " https://Example.com/ ", "http://example.com.", "EXAMPLE.COM"])
    assert.equal(changeEffects({ token: "eyJ", domain: typed }, "example.com").movesDomain, false, typed);
});

test("sessions end with the old domain, so a refused Admin has been moved to the new one", () => {
  const change = { domain: "new.example.org" };
  assert.equal(missedAnswer(change, "example.com", { status: 401, code: "not_signed_in" }), "moved");
  // The old address stops serving the Hub: the answer is no longer the Hub's own.
  assert.equal(missedAnswer(change, "example.com", { status: 404, code: "unknown" }), "moved");
});

test("a new token on the same domain signs nobody out, so a refused Admin signed out", () => {
  assert.equal(missedAnswer({ domain: "example.com" }, "example.com", { status: 401, code: "not_signed_in" }), "signed-out");
});

test("a Hub that restarted during a change dropped it", () => {
  assert.equal(missedAnswer({ domain: "new.example.org" }, "example.com", { status: 404, code: "no_tunnel_change" }), "dropped");
});

test("no answer, or Cloudflare's own error, only means the Hub is out of reach for now", () => {
  assert.equal(missedAnswer({ domain: "example.com" }, "example.com", null), "unreachable");
  assert.equal(missedAnswer({ domain: "new.example.org" }, "example.com", { status: 530, code: "unknown" }), "unreachable");
});

test("a change is under way until it is saved or everything is back as it was", () => {
  for (const state of ["connecting", "verifying", "moving", "undoing"] as const) assert.equal(changeUnderWay({ state }), true, state);
  for (const state of ["done", "failed", "expired", "cancelled"] as const) assert.equal(changeUnderWay({ state }), false, state);
});

test("a tunnel needs a route for the Hub and one for every App", () => {
  assert.deepEqual(routesFor("example.com", "http://caddy:8081"), [
    { hostname: "hub.example.com", service: "http://caddy:8081" },
    { hostname: "*.example.com", service: "http://caddy:8081" },
  ]);
});
