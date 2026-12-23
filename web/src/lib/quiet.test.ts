import assert from "node:assert/strict";
import { test } from "node:test";

import { isQuiet, nowIn, spansOf } from "./quiet.ts";

test("quiet hours may run past midnight", () => {
  assert.deepEqual(spansOf("22:00", "07:30"), [[0, 450], [1320, 1440]]);
  assert.deepEqual(spansOf("12:00", "13:00"), [[720, 780]]);
  assert.deepEqual(spansOf("22:00", "00:00"), [[1320, 1440]]);
  assert.deepEqual(spansOf("08:00", "08:00"), []);
  assert.deepEqual(["21:59", "22:00", "06:59", "07:00"].map((t) => isQuiet("22:00", "07:00", t)), [false, true, true, false]);
});

test("the time is the user's, and UTC without a zone that is known", () => {
  const at = new Date("2026-12-24T16:30:00Z");
  assert.equal(nowIn("Asia/Shanghai", at), "00:30");
  assert.equal(nowIn("", at), "16:30");
  assert.equal(nowIn("Mars/Base", at), "16:30");
});
