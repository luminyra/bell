import assert from "node:assert/strict";
import { test } from "node:test";

import { problem } from "./problem.ts";

test("problem reads bell's reason and words", () => {
  const info = { title: "Conflict", detail: "The template changed.", details: [{ "@type": "type.googleapis.com/google.rpc.ErrorInfo", reason: "BELL_TEMPLATE_CHANGED", domain: "bell.luminyra.dev" }] };
  assert.deepEqual(problem(JSON.stringify(info)), { message: "The template changed.", reason: "BELL_TEMPLATE_CHANGED" });
  assert.deepEqual(problem(JSON.stringify({ type: "https://bell.luminyra.dev/errors/BELL_NOT_FOUND", title: "Not Found" })), { message: "Not Found", reason: "BELL_NOT_FOUND" });
});

test("problem takes any other answer as it is", () => {
  assert.deepEqual(problem(" bad gateway\n"), { message: "bad gateway", reason: "" });
  assert.deepEqual(problem("null"), { message: "null", reason: "" });
  assert.deepEqual(problem(JSON.stringify({ details: [{ reason: "OTHER" }], message: "x" })), { message: "x", reason: "" });
});
