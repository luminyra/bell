import assert from "node:assert/strict";
import { test } from "node:test";

import { active, auditSearch, notificationSearch } from "./filters.ts";

test("a search names only what is asked", () => {
  assert.deepEqual(notificationSearch("shop", {}), { appId: "shop" });
  assert.deepEqual(notificationSearch("shop", { recipient: "+8613800138000", template: "a", state: "FAILED", channel: "CHANNEL_SMS", delivery: "SENT" }), {
    appId: "shop", recipient: "+8613800138000", template: "a", state: "NOTIFICATION_STATE_FAILED", channel: "CHANNEL_SMS", deliveryState: "DELIVERY_STATE_SENT",
  });
});

test("days run from the start of the first to the end of the last, here", () => {
  const { since, until } = notificationSearch("shop", { from: "2026-02-28", to: "2026-02-28" });
  assert.equal(since, new Date(2026, 1, 28).toISOString());
  assert.equal(until, new Date(2026, 2, 1).toISOString());
  assert.equal(auditSearch({ to: "2026-12-31" }).until, new Date(2027, 0, 1).toISOString());
});

test("a filter of nothing is not active", () => {
  assert.equal(active({ app: undefined, actor: "" }), false);
  assert.equal(active({ app: "shop" }), true);
});
