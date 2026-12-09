import type { ShopQuery } from "../api.ts";

/** shopQuery reads the Shop's filters from the page address, so Back returns to the same view. */
export function shopQuery(params: URLSearchParams): Required<ShopQuery> {
  const source = params.get("source");
  return {
    q: params.get("q") ?? "",
    category: params.get("category") ?? "",
    source: source === "official" || source === "community" ? source : "",
  };
}

/** shopSearch is the page address's query for the Shop's filters, naming only those in use. */
export function shopSearch(query: ShopQuery): string {
  const params = new URLSearchParams();
  if (query.q) params.set("q", query.q);
  if (query.category) params.set("category", query.category);
  if (query.source) params.set("source", query.source);
  return params.toString();
}
