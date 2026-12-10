// What a change of the Tunnel does to the Hub, and what it means when the
// Hub stops answering during one. No imports but types, so `node --test`
// runs it as it is.
import type { TunnelChange, TunnelRoute } from "../api";

/** tidyDomain is the domain an Admin typed as the Hub will read it: no case, https://, or trailing dot or slash. */
export function tidyDomain(typed: string): string {
  return typed
    .trim()
    .toLowerCase()
    .replace(/^https?:\/\//, "")
    .replace(/\/$/, "")
    .replace(/\.$/, "");
}

/** routesFor are the routes a tunnel needs in the Cloudflare dashboard for a Hub at domain; origin is where they lead. */
export function routesFor(domain: string, origin: string): TunnelRoute[] {
  return [`hub.${domain}`, `*.${domain}`].map((hostname) => ({ hostname, service: origin }));
}

/** changeEffects says what asking for a change would do to a Hub at the domain current, for the Admin to confirm. */
export function changeEffects(asked: { token: string; domain: string }, current: string) {
  // Tidied, so typing the domain the Hub has counts as no move.
  const domain = tidyDomain(asked.domain);
  return {
    /** Nobody reaches the Hub while a new token is checked. */
    unreachable: asked.token.trim() !== "",
    /** Every App restarts, every User signs in again and phones pair again. */
    movesDomain: domain !== "" && domain !== current,
  };
}

/**
 * missedAnswer is why a Hub that was at the domain before did not tell how
 * change goes: err is its answer, or null when there was none. A Hub that
 * "moved" saved the change; one that "dropped" it restarted meanwhile.
 */
export function missedAnswer(
  change: Pick<TunnelChange, "domain">,
  before: string,
  err: { status: number; code: string } | null,
): "moved" | "signed-out" | "dropped" | "unreachable" {
  if (!err) return "unreachable";
  if (err.status === 404 && err.code === "no_tunnel_change") return "dropped";
  const moving = change.domain !== before;
  // Every session ends with the old domain, which then serves no Hub.
  if (moving && (err.status === 401 || err.status === 404)) return "moved";
  return err.status === 401 ? "signed-out" : "unreachable";
}

/** changeUnderWay says whether a change has not ended yet. */
export function changeUnderWay(change: Pick<TunnelChange, "state">): boolean {
  return ["connecting", "verifying", "moving", "undoing"].includes(change.state);
}
