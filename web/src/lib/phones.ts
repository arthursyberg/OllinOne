// What "Connect phone" makes of a User's connected phones. No imports but
// types, so `node --test` runs it as it is.
import type { Device } from "../api";

/** newPhone is the phone connected last of those whose ids are not in known, if any. */
export function newPhone(known: ReadonlySet<number>, now: Device[]): Device | undefined {
  return now.filter((d) => !known.has(d.id)).sort((a, b) => b.id - a.id)[0];
}
