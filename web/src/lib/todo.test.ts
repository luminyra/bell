import assert from "node:assert/strict";
import { test } from "node:test";

import { linkOf, todoState } from "./todo.ts";

test("an item waits until it was settled or its time is over", () => {
  const now = Date.parse("2026-12-26T08:00:00Z");
  assert.equal(todoState({}, now), "open");
  assert.equal(todoState({ expireTime: "2026-12-26T08:00:01Z" }, now), "open");
  assert.equal(todoState({ expireTime: "2026-12-26T08:00:00Z" }, now), "expired");
  assert.equal(todoState({ expireTime: "2026-12-26T07:00:00Z", closeTime: "2026-12-26T06:00:00Z" }, now), "closed");
});

test("only a web address is a link", () => {
  assert.equal(linkOf({ data: { url: "https://console.example.com/#/apps/shop/reports/7" } }), "https://console.example.com/#/apps/shop/reports/7");
  for (const url of ["", "javascript:alert(1)", "/reports/7", "data:text/html,x"]) assert.equal(linkOf({ data: { url } }), undefined, url);
  assert.equal(linkOf({}), undefined);
});
