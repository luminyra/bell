import assert from "node:assert/strict";
import { test } from "node:test";

import type { Overview } from "./api";
import { rate, slots, slotsOf, sums } from "./spans.ts";

const answer = (since: string, sent: number, failed = 0): Overview => ({ since, channels: [{ channel: "CHANNEL_EMAIL", sent: String(sent), failed: String(failed) }] });

test("slots are what each answer has more than the one that reaches less far back", () => {
  const got = slots([answer("c", 3, 1), answer("b", 10, 1), answer("a", 9, 4)]);
  assert.deepEqual(got.map((s) => [s.since, s.sent, s.failed]), [["a", 0, 3], ["b", 7, 0], ["c", 3, 1]]);
});

test("the slots of a range end where it starts", () => {
  for (const hours of [24, 168, 720]) assert.equal(slotsOf(hours).at(-1), hours);
});

test("a rate leaves out what waits or was not to be sent, and nothing has none", () => {
  assert.equal(rate({ ...sums(undefined), sent: 9, failed: 1 }), 0.9);
  assert.equal(rate(sums({ since: "" })), undefined);
});
