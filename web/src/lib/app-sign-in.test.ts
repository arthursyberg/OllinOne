// Run with `npm test` (node --test): which screen the sign-in page shows a
// browser that an App or a Sister App sent to the Hub.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { AppSignInQuestion } from "../api.ts";
import { afterError, appSignInScreen } from "./app-sign-in.ts";

const app: AppSignInQuestion = { appId: "fyi.ollinone.helpwiki", appName: "Help Wiki", phone: false };
const phone: AppSignInQuestion = {
  ...app,
  phone: true,
  deviceName: "Ana's iPhone",
  cancel: "fyi.ollinone.helpwiki.mobile:/signed-in?error=access_denied",
};

test("a phone's sign-in is always asked about, also in a browser already signed in", () => {
  assert.equal(appSignInScreen({ state: "open", question: phone }, "ana").show, "ask");
});

test("an App's own sign-in goes on without a question", () => {
  assert.equal(appSignInScreen({ state: "open", question: app }, "ana").show, "continue");
});

test("whoever is not signed in signs in first", () => {
  assert.equal(appSignInScreen({ state: "open", question: phone }, null).show, "sign-in");
  assert.equal(appSignInScreen({ state: "open", question: app }, null).show, "sign-in");
});

test("a request that has expired or was used says so before anyone types a password", () => {
  assert.equal(appSignInScreen({ state: "expired" }, null).show, "expired");
  assert.equal(appSignInScreen({ state: "expired" }, "ana").show, "expired");
});

test("a User an Admin restricted out is told so, and another account is still asked", () => {
  const request = { state: "open", question: phone, refused: "bo" } as const;
  assert.equal(appSignInScreen(request, "bo").show, "refused");
  assert.equal(appSignInScreen(request, null).show, "sign-in");
  assert.equal(appSignInScreen(request, "ana").show, "ask");
});

test("a phone the User agreed to leads back to its app, and stays there once signed out", () => {
  const request = { state: "approved", question: phone, redirect: "fyi.ollinone.helpwiki.mobile:/signed-in?code=1" } as const;
  assert.equal(appSignInScreen(request, "ana").show, "return");
  assert.equal(appSignInScreen(request, null).show, "return");
  assert.equal(appSignInScreen({ ...request, question: app }, "ana").show, "continue");
});

test("the Hub's refusals say what became of the request", () => {
  const request = { state: "open", question: phone } as const;
  assert.deepEqual(afterError(request, "bo", "sign_in_request_invalid"), { state: "expired" });
  assert.deepEqual(afterError(request, "bo", "app_not_allowed"), { ...request, refused: "bo" });
});

test("a request the Hub does not know is over before its question could be read", () => {
  assert.deepEqual(afterError({ state: "loading" }, null, "sign_in_request_invalid"), { state: "expired" });
});

test("a request stays as it was when the Hub could not answer", () => {
  assert.equal(afterError({ state: "open", question: phone }, "bo", "internal"), null);
});
