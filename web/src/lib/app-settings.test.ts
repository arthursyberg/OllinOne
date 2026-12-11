import assert from "node:assert/strict";
import { test } from "node:test";

import type { AppSetting } from "../api.ts";
import { settingDraft, settingValues } from "./app-settings.ts";

const settings: AppSetting[] = [
  { key: "title", label: "Site title", type: "string", default: "Notes", required: false },
  { key: "port", label: "Port", type: "number", required: true },
  { key: "public", label: "Public", type: "boolean", default: true, required: false },
  { key: "token", label: "API token", type: "secret", required: false },
];

test("the install form starts from each setting's default", () => {
  assert.deepEqual(settingDraft(settings), { title: "Notes", port: "", public: true, token: "" });
});

test("a field left empty is not sent, so the App gets its default", () => {
  assert.deepEqual(settingValues(settings, { title: "", port: "8080", public: false, token: "" }), {
    port: 8080,
    public: false,
  });
});

test("text and secrets are sent as typed", () => {
  assert.deepEqual(settingValues(settings, { title: "My notes", port: "1.5", public: true, token: "s3cret" }), {
    title: "My notes",
    port: 1.5,
    public: true,
    token: "s3cret",
  });
});

test("text of only spaces is sent as typed, such as a separator", () => {
  assert.deepEqual(settingValues([settings[0]], { title: " " }), { title: " " });
});
