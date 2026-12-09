import assert from "node:assert/strict";
import { test } from "node:test";

import { shopQuery, shopSearch } from "./shop-query.ts";

test("an empty address is the whole Shop", () => {
  assert.deepEqual(shopQuery(new URLSearchParams("")), { q: "", category: "", source: "" });
});

test("the address carries the search, category and Source", () => {
  const q = shopQuery(new URLSearchParams("q=notes&category=Productivity&source=community"));
  assert.deepEqual(q, { q: "notes", category: "Productivity", source: "community" });
});

test("an unknown Source in the address shows both Sources", () => {
  assert.equal(shopQuery(new URLSearchParams("source=everything")).source, "");
});

test("only the filters in use go in the address", () => {
  assert.equal(shopSearch({ q: "", category: "Media", source: "" }), "category=Media");
  assert.equal(shopSearch({ q: "", category: "", source: "" }), "");
  assert.equal(shopSearch({ q: "a b", category: "", source: "official" }), "q=a+b&source=official");
});
