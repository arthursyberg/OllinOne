// Run with `npm test` (node --test). The Hub's other UI has no automated
// tests; these cover the backup status a Backup Destination shows at a glance.
import assert from "node:assert/strict";
import { test } from "node:test";

import { backupGlance, testRestoreGlance, testRestoreSummary } from "./backup-status.ts";

test("a destination never backed up to says so", () => {
  assert.deepEqual(backupGlance({ lastSuccessAt: null, lastFailureAt: null, lastError: "" }), { state: "never" });
});

test("the last successful backup shows when nothing failed since", () => {
  assert.deepEqual(
    backupGlance({ lastSuccessAt: "2026-12-07T02:00:00Z", lastFailureAt: "2026-12-01T02:00:00Z", lastError: "disk full" }),
    { state: "ok", at: "2026-12-07T02:00:00Z" },
  );
});

test("a failure after the last success shows the failure and the last success", () => {
  assert.deepEqual(
    backupGlance({ lastSuccessAt: "2026-12-06T02:00:00Z", lastFailureAt: "2026-12-07T02:00:00Z", lastError: "disk full" }),
    { state: "failed", at: "2026-12-07T02:00:00Z", error: "disk full", lastSuccessAt: "2026-12-06T02:00:00Z" },
  );
});

test("a destination that has only failed shows the failure", () => {
  assert.deepEqual(backupGlance({ lastSuccessAt: null, lastFailureAt: "2026-12-07T02:00:00Z", lastError: "unreachable" }), {
    state: "failed",
    at: "2026-12-07T02:00:00Z",
    error: "unreachable",
    lastSuccessAt: null,
  });
});

test("timestamps are compared as times, not as text", () => {
  // The same instant written with an offset sorts differently as text.
  assert.equal(
    backupGlance({ lastSuccessAt: "2026-12-07T03:00:00+01:00", lastFailureAt: "2026-12-07T02:30:00Z", lastError: "x" }).state,
    "failed",
  );
});

test("a destination never test-restored says so", () => {
  assert.deepEqual(testRestoreGlance({ lastTestAt: null, lastTestApp: "", lastTestError: "" }), { state: "never" });
});

test("a passed Test Restore names what came back intact", () => {
  assert.deepEqual(testRestoreGlance({ lastTestAt: "2026-12-05T03:00:00Z", lastTestApp: "notes", lastTestError: "" }), {
    state: "ok",
    at: "2026-12-05T03:00:00Z",
    app: "notes",
  });
});

test("a failed Test Restore carries its error", () => {
  assert.deepEqual(
    testRestoreGlance({ lastTestAt: "2026-12-05T03:00:00Z", lastTestApp: "notes", lastTestError: "checksum mismatch" }),
    { state: "failed", at: "2026-12-05T03:00:00Z", error: "checksum mismatch" },
  );
});

const describe = (name: string) => ({ "hub-disk": "the Hub's disk", bucket: "your bucket" })[name] ?? name;

test("a Test Restore with nothing to test says there is no backup yet", () => {
  assert.deepEqual(testRestoreSummary([], describe), { ok: true, text: "There is no backup to test yet." });
});

test("a Test Restore where every destination passed says so", () => {
  assert.deepEqual(
    testRestoreSummary(
      [
        { destination: "hub-disk", app: "notes", ok: true },
        { destination: "bucket", app: "hub", ok: true },
      ],
      describe,
    ),
    { ok: true, text: "Every destination test-restored intact." },
  );
});

test("a Test Restore that failed somewhere names where", () => {
  assert.deepEqual(
    testRestoreSummary(
      [
        { destination: "hub-disk", app: "notes", ok: false, error: "x" },
        { destination: "bucket", app: "hub", ok: false, error: "y" },
        { destination: "external", app: "hub", ok: true },
      ],
      describe,
    ),
    { ok: false, text: "The test restore failed for the Hub's disk and your bucket." },
  );
});
