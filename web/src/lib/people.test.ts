// Run with `npm test` (Node's own test runner, which strips the types).
import assert from "node:assert/strict";
import { test } from "node:test";

import type { UserDeletion } from "../api.ts";
import { countdown, erasureProgress, restrictionSummary, timeLeft } from "./people.ts";

const now = Date.parse("2026-12-08T12:00:00Z");

test("a Tunnel change's countdown shows minutes and seconds left", () => {
  assert.equal(countdown("2026-12-08T12:05:00Z", now), "5:00");
  assert.equal(countdown("2026-12-08T12:00:09.400Z", now), "0:10");
});

test("an expired Tunnel change counts down to zero, not below", () => {
  assert.equal(countdown("2026-12-08T11:59:00Z", now), "0:00");
});

test("a User Deletion's undo window says roughly how long is left, to the nearest hour", () => {
  assert.equal(timeLeft("2026-12-09T12:00:00Z", now), "24 hours");
  assert.equal(timeLeft("2026-12-09T11:10:00Z", now), "23 hours");
  assert.equal(timeLeft("2026-12-09T11:59:30Z", now), "24 hours");
  assert.equal(timeLeft("2026-12-08T13:20:00Z", now), "1 hour");
  assert.equal(timeLeft("2026-12-08T12:45:00Z", now), "45 minutes");
  assert.equal(timeLeft("2026-12-08T12:01:00Z", now), "1 minute");
  assert.equal(timeLeft("2026-12-08T12:00:20Z", now), "less than a minute");
  assert.equal(timeLeft("2026-12-08T11:00:00Z", now), "less than a minute");
});

test("a Restriction says who may open the App", () => {
  assert.equal(restrictionSummary({ restricted: false, users: [] }), "Every User");
  assert.equal(restrictionSummary({ restricted: true, users: [] }), "Nobody");
  assert.equal(restrictionSummary({ restricted: true, users: ["ana"] }), "Only ana");
  assert.equal(restrictionSummary({ restricted: true, users: ["ana", "bo"] }), "Only ana and bo");
  assert.equal(restrictionSummary({ restricted: true, users: ["ana", "bo", "cy"] }), "Only ana, bo and cy");
});

function deletion(over: Partial<UserDeletion>): UserDeletion {
  return {
    id: "1",
    username: null,
    deletedBy: "ana",
    deletedAt: "2026-12-07T12:00:00Z",
    eraseAt: "2026-12-08T12:00:00Z",
    erasedAt: "2026-12-08T12:00:05Z",
    canUndo: false,
    complete: false,
    apps: [],
    ...over,
  };
}

const app = (name: string, confirmedAt: string | null) => ({ id: name, name, installed: true, attempts: 0, confirmedAt });

test("an erased User's deletion says how many Apps have confirmed erasing them", () => {
  assert.equal(erasureProgress(deletion({ apps: [app("notes", "2026-12-08T12:01:00Z"), app("photos", null)] })), "1 of 2 Apps have confirmed");
  assert.equal(erasureProgress(deletion({ apps: [app("notes", "2026-12-08T12:01:00Z")], complete: true })), "Every App has confirmed");
  assert.equal(erasureProgress(deletion({ apps: [], complete: true })), "Every App has confirmed");
  assert.equal(erasureProgress(deletion({ erasedAt: null })), "Being erased now");
});
