import assert from "node:assert/strict";
import { test } from "node:test";

import { problemOf } from "./problems.ts";

test("bell's problems are known by their words", () => {
  assert.deepEqual(problemOf('template "stock.back": the default locale lacks stock.back.push.body'), ["lacks", { channel: "push", part: "body" }]);
  assert.deepEqual(problemOf('template "x": category "arrivals" is not in categories'), ["category", { name: "arrivals" }]);
  assert.deepEqual(problemOf('template "x": fallback of push must be another channel'), ["fallbackSame", { channel: "push" }]);
  assert.equal(problemOf("something new"), null);
});
