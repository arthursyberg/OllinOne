// What the people screens (Users, Restrictions, Password and sign-in) and
// the Tunnel's say about times and choices, kept apart from React so it can
// be tested on its own.

import type { AppRestriction, UserDeletion } from "../api";

/** countdown is the time left until expiresAt as m:ss, rounded up, never below 0:00. */
export function countdown(expiresAt: string, now: number): string {
  const s = Math.max(0, Math.ceil((Date.parse(expiresAt) - now) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/** timeLeft is roughly how long until at, to the nearest hour, or in minutes under an hour, such as a User Deletion's undo window. */
export function timeLeft(at: string, now: number): string {
  const minutes = Math.floor((Date.parse(at) - now) / 60_000);
  if (minutes < 1) return "less than a minute";
  if (minutes < 60) return plural(minutes, "minute");
  return plural(Math.max(1, Math.round(minutes / 60)), "hour");
}

function plural(n: number, unit: string): string {
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
}

/** restrictionSummary says who may open an App under a Restriction. */
export function restrictionSummary(r: AppRestriction): string {
  if (!r.restricted) return "Every User";
  if (r.users.length === 0) return "Nobody";
  if (r.users.length === 1) return `Only ${r.users[0]}`;
  return `Only ${r.users.slice(0, -1).join(", ")} and ${r.users[r.users.length - 1]}`;
}

/** erasureProgress says how far a User Deletion past its undo window has gone. */
export function erasureProgress(d: UserDeletion): string {
  if (!d.erasedAt) return "Being erased now";
  if (d.complete) return "Every App has confirmed";
  const confirmed = d.apps.filter((a) => a.confirmedAt).length;
  return `${confirmed} of ${d.apps.length} App${d.apps.length === 1 ? " has" : "s have"} confirmed`;
}
