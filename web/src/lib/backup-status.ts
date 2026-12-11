// How the last backup to a Backup Destination, and the last Test Restore
// from it, went: what the Backups screen shows of each at a glance. No
// imports but types, so `node --test` runs it as it is.
import type { Destination, TestRestoreResult } from "../api";

/** BackupGlance is how the last backup to a Backup Destination went. */
export type BackupGlance =
  | { state: "never" }
  | { state: "ok"; at: string }
  | { state: "failed"; at: string; error: string; lastSuccessAt: string | null };

/**
 * backupGlance says whether the last backup failed: it did when an error
 * was recorded after the last success (or with no success at all).
 */
export function backupGlance(d: Pick<Destination, "lastSuccessAt" | "lastFailureAt" | "lastError">): BackupGlance {
  const failedAfter =
    d.lastError !== "" &&
    d.lastFailureAt !== null &&
    (d.lastSuccessAt === null || Date.parse(d.lastFailureAt) > Date.parse(d.lastSuccessAt));
  if (failedAfter) return { state: "failed", at: d.lastFailureAt!, error: d.lastError, lastSuccessAt: d.lastSuccessAt };
  if (d.lastSuccessAt) return { state: "ok", at: d.lastSuccessAt };
  return { state: "never" };
}

/** TestRestoreGlance is how the last Test Restore from a Backup Destination went. */
export type TestRestoreGlance =
  | { state: "never" }
  | { state: "ok"; at: string; app: string }
  | { state: "failed"; at: string; error: string };

/** testRestoreGlance says whether the last Test Restore passed, and what it brought back. */
export function testRestoreGlance(d: Pick<Destination, "lastTestAt" | "lastTestApp" | "lastTestError">): TestRestoreGlance {
  if (!d.lastTestAt) return { state: "never" };
  if (d.lastTestError) return { state: "failed", at: d.lastTestAt, error: d.lastTestError };
  return { state: "ok", at: d.lastTestAt, app: d.lastTestApp };
}

/**
 * testRestoreSummary is what to tell the Admin after a Test Restore they
 * asked for, naming each destination it failed for by describe(name).
 */
export function testRestoreSummary(
  results: TestRestoreResult[],
  describe: (destination: string) => string,
): { ok: boolean; text: string } {
  if (results.length === 0) return { ok: true, text: "There is no backup to test yet." };
  const failed = results.filter((r) => !r.ok);
  if (failed.length === 0) return { ok: true, text: "Every destination test-restored intact." };
  return { ok: false, text: `The test restore failed for ${failed.map((r) => describe(r.destination)).join(" and ")}.` };
}
