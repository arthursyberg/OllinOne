import type { AppSetting, SettingValues } from "../api.ts";

/** SettingDraft is the install form's state: what the Admin has typed or ticked, by setting key. */
export type SettingDraft = Record<string, string | boolean>;

/** settingDraft starts the install form from each setting's default. */
export function settingDraft(settings: AppSetting[]): SettingDraft {
  const out: SettingDraft = {};
  for (const s of settings) {
    out[s.key] = s.type === "boolean" ? s.default === true : s.default === undefined ? "" : String(s.default);
  }
  return out;
}

/**
 * settingValues is what installing sends for the App's settings: a field
 * left empty is not sent, so the App gets the setting's default, if it
 * has one.
 */
export function settingValues(settings: AppSetting[], draft: SettingDraft): SettingValues {
  const out: SettingValues = {};
  for (const s of settings) {
    const v = draft[s.key];
    if (s.type === "boolean") out[s.key] = v === true;
    else if (typeof v === "string" && v.trim() !== "") out[s.key] = s.type === "number" ? Number(v) : v;
  }
  return out;
}
