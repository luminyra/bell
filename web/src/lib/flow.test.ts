import assert from "node:assert/strict";
import { test } from "node:test";

import type { Channel, Delivery, NotificationView } from "./api";
import { graph, rest, resultOf, ways } from "./flow.ts";

const view = (template: string, deliveries: [Channel, string, string?][], state = "PLANNED", appId = "shop") => ({ appId, notification: { id: "n", template, category: "c", state: `NOTIFICATION_STATE_${state}`, createTime: "", deliveries: deliveries.map(([channel, s, reason]) => ({ id: "d", channel, state: `DELIVERY_STATE_${s}`, reason, createTime: "", updateTime: "" })) } }) as NotificationView;

test("a delivery ends as sent, waiting, not sent or failed, with bell's reason", () => {
  const of = (state: string, reason?: string) => resultOf({ state: `DELIVERY_STATE_${state}` as Delivery["state"], reason });
  assert.deepEqual([of("SENT"), of("DELIVERED"), of("PENDING"), of("SKIPPED", "opted_out"), of("THROTTLED"), of("EXPIRED"), of("FAILED", "refused")], ["sent", "sent", "pending", "notSent:opted_out", "notSent:rate_limited", "notSent:expired", "failed:refused"]);
});

test("ways add up, and what reaches a node leaves it", () => {
  const all = ways([
    view("till.payment.receipt", [["CHANNEL_EMAIL", "SENT"], ["CHANNEL_INBOX", "DELIVERED"]]),
    view("till.payment.receipt", [["CHANNEL_EMAIL", "FAILED", "refused"]]),
    view("order.shipped", [], "ACCEPTED"),
    view("order.shipped", [], "FAILED"),
  ]);
  const { places, bands, total } = graph(all);
  assert.equal(total, 5);
  for (const column of [0, 1, 2, 3]) assert.equal(places.filter((p) => p.column === column).reduce((n, p) => n + p.count, 0), total);
  for (const p of places.filter((p) => p.column > 0)) assert.equal(bands.filter((b) => b.to === p.id).reduce((n, b) => n + b.count, 0), p.count, p.id);
  assert.deepEqual(places.filter((p) => p.column === 0).map((p) => p.key), ["till.payment.receipt", "app:shop"]);
  assert.deepEqual(places.filter((p) => p.column === 3).map((p) => p.key), ["sent", "pending", "failed:refused", "failed:unplanned"]);
});

test("what coffer reports is an event of its own", () => {
  const { places } = graph(ways([view("coffer.approval.requested", [["CHANNEL_INBOX", "DELIVERED"]])]));
  assert.equal(places.find((p) => p.column === 0)!.key, "coffer.approval.requested");
});

test("many templates fold into one, and none is lost", () => {
  const { places, total } = graph(ways(Array.from({ length: 30 }, (_, i) => view(`t${i % 15}`, [["CHANNEL_PUSH", "SENT"]]))), 10);
  const templates = places.filter((p) => p.column === 1);
  assert.equal(templates.length, 11);
  assert.equal(templates.at(-1)!.key, rest);
  assert.equal(templates.reduce((n, p) => n + p.count, 0), total);
});
